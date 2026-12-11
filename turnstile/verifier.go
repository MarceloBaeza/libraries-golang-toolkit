// Package turnstile verifica con Cloudflare Turnstile (siteverify) que quien envía un formulario es una persona.
//
// Falla cerrado: si Cloudflare no responde, responde 5xx, manda algo que no es JSON o el secreto es inválido, Verify
// devuelve ErrUnavailable (nunca deja pasar). Un token vacío, de más de 2048 caracteres, rechazado por Cloudflare,
// resuelto en otro dominio u otra acción devuelve ErrFailed. Los errores de red y del servicio se reintentan (3
// intentos de 10 s como máximo cada uno, espera 2 s y 4 s entre ellos) con la misma idempotency_key, para que
// Cloudflare no cuente dos veces el mismo token. Ambos errores se comparan con errors.Is; cuando hay una causa (error de
// red, JSON inválido) va envuelta junto al sentinel.
//
// La respuesta de siteverify se lee con un tope de 64 KiB (maxResponseBytes): una más larga se trata como ilegible
// (ErrUnavailable), sin leerla entera.
//
// Acción: por defecto, si Check.Action y la acción que devuelve Cloudflare vienen las dos, deben coincidir; si
// Cloudflare no trae acción, no se exige. Con Options.RequireAction la acción pasa a ser obligatoria: quien llama debe
// nombrarla en Check.Action y Cloudflare debe devolver exactamente esa (vacía o distinta → ErrFailed). Úsalo cuando el
// widget siempre declara su acción, para que un token resuelto en otro formulario del mismo sitio no sirva aquí.
//
// El token del widget dura 5 minutos y sirve una sola vez. Skip no comprueba nada y es solo para desarrollo.
package turnstile

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"
)

const (
	siteverifyURL = "https://challenges.cloudflare.com/turnstile/v0/siteverify"
	// maxTokenLength es el máximo que documenta Cloudflare; uno más largo no puede ser válido.
	maxTokenLength = 2048
	attempts       = 3
	attemptTimeout = 10 * time.Second
	// maxResponseBytes es lo más que se lee de la respuesta de siteverify (trae unos cientos de bytes).
	maxResponseBytes = 64 << 10
)

var (
	// ErrFailed: la persona no pasó la comprobación (token vacío, vencido, repetido, de otro sitio u otra acción).
	ErrFailed = errors.New("turnstile: no se pudo comprobar que eres una persona")
	// ErrUnavailable: la comprobación no se pudo hacer (Cloudflare caído, secreto inválido, respuesta ilegible).
	// No es culpa de quien llama; se rechaza igual.
	ErrUnavailable = errors.New("turnstile: la comprobación no está disponible")
	// ErrMissingSecret lo devuelve New sin secreto.
	ErrMissingSecret = errors.New("turnstile: falta el secreto del widget")
)

// Check es lo que manda el formulario: el token del widget, la IP de quien llama (opcional) y la acción que declaró el
// widget (opcional; si ambos lados la traen, deben coincidir; con Options.RequireAction es obligatoria).
type Check struct {
	Token  string
	IP     string
	Action string
}

// Checker es lo que implementan Verifier y Skip; conviene depender de esta interfaz.
type Checker interface {
	Verify(ctx context.Context, check Check) error
}

// Options ajusta el Verifier. El valor cero sirve.
type Options struct {
	// Hostname, si no va vacío, exige que el widget se haya resuelto en ese dominio.
	Hostname string
	// HTTPClient reemplaza al cliente por defecto (timeout de 10 s por intento).
	HTTPClient *http.Client
	// Logger recibe los avisos (Cloudflare caído, secreto inválido, otro dominio). nil usa slog.Default().
	Logger *slog.Logger
	// RequireAction exige la acción: Check.Action no puede ir vacía (si va vacía, Verify devuelve ErrFailed sin llamar
	// a Cloudflare: quien llama debe nombrar la acción) y la respuesta de Cloudflare debe traer esa misma acción; si
	// viene vacía o distinta, ErrFailed. En false (valor cero) la acción solo se compara cuando ambos lados la traen.
	RequireAction bool
}

// Verifier valida el token que entrega el widget. Es seguro para usar en paralelo.
type Verifier struct {
	secret   string
	hostname string
	action   bool // RequireAction
	url      string
	client   *http.Client
	logger   *slog.Logger
	backoff  time.Duration
}

// New recibe el secreto del widget (TURNSTILE_SECRET_KEY o similar) y las opciones.
func New(secret string, opts Options) (*Verifier, error) {
	if strings.TrimSpace(secret) == "" {
		return nil, ErrMissingSecret
	}
	client := opts.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: attemptTimeout}
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &Verifier{
		secret: secret, hostname: strings.TrimSpace(opts.Hostname), action: opts.RequireAction, url: siteverifyURL,
		client: client, logger: logger, backoff: 2 * time.Second,
	}, nil
}

type response struct {
	Success    bool     `json:"success"`
	Hostname   string   `json:"hostname"`
	Action     string   `json:"action"`
	ErrorCodes []string `json:"error-codes"`
}

