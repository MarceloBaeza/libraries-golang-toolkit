// Package text deja el texto que escribe una persona (nombres, comentarios, descripciones) en una forma segura para
// guardarlo y mostrarlo: UTF-8 válido, NFC, sin controles ni controles bidireccionales, sin espacios en los bordes, y
// vacío si no trae nada visible. Sin estado: funciones puras, seguras en paralelo.
package text

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// Sanitize deja un texto escrito por una persona en su forma segura para guardarlo y mostrarlo:
//   - UTF-8 válido y en NFC (la «é» de una letra y la de e + acento son lo mismo);
//   - sin caracteres de control (salvo salto de línea y tabulación) ni controles bidireccionales, que invierten el texto que
//     los rodea y sirven para disfrazar nombres;
//   - sin espacios en los bordes, y un texto que no trae nada visible (solo espacios invisibles, como U+200B) queda vacío:
//     para un dato obligatorio eso es «falta el dato», no un nombre en blanco.
//
// Es idempotente: Sanitize(Sanitize(s)) == Sanitize(s).
func Sanitize(value string) string {
	if !utf8.ValidString(value) {
		value = strings.ToValidUTF8(value, "\uFFFD")
	}
	value = strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\r' || r == '\t':
			return r
		case unicode.IsControl(r):
			return -1
		case r >= 0x202A && r <= 0x202E, r >= 0x2066 && r <= 0x2069: // embeddings, overrides y aislados bidireccionales
			return -1
		case r == 0x200E || r == 0x200F || r == 0x061C: // marcas de dirección LRM, RLM y ALM (también Bidi_Control; QA-P2)
			return -1
		case r == 0xFFFE || r == 0xFFFF:
			return -1
		}
		return r
	}, value)
	value = norm.NFC.String(strings.TrimSpace(value))
	if !HasVisible(value) {
		return ""
	}
	return value
}

// HasVisible dice si el texto trae algo que se vea: no cuenta espacios, caracteres de formato (U+200B, U+2060, U+FEFF, guion
// blando…), los «rellenos» que se dibujan en blanco (braille vacío, filler de hangul) ni las marcas que no se dibujan solas
// (U+034F, selectores de variación): solo acompañan a una letra (QA-F3).
func HasVisible(value string) bool {
	for _, r := range value {
		if unicode.IsSpace(r) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Zs, r) || unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) {
			continue
		}
		switch r {
		case 0x2800, 0x3164, 0x115F, 0x1160, 0xFFA0, 0x180E:
			continue
		}
		return true
	}
	return false
}

// ErrRequired y ErrTooLong son los errores de Clean; se comparan con errors.Is.
var (
	ErrRequired = errors.New("text: el dato es obligatorio")
	ErrTooLong  = errors.New("text: el texto es demasiado largo")
)

// Clean sanitiza value (ver Sanitize) y luego aplica dos reglas: si required, un texto que queda vacío (o que solo traía
// caracteres invisibles) es ErrRequired; si tiene más de maxRunes caracteres (runas, no bytes) es ErrTooLong. Con
// maxRunes <= 0 no hay tope. Devuelve el texto limpio.
func Clean(value string, maxRunes int, required bool) (string, error) {
	value = Sanitize(value)
	if required && value == "" {
		return "", ErrRequired
	}
	if maxRunes > 0 && utf8.RuneCountInString(value) > maxRunes {
		return "", ErrTooLong
	}
	return value, nil
}
