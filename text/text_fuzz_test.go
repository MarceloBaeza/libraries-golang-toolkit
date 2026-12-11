package text

import (
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// fzInvisible dice si son runas que se dibujan en blanco o no se dibujan y que no son Cf ni espacios (marcas que no ocupan lugar).
func fzInvisible(r rune) bool {
	if unicode.IsSpace(r) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Zs, r) || unicode.IsControl(r) {
		return true
	}
	switch r {
	case 0x2800, 0x3164, 0x115F, 0x1160, 0xFFA0, 0x180E, 0xFFFE, 0xFFFF:
		return true
	}
	return false
}

func fzBidi(r rune) bool {
	return (r >= 0x202A && r <= 0x202E) || (r >= 0x2066 && r <= 0x2069)
}

func FuzzSanitize(f *testing.F) {
	for _, s := range []string{
		"", "  Lomo a lo pobre  ", "e\u0301", "\u200b", "⠀ㅤ", "\xff\xfe", "a\x00b", "\u202eabc", "\u2066x\u2069",
		"\ufeff", "\u00ad", "línea\nnueva\ttab", "\r\n", "\u0301", "\U0001F600", "\ufffe\uffff", "\u034f", "\ufe0f",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		out := Sanitize(s)
		if !utf8.ValidString(out) {
			t.Fatalf("salida no UTF-8: %q -> %q", s, out)
		}
		if !norm.NFC.IsNormalString(out) {
			t.Fatalf("salida no NFC: %q -> %q", s, out)
		}
		if out != strings.TrimSpace(out) {
			t.Fatalf("espacios en los bordes: %q -> %q", s, out)
		}
		visible := false
		for _, r := range out {
			if r != '\n' && r != '\r' && r != '\t' && unicode.IsControl(r) {
				t.Fatalf("quedó un control %U: %q -> %q", r, s, out)
			}
			if fzBidi(r) {
				t.Fatalf("quedó un control bidi %U: %q -> %q", r, s, out)
			}
			if !fzInvisible(r) {
				visible = true
			}
		}
		if out != "" && !visible {
			t.Fatalf("texto invisible no quedó vacío: %q -> %q", s, out)
		}
		if again := Sanitize(out); again != out {
			t.Fatalf("no es idempotente: %q -> %q -> %q", s, out, again)
		}
		c, err := Clean(s, 10, true)
		if err == nil && (c == "" || utf8.RuneCountInString(c) > 10) {
			t.Fatalf("Clean aceptó %q -> %q", s, c)
		}
	})
}

// Marcas que no se dibujan solas (U+034F, selectores de variación U+FE00–FE0F y U+E0100–E01EF, Mn y no Cf) no cuentan
// como visibles: un nombre hecho solo de ellas se vería en blanco. Antes HasVisible las contaba como visibles marcas que no se dibujan solas (U+034F, selectores de variación U+FE00–FE0F y
// U+E0100–E01EF, que son Mn y no Cf): un nombre hecho solo de ellas pasa como dato obligatorio presente y se ve en blanco.
func TestNombreDeMarcasInvisiblesQuedaVacio(t *testing.T) {
	for _, s := range []string{"\u034f", "\ufe0f", "\U000E0100", "\u034f\ufe0f"} {
		if got := Sanitize(s); got != "" {
			t.Errorf("Sanitize(%q) = %q, se esperaba vacío", s, got)
		}
	}
}
