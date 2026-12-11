package onetime

import (
	"testing"

	"pgregory.net/rapid"
)

func TestPropNewSiempreValidoYCoincide(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		raw, hash, err := New()
		if err != nil {
			t.Fatal(err)
		}
		if !Valid(raw) || !Equal(Hash(raw), hash) {
			t.Fatalf("raw %q / hash %q no cuadran", raw, hash)
		}
	})
}

func TestPropOtroRawNoCoincide(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		raw, hash, err := New()
		if err != nil {
			t.Fatal(err)
		}
		other := rapid.String().Filter(func(s string) bool { return s != raw }).Draw(t, "otro")
		if Equal(Hash(other), hash) {
			t.Fatalf("%q coincide con el hash de %q", other, raw)
		}
	})
}

func TestPropUnCaracterCambiadoSigueValidoSoloSiEsBase64URL(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		raw, _, _ := New()
		i := rapid.IntRange(0, RawLength-1).Draw(t, "pos")
		c := rapid.Byte().Draw(t, "byte")
		b := []byte(raw)
		b[i] = c
		allowed := c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '-'
		if Valid(string(b)) != allowed {
			t.Fatalf("byte %q en %d: Valid = %v", c, i, !allowed)
		}
	})
}
