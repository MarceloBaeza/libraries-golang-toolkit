package rut

import (
	"strings"
	"testing"
)

func TestValid(t *testing.T) {
	valid := []string{"12.345.678-5", "12345678-5", "76.543.210-3", "10.000.013-k", "10.000.013-K", "10.000.004-0", " 12.345.678-5 ", "1.234.567-4", "1234567-4"}
	for _, r := range valid {
		if !Valid(r) {
			t.Errorf("%q debería ser válido", r)
		}
	}
	invalid := []string{"12.345.678-9", "12.345.678", "76.543.210-K", "abc", "", "1.234-5", "123456789-0", "12..345.678-5"}
	for _, r := range invalid {
		if Valid(r) {
			t.Errorf("%q debería ser inválido", r)
		}
	}
}

// Un RUT de ceros cumple el dígito verificador, pero no es de nadie.
func TestUnRUTDeCerosNoEsValido(t *testing.T) {
	for _, r := range []string{"00.000.000-0", "0-0", "00000000-0", "000.000-0", "0000000-0"} {
		if Valid(r) {
			t.Errorf("%q no es de nadie y no debe validarse", r)
		}
	}
}

// Los dos puntos o ninguno: con puntos a medias el dato queda con formatos mezclados.
func TestPuntosAMediasNoSeAceptan(t *testing.T) {
	for _, s := range []string{"12.345678-5", "12345.678-5"} {
		if Valid(s) {
			t.Errorf("aceptó %q con puntos a medias", s)
		}
	}
}

func TestCheckDigit(t *testing.T) {
	for body, want := range map[string]string{"12345678": "5", "76543210": "3", "10000013": "K", "10000004": "0", "1234567": "4", "": "", "12a4": "", "１２": ""} {
		if got := CheckDigit(body); got != want {
			t.Errorf("CheckDigit(%q) = %q, se esperaba %q", body, got, want)
		}
	}
}

// El mismo RUT con un cero a la izquierda es válido en ambas formas y se normaliza igual.
func TestNormalizeQuitaCerosPuntosYMinusculas(t *testing.T) {
	a, b := "01.234.567-4", "1.234.567-4"
	if !Valid(a) || !Valid(b) {
		t.Fatalf("ambos deberían ser válidos")
	}
	if Normalize(a) != Normalize(b) || Normalize(a) != "1234567-4" {
		t.Fatalf("Normalize: %q / %q", Normalize(a), Normalize(b))
	}
	for in, want := range map[string]string{" 10.000.013-k ": "10000013-K", "78565904K": "78565904K", "": ""} {
		if got := Normalize(in); got != want {
			t.Errorf("Normalize(%q) = %q, se esperaba %q", in, got, want)
		}
	}
}

func TestFormat(t *testing.T) {
	for in, want := range map[string]string{"78565904-K": "78.565.904-K", "1234567-4": "1.234.567-4", "123-4": "123-4", "x": "x"} {
		if got := Format(in); got != want {
			t.Errorf("Format(%q) = %q, se esperaba %q", in, got, want)
		}
	}
	// Format(Normalize(s)) de un RUT válido vuelve a ser válido (cuerpo de 7 u 8 dígitos sin ceros a la izquierda).
	for _, s := range []string{"12345678-5", "10.000.013-k", "1.234.567-4"} {
		if f := Format(Normalize(s)); !Valid(f) || !strings.Contains(f, ".") {
			t.Errorf("Format(Normalize(%q)) = %q", s, f)
		}
	}
}
