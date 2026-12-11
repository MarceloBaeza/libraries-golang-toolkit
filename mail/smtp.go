package mail

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	defaultPort = 587
	sendTimeout = 15 * time.Second
)

// SMTPConfig sirve para cualquier proveedor que hable SMTP (Mailjet, Brevo, Gmail...).
type SMTPConfig struct {
	Host     string
	Port     int // 587 usa STARTTLS; 465, TLS directo
	User     string
	Password string
	From     string
	FromName string
	// ReplyTo es opcional: a dónde llegan las respuestas, ya que el remitente no recibe correo.
	ReplyTo string
	// Headers son encabezados fijos que se agregan a cada correo (p. ej. los de seguimiento de un proveedor). El nombre
	// solo puede tener letras ASCII, dígitos y «-», y no puede ser uno que arma el paquete (From, To, Subject, ...).
	Headers map[string]string
	// TagHeader es el encabezado donde va Message.Tag (p. ej. «X-MJ-CustomID» en Mailjet). Vacío: el Tag no se envía.
	TagHeader string
	// Logger recibe los avisos del envío (p. ej. un QUIT que falla tras entregar el correo). nil usa slog.Default().
	Logger *slog.Logger
}

// Mailjet devuelve cfg con los encabezados de Mailjet: sin seguimiento de clics ni aperturas (reescribir los enlaces
// rompe los de un solo uso y un enlace ajeno al dominio del remitente parece phishing) y el Tag en X-MJ-CustomID.
func Mailjet(cfg SMTPConfig) SMTPConfig {
	headers := make(map[string]string, len(cfg.Headers)+2)
	for name, value := range cfg.Headers {
		headers[name] = value
	}
	headers["X-Mailjet-TrackClick"] = "0"
	headers["X-Mailjet-TrackOpen"] = "0"
	cfg.Headers = headers
	cfg.TagHeader = "X-MJ-CustomID"
	return cfg
}

// SMTPSender envía por SMTP con un tiempo máximo, para que un proveedor lento no cuelgue la petición que lo pidió.
// Es seguro para usar en paralelo: cada envío abre su propia conexión.
type SMTPSender struct {
	cfg     SMTPConfig
	headers headerSet
	// tlsHook solo lo usan las pruebas, para confiar en el certificado de un servidor local.
	tlsHook func(*tls.Config)
}

// NewSMTPSender valida la configuración: exige Host, un From que sea una dirección y encabezados válidos. Port 0 es 587.
func NewSMTPSender(cfg SMTPConfig) (*SMTPSender, error) {
	cfg.Host = strings.TrimSpace(cfg.Host)
	cfg.From = strings.TrimSpace(cfg.From)
	if cfg.Port == 0 {
		cfg.Port = defaultPort
	}
	if cfg.Host == "" {
		return nil, errors.New("mail: falta el servidor SMTP")
	}
	if _, err := mail.ParseAddress(cfg.From); err != nil {
		return nil, fmt.Errorf("mail: remitente inválido: %w", err)
	}
	headers, err := newHeaderSet(cfg.Headers, cfg.TagHeader)
	if err != nil {
		return nil, err
	}
	return &SMTPSender{cfg: cfg, headers: headers}, nil
}

// Send arma el mensaje y lo entrega. Devuelve error si To o ReplyTo no son direcciones, o si el servidor rechaza algo.
func (m *SMTPSender) Send(ctx context.Context, email Message) error {
	to, err := mail.ParseAddress(email.To)
	if err != nil {
		return fmt.Errorf("destinatario inválido: %w", err)
	}
	from := mail.Address{Name: m.cfg.FromName, Address: m.cfg.From}
	if email.ReplyTo == "" {
		email.ReplyTo = m.cfg.ReplyTo
	}
	message, err := buildMessage(from, *to, email, m.headers)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	return m.deliver(ctx, from.Address, to.Address, message)
}

