package requestid

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

var hex32 = regexp.MustCompile(`^[0-9a-f]{32}$`)

func serve(t *testing.T, h http.Handler, incoming *string, header string) (*httptest.ResponseRecorder, string) {
	t.Helper()
	if header == "" {
		header = Header
	}
	var seen string
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = FromContext(r.Context())
		if r.Header.Get(header) != seen {
			t.Errorf("header de la petición %q != contexto %q", r.Header.Get(header), seen)
		}
		w.WriteHeader(http.StatusOK)
	})
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	if incoming != nil {
		req.Header.Set(header, *incoming)
	}
	rec := httptest.NewRecorder()
	if h == nil {
		Middleware(inner).ServeHTTP(rec, req)
	} else {
		h.ServeHTTP(rec, req)
	}
	return rec, seen
}

func ptr[T any](v T) *T { return &v }

func TestRespetaIDValido(t *testing.T) {
	id := "abc-123_x.y:z"
	rec, seen := serve(t, nil, &id, "")
	if got := rec.Header().Get(Header); got != id || seen != id {
		t.Fatalf("respuesta %q, contexto %q", got, seen)
	}
}

func TestReemplazaIDInvalido(t *testing.T) {
	casos := []string{"", strings.Repeat("a", 129), "a b", "a\nb", "ñandú", "a;b"}
	for _, in := range casos {
		rec, seen := serve(t, nil, &in, "")
		got := rec.Header().Get(Header)
		if !hex32.MatchString(got) || seen != got {
			t.Errorf("%q: respuesta %q, contexto %q", in, got, seen)
		}
	}
	rec, _ := serve(t, nil, nil, "")
	if !hex32.MatchString(rec.Header().Get(Header)) {
		t.Errorf("sin header: %q", rec.Header().Get(Header))
	}
	// 128 sí se acepta.
	in := strings.Repeat("a", 128)
	if rec, _ := serve(t, nil, &in, ""); rec.Header().Get(Header) != in {
		t.Error("rechazó 128 bytes")
	}
}

func TestHeaderEnRespuestaDeError(t *testing.T) {
	h := Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "falla", http.StatusInternalServerError)
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != 500 || !hex32.MatchString(rec.Header().Get(Header)) {
		t.Fatalf("code %d, id %q", rec.Code, rec.Header().Get(Header))
	}
}

func TestNoMutaLaPeticionOriginal(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set(Header, "malo id")
	Middleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})).ServeHTTP(httptest.NewRecorder(), req)
	if req.Header.Get(Header) != "malo id" {
		t.Fatalf("mutó la original: %q", req.Header.Get(Header))
	}
	if FromContext(req.Context()) != "" {
		t.Fatal("mutó el contexto original")
	}
}

func TestTrustIncomingFalse(t *testing.T) {
	var seen string
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { seen = FromContext(r.Context()) })
	h := New(Options{TrustIncoming: ptr(false)})(inner)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set(Header, "valido-123")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if got := rec.Header().Get(Header); got == "valido-123" || !hex32.MatchString(got) || seen != got {
		t.Fatalf("respuesta %q, contexto %q", got, seen)
	}
	// TrustIncoming true explícito respeta.
	h = New(Options{TrustIncoming: ptr(true)})(inner)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Header().Get(Header) != "valido-123" {
		t.Fatal("TrustIncoming=true no respetó")
	}
}

func TestHeaderPersonalizado(t *testing.T) {
	h := New(Options{Header: "X-Correlation-ID"})
	id := "corr-1"
	var seen string
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = FromContext(r.Context())
		if r.Header.Get("X-Correlation-ID") != id {
			t.Errorf("header en petición: %q", r.Header.Get("X-Correlation-ID"))
		}
	})
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("X-Correlation-ID", id)
	req.Header.Set(Header, "otro")
	rec := httptest.NewRecorder()
	h(inner).ServeHTTP(rec, req)
	if rec.Header().Get("X-Correlation-ID") != id || seen != id {
		t.Fatalf("respuesta %q, contexto %q", rec.Header().Get("X-Correlation-ID"), seen)
	}
	if rec.Header().Get(Header) != "" {
		t.Fatal("escribió también el header por omisión")
	}
}

func TestGenerate(t *testing.T) {
	inner := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	rec := httptest.NewRecorder()
	New(Options{Generate: func() string { return "mio-1" }})(inner).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Header().Get(Header) != "mio-1" {
		t.Fatalf("no usó Generate: %q", rec.Header().Get(Header))
	}
	for _, bad := range []string{"", "con espacio", strings.Repeat("x", 200)} {
		rec = httptest.NewRecorder()
		New(Options{Generate: func() string { return bad }})(inner).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		if !hex32.MatchString(rec.Header().Get(Header)) {
			t.Errorf("Generate inválido %q dejó %q", bad, rec.Header().Get(Header))
		}
	}
}

func TestContexto(t *testing.T) {
	if FromContext(context.Background()) != "" {
		t.Fatal("contexto vacío trae id")
	}
	if FromContext(NewContext(context.Background(), "x")) != "x" {
		t.Fatal("NewContext no guarda")
	}
}

func decodeLines(t *testing.T, buf *bytes.Buffer) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("línea %q: %v", line, err)
		}
		out = append(out, m)
	}
	return out
}

func TestSlogHandler(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(NewHandler(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo})))
	ctx := NewContext(context.Background(), "req-1")

	log.InfoContext(ctx, "con")
	log.Info("sin")
	log.With("k", "v").InfoContext(ctx, "attrs")
	log.WithGroup("g").InfoContext(ctx, "grupo", "a", 1)
	log.DebugContext(ctx, "oculto")

	lines := decodeLines(t, &buf)
	if len(lines) != 4 {
		t.Fatalf("%d líneas: %s", len(lines), buf.String())
	}
	if lines[0][LogKey] != "req-1" {
		t.Errorf("con ctx: %v", lines[0])
	}
	if _, ok := lines[1][LogKey]; ok {
		t.Errorf("sin ctx trae id: %v", lines[1])
	}
	if lines[2][LogKey] != "req-1" || lines[2]["k"] != "v" {
		t.Errorf("WithAttrs: %v", lines[2])
	}
	g, _ := lines[3]["g"].(map[string]any)
	if g == nil || g[LogKey] != "req-1" {
		t.Errorf("WithGroup: %v", lines[3])
	}
	if NewHandler(slog.NewJSONHandler(&buf, nil)).Enabled(ctx, slog.LevelDebug) {
		t.Error("Enabled no delega")
	}
}
