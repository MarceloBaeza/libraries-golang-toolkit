package turnstile

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type captured struct {
	Secret, Response, RemoteIP, Key string
}

// fake responde según el guion; cada elemento atiende una llamada.
func fake(t *testing.T, replies ...func(http.ResponseWriter, captured)) (*Verifier, *atomic.Int32, *[]captured) {
	t.Helper()
	var calls atomic.Int32
	seen := &[]captured{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		got := captured{body["secret"], body["response"], body["remoteip"], body["idempotency_key"]}
		*seen = append(*seen, got)
		index := int(calls.Add(1)) - 1
		if index >= len(replies) {
			index = len(replies) - 1
		}
		replies[index](w, got)
	}))
	t.Cleanup(server.Close)
	v, err := New("secreto", Options{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	v.url, v.backoff = server.URL, time.Millisecond
	return v, &calls, seen
}

func reply(body string) func(http.ResponseWriter, captured) {
	return func(w http.ResponseWriter, _ captured) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}
}

func status(code int) func(http.ResponseWriter, captured) {
	return func(w http.ResponseWriter, _ captured) { w.WriteHeader(code) }
}

var check = Check{Token: "tok", IP: "9.9.9.9", Action: "register"}

func TestPasaCuandoCloudflareAprueba(t *testing.T) {
	v, _, seen := fake(t, reply(`{"success":true,"hostname":"ejemplo.cl","action":"register"}`))
	if err := v.Verify(context.Background(), check); err != nil {
		t.Fatal(err)
	}
	got := (*seen)[0]
	if got.Secret != "secreto" || got.Response != "tok" || got.RemoteIP != "9.9.9.9" || got.Key == "" {
		t.Fatalf("lo enviado = %+v", got)
	}
}

func TestRechazaCuandoCloudflareRechaza(t *testing.T) {
	for name, body := range map[string]string{
		"token inválido": `{"success":false,"error-codes":["invalid-input-response"]}`,
		"duplicado":      `{"success":false,"error-codes":["timeout-or-duplicate"]}`,
		"sin códigos":    `{"success":false}`,
	} {
		v, calls, _ := fake(t, reply(body))
		if err := v.Verify(context.Background(), check); !errors.Is(err, ErrFailed) {
			t.Errorf("%s: error = %v", name, err)
		}
		if calls.Load() != 1 {
			t.Errorf("%s: se reintentó un rechazo definitivo (%d llamadas)", name, calls.Load())
		}
	}
}

func TestUnSecretoMaloEsUnProblemaNuestroNoDeQuienSeRegistra(t *testing.T) {
	v, _, _ := fake(t, reply(`{"success":false,"error-codes":["invalid-input-secret"]}`))
	if err := v.Verify(context.Background(), check); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("error = %v", err)
	}
}

func TestSinTokenOConTokenEnormeNiSiquieraLlamaACloudflare(t *testing.T) {
	v, calls, _ := fake(t, reply(`{"success":true}`))
	for _, token := range []string{"", "   ", strings.Repeat("x", maxTokenLength+1)} {
		if err := v.Verify(context.Background(), Check{Token: token}); !errors.Is(err, ErrFailed) {
			t.Errorf("token de %d caracteres: %v", len(token), err)
		}
	}
	if calls.Load() != 0 {
		t.Fatalf("se llamó a Cloudflare %d veces", calls.Load())
	}
}

func TestReintentaConLaMismaClaveYSeRecuperaDeUnError500(t *testing.T) {
	v, calls, seen := fake(t, status(http.StatusInternalServerError), status(http.StatusBadGateway), reply(`{"success":true}`))
	if err := v.Verify(context.Background(), check); err != nil {
		t.Fatalf("debía recuperarse: %v", err)
	}
	if calls.Load() != 3 {
		t.Fatalf("llamadas = %d", calls.Load())
	}
	if (*seen)[0].Key != (*seen)[1].Key || (*seen)[1].Key != (*seen)[2].Key {
		t.Fatal("cada reintento debe llevar la misma idempotency_key")
	}
}

func TestFallaCerradoSiCloudflareNoResponde(t *testing.T) {
	v, calls, _ := fake(t, status(http.StatusServiceUnavailable))
	if err := v.Verify(context.Background(), check); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("error = %v: nunca debe dejar pasar", err)
	}
	if calls.Load() != attempts {
		t.Fatalf("llamadas = %d, se esperaban %d", calls.Load(), attempts)
	}
}

func TestReintentaConInternalError(t *testing.T) {
	v, calls, _ := fake(t, reply(`{"success":false,"error-codes":["internal-error"]}`), reply(`{"success":true}`))
	if err := v.Verify(context.Background(), check); err != nil || calls.Load() != 2 {
		t.Fatalf("error = %v, llamadas = %d", err, calls.Load())
	}
}

func TestUnaRespuestaQueNoEsJSONFallaCerrado(t *testing.T) {
	v, _, _ := fake(t, reply(`<html>oops</html>`))
	if err := v.Verify(context.Background(), check); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("error = %v", err)
	}
}

func TestSeAbandonaSiSeCancelaElContexto(t *testing.T) {
	v, _, _ := fake(t, status(http.StatusInternalServerError))
	v.backoff = time.Hour
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	started := time.Now()
	if err := v.Verify(ctx, check); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("error = %v", err)
	}
	if time.Since(started) > 2*time.Second {
		t.Fatal("no respetó la cancelación del contexto")
	}
}

func TestExigeElDominioYLaAccionCuandoSePiden(t *testing.T) {
	v, _, _ := fake(t, reply(`{"success":true,"hostname":"otro.com","action":"register"}`))
	v.hostname = "ejemplo.cl"
	if err := v.Verify(context.Background(), check); !errors.Is(err, ErrFailed) {
		t.Fatalf("otro dominio = %v", err)
	}

	v, _, _ = fake(t, reply(`{"success":true,"hostname":"ejemplo.cl","action":"forgot"}`))
	v.hostname = "ejemplo.cl"
	if err := v.Verify(context.Background(), check); !errors.Is(err, ErrFailed) {
		t.Fatalf("otra acción = %v", err)
	}

	// Si el widget no declaró acción, no se exige: no es un motivo para rechazar.
	v, _, _ = fake(t, reply(`{"success":true,"hostname":"ejemplo.cl"}`))
	v.hostname = "ejemplo.cl"
	if err := v.Verify(context.Background(), check); err != nil {
		t.Fatalf("sin acción = %v", err)
	}
}

func TestSkipDejaPasarSoloParaDesarrollo(t *testing.T) {
	if err := (Skip{}).Verify(context.Background(), Check{}); err != nil {
		t.Fatal(err)
	}
}

func TestNewExigeSecreto(t *testing.T) {
	for _, secret := range []string{"", "   "} {
		if _, err := New(secret, Options{}); !errors.Is(err, ErrMissingSecret) {
			t.Errorf("New(%q) = %v", secret, err)
		}
	}
	v, err := New("s", Options{Hostname: " ejemplo.cl "})
	if err != nil || v.hostname != "ejemplo.cl" || v.client.Timeout != attemptTimeout || v.logger == nil {
		t.Fatalf("New con opciones por defecto: %+v, %v", v, err)
	}
}

func TestElErrorDeRedConservaLaCausa(t *testing.T) {
	v, _, _ := fake(t, reply(`{}`))
	v.url = "http://127.0.0.1:1/nada" // puerto cerrado
	err := v.Verify(context.Background(), check)
	if !errors.Is(err, ErrUnavailable) || err.Error() == ErrUnavailable.Error() {
		t.Fatalf("error = %v: debe envolver la causa", err)
	}
}