// Verify devuelve nil si Cloudflare aprueba el token, ErrFailed si lo rechaza y ErrUnavailable si no se pudo
// comprobar. Falla cerrado: ante la duda, rechaza. Respeta la cancelación de ctx también durante la espera entre
// reintentos.
func (v *Verifier) Verify(ctx context.Context, check Check) error {
	token := strings.TrimSpace(check.Token)
	if token == "" || len(token) > maxTokenLength {
		return ErrFailed
	}
	if v.action && check.Action == "" {
		v.logger.ErrorContext(ctx, "turnstile: RequireAction sin Check.Action; quien llama debe nombrar la acción")
		return fmt.Errorf("%w: falta la acción esperada", ErrFailed)
	}
	// La misma clave en cada reintento: Cloudflare no cuenta dos veces la misma comprobación.
	key, err := newKey()
	if err != nil {
		return fmt.Errorf("%w: idempotency_key: %w", ErrUnavailable, err)
	}
	body, err := json.Marshal(map[string]string{
		"secret": v.secret, "response": token, "remoteip": check.IP, "idempotency_key": key,
	})
	if err != nil {
		return fmt.Errorf("%w: %w", ErrUnavailable, err)
	}

	last := ErrUnavailable
	for attempt := 0; attempt < attempts; attempt++ {
		if attempt > 0 {
			timer := time.NewTimer(v.backoff << (attempt - 1))
			select {
			case <-ctx.Done():
				timer.Stop()
				return fmt.Errorf("%w: %w (último intento: %w)", ErrUnavailable, ctx.Err(), last)
			case <-timer.C:
			}
		}
		result, retry, err := v.call(ctx, body)
		if err == nil {
			return v.judge(ctx, result, check)
		}
		last = err
		if !retry {
			break
		}
	}
	return last
}

// call devuelve retry en true si vale la pena insistir (red caída o error de Cloudflare). Todo error que devuelve
// envuelve a ErrUnavailable.
func (v *Verifier) call(ctx context.Context, body []byte) (*response, bool, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, v.url, bytes.NewReader(body))
	if err != nil {
		return nil, false, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	request.Header.Set("Content-Type", "application/json")
	reply, err := v.client.Do(request)
	if err != nil {
		v.logger.WarnContext(ctx, "turnstile: sin respuesta", "error", err)
		return nil, true, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	defer func() { _ = reply.Body.Close() }() // solo se leyó: un error al cerrar no cambia el resultado
	if reply.StatusCode >= http.StatusInternalServerError {
		v.logger.WarnContext(ctx, "turnstile: error del servicio", "status", reply.StatusCode)
		return nil, true, fmt.Errorf("%w: HTTP %d", ErrUnavailable, reply.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(reply.Body, maxResponseBytes+1))
	if err != nil {
		v.logger.WarnContext(ctx, "turnstile: respuesta cortada", "status", reply.StatusCode, "error", err)
		return nil, false, fmt.Errorf("%w: respuesta ilegible (HTTP %d): %w", ErrUnavailable, reply.StatusCode, err)
	}
	if len(raw) > maxResponseBytes {
		v.logger.WarnContext(ctx, "turnstile: respuesta demasiado larga", "status", reply.StatusCode)
		return nil, false, fmt.Errorf("%w: respuesta de más de %d bytes (HTTP %d)", ErrUnavailable, maxResponseBytes, reply.StatusCode)
	}
	var result response
	if err := json.Unmarshal(raw, &result); err != nil {
		v.logger.WarnContext(ctx, "turnstile: respuesta ilegible", "status", reply.StatusCode, "error", err)
		return nil, false, fmt.Errorf("%w: respuesta ilegible (HTTP %d): %w", ErrUnavailable, reply.StatusCode, err)
	}
	for _, code := range result.ErrorCodes {
		if code == "internal-error" {
			return nil, true, fmt.Errorf("%w: internal-error de Cloudflare", ErrUnavailable)
		}
	}
	return &result, false, nil
}

func (v *Verifier) judge(ctx context.Context, result *response, check Check) error {
	if !result.Success {
		for _, code := range result.ErrorCodes {
			// Un secreto malo es un error nuestro: no se le echa la culpa a quien envía el formulario.
			if code == "missing-input-secret" || code == "invalid-input-secret" {
				v.logger.ErrorContext(ctx, "turnstile: secreto inválido; revisa el secreto del widget", "code", code)
				return fmt.Errorf("%w: %s", ErrUnavailable, code)
			}
		}
		return ErrFailed
	}
	if v.hostname != "" && result.Hostname != v.hostname {
		v.logger.WarnContext(ctx, "turnstile: comprobación hecha en otro sitio", "hostname", result.Hostname)
		return ErrFailed
	}
	if v.action {
		if result.Action != check.Action {
			v.logger.WarnContext(ctx, "turnstile: acción distinta o ausente", "want", check.Action, "got", result.Action)
			return fmt.Errorf("%w: acción %q, se esperaba %q", ErrFailed, result.Action, check.Action)
		}
		return nil
	}
	if check.Action != "" && result.Action != "" && result.Action != check.Action {
		return ErrFailed
	}
	return nil
}

// newKey arma un UUID v4 al azar para la idempotency_key.
func newKey() (string, error) {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	raw[6] = raw[6]&0x0f | 0x40
	raw[8] = raw[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", raw[0:4], raw[4:6], raw[6:8], raw[8:10], raw[10:]), nil
}

// Skip no comprueba nada y deja pasar todo. Solo para desarrollo, cuando no hay secreto configurado; nunca en producción.
type Skip struct{}

// Verify siempre devuelve nil.
func (Skip) Verify(context.Context, Check) error { return nil }

var (
	_ Checker = (*Verifier)(nil)
	_ Checker = Skip{}
)
