package text

import (
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
	"pgregory.net/rapid"
)

// textoHostil mezcla bytes inválidos, controles, bidi, invisibles, combinantes y texto normal.
func textoHostil() *rapid.Generator[string] {
	special := []rune{
		0, 1, 0x1B, 0x7F, 0x85, 0x9F, '\n', '\r', '\t', ' ', 0xA0, 0x2028, 0x2029,
		0x202A, 0x202B, 0x202C, 0x202D, 0x202E, 0x2066, 0x2067, 0x2068, 0x2069, 0x200E, 0x200F, 0x061C,
		0x200B, 0x2060, 0xFEFF, 0xAD, 0x2800, 0x3164, 0xFFFE, 0xFFFF, 0xFFFD,
		'e', 0x0301, 0x0327, 0x00E9, 'A', 0x212B, 0x1100, 0x1161, 0x11A8, 'n', 0x0303,
	}
	piece := rapid.OneOf(
		rapid.Map(rapid.SampledFrom(special), func(r rune) string { return string(r) }),
		rapid.String(),
		rapid.Map(rapid.SliceOfN(rapid.Byte(), 1, 4), func(b []byte) string { return string(b) }),
	)
	return rapid.Map(rapid.SliceOfN(piece, 0, 12), func(parts []string) string { return strings.Join(parts, "") })
}

func TestPropSanitizeTextEsIdempotente(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		in := textoHostil().Draw(t, "texto")
		once := Sanitize(in)
		if twice := Sanitize(once); twice != once {
			t.Fatalf("no idempotente: %q -> %q -> %q", in, once, twice)
		}
	})
}

func TestPropSanitizeTextDejaTextoSeguro(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		in := textoHostil().Draw(t, "texto")
		out := Sanitize(in)
		if !utf8.ValidString(out) {
			t.Fatalf("UTF-8 inválido: %q", out)
		}
		if !norm.NFC.IsNormalString(out) {
			t.Fatalf("no está en NFC: %q", out)
		}
		if strings.TrimSpace(out) != out {
			t.Fatalf("quedan espacios en los bordes: %q", out)
		}
		if out != "" && !HasVisible(out) {
			t.Fatalf("no vacío sin nada visible: %q", out)
		}
		for _, r := range out {
			if unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t' {
				t.Fatalf("control %U en %q", r, out)
			}
			if (r >= 0x202A && r <= 0x202E) || (r >= 0x2066 && r <= 0x2069) {
				t.Fatalf("control bidireccional %U en %q", r, out)
			}
		}
	})
}

// Bidi_Control de Unicode incluye además U+061C, U+200E y U+200F (marcas de dirección).
func TestPropSanitizeTextQuitaTodoBidiControl(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		out := Sanitize(textoHostil().Draw(t, "texto"))
		for _, r := range out {
			if unicode.Is(unicode.Bidi_Control, r) {
				t.Fatalf("Bidi_Control %U en %q", r, out)
			}
		}
	})
}

func TestEjemploSanitizeDejaMarcasDeDireccion(t *testing.T) {
	for _, r := range []rune{0x061C, 0x200E, 0x200F} {
		in := "Mesa" + string(r) + "12"
		if out := Sanitize(in); strings.ContainsRune(out, r) {
			t.Logf("QA-P2: %U sobrevive: %q", r, out)
		}
	}
}

func TestPropSanitizeTextConservaTextoComun(t *testing.T) {
	letters := []rune("abcdefghijklmnñopqrstuvwxyzáéíóúüÁÉÍÓÚÑ0123456789 .,-'")
	rapid.Check(t, func(t *rapid.T) {
		in := rapid.StringOf(rapid.SampledFrom(letters)).Draw(t, "texto")
		want := strings.TrimSpace(in)
		if !HasVisible(want) {
			want = ""
		}
		if got := Sanitize(in); got != want {
			t.Fatalf("alteró texto común: %q -> %q (esperado %q)", in, got, want)
		}
	})
}
