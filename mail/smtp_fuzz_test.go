package mail

import (
	"bytes"
	"encoding/base64"
	"io"
	"mime"
	"mime/multipart"
	"net/mail"
	"strings"
	"testing"
)

// knownHeaders son los únicos encabezados de primer nivel que buildMessage puede generar.
var knownHeaders = map[string]bool{
	"From": true, "To": true, "Subject": true, "Date": true, "Mime-Version": true, "X-Mailjet-Trackclick": true,
	"X-Mailjet-Trackopen": true, "Reply-To": true, "X-Mj-Customid": true, "Content-Type": true, "Content-Transfer-Encoding": true,
}

func FuzzBuildMessage(f *testing.F) {
	pdf := []byte("%PDF-1.7\nfactura\n%%EOF")
	f.Add("Tu factura", "factura", "soporte@ejemplo.cl", "Hola", "<p>Hola</p>", "factura-1.pdf", "application/pdf", pdf)
	f.Add("Hola\r\nBcc: victima@x.cl", "t\r\nX-Injected: 1", "a@b.cl", "cuerpo\r\n.\r\nQUIT", "", "a\r\nX-Injected: 1.pdf", "application/pdf\r\nX-Injected: 1", pdf)
	f.Add("ñandú", "", "", "", "", "../../etc/passwd", "text/html; charset=\"x\"", []byte{0, 255, 13, 10})
	f.Add("", "tag", "Nombre <x@y.cl>", "--part-", "--part-\r\n", "", "", []byte{})
	f.Add(strings.Repeat("á", 300), strings.Repeat("t", 500), "x@y.cl", "x", "y", strings.Repeat(".", 200), "a;b", pdf)

	from := mail.Address{Name: "Ejemplo", Address: "no-responder@ejemplo.cl"}
	to := mail.Address{Name: "Cliente", Address: "cliente@cafe.cl"}

	f.Fuzz(func(t *testing.T, subject, tag, replyTo, body, html, attName, attType string, data []byte) {
		if len(subject)+len(tag)+len(body)+len(html)+len(attName)+len(data) > 1<<16 {
			t.Skip()
		}
		email := Message{To: to.Address, Subject: subject, Tag: tag, ReplyTo: replyTo, Body: body, HTML: html}
		withAttachment := len(data) > 0 || attName != ""
		if withAttachment {
			email.Attachments = []Attachment{{Name: attName, ContentType: attType, Data: data}}
		}
		raw, err := buildTest(from, to, email)
		if err != nil {
			// Solo se admite fallar por un ReplyTo que no es una dirección.
			if replyTo == "" {
				t.Fatalf("falló sin motivo: %v", err)
			}
			if _, perr := mail.ParseAddress(replyTo); perr == nil {
				t.Fatalf("rechazó un Reply-To válido %q: %v", replyTo, err)
			}
			return
		}
		msg, err := mail.ReadMessage(bytes.NewReader(raw))
		if err != nil {
			t.Fatalf("net/mail no puede leer el mensaje: %v\n%q", err, raw)
		}
		// Ningún encabezado que el código no generó.
		for name := range msg.Header {
			if !knownHeaders[name] {
				t.Fatalf("encabezado inyectado %q en %q", name, subject+"|"+tag+"|"+replyTo)
			}
		}
		for _, name := range []string{"From", "To", "Subject", "Date", "Mime-Version"} {
			if len(msg.Header[name]) != 1 {
				t.Fatalf("encabezado %s aparece %d veces", name, len(msg.Header[name]))
			}
		}
		if len(msg.Header["Reply-To"]) > 1 || len(msg.Header["X-Mj-Customid"]) > 1 {
			t.Fatalf("encabezado duplicado: %v", msg.Header)
		}
		// El asunto sin saltos de línea sobrevive (decodificado).
		dec := new(mime.WordDecoder)
		gotSubject, err := dec.DecodeHeader(msg.Header.Get("Subject"))
		if err != nil {
			t.Fatalf("asunto no decodifica: %v", err)
		}
		if strings.ContainsAny(gotSubject, "\r\n") {
			t.Fatalf("el asunto decodificado tiene saltos de línea: %q", gotSubject)
		}

		// Estructura: sin adjunto, cuerpo directo; con adjunto, multipart/mixed con el adjunto idéntico.
		if !withAttachment {
			return
		}
		mt, params, err := mime.ParseMediaType(msg.Header.Get("Content-Type"))
		if err != nil || mt != "multipart/mixed" {
			t.Fatalf("Content-Type %q: %v", msg.Header.Get("Content-Type"), err)
		}
		mr := multipart.NewReader(msg.Body, params["boundary"])
		var parts int
		for {
			p, err := mr.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatalf("multipart roto: %v", err)
			}
			parts++
			if parts == 1 {
				continue // el cuerpo
			}
			encoded, _ := io.ReadAll(p)
			decoded, err := base64.StdEncoding.DecodeString(strings.NewReplacer("\r", "", "\n", "").Replace(string(encoded)))
			if err != nil {
				t.Fatalf("adjunto no es base64 válido: %v", err)
			}
			if !bytes.Equal(decoded, data) {
				t.Fatalf("adjunto alterado: %d bytes vs %d", len(decoded), len(data))
			}
			_, dp, err := mime.ParseMediaType(p.Header.Get("Content-Disposition"))
			if err != nil || dp["filename"] != attachmentName(attName) {
				t.Fatalf("filename %q (%v) vs %q", dp["filename"], err, attachmentName(attName))
			}
			if len(p.Header) != 3 {
				t.Fatalf("la parte del adjunto trae encabezados de más: %v", p.Header)
			}
		}
		if parts != 2 {
			t.Fatalf("esperaba 2 partes (cuerpo + adjunto) y hay %d", parts)
		}
	})
}

func FuzzAttachmentName(f *testing.F) {
	for _, s := range []string{"factura-1.pdf", "", "...", "../../x", "a b", "ñ", strings.Repeat("a", 200), "..\\x", "\x00.pdf", ".hidden"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, name string) {
		got := attachmentName(name)
		if got == "" || len(got) > 80 || strings.HasPrefix(got, ".") {
			t.Fatalf("attachmentName(%q) = %q", name, got)
		}
		for _, r := range got {
			if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '_' || r == '-') {
				t.Fatalf("attachmentName(%q) = %q trae %q", name, got, r)
			}
		}
	})
}

func hasControl(s string) bool {
	for _, r := range s {
		if r < 0x20 && r != 0x0d && r != 0x0a || r == 0x7f {
			return true
		}
	}
	return false
}

// QA-F2 (corregido): un ContentType que no es un tipo MIME simple pasa a application/octet-stream; el encabezado nunca se rompe.
func TestHallazgoQAF2ContentTypeControl(t *testing.T) {
	raw, err := buildTest(mail.Address{Address: "a@b.cl"}, mail.Address{Address: "c@d.cl"},
		Message{Body: "x", Attachments: []Attachment{{Name: "a.pdf", ContentType: "\x00", Data: []byte("x")}}})
	if err != nil {
		t.Fatal(err)
	}
	msg, _ := mail.ReadMessage(bytes.NewReader(raw))
	_, params, _ := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	mr := multipart.NewReader(msg.Body, params["boundary"])
	_, _ = mr.NextPart()
	if _, err := mr.NextPart(); err != nil {
		t.Fatal(err)
	}
}