func (m *SMTPSender) deliver(ctx context.Context, from, to string, message []byte) error {
	address := net.JoinHostPort(m.cfg.Host, strconv.Itoa(m.cfg.Port))
	dialer := &net.Dialer{}
	tlsConfig := &tls.Config{ServerName: m.cfg.Host, MinVersion: tls.VersionTLS12}
	if m.tlsHook != nil {
		m.tlsHook(tlsConfig)
	}

	var conn net.Conn
	var err error
	if m.cfg.Port == 465 {
		conn, err = (&tls.Dialer{NetDialer: dialer, Config: tlsConfig}).DialContext(ctx, "tcp", address)
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", address)
	}
	if err != nil {
		return fmt.Errorf("conexión SMTP: %w", err)
	}
	if deadline, ok := ctx.Deadline(); ok {
		if err := conn.SetDeadline(deadline); err != nil {
			_ = conn.Close() // ya se devuelve el error del plazo
			return fmt.Errorf("plazo de la conexión SMTP: %w", err)
		}
	}

	client, err := smtp.NewClient(conn, m.cfg.Host)
	if err != nil {
		_ = conn.Close()
		return fmt.Errorf("saludo SMTP: %w", err)
	}
	defer func() { _ = client.Close() }()

	if m.cfg.Port != 465 {
		if ok, _ := client.Extension("STARTTLS"); !ok {
			return errors.New("el servidor SMTP no ofrece STARTTLS: no se envía sin cifrar")
		}
		if err := client.StartTLS(tlsConfig); err != nil {
			return fmt.Errorf("STARTTLS: %w", err)
		}
	}
	if m.cfg.User != "" {
		if err := client.Auth(smtp.PlainAuth("", m.cfg.User, m.cfg.Password, m.cfg.Host)); err != nil {
			return fmt.Errorf("autenticación SMTP: %w", err)
		}
	}
	if err := client.Mail(from); err != nil {
		return fmt.Errorf("remitente rechazado: %w", err)
	}
	if err := client.Rcpt(to); err != nil {
		return fmt.Errorf("destinatario rechazado: %w", err)
	}
	writer, err := client.Data()
	if err != nil {
		return fmt.Errorf("DATA: %w", err)
	}
	if _, err := writer.Write(message); err != nil {
		return fmt.Errorf("escribir el mensaje: %w", err)
	}
	if err := writer.Close(); err != nil {
		return fmt.Errorf("el servidor no aceptó el mensaje: %w", err)
	}
	// El servidor ya aceptó el DATA: el correo está entregado. Si QUIT falla (conexión cortada, plazo vencido), devolver
	// error haría que quien llama lo reintente y el destinatario lo reciba dos veces; solo se avisa.
	if err := client.Quit(); err != nil {
		logger := m.cfg.Logger
		if logger == nil {
			logger = slog.Default()
		}
		logger.WarnContext(ctx, "mail: el servidor aceptó el correo pero QUIT falló; se da por entregado", "error", err)
	}
	return nil
}

// buildMessage arma el mensaje en UTF-8. Los encabezados salen de mail.Address y del
// codificador MIME, que no dejan pasar saltos de línea (inyección de encabezados). Con HTML va
// como multipart/alternative: los clientes que no lo muestran leen el texto.
func buildMessage(from, to mail.Address, email Message, extra headerSet) ([]byte, error) {
	subject := cleanHeader(email.Subject)
	headers := []string{
		"From: " + from.String(),
		"To: " + to.String(),
		"Subject: " + mime.QEncoding.Encode("utf-8", subject),
		"Date: " + time.Now().Format(time.RFC1123Z),
		"MIME-Version: 1.0",
	}
	headers = append(headers, extra.lines...)
	if email.ReplyTo != "" {
		replyTo, err := mail.ParseAddress(email.ReplyTo)
		if err != nil {
			return nil, fmt.Errorf("responder a inválido: %w", err)
		}
		headers = append(headers, "Reply-To: "+replyTo.String())
	}
	if tag := cleanHeader(email.Tag); tag != "" && extra.tagHeader != "" {
		headers = append(headers, extra.tagHeader+": "+mime.QEncoding.Encode("utf-8", tag))
	}

	bodyHeaders, body, err := buildBody(email)
	if err != nil {
		return nil, err
	}
	if len(email.Attachments) == 0 {
		headers = append(headers, bodyHeaders...)
		return []byte(strings.Join(headers, "\r\n") + "\r\n\r\n" + body), nil
	}

	// Con adjuntos: multipart/mixed con el cuerpo de siempre como primera parte y cada archivo después.
	boundary, err := newBoundary()
	if err != nil {
		return nil, err
	}
	headers = append(headers, `Content-Type: multipart/mixed; boundary="`+boundary+`"`)
	var out strings.Builder
	out.WriteString(strings.Join(headers, "\r\n") + "\r\n\r\n")
	out.WriteString("--" + boundary + "\r\n" + strings.Join(bodyHeaders, "\r\n") + "\r\n\r\n" + body + "\r\n")
	for _, file := range email.Attachments {
		name := attachmentName(file.Name)
		contentType := attachmentType(file.ContentType)
		out.WriteString("--" + boundary + "\r\n")
		out.WriteString("Content-Type: " + contentType + "; name=\"" + name + "\"\r\n")
		out.WriteString("Content-Disposition: attachment; filename=\"" + name + "\"\r\n")
		out.WriteString("Content-Transfer-Encoding: base64\r\n\r\n")
		out.WriteString(wrapBase64(string(file.Data)) + "\r\n")
	}
	out.WriteString("--" + boundary + "--\r\n")
	return []byte(out.String()), nil
}

