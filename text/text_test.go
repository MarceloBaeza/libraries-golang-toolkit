package text

import (
	"errors"
	"strings"
	"testing"
)

// Hallazgo M3.12: nombres de solo caracteres invisibles (se ven en blanco) y controles bidireccionales guardados tal cual.
func TestSanitizeTextLimpiaLosTextosDePersonas(t *testing.T) {
	casos := map[string]string{
		"Caf\u00e9":                            "Caf\u00e9",
		"  Caf\u00e9  ":                        "Caf\u00e9",
		"Cafe\u0301":                           "Caf\u00e9",                       // NFD a NFC
		"\u202Eevil.exe":                       "evil.exe",                        // anulacion de direccion
		"a\u202Ab\u202C":                       "ab",                              // incrustaciones
		"\u2066x\u2069":                        "x",                               // aislados
		"a\u0007b\u001b[31m\u007fc":            "ab[31mc",                         // controles
		"l\u00ednea 1\nl\u00ednea 2\tcol":      "l\u00ednea 1\nl\u00ednea 2\tcol", // salto y tabulacion se conservan
		"\u200b":                               "",                                // solo un espacio de ancho cero
		"\u200b\u200c\u200d\u2060\ufeff\u00ad": "",
		"\u2800":                               "", // braille vacio
		"\u3164":                               "", // filler de hangul
		" \t\n ":                               "",
		"\U0001F468\u200d\U0001F469\u200d\U0001F467": "\U0001F468\u200d\U0001F469\u200d\U0001F467", // ZWJ dentro de un emoji se respeta
		"a\u200bb":           "a\u200bb", // invisible entre letras: no se toca
		"\u65e5\u672c\u8a9e": "\u65e5\u672c\u8a9e",
		"\xff\xfe":           "\uFFFD", // UTF-8 invalido: una sustitucion por tramo
		"\u0000a\u0000":      "a",
	}
	for entrada, esperado := range casos {
		if got := Sanitize(entrada); got != esperado {
			t.Errorf("Sanitize(%+q) = %+q, esperaba %+q", entrada, got, esperado)
		}
	}
}

func TestUnNombreInvisibleEsUnDatoFaltante(t *testing.T) {
	for _, v := range []string{"\u200b", "\u2800", "\u3164", " \u200c "} {
		if _, err := Clean(v, 50, true); !errors.Is(err, ErrRequired) {
			t.Errorf("%+q no es un nombre: debe rechazarse como dato obligatorio", v)
		}
		if got, err := Clean(v, 50, false); err != nil || got != "" {
			t.Errorf("%+q en un dato opcional debe quedar vacio, quedo %+q (err %v)", v, got, err)
		}
	}
}

func TestCleanRespetaElTopeEnRunas(t *testing.T) {
	if got, err := Clean("  ñandú  ", 5, true); err != nil || got != "ñandú" {
		t.Fatalf("Clean = %q, %v", got, err)
	}
	if _, err := Clean(strings.Repeat("ñ", 6), 5, true); !errors.Is(err, ErrTooLong) {
		t.Fatalf("6 runas con tope 5: %v", err)
	}
	if got, err := Clean(strings.Repeat("a", 1000), 0, false); err != nil || len(got) != 1000 {
		t.Fatalf("sin tope: %d, %v", len(got), err)
	}
}
