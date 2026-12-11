// Package rut valida, normaliza y da formato al RUT chileno (Rol Único Tributario).
//
// Reglas:
//   - se acepta con sus dos puntos de miles o sin ninguno («12.345.678-5» o «12345678-5»); con puntos a medias
//     («12.345678-5») no;
//   - el cuerpo tiene 7 u 8 dígitos ASCII, el guion es obligatorio y el dígito verificador es 0-9 o K (mayúscula o
//     minúscula), calculado con módulo 11;
//   - un RUT de puros ceros («00.000.000-0») cumple el dígito verificador pero no es de nadie: no es válido;
//   - se ignoran los espacios en los bordes (strings.TrimSpace).
//
// El paquete no guarda estado: todas las funciones son puras y seguras para usar en paralelo.
package rut

import (
	"regexp"
	"strconv"
	"strings"
)

// format acepta el RUT con sus dos puntos o sin ninguno. Se compila una vez y nunca cambia.
var format = regexp.MustCompile(`^(\d{1,2}\.\d{3}\.\d{3}|\d{7,8})-[\dK]$`)

// Valid revisa el formato chileno y el dígito verificador (módulo 11).
func Valid(value string) bool {
	r := strings.ToUpper(strings.TrimSpace(value))
	if !format.MatchString(r) {
		return false
	}
	body, digit, _ := strings.Cut(strings.ReplaceAll(r, ".", ""), "-")
	// 00.000.000-0 cumple el dígito verificador pero no es de nadie.
	if strings.Trim(body, "0") == "" {
		return false
	}
	return CheckDigit(body) == digit
}

// CheckDigit calcula el dígito verificador ("0"-"9" o "K") de un cuerpo de RUT hecho solo de dígitos ASCII, sin
// puntos ni guion. Si body trae algo que no es un dígito ASCII, o viene vacío, devuelve "".
func CheckDigit(body string) string {
	if body == "" {
		return ""
	}
	sum, factor := 0, 2
	for i := len(body) - 1; i >= 0; i-- {
		c := body[i]
		if c < '0' || c > '9' {
			return ""
		}
		sum += int(c-'0') * factor
		factor++
		if factor > 7 {
			factor = 2
		}
	}
	switch result := 11 - sum%11; result {
	case 11:
		return "0"
	case 10:
		return "K"
	default:
		return strconv.Itoa(result)
	}
}

// Normalize deja el RUT en su forma canónica para comparar identidades: sin puntos, con K mayúscula y sin ceros a la
// izquierda («01.234.567-4» y «1.234.567-4» son el mismo RUT: el cero no cambia el dígito verificador).
// No valida: si el valor no trae guion, lo devuelve recortado, en mayúsculas y sin puntos. Es idempotente para todo RUT
// que pase Valid (con basura, como «00000 000-0», puede no serlo: validar antes).
func Normalize(value string) string {
	r := strings.ReplaceAll(strings.ToUpper(strings.TrimSpace(value)), ".", "")
	body, digit, ok := strings.Cut(r, "-")
	if !ok {
		return r
	}
	return strings.TrimLeft(body, "0") + "-" + digit
}

// Format pone los puntos de miles a un RUT ya normalizado: 78565904-K → 78.565.904-K. Un valor sin guion se devuelve
// tal cual. No valida ni normaliza: para un RUT escrito por una persona, usar Format(Normalize(s)).
func Format(value string) string {
	body, digit, ok := strings.Cut(value, "-")
	if !ok {
		return value
	}
	var b strings.Builder
	for i, c := range body {
		if i > 0 && (len(body)-i)%3 == 0 {
			b.WriteByte('.')
		}
		b.WriteRune(c)
	}
	return b.String() + "-" + digit
}
