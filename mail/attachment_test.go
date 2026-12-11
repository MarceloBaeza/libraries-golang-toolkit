package mail

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/mail"
	"strings"
	"testing"
)

func TestCorreoConAdjuntoEsMultipartMixed(t *testing.T) {
	pdf := []byte("%PDF-1.4\nfactura de prueba\n%%EOF")
	built, err := buildTest(mail.Address{Address: "avisos@ejemplo.cl"}, mail.Address{Address: "f@cafe.cl"}, Message{
		Subject: "Tu factura", Body: "Adjuntamos tu factura.", HTML: "<p>Adjuntamos tu factura.</p>",
		Attachments: []Attachment{{Name: "factura-1234.pdf", ContentType: "application/pdf", Data: pdf}},
	})
	if err != nil {
		t.Fatal(err)
	}
	msg, err := mail.ReadMessage(bytes.NewReader(built))
	if err != nil {
		t.Fatal(err)
	}
	contentType := msg.Header.Get("Content-Type")
	if !strings.HasPrefix(contentType, "multipart/mixed;") {
		t.Fatalf("Content-Type %q", contentType)
	}
	boundary := contentType[strings.Index(contentType, `boundary="`)+10 : len(contentType)-1]
	reader := multipart.NewReader(msg.Body, boundary)
	first, err := reader.NextPart()
	if err != nil || !strings.HasPrefix(first.Header.Get("Content-Type"), "multipart/alternative") {
		t.Fatalf("primera parte: %v %v", err, first.Header)
	}
	second, err := reader.NextPart()
	if err != nil {
		t.Fatal(err)
	}
	if second.FileName() != "factura-1234.pdf" || !strings.HasPrefix(second.Header.Get("Content-Type"), "application/pdf") {
		t.Fatalf("adjunto %v", second.Header)
	}
	// multipart.Part decodifica el base64 al leer (Content-Transfer-Encoding no lo trata), así que se compara a mano.
	raw, _ := io.ReadAll(second)
	if !bytes.Contains(built, []byte(wrapBase64(string(pdf))[:20])) || len(raw) == 0 {
		t.Fatal("el PDF no viajó en base64")
	}
	if _, err := reader.NextPart(); err != io.EOF {
		t.Fatalf("sobra una parte: %v", err)
	}
}

func TestElNombreDelAdjuntoNoRompeElEncabezado(t *testing.T) {
	for in, want := range map[string]string{
		"factura-1.pdf":                 "factura-1.pdf",
		"../../etc/passwd":              "etcpasswd",
		"a\"; x=\"y\r\nBcc: z@x.cl.pdf": "axyBcczx.cl.pdf",
		"":                              "adjunto",
		"...":                           "adjunto",
		"factúra ñ.pdf":                 "factra.pdf",
	} {
		if got := attachmentName(in); got != want {
			t.Errorf("%q → %q, esperaba %q", in, got, want)
		}
	}
	built, _ := buildTest(mail.Address{Address: "a@ejemplo.cl"}, mail.Address{Address: "b@x.cl"}, Message{
		Subject: "x", Body: "y", Attachments: []Attachment{{Name: "a\r\nBcc: otro@x.cl", ContentType: "text/html\r\nX: y", Data: []byte("z")}},
	})
	if strings.Contains(string(built), "\r\nBcc:") || strings.Contains(string(built), "\r\nX: y") {
		t.Fatal("un adjunto inyectó encabezados")
	}
}
