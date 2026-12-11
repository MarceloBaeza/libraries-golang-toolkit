package mail

import (
	"context"
	"io"
	"log/slog"
	"mime"
	"net/mail"
	"os"
	"strings"
	"testing"
)

func TestMensajeNoDejaInyectarEncabezados(t *testing.T) {
	from := mail.Address{Name: "Ejemplo", Address: "avisos@ejemplo.cl"}
	to := mail.Address{Address: "dueno@cafe.cl"}
	built, err := buildTest(from, to, Message{Subject: "Hola\r\nBcc: otro@x.cl", Body: "Cuerpo con ñ y tildes: aprobación"})
	if err != nil {
		t.Fatal(err)
	}
	raw := string(built)

	head, body, _ := strings.Cut(raw, "\r\n\r\n")
	if strings.Contains(head, "\r\nBcc:") {
		t.Fatalf("se coló un encabezado:\n%s", head)
	}
	if !strings.Contains(head, "Content-Type: text/plain; charset=utf-8") || strings.Contains(body, "aprobación") {
		t.Fatalf("el cuerpo debe ir en base64 y UTF-8:\n%s", raw)
	}
}

func TestAsuntoConTildesSeCodifica(t *testing.T) {
	built, err := buildTest(mail.Address{Address: "a@ejemplo.cl"}, mail.Address{Address: "b@x.cl"}, Message{Subject: "Tu local fue aprobado: ¡bienvenido!"})
	if err != nil {
		t.Fatal(err)
	}
	raw := string(built)
	for _, line := range strings.Split(raw, "\r\n") {
		if value, ok := strings.CutPrefix(line, "Subject: "); ok {
			decoded, err := new(mime.WordDecoder).DecodeHeader(value)
			if err != nil || decoded != "Tu local fue aprobado: ¡bienvenido!" {
				t.Fatalf("asunto = %q (%v)", decoded, err)
			}
			return
		}
	}
	t.Fatal("sin asunto")
}

func TestSinHostUsaElLog(t *testing.T) {
	mailer, err := New(SMTPConfig{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := mailer.(LogSender); !ok {
		t.Fatalf("mailer = %T", mailer)
	}
	if err := mailer.Send(context.Background(), Message{To: "a@b.cl", Subject: "x", Body: "y"}); err != nil {
		t.Fatal(err)
	}
}

func TestSMTPExigeHostYRemitenteValido(t *testing.T) {
	if _, err := NewSMTPSender(SMTPConfig{From: "avisos@ejemplo.cl"}); err == nil {
		t.Fatal("se esperaba error sin host")
	}
	if _, err := NewSMTPSender(SMTPConfig{Host: "smtp.test", From: "no-es-un-correo"}); err == nil {
		t.Fatal("se esperaba error con remitente inválido")
	}
}

// Envío real: solo corre si se piden destino y servidor. No se usa en CI.
//
//	MAIL_TEST_TO=yo@correo.cl MAIL_SMTP_HOST=... MAIL_SMTP_USER=... MAIL_SMTP_PASSWORD=... MAIL_FROM=... go test ./internal/infra/secondary/mail -run Real -v
func TestEnvioReal(t *testing.T) {
	to := os.Getenv("MAIL_TEST_TO")
	if to == "" || os.Getenv("MAIL_SMTP_HOST") == "" {
		t.Skip("sin MAIL_TEST_TO ni MAIL_SMTP_HOST")
	}
	mailer, err := NewSMTPSender(SMTPConfig{
		Host: os.Getenv("MAIL_SMTP_HOST"), User: os.Getenv("MAIL_SMTP_USER"), Password: os.Getenv("MAIL_SMTP_PASSWORD"),
		From: os.Getenv("MAIL_FROM"), FromName: "Ejemplo",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := mailer.Send(context.Background(), Message{To: to, Subject: "Prueba de RestIo", Body: "Si lees esto, el envío funciona.\n\nÑandú, aprobación, ¡listo!"}); err != nil {
		t.Fatal(err)
	}
}

// buildTest arma el mensaje con los encabezados de Mailjet, como en producción en RestIo.
func buildTest(from, to mail.Address, msg Message) ([]byte, error) {
	cfg := Mailjet(SMTPConfig{})
	set, err := newHeaderSet(cfg.Headers, cfg.TagHeader)
	if err != nil {
		return nil, err
	}
	return buildMessage(from, to, msg, set)
}

func TestSinTagHeaderElTagNoViaja(t *testing.T) {
	built, err := buildMessage(mail.Address{Address: "a@ejemplo.cl"}, mail.Address{Address: "b@x.cl"}, Message{Subject: "x", Tag: "verify", Body: "y"}, headerSet{})
	if err != nil {
		t.Fatal(err)
	}
	if head, _, _ := strings.Cut(string(built), "\r\n\r\n"); strings.Contains(head, "verify") || strings.Contains(head, "Mailjet") {
		t.Fatalf("encabezados de más:\n%s", head)
	}
}

func TestEncabezadosPropiosSeValidan(t *testing.T) {
	for name, cfg := range map[string]SMTPConfig{
		"reservado":       {Headers: map[string]string{"Bcc": "x@y.cl"}},
		"reservado minús": {Headers: map[string]string{"content-type": "text/html"}},
		"con salto":       {Headers: map[string]string{"X-A\r\nBcc": "1"}},
		"con dos puntos":  {Headers: map[string]string{"X-A:": "1"}},
		"vacío":           {Headers: map[string]string{"": "1"}},
		"repetido":        {Headers: map[string]string{"X-A": "1", "x-a": "2"}},
		"tag reservado":   {TagHeader: "Subject"},
		"tag repetido":    {Headers: map[string]string{"X-Tag": "1"}, TagHeader: "x-tag"},
	} {
		cfg.Host, cfg.From = "smtp.test", "a@ejemplo.cl"
		if _, err := NewSMTPSender(cfg); err == nil {
			t.Errorf("%s: se esperaba error", name)
		}
	}
	m, err := NewSMTPSender(SMTPConfig{Host: "smtp.test", From: "a@ejemplo.cl", Headers: map[string]string{"X-Valor": "uno\r\nBcc: z@x.cl"}})
	if err != nil {
		t.Fatal(err)
	}
	built, err := buildMessage(mail.Address{Address: "a@ejemplo.cl"}, mail.Address{Address: "b@x.cl"}, Message{Subject: "x", Body: "y"}, m.headers)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(built), "\r\nBcc:") || !strings.Contains(string(built), "X-Valor: uno") {
		t.Fatalf("encabezado propio mal armado:\n%s", built)
	}
}
