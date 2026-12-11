package onetime

import (
	"encoding/base64"
	"strings"
	"testing"
)

func FuzzValid(f *testing.F) {
	raw, _, _ := New()
	for _, s := range []string{"", raw, raw[:42], raw + "a", strings.Repeat("+", 43), strings.Repeat("a", 41) + "ñ", "\x00"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if Valid(s) {
			if len(s) != RawLength {
				t.Fatalf("Valid aceptó largo %d", len(s))
			}
			b, err := base64.RawURLEncoding.DecodeString(s)
			if err != nil || len(b) != 32 {
				t.Fatalf("Valid aceptó %q que no decodifica a 32 bytes (%v)", s, err)
			}
		}
		h := Hash(s)
		if len(h) != HashLength {
			t.Fatalf("hash de largo %d", len(h))
		}
		for i := 0; i < len(h); i++ {
			c := h[i]
			if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
				t.Fatalf("hash con %q", c)
			}
		}
		if !Equal(h, Hash(s)) {
			t.Fatal("Equal(Hash(s), Hash(s)) = false")
		}
	})
}