// buildBody arma el cuerpo: solo texto, o texto y HTML como multipart/alternative.
func buildBody(email Message) (headers []string, body string, err error) {
	if email.HTML == "" {
		return []string{"Content-Type: text/plain; charset=utf-8", "Content-Transfer-Encoding: base64"}, wrapBase64(email.Body), nil
	}
	boundary, err := newBoundary()
	if err != nil {
		return nil, "", err
	}
	var out strings.Builder
	for _, part := range []struct{ kind, content string }{{"plain", email.Body}, {"html", email.HTML}} {
		out.WriteString("--" + boundary + "\r\n")
		out.WriteString("Content-Type: text/" + part.kind + "; charset=utf-8\r\nContent-Transfer-Encoding: base64\r\n\r\n")
		out.WriteString(wrapBase64(part.content) + "\r\n")
	}
	out.WriteString("--" + boundary + "--\r\n")
	return []string{`Content-Type: multipart/alternative; boundary="` + boundary + `"`}, out.String(), nil
}

// attachmentType acepta solo un tipo MIME simple («tipo/subtipo» con letras, números y . + -); cualquier otra cosa (controles,
// parámetros, comillas) pasa a application/octet-stream (QA-F2).
func attachmentType(value string) string {
	value = strings.TrimSpace(value)
	slash := strings.IndexByte(value, '/')
	if slash <= 0 || slash == len(value)-1 || len(value) > 100 {
		return "application/octet-stream"
	}
	for i := 0; i < len(value); i++ {
		c := value[i]
		ok := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '+' || c == '-' || (c == '/' && i == slash)
		if !ok {
			return "application/octet-stream"
		}
	}
	return value
}

// attachmentName deja solo caracteres seguros en el nombre del archivo: no puede romper el encabezado ni traer una ruta.
func attachmentName(name string) string {
	clean := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			return r
		}
		return -1
	}, name)
	clean = strings.TrimLeft(clean, ".")
	if clean == "" {
		return "adjunto"
	}
	if len(clean) > 80 {
		clean = clean[:80]
	}
	return clean
}

func cleanHeader(value string) string {
	return strings.TrimSpace(strings.NewReplacer("\r", " ", "\n", " ").Replace(value))
}

func newBoundary() (string, error) {
	raw := make([]byte, 12)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return "part-" + hex.EncodeToString(raw), nil
}

// headerSet son los encabezados fijos de SMTPConfig ya validados y en orden estable.
type headerSet struct {
	lines     []string
	tagHeader string
}

// reservedHeaders los arma el paquete; no se pueden pisar con SMTPConfig.Headers.
var reservedHeaders = map[string]bool{
	"From": true, "To": true, "Cc": true, "Bcc": true, "Subject": true, "Date": true, "Mime-Version": true,
	"Reply-To": true, "Content-Type": true, "Content-Transfer-Encoding": true, "Content-Disposition": true,
	"Sender": true, "Return-Path": true, "Message-Id": true,
}

func newHeaderSet(headers map[string]string, tagHeader string) (headerSet, error) {
	names := make([]string, 0, len(headers))
	for name := range headers {
		names = append(names, name)
	}
	sort.Strings(names)
	set := headerSet{lines: make([]string, 0, len(names))}
	seen := map[string]bool{}
	for _, name := range names {
		canonical, err := checkHeaderName(name)
		if err != nil {
			return headerSet{}, err
		}
		if seen[canonical] {
			return headerSet{}, fmt.Errorf("mail: encabezado %q repetido", name)
		}
		seen[canonical] = true
		set.lines = append(set.lines, name+": "+mime.QEncoding.Encode("utf-8", cleanHeader(headers[name])))
	}
	if tagHeader = strings.TrimSpace(tagHeader); tagHeader != "" {
		canonical, err := checkHeaderName(tagHeader)
		if err != nil {
			return headerSet{}, err
		}
		if seen[canonical] {
			return headerSet{}, fmt.Errorf("mail: TagHeader %q ya está en Headers", tagHeader)
		}
		set.tagHeader = tagHeader
	}
	return set, nil
}

// checkHeaderName acepta un nombre de encabezado propio (letras ASCII, dígitos y «-», hasta 76) que no sea reservado.
func checkHeaderName(name string) (string, error) {
	if name == "" || len(name) > 76 {
		return "", fmt.Errorf("mail: nombre de encabezado inválido %q", name)
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-') {
			return "", fmt.Errorf("mail: nombre de encabezado inválido %q", name)
		}
	}
	canonical := textproto.CanonicalMIMEHeaderKey(name)
	if reservedHeaders[canonical] {
		return "", fmt.Errorf("mail: el encabezado %q lo arma el paquete", name)
	}
	return canonical, nil
}
