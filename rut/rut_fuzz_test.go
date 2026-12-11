package rut

import (
	"strings"
	"testing"
)

// oracle es una implementación independiente de la regla: normaliza, acepta el cuerpo sin puntos o con los dos puntos
// en su lugar, exige 7 u 8 dígitos ASCII que no sean solo ceros y comprueba el módulo 11.
func oracle(s string) bool {
	s = strings.ToUpper(strings.TrimSpace(s))
	body, dv, ok := strings.Cut(s, "-")
	if !ok || len(dv) != 1 {
		return false
	}
	if !((dv[0] >= '0' && dv[0] <= '9') || dv[0] == 'K') {
		return false
	}
	digits := make([]byte, 0, 8)
	for i := 0; i < len(body); i++ {
		c := body[i]
		if c >= '0' && c <= '9' {
			digits = append(digits, c)
		} else if c != '.' {
			return false
		}
	}
	if len(digits) < 7 || len(digits) > 8 {
		return false
	}
	// Cada punto va justo antes de los últimos 6 o de los últimos 3 dígitos, a lo más uno en cada lugar y nunca al comienzo.
	used := map[int]bool{}
	for i := 0; i < len(body); i++ {
		if body[i] != '.' {
			continue
		}
		after := len(strings.ReplaceAll(body[i+1:], ".", ""))
		if i == 0 || (after != 3 && after != 6) || used[after] {
			return false
		}
		used[after] = true
	}
	if len(used) == 1 { // los dos puntos o ninguno
		return false
	}
	nonZero := false
	for _, c := range digits {
		if c != '0' {
			nonZero = true
		}
	}
	if !nonZero {
		return false
	}
	sum, mult := 0, 2
	for i := len(digits) - 1; i >= 0; i-- {
		sum += int(digits[i]-'0') * mult
		mult++
		if mult == 8 {
			mult = 2
		}
	}
	var want byte
	switch r := 11 - sum%11; r {
	case 11:
		want = '0'
	case 10:
		want = 'K'
	default:
		want = byte('0' + r)
	}
	return dv[0] == want
}

func FuzzValid(f *testing.F) {
	for _, s := range []string{
		"12.345.678-5", "12345678-5", "1.234.567-4", "1234567-4", "76.543.210-3", "10.000.004-0",
		"00.000.000-0", "0000000-0", "12.345678-5", "12345.678-5", "12.345.678-k", " 12.345.678-5 ",
		"", "-", "K-K", "1-9", "123456789-0", "12..345.678-5", ".12.345.678-5", "12.345.678--5",
		"１２.３４５.６７８-５", "12.345.678-5\n", "\u00a012.345.678-5", "\ufeff12.345.678-5", "12.345.678-٥",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		got := Valid(s) // no debe entrar en pánico
		if want := oracle(s); got != want {
			t.Fatalf("Valid(%q) = %v, el oráculo dice %v", s, got, want)
		}
		_ = Format(s)
		_ = CheckDigit(s)
		if got {
			body, _, _ := strings.Cut(strings.ReplaceAll(strings.ToUpper(strings.TrimSpace(s)), ".", ""), "-")
			if strings.Trim(body, "0") == "" {
				t.Fatalf("aceptó un RUT de puros ceros: %q", s)
			}
			n := Normalize(s)
			if Normalize(n) != n {
				t.Fatalf("Normalize no es idempotente: %q -> %q -> %q", s, n, Normalize(n))
			}
			if strings.ContainsAny(n, ".k") || strings.HasPrefix(n, "0") {
				t.Fatalf("la forma normalizada de %q (%q) no es canónica", s, n)
			}
		}
	})
}
