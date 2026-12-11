package tokens

import (
	"strings"
	"testing"
	"time"
)

const fzSecreto = "clave-de-fuzz-de-al-menos-32-caracteres!!"

func fzTokens(t testing.TB) *Tokens {
	t.Helper()
	tk, err := New(Config{Secret: fzSecreto, Issuer: "pruebas", AccessTTL: 15 * time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	return tk
}

// FuzzTokenAlteradoNoValida toma un token válido y cambia un byte (posición y valor elegidos por el fuzzer): nunca debe
// validar salvo que el cambio no altere nada. Los tokens arbitrarios tampoco deben entrar en pánico.
func FuzzTokenAlteradoNoValida(f *testing.F) {
	f.Add(uint16(0), byte('x'), "")
	f.Add(uint16(10), byte('.'), "eyJhbGciOiJub25lIn0.e30.")
	f.Add(uint16(500), byte(0), "a.b.c")
	f.Add(uint16(5), byte('A'), strings.Repeat(".", 50))
	f.Fuzz(func(t *testing.T, pos uint16, b byte, arbitrario string) {
		tk := fzTokens(t)
		_, _ = tk.ParseAccess(arbitrario) // no debe entrar en pánico
		_, _ = tk.ParseRefresh(arbitrario)

		access, err := tk.IssueAccess(AccessClaims{Subject: "u-1", TenantID: "m-1"})
		if err != nil {
			t.Fatal(err)
		}
		refresh, err := tk.IssueRefresh("u-1", "fam-1", time.Now().Add(time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		for _, raw := range []string{access, refresh.Token} {
			i := int(pos) % len(raw)
			if raw[i] == b {
				continue
			}
			// La firma en base64url sin relleno: el último carácter lleva 4 bits de relleno que el decodificador no
			// estricto ignora. Ese caso se prueba aparte (TestTokenConUltimoCaracterCambiadoNoValida) y aquí se excluye para que las semillas pasen.
			if i == len(raw)-1 && fzMismoBloqueBase64(raw[i], b) {
				continue
			}
			mutado := raw[:i] + string([]byte{b}) + raw[i+1:]
			if _, err := tk.ParseAccess(mutado); err == nil {
				t.Fatalf("token de acceso alterado en %d (%q→%q) validó", i, raw[i], b)
			}
			if _, err := tk.ParseRefresh(mutado); err == nil {
				t.Fatalf("token de refresco alterado en %d (%q→%q) validó", i, raw[i], b)
			}
		}
	})
}

const fzAlfabeto = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"

// fzMismoBloqueBase64 dice si dos caracteres base64url comparten los 2 bits altos (en el último carácter de 32 bytes
// codificados, solo esos 2 bits cuentan).
func fzMismoBloqueBase64(a, b byte) bool {
	ia, ib := strings.IndexByte(fzAlfabeto, a), strings.IndexByte(fzAlfabeto, b)
	return ia >= 0 && ib >= 0 && ia>>4 == ib>>4
}

// La firma HS256 son 32 bytes → 43 caracteres base64url; el último aporta 2 bits y 4 de relleno. sin modo estricto,
// jwt/v5 dejaría pasar cambiar el último carácter por otro del mismo bloque de 16 deja el token válido (maleabilidad).
func TestTokenConUltimoCaracterCambiadoNoValida(t *testing.T) {
	tk := fzTokens(t)
	raw, err := tk.IssueAccess(AccessClaims{Subject: "u-1", TenantID: "m-1"})
	if err != nil {
		t.Fatal(err)
	}
	last := raw[len(raw)-1]
	i := strings.IndexByte(fzAlfabeto, last)
	otro := fzAlfabeto[(i&^15)|((i+1)&15)]
	if _, err := tk.ParseAccess(raw[:len(raw)-1] + string(otro)); err == nil {
		t.Fatalf("validó un token alterado (%q→%q)", last, otro)
	}
}
