package onetime

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestNewEntregaRawValidoYSuHash(t *testing.T) {
	raw, hash, err := New()
	if err != nil {
		t.Fatal(err)
	}
	if !Valid(raw) {
		t.Fatalf("raw inválido: %q", raw)
	}
	if hash != Hash(raw) {
		t.Fatalf("hash distinto de Hash(raw)")
	}
	if len(hash) != HashLength {
		t.Fatalf("largo del hash = %d", len(hash))
	}
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil || len(b) != 32 {
		t.Fatalf("raw no decodifica a 32 bytes: %v %d", err, len(b))
	}
}

func TestNewEsUnico(t *testing.T) {
	seen := make(map[string]bool)
	for i := 0; i < 1000; i++ {
		raw, hash, err := New()
		if err != nil {
			t.Fatal(err)
		}
		if seen[raw] || seen[hash] {
			t.Fatalf("repetido en la vuelta %d", i)
		}
		seen[raw], seen[hash] = true, true
	}
}

func TestHashConocido(t *testing.T) {
	// SHA-256("") conocido.
	if got := Hash(""); got != "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855" {
		t.Fatalf("Hash(\"\") = %s", got)
	}
}

func TestValidRechaza(t *testing.T) {
	ok := strings.Repeat("a", RawLength)
	if !Valid(ok) {
		t.Fatal("debería aceptar 43 'a'")
	}
	if !Valid(strings.Repeat("Z", 20) + "_-09" + strings.Repeat("x", 19)) {
		t.Fatal("debería aceptar el alfabeto base64url")
	}
	casos := map[string]string{
		"vacío":   "",
		"42":      strings.Repeat("a", 42),
		"44":      strings.Repeat("a", 44),
		"más":     strings.Repeat("a", 42) + "+",
		"barra":   strings.Repeat("a", 42) + "/",
		"igual":   strings.Repeat("a", 42) + "=",
		"punto":   strings.Repeat("a", 42) + ".",
		"espacio": strings.Repeat("a", 42) + " ",
		"nulo":    strings.Repeat("a", 42) + "\x00",
		"unicode": strings.Repeat("a", 41) + "ñ", // ñ ocupa 2 bytes: 43 bytes en total
		"gigante": strings.Repeat("a", 1<<20),
	}
	for name, s := range casos {
		if Valid(s) {
			t.Errorf("%s: aceptó %q", name, s)
		}
	}
}

func TestEqual(t *testing.T) {
	h := Hash("x")
	cases := []struct {
		a, b string
		want bool
	}{
		{h, h, true},
		{h, Hash("y"), false},
		{"", "", false},
		{h, "", false},
		{"", h, false},
		{h, h[:63], false},
		{h, strings.ToUpper(h), false},
	}
	for i, c := range cases {
		if got := Equal(c.a, c.b); got != c.want {
			t.Errorf("caso %d: Equal = %v", i, got)
		}
	}
}
