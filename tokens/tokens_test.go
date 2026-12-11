package tokens

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const secret = "0123456789abcdef0123456789abcdef"

func tokens(t *testing.T) *Tokens {
	t.Helper()
	issued, err := New(Config{Secret: secret, Issuer: "pruebas", AccessTTL: 15 * time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	return issued
}

func TestNewRechazaConfiguracionInsegura(t *testing.T) {
	if _, err := New(Config{Secret: "corta", Issuer: "pruebas", AccessTTL: 15 * time.Minute}); err == nil {
		t.Error("aceptó una clave corta")
	}
	if _, err := New(Config{Secret: secret, Issuer: "pruebas"}); err == nil {
		t.Error("aceptó expiración en cero")
	}
	if _, err := New(Config{Secret: secret, AccessTTL: time.Minute}); err == nil {
		t.Error("aceptó sin issuer")
	}
}

func TestAccessIdaYVuelta(t *testing.T) {
	issuer := tokens(t)
	raw, err := issuer.IssueAccess(AccessClaims{Subject: "u1", TenantID: "m1"})
	if err != nil {
		t.Fatal(err)
	}
	claims, err := issuer.ParseAccess(raw)
	if err != nil || claims.Subject != "u1" || claims.TenantID != "m1" {
		t.Fatalf("%+v %v", claims, err)
	}
}

func TestUnTokenNoSirveComoElOtro(t *testing.T) {
	issuer := tokens(t)
	access, _ := issuer.IssueAccess(AccessClaims{Subject: "u1"})
	refresh, _ := issuer.IssueRefresh("u1", "", time.Now().Add(time.Hour))
	if _, err := issuer.ParseRefresh(access); err == nil {
		t.Error("un access pasó como refresh")
	}
	if _, err := issuer.ParseAccess(refresh.Token); err == nil {
		t.Error("un refresh pasó como access")
	}
}

func TestRechazaTokenAlterado(t *testing.T) {
	issuer := tokens(t)
	raw, _ := issuer.IssueAccess(AccessClaims{Subject: "u1"})
	parts := strings.Split(raw, ".")
	parts[1] = parts[1][:len(parts[1])-2] + "AA"
	if _, err := issuer.ParseAccess(strings.Join(parts, ".")); err == nil {
		t.Error("aceptó un token alterado")
	}
}

func TestRechazaOtraClaveYAlgoritmoNone(t *testing.T) {
	other, _ := New(Config{Secret: "ffffffffffffffffffffffffffffffff", Issuer: "pruebas", AccessTTL: 15 * time.Minute})
	raw, _ := other.IssueAccess(AccessClaims{Subject: "u1"})
	if _, err := tokens(t).ParseAccess(raw); err == nil {
		t.Error("aceptó otra clave")
	}
	none, _ := jwt.NewWithClaims(jwt.SigningMethodNone, accessClaims{Type: typeAccess}).SignedString(jwt.UnsafeAllowNoneSignatureType)
	if _, err := tokens(t).ParseAccess(none); err == nil {
		t.Error("aceptó alg none")
	}
}

func TestRechazaVencido(t *testing.T) {
	issuer := tokens(t)
	issuer.accessTTL = -1
	raw, _ := issuer.IssueAccess(AccessClaims{Subject: "u1"})
	if _, err := tokens(t).ParseAccess(raw); err == nil {
		t.Error("aceptó un token vencido")
	}
}

func TestLaFamiliaSeConservaAlRotar(t *testing.T) {
	issuer := tokens(t)
	first, _ := issuer.IssueRefresh("u1", "", time.Now().Add(time.Hour))
	next, _ := issuer.IssueRefresh("u1", first.Family, time.Now().Add(time.Hour))
	if next.Family != first.Family || next.JTI == first.JTI {
		t.Fatalf("%+v %+v", first, next)
	}
	claims, err := issuer.ParseRefresh(next.Token)
	if err != nil || claims.JTI != next.JTI || claims.Family != first.Family || claims.Subject != "u1" {
		t.Fatalf("%+v %v", claims, err)
	}
}

// El vencimiento del refresco lo decide la política de sesión (inactividad y tope), no una constante de los tokens: el JWT debe llevar
// exactamente el exp que se le pidió, y no puede nacer vencido.
func TestRefreshLlevaElVencimientoPedido(t *testing.T) {
	issuer := tokens(t)
	want := time.Now().Add(75 * time.Minute).Truncate(time.Second)
	refresh, err := issuer.IssueRefresh("u1", "", want)
	if err != nil {
		t.Fatal(err)
	}
	if !refresh.ExpiresAt.Equal(want) {
		t.Errorf("ExpiresAt = %v, se pidió %v", refresh.ExpiresAt, want)
	}
	var claims refreshClaims
	if _, _, err := jwt.NewParser().ParseUnverified(refresh.Token, &claims); err != nil {
		t.Fatal(err)
	}
	if claims.ExpiresAt == nil || !claims.ExpiresAt.Time.Equal(want) {
		t.Errorf("exp del JWT = %v, se pidió %v", claims.ExpiresAt, want)
	}
}

func TestRefreshNoPuedeNacerVencido(t *testing.T) {
	issuer := tokens(t)
	if _, err := issuer.IssueRefresh("u1", "", time.Now().Add(-time.Second)); err == nil {
		t.Error("emitió un refresco ya vencido")
	}
	if _, err := issuer.IssueRefresh("u1", "", time.Time{}); err == nil {
		t.Error("emitió un refresco sin vencimiento")
	}
}

// El token de acceso nunca vive más allá del tope de la sesión, aunque su duración normal sea mayor.
func TestAccesoNoPasaDelTopeDeLaSesion(t *testing.T) {
	tk := fzTokens(t)
	notAfter := time.Now().Add(2 * time.Second)
	raw, err := tk.IssueAccess(AccessClaims{Subject: "u-1", TenantID: "m-1", NotAfter: notAfter})
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(raw, ".")
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatal(err)
	}
	var claims struct {
		Exp int64 `json:"exp"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil {
		t.Fatal(err)
	}
	if claims.Exp > notAfter.Unix() {
		t.Fatalf("exp %d pasa del tope %d", claims.Exp, notAfter.Unix())
	}
}

func TestAccesoNoSeEmiteConLaSesionTerminada(t *testing.T) {
	tk := fzTokens(t)
	for _, notAfter := range []time.Time{time.Now().Add(-time.Second), time.Now().Add(-24 * time.Hour)} {
		raw, err := tk.IssueAccess(AccessClaims{Subject: "u-1", NotAfter: notAfter})
		if !errors.Is(err, ErrSessionEnded) || raw != "" {
			t.Fatalf("NotAfter %v: token %q, error %v; se esperaba ErrSessionEnded", notAfter, raw, err)
		}
	}
	// Cero sigue siendo «sin tope» y uno futuro, válido.
	if _, err := tk.IssueAccess(AccessClaims{Subject: "u-1"}); err != nil {
		t.Fatalf("sin tope: %v", err)
	}
	if _, err := tk.IssueAccess(AccessClaims{Subject: "u-1", NotAfter: time.Now().Add(time.Minute)}); err != nil {
		t.Fatalf("tope futuro: %v", err)
	}
}

func TestAccessLlevaRolYExtras(t *testing.T) {
	issuer := tokens(t)
	raw, err := issuer.IssueAccess(AccessClaims{Subject: "u1", Role: "admin", Extra: map[string]string{"plan": "pro"}})
	if err != nil {
		t.Fatal(err)
	}
	claims, err := issuer.ParseAccess(raw)
	if err != nil || claims.Role != "admin" || claims.Extra["plan"] != "pro" || claims.TenantID != "" || claims.ID == "" || claims.ExpiresAt.IsZero() {
		t.Fatalf("%+v %v", claims, err)
	}
	if _, err := issuer.IssueAccess(AccessClaims{}); err == nil {
		t.Error("emitió un acceso sin subject")
	}
	if _, err := issuer.IssueRefresh("", "", time.Now().Add(time.Hour)); err == nil {
		t.Error("emitió un refresco sin subject")
	}
}

func TestOtroIssuerNoValidaYLosErroresSonDelPaquete(t *testing.T) {
	other, err := New(Config{Secret: secret, Issuer: "otro", AccessTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := other.IssueAccess(AccessClaims{Subject: "u1"})
	if _, err := tokens(t).ParseAccess(raw); !errors.Is(err, ErrInvalidToken) || !errors.Is(err, jwt.ErrTokenInvalidIssuer) {
		t.Fatalf("otro issuer: %v", err)
	}
	if _, err := tokens(t).ParseRefresh("basura"); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("basura: %v", err)
	}
	expired := tokens(t)
	expired.accessTTL = -time.Minute
	raw, _ = expired.IssueAccess(AccessClaims{Subject: "u1"})
	if _, err := tokens(t).ParseAccess(raw); !errors.Is(err, ErrInvalidToken) || !errors.Is(err, ErrExpired) {
		t.Fatalf("vencido: %v", err)
	}
}
