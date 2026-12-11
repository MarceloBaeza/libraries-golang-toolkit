package requestid

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func FuzzValid(f *testing.F) {
	for _, s := range []string{"", "a", "abc-123_x.y:z", strings.Repeat("a", 128), strings.Repeat("a", 129), "a b", "a\nb", "ñ", "a;b", "\x00"} {
		f.Add(s)
	}
	h := Middleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	f.Fuzz(func(t *testing.T, s string) {
		if Valid(s) {
			if len(s) < 1 || len(s) > MaxLength {
				t.Fatalf("aceptó largo %d", len(s))
			}
			for i := 0; i < len(s); i++ {
				if !strings.ContainsRune("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789._:-", rune(s[i])) {
					t.Fatalf("aceptó el byte %q", s[i])
				}
			}
		}
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		// Se asigna directo para que llegue tal cual, aunque Set lo normalizaría.
		req.Header[http.CanonicalHeaderKey(Header)] = []string{s}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		got := rec.Header().Get(Header)
		if !Valid(got) {
			t.Fatalf("respuesta con id inválido %q para %q", got, s)
		}
		if Valid(s) && got != s {
			t.Fatalf("no respetó %q (dejó %q)", s, got)
		}
	})
}
