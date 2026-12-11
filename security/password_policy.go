package security

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// MinPasswordLength y MaxPasswordLength acotan la contraseña de una cuenta nueva (en caracteres, no bytes). El máximo
	// deja pasar frases largas y claves de gestores; bcrypt solo admite 72 bytes, y 64 caracteres con tildes caben.
	MinPasswordLength = 8
	MaxPasswordLength = 64
	// maxPasswordBytes es el límite real de bcrypt: se rechaza en vez de cortar la contraseña en silencio.
	maxPasswordBytes = 72
)

// ErrWeakPassword es la causa de todo *PasswordError: errors.Is(err, ErrWeakPassword) dice si ValidatePassword rechazó
// la contraseña, sin importar el motivo.
var ErrWeakPassword = errors.New("security: contraseña no aceptada")

// PasswordReason dice por qué se rechazó una contraseña, para que quien llama elija su propio mensaje o lo traduzca.
type PasswordReason string

const (
	PasswordTooShort   PasswordReason = "too_short"  // menos de MinPasswordLength caracteres
	PasswordTooLong    PasswordReason = "too_long"   // más de MaxPasswordLength caracteres o más de 72 bytes (bcrypt)
	PasswordBlank      PasswordReason = "blank"      // solo espacios
	PasswordRepetitive PasswordReason = "repetitive" // un solo carácter repetido
	PasswordCommon     PasswordReason = "common"     // de las más usadas
	PasswordIsEmail    PasswordReason = "is_email"   // es el correo de la cuenta, o su parte local si es larga
)

// PasswordError es el rechazo de ValidatePassword. Message viene en español, listo para mostrar a la persona.
type PasswordError struct {
	Reason  PasswordReason
	Message string
}

func (e *PasswordError) Error() string { return e.Message }

// Unwrap permite errors.Is(err, ErrWeakPassword).
func (e *PasswordError) Unwrap() error { return ErrWeakPassword }

// commonPasswords son las claves más usadas que cumplen el largo mínimo. Es una lista corta a propósito: frena lo obvio
// sin pretender ser un diccionario. Solo se lee; nunca se modifica.
var commonPasswords = map[string]bool{
	"12345678": true, "123456789": true, "1234567890": true, "11111111": true, "00000000": true,
	"87654321": true, "password": true, "password1": true, "password123": true, "passw0rd": true,
	"qwertyui": true, "qwerty123": true, "qwertyuiop": true, "asdfghjk": true, "abc12345": true,
	"abcd1234": true, "iloveyou": true, "admin123": true, "administrador": true, "welcome1": true,
	"contraseña": true, "contrasena": true, "contraseña1": true, "contrasena1": true, "contraseña123": true,
	"chile1234": true, "santiago": true, "colocolo": true, "restaurante": true,
	"restaurant": true, "12341234": true, "1q2w3e4r": true, "letmein1": true, "monkey123": true,
}

// ValidatePassword aplica las reglas de una contraseña nueva: entre MinPasswordLength y MaxPasswordLength caracteres y
// a lo más 72 bytes, no solo espacios, no un único carácter repetido, no de las más usadas (sin distinguir mayúsculas)
// y distinta del correo de la cuenta (`email`, puede ir vacío). Devuelve nil si es aceptable o un *PasswordError.
func ValidatePassword(password, email string) error {
	fail := func(reason PasswordReason, message string) error {
		return &PasswordError{Reason: reason, Message: message}
	}
	runes := utf8.RuneCountInString(password)
	switch {
	case runes < MinPasswordLength:
		return fail(PasswordTooShort, "La contraseña debe tener al menos 8 caracteres.")
	case runes > MaxPasswordLength || len(password) > maxPasswordBytes:
		return fail(PasswordTooLong, "La contraseña no puede superar 64 caracteres.")
	case strings.TrimSpace(password) == "":
		return fail(PasswordBlank, "La contraseña no puede ser solo espacios.")
	case onlyOneCharacter(password):
		return fail(PasswordRepetitive, "Esa contraseña es muy fácil de adivinar. Mezcla letras y números.")
	case commonPasswords[strings.ToLower(password)]:
		return fail(PasswordCommon, "Esa contraseña es de las más usadas. Elige otra.")
	}
	if email = strings.ToLower(strings.TrimSpace(email)); email != "" {
		local, _, _ := strings.Cut(email, "@")
		if lower := strings.ToLower(password); lower == email || (len(local) >= MinPasswordLength && lower == local) {
			return fail(PasswordIsEmail, "La contraseña no puede ser tu correo.")
		}
	}
	return nil
}

// PasswordStrength la puntúa de 0 (débil) a 3 (fuerte) con estas ideas:
// el largo pesa más que los símbolos. No es una regla de aceptación, solo una guía.
func PasswordStrength(password string) int {
	if ValidatePassword(password, "") != nil {
		return 0
	}
	var lower, upper, digit, other bool
	for _, r := range password {
		switch {
		case unicode.IsLower(r):
			lower = true
		case unicode.IsUpper(r):
			upper = true
		case unicode.IsDigit(r):
			digit = true
		default:
			other = true
		}
	}
	classes := 0
	for _, has := range []bool{lower, upper, digit, other} {
		if has {
			classes++
		}
	}
	length := utf8.RuneCountInString(password)
	switch {
	case length >= 16 && classes >= 2, length >= 12 && classes >= 3:
		return 3
	case length >= 10 && classes >= 2, classes >= 3:
		return 2
	}
	return 1
}

func onlyOneCharacter(password string) bool {
	first, _ := utf8.DecodeRuneInString(password)
	for _, r := range password {
		if r != first {
			return false
		}
	}
	return true
}
