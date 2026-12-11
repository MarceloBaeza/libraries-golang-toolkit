package security

import (
	"errors"
	"strings"
	"testing"
)

func TestValidatePassword(t *testing.T) {
	cases := []struct {
		name, password, email string
		ok                    bool
	}{
		{"mínimo exacto", "Zorro-91", "", true},
		{"solo letras minúsculas largas sirve", "cafetalmedioelcentro", "", true},
		{"frase con espacios", "mi café favorito es el de Ñuñoa", "", true},
		{"máximo exacto", strings.Repeat("a1", 32), "", true},
		{"muy corta", "Ab1", "", false},
		{"siete caracteres", "Abcd123", "", false},
		{"sobre el máximo", strings.Repeat("a1", 33), "", false},
		{"dentro de 64 caracteres pero sobre 72 bytes", strings.Repeat("ñ", 40), "", false},
		{"solo espacios", "        ", "", false},
		{"un solo carácter repetido", "aaaaaaaaaaaa", "", false},
		{"de las más usadas", "password", "", false},
		{"más usada con otras mayúsculas", "PassWord", "", false},
		{"en español", "Contraseña", "", false},
		{"numérica obvia", "12345678", "", false},
		{"su propio correo", "ana@restio.cl", "ana@restio.cl", false},
		{"la parte local del correo, si es larga", "anamariaperez", "anamariaperez@restio.cl", false},
		{"parte local corta no cuenta", "ana-es-simpatica", "ana@restio.cl", true},
	}
	for _, tc := range cases {
		err := ValidatePassword(tc.password, tc.email)
		if (err == nil) != tc.ok {
			t.Errorf("%s: aceptada=%v, se esperaba %v (%v)", tc.name, err == nil, tc.ok, err)
		}
		var pe *PasswordError
		if err != nil && (!errors.As(err, &pe) || !errors.Is(err, ErrWeakPassword) || pe.Message == "" || pe.Reason == "") {
			t.Errorf("%s: error mal formado: %#v", tc.name, err)
		}
	}
}

func TestPasswordStrength(t *testing.T) {
	cases := map[string]int{
		"password":                 0, // rechazada
		"12345678":                 0,
		"abcdefgh":                 1,
		"abcdefghij":               1,
		"abcdefgh1":                1,
		"Abcdefg1":                 2, // tres clases
		"abcdefghij1":              2, // largo 10+ con dos clases
		"Abcdefghij12":             3, // 12+ con tres clases
		"cafetalmedioelcentro1":    3, // 16+ con dos clases
		"cafetalmedioelcentroxxxx": 1, // 16+ pero una sola clase
	}
	for password, want := range cases {
		if got := PasswordStrength(password); got != want {
			t.Errorf("PasswordStrength(%q) = %d, want %d", password, got, want)
		}
	}
}

func TestValidatePasswordDiceElMotivo(t *testing.T) {
	for password, want := range map[string]PasswordReason{
		"Ab1": PasswordTooShort, strings.Repeat("a1", 33): PasswordTooLong, "        ": PasswordBlank,
		"aaaaaaaaaaaa": PasswordRepetitive, "PassWord": PasswordCommon, "ana@restio.cl": PasswordIsEmail,
	} {
		var pe *PasswordError
		if err := ValidatePassword(password, "ana@restio.cl"); !errors.As(err, &pe) || pe.Reason != want {
			t.Errorf("ValidatePassword(%q) = %v, se esperaba %s", password, err, want)
		}
	}
	// Un nil de verdad, no un *PasswordError nil dentro de la interfaz.
	if err := ValidatePassword("Zorro-91", ""); err != nil {
		t.Fatalf("err = %#v", err)
	}
}
