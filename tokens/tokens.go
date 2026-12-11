// Package tokens firma y valida los JWT de una sesión: un token de acceso de vida corta y un token de refresco que
// pertenece a una «familia» (la sesión), con golang-jwt v5 y HS256.
//
//   - Ambos tokens usan la misma clave; el claim «typ» impide presentar uno como el otro.
//   - Solo se acepta HS256 (nunca «none» ni otro algoritmo), con el issuer configurado y decodificación base64 estricta
//     (sin ella, cambiar el último carácter de la firma dejaba el token válido).
//   - El vencimiento del refresco no es una constante: lo decide la política de sesión de quien llama (inactividad,
//     tope absoluto) y llega en cada IssueRefresh. El acceso dura Config.AccessTTL, acotado por AccessClaims.NotAfter.
//   - Rotación: IssueRefresh con family vacío inicia una sesión nueva; con la familia del refresco anterior la continúa.
//     Guardar el JTI de cada refresco emitido permite detectar la reutilización de uno ya rotado y revocar la familia
//     entera; eso lo hace quien llama (este paquete no tiene estado).
//
// Todo error de Parse* envuelve a ErrInvalidToken (y a ErrExpired si venció), además del error original de jwt.
package tokens

import (
	"errors"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

const (
	typeAccess  = "access"
	typeRefresh = "refresh"

	// MinSecretLength es el largo mínimo de Config.Secret, en bytes (256 bits para HS256).
	MinSecretLength = 32
)

var (
	// ErrInvalidToken: el token no es válido (firma, algoritmo, issuer, tipo, claims faltantes, formato o vencido).
	ErrInvalidToken = errors.New("tokens: token inválido")
	// ErrExpired: el token venció. Siempre viene junto con ErrInvalidToken.
	ErrExpired = errors.New("tokens: token vencido")
	// ErrSessionEnded lo devuelve IssueAccess cuando AccessClaims.NotAfter (el tope de la sesión) no es cero y ya pasó
	// (o es ahora): la sesión terminó y no se emite un acceso nacido vencido. Quien llama debe pedir iniciar sesión de
	// nuevo, no reintentar.
	ErrSessionEnded = errors.New("tokens: la sesión ya terminó")
)

// signingMethod es el único algoritmo aceptado. Es un valor de golang-jwt que nunca se modifica.
var signingMethod = jwt.SigningMethodHS256

// Config configura New.
type Config struct {
	// Secret es la clave HMAC, de al menos MinSecretLength bytes.
	Secret string
	// Issuer va en «iss» y se exige al validar (p. ej. el nombre del servicio). Obligatorio.
	Issuer string
	// AccessTTL es la vida del token de acceso. Mayor que cero.
	AccessTTL time.Duration
}

// AccessClaims es lo que viaja en el token de acceso.
type AccessClaims struct {
	// Subject es el usuario («sub»). Obligatorio.
	Subject string
	// TenantID es opcional («tid»): la organización, el local o la membresía con que actúa el usuario.
	TenantID string
	// Role es opcional («role»). Si el rol puede cambiar mientras el token vive, conviene leerlo de la base en vez de
	// confiar en este claim.
	Role string
	// Extra son claims propios de la aplicación («ext»), opcionales. No guardar secretos: el JWT no va cifrado.
	Extra map[string]string
	// NotAfter, si no es cero, acota el vencimiento al emitir: el token nunca vive más allá del tope de la sesión. Si ya
	// no está en el futuro, IssueAccess devuelve ErrSessionEnded. Solo se usa en IssueAccess; ParseAccess no lo llena.
	NotAfter time.Time

	// ID («jti») y ExpiresAt («exp») los llena ParseAccess; IssueAccess los ignora.
	ID        string
	ExpiresAt time.Time
}

// IssuedRefresh es un token de refresco recién firmado.
type IssuedRefresh struct {
	Token     string
	JTI       string
	Family    string
	ExpiresAt time.Time
}

// RefreshClaims son los datos de un token de refresco con firma y vigencia válidas.
type RefreshClaims struct {
	Subject   string
	JTI       string
	Family    string
	ExpiresAt time.Time
}

type accessClaims struct {
	TenantID string            `json:"tid,omitempty"`
	Role     string            `json:"role,omitempty"`
	Extra    map[string]string `json:"ext,omitempty"`
	Type     string            `json:"typ"`
	jwt.RegisteredClaims
}

type refreshClaims struct {
	Family string `json:"fam"`
	Type   string `json:"typ"`
	jwt.RegisteredClaims
}

// Tokens firma y valida con HS256. Es inmutable y seguro para usar en paralelo.
type Tokens struct {
	secret    []byte
	issuer    string
	accessTTL time.Duration
}

// New rechaza una configuración que permitiría forjar tokens o los emitiría vencidos.
func New(cfg Config) (*Tokens, error) {
	if len(cfg.Secret) < MinSecretLength {
		return nil, fmt.Errorf("tokens: la clave debe tener al menos %d bytes", MinSecretLength)
	}
	if cfg.Issuer == "" {
		return nil, errors.New("tokens: falta el issuer")
	}
	if cfg.AccessTTL <= 0 {
		return nil, errors.New("tokens: AccessTTL debe ser mayor que 0")
	}
	return &Tokens{secret: []byte(cfg.Secret), issuer: cfg.Issuer, accessTTL: cfg.AccessTTL}, nil
}

func (t *Tokens) registered(subject string, expires time.Time) jwt.RegisteredClaims {
	now := time.Now()
	return jwt.RegisteredClaims{
		ID:        uuid.NewString(),
		Issuer:    t.issuer,
		Subject:   subject,
		IssuedAt:  jwt.NewNumericDate(now),
		NotBefore: jwt.NewNumericDate(now),
		ExpiresAt: jwt.NewNumericDate(expires),
	}
}

// IssueAccess firma un token de acceso que vence en AccessTTL (o en claims.NotAfter, si es antes). Con un NotAfter no
// cero que ya no está en el futuro devuelve ErrSessionEnded.
func (t *Tokens) IssueAccess(claims AccessClaims) (string, error) {
	if claims.Subject == "" {
		return "", errors.New("tokens: falta el subject")
	}
	now := time.Now()
	if !claims.NotAfter.IsZero() && !claims.NotAfter.After(now) {
		return "", ErrSessionEnded
	}
	expires := now.Add(t.accessTTL)
	if !claims.NotAfter.IsZero() && claims.NotAfter.Before(expires) {
		expires = claims.NotAfter
	}
	token := jwt.NewWithClaims(signingMethod, accessClaims{
		TenantID: claims.TenantID, Role: claims.Role, Extra: claims.Extra, Type: typeAccess,
		RegisteredClaims: t.registered(claims.Subject, expires),
	})
	signed, err := token.SignedString(t.secret)
	if err != nil {
		return "", fmt.Errorf("tokens: firmar el acceso: %w", err)
	}
	return signed, nil
}

// ParseAccess valida un token de acceso y devuelve sus claims.
func (t *Tokens) ParseAccess(raw string) (AccessClaims, error) {
	var claims accessClaims
	if err := t.parse(raw, &claims); err != nil {
		return AccessClaims{}, err
	}
	if claims.Type != typeAccess || claims.Subject == "" {
		return AccessClaims{}, fmt.Errorf("%w: %w", ErrInvalidToken, jwt.ErrTokenInvalidClaims)
	}
	out := AccessClaims{
		Subject: claims.Subject, TenantID: claims.TenantID, Role: claims.Role, Extra: claims.Extra, ID: claims.ID,
	}
	if claims.ExpiresAt != nil {
		out.ExpiresAt = claims.ExpiresAt.Time
	}
	return out, nil
}

// IssueRefresh firma un token de refresco para subject que vence exactamente en expiresAt (el JWT lleva ese exp, al
// segundo). Con family vacío inicia una familia nueva; con una existente, la continúa (rotación). Falla si expiresAt
// no es futuro.
func (t *Tokens) IssueRefresh(subject, family string, expiresAt time.Time) (IssuedRefresh, error) {
	if subject == "" {
		return IssuedRefresh{}, errors.New("tokens: falta el subject")
	}
	if !expiresAt.After(time.Now()) {
		return IssuedRefresh{}, errors.New("tokens: el token de refresco ya nace vencido")
	}
	if family == "" {
		family = uuid.NewString()
	}
	registered := t.registered(subject, expiresAt)
	token, err := jwt.NewWithClaims(signingMethod, refreshClaims{
		Family: family, Type: typeRefresh, RegisteredClaims: registered,
	}).SignedString(t.secret)
	if err != nil {
		return IssuedRefresh{}, fmt.Errorf("tokens: firmar el refresco: %w", err)
	}
	return IssuedRefresh{Token: token, JTI: registered.ID, Family: family, ExpiresAt: registered.ExpiresAt.Time}, nil
}

// ParseRefresh valida un token de refresco y devuelve sus claims. No sabe si ya se rotó: eso lo revisa quien llama
// contra los JTI guardados.
func (t *Tokens) ParseRefresh(raw string) (RefreshClaims, error) {
	var claims refreshClaims
	if err := t.parse(raw, &claims); err != nil {
		return RefreshClaims{}, err
	}
	if claims.Type != typeRefresh || claims.Subject == "" || claims.ID == "" || claims.Family == "" {
		return RefreshClaims{}, fmt.Errorf("%w: %w", ErrInvalidToken, jwt.ErrTokenInvalidClaims)
	}
	out := RefreshClaims{Subject: claims.Subject, JTI: claims.ID, Family: claims.Family}
	if claims.ExpiresAt != nil {
		out.ExpiresAt = claims.ExpiresAt.Time
	}
	return out, nil
}

func (t *Tokens) parse(raw string, claims jwt.Claims) error {
	_, err := jwt.ParseWithClaims(raw, claims, func(token *jwt.Token) (any, error) {
		if token.Method != signingMethod {
			return nil, jwt.ErrSignatureInvalid
		}
		return t.secret, nil
	}, jwt.WithIssuer(t.issuer),
		jwt.WithValidMethods([]string{signingMethod.Alg()}),
		jwt.WithExpirationRequired(),
		// Decodificación estricta: sin ella, los bits de relleno del último carácter de la firma no se revisan y un token
		// con ese carácter cambiado seguía siendo válido (maleabilidad).
		jwt.WithStrictDecoding())
	if err == nil {
		return nil
	}
	if errors.Is(err, jwt.ErrTokenExpired) {
		return fmt.Errorf("%w: %w: %w", ErrInvalidToken, ErrExpired, err)
	}
	return fmt.Errorf("%w: %w", ErrInvalidToken, err)
}
