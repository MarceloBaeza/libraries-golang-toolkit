// Package onetime genera y verifica tokens de un solo uso para enlaces de
// correo (verificar el correo, restablecer la contraseña, etc.).
//
// Uso:
//
//   - New entrega el token en claro (raw), que va solo en el enlace del
//     correo, y su hash. En la base se guarda SOLO el hash: quien lea la base
//     (un respaldo filtrado, una consulta de soporte) no puede usar el enlace.
//   - Al recibir el enlace, primero Valid(raw): es barato, revisa el largo
//     antes de recorrer el texto y no calcula ningún hash, así que corta la
//     basura (enlaces truncados, textos gigantes, caracteres ajenos) sin tocar
//     la base de datos.
//   - Después Hash(raw) y se busca la fila por ese hash. Si el hash se compara
//     en memoria contra uno ya leído, usar Equal (tiempo constante).
//   - Marcar el token como usado (o borrarlo) en la misma transacción que la
//     acción que autoriza, y darle vencimiento corto.
//
// El token tiene 256 bits de crypto/rand, así que SHA-256 sin sal basta: no
// es una contraseña adivinable que necesite un hash lento.
package onetime

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
)

// RawLength es el largo del token en claro: 32 bytes (256 bits) en base64url
// sin relleno.
const RawLength = 43

// HashLength es el largo del hash: SHA-256 en hex minúscula.
const HashLength = 64

const rawBytes = 32

// New genera un token nuevo. raw va en el enlace; hash es lo que se guarda.
func New() (raw string, hash string, err error) {
	buf := make([]byte, rawBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", "", err
	}
	raw = base64.RawURLEncoding.EncodeToString(buf)
	return raw, Hash(raw), nil
}

// Hash devuelve el SHA-256 de raw en hex minúscula (HashLength caracteres).
func Hash(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// Equal compara dos hashes en tiempo constante. Es false si alguno está vacío
// o si sus largos difieren.
func Equal(hashA, hashB string) bool {
	if hashA == "" || hashB == "" || len(hashA) != len(hashB) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(hashA), []byte(hashB)) == 1
}

// Valid dice si raw tiene el formato de un token de New: largo exacto
// RawLength y solo caracteres base64url [A-Za-z0-9_-]. No calcula hash ni
// consulta nada; sirve para descartar basura antes de ir a la base.
func Valid(raw string) bool {
	if len(raw) != RawLength {
		return false
	}
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		switch {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '_', c == '-':
		default:
			return false
		}
	}
	return true
}
