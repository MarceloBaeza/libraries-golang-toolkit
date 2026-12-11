package security

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf8"
)

func FuzzValidatePassword(f *testing.F) {
	for _, s := range []string{
		"", "1234567", "12345678", "Restio2026!", strings.Repeat("a", 64), strings.Repeat("ñ", 37), strings.Repeat("ñ", 36),
		strings.Repeat("x", 73), "\xff\xff\xff\xff\xff\xff\xff\xff", "        ", "\u00a0\u00a0\u00a0\u00a0\u00a0\u00a0\u00a0\u00a0",
		"PASSWORD", "Contraseña", "ana.perez@x.cl",
	} {
		f.Add(s, "ana.perez@x.cl")
	}
	f.Fuzz(func(t *testing.T, pw, email string) {
		err := ValidatePassword(pw, email)
		_ = PasswordStrength(pw)
		if err != nil {
			var pe *PasswordError
			if !errors.As(err, &pe) || !errors.Is(err, ErrWeakPassword) || pe.Message == "" {
				t.Fatalf("error mal formado: %+v", err)
			}
			return
		}
		if len(pw) > 72 {
			t.Fatalf("aceptó %d bytes (> 72, bcrypt la cortaría): %q", len(pw), pw)
		}
		if n := utf8.RuneCountInString(pw); n < 8 || n > 64 {
			t.Fatalf("aceptó %d caracteres: %q", n, pw)
		}
		if strings.TrimSpace(pw) == "" {
			t.Fatalf("aceptó solo espacios: %q", pw)
		}
		if commonPasswords[strings.ToLower(pw)] {
			t.Fatalf("aceptó una clave común: %q", pw)
		}
		if e := strings.ToLower(strings.TrimSpace(email)); e != "" && strings.ToLower(pw) == e {
			t.Fatalf("aceptó el correo como clave: %q", pw)
		}
	})
}
