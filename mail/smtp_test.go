package mail

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"log/slog"
	"math/big"
	"mime"
	"mime/multipart"
	"net"
	"net/mail"
	"net/textproto"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// smtpServer es un servidor SMTP mínimo con STARTTLS que guarda lo que recibe.
type smtpServer struct {
	addr      string
	tlsConfig *tls.Config
	// advertiseTLS en false simula un servidor sin STARTTLS.
	advertiseTLS bool
	// quitReply, si no va vacío, es la respuesta a QUIT (p. ej. un 421 para simular que falla tras entregar).
	quitReply string
	mu        sync.Mutex
	authLine  string
	from, to  string
	data      string
	done      chan struct{}
}

func selfSigned(t *testing.T) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "127.0.0.1"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

func startSMTP(t *testing.T, advertiseTLS bool) *smtpServer {
	t.Helper()
	return startSMTPQuit(t, advertiseTLS, "")
}

// startSMTPQuit es startSMTP con la respuesta a QUIT elegida antes de aceptar la conexión (sin carreras).
func startSMTPQuit(t *testing.T, advertiseTLS bool, quitReply string) *smtpServer {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	server := &smtpServer{
		addr: listener.Addr().String(), advertiseTLS: advertiseTLS, quitReply: quitReply, done: make(chan struct{}),
		tlsConfig: &tls.Config{Certificates: []tls.Certificate{selfSigned(t)}, MinVersion: tls.VersionTLS12},
	}
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		server.serve(conn)
	}()
	return server
}

func (s *smtpServer) serve(conn net.Conn) {
	defer close(s.done)
	defer func() { _ = conn.Close() }()
	reply := func(w net.Conn, line string) { _, _ = w.Write([]byte(line + "\r\n")) }
	reader := bufio.NewReader(conn)
	reply(conn, "220 prueba ESMTP")
	secured := false
	current := conn
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return
		}
		command := strings.ToUpper(strings.TrimSpace(line))
		switch {
		case strings.HasPrefix(command, "EHLO"):
			_, _ = current.Write([]byte("250-prueba\r\n"))
			if s.advertiseTLS && !secured {
				_, _ = current.Write([]byte("250-STARTTLS\r\n"))
			}
			reply(current, "250 AUTH PLAIN")
		case command == "STARTTLS":
			reply(current, "220 listo")
			secure := tls.Server(conn, s.tlsConfig)
			if err := secure.Handshake(); err != nil {
				return
			}
			current, reader, secured = secure, bufio.NewReader(secure), true
		case strings.HasPrefix(command, "AUTH PLAIN"):
			s.mu.Lock()
			s.authLine = strings.TrimSpace(line)
			s.mu.Unlock()
			reply(current, "235 ok")
		case strings.HasPrefix(command, "MAIL FROM"):
			s.mu.Lock()
			s.from = strings.TrimSpace(line)
			s.mu.Unlock()
			reply(current, "250 ok")
		case strings.HasPrefix(command, "RCPT TO"):
			s.mu.Lock()
			s.to = strings.TrimSpace(line)
			s.mu.Unlock()
			reply(current, "250 ok")
		case command == "DATA":
			reply(current, "354 sigue")
			var data strings.Builder
			for {
				part, err := reader.ReadString('\n')
				if err != nil || part == ".\r\n" {
					break
				}
				data.WriteString(part)
			}
			s.mu.Lock()
			s.data = data.String()
			s.mu.Unlock()
			reply(current, "250 recibido")
		case command == "QUIT":
			if s.quitReply != "" {
				reply(current, s.quitReply)
				return
			}
			reply(current, "221 chao")
			return
		default:
			reply(current, "250 ok")
		}
	}
}

func (s *smtpServer) mailer(t *testing.T) *SMTPSender {
	t.Helper()
	host, portText, _ := net.SplitHostPort(s.addr)
	number, _ := strconv.Atoi(portText)
	m, err := NewSMTPSender(Mailjet(SMTPConfig{
		Host: host, Port: number, User: "usuario", Password: "clave",
		From: "avisos@ejemplo.cl", FromName: "Ejemplo", ReplyTo: "soporte@ejemplo.cl",
	}))
	if err != nil {
		t.Fatal(err)
	}
	m.tlsHook = s.trustTestCertificate
	return m
}

// trustTestCertificate hace que el cliente acepte el certificado de prueba. El código de producción sigue verificando
// siempre: solo la prueba lo cambia (campo no exportado del SMTPSender), y solo porque el servidor es local.
func (s *smtpServer) trustTestCertificate(cfg *tls.Config) {
	pool := x509.NewCertPool()
	leaf, _ := x509.ParseCertificate(s.tlsConfig.Certificates[0].Certificate[0])
	pool.AddCert(leaf)
	cfg.RootCAs = pool
	cfg.ServerName = "127.0.0.1"
}

func TestEnviaPorSMTPConSTARTTLSMultipartYEncabezados(t *testing.T) {
	server := startSMTP(t, true)

	err := server.mailer(t).Send(context.Background(), Message{
		To: "dueno@cafe.cl", Subject: "Confirma tu correo: ¡bienvenido!",
		Body: "Texto con ñ y tildes: aprobación", HTML: "<p>HTML con <b>ñ</b></p>", Tag: "email-verify",
	})
	if err != nil {
		t.Fatal(err)
	}
	<-server.done

	server.mu.Lock()
	defer server.mu.Unlock()
	if want := base64.StdEncoding.EncodeToString([]byte("\x00usuario\x00clave")); !strings.HasSuffix(server.authLine, want) {
		t.Fatalf("autenticación = %q", server.authLine)
	}
	if !strings.Contains(server.from, "avisos@ejemplo.cl") || !strings.Contains(server.to, "dueno@cafe.cl") {
		t.Fatalf("sobre = %q / %q", server.from, server.to)
	}

	message, err := mail.ReadMessage(strings.NewReader(server.data))
	if err != nil {
		t.Fatal(err)
	}
	for header, want := range map[string]string{
		"X-Mailjet-Trackclick": "0", "X-Mailjet-Trackopen": "0", "X-Mj-Customid": "email-verify",
		"Reply-To": "<soporte@ejemplo.cl>",
	} {
		if got := message.Header.Get(header); got != want {
			t.Errorf("%s = %q, se esperaba %q", header, got, want)
		}
	}
	subject, _ := new(mime.WordDecoder).DecodeHeader(message.Header.Get("Subject"))
	if subject != "Confirma tu correo: ¡bienvenido!" {
		t.Errorf("asunto = %q", subject)
	}

	mediaType, params, err := mime.ParseMediaType(message.Header.Get("Content-Type"))
	if err != nil || mediaType != "multipart/alternative" {
		t.Fatalf("tipo = %q (%v)", mediaType, err)
	}
	reader := multipart.NewReader(message.Body, params["boundary"])
	parts := map[string]string{}
	for {
		part, err := reader.NextPart()
		if err != nil {
			break
		}
		raw := make([]byte, 4096)
		n, _ := part.Read(raw)
		decoded, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(strings.ReplaceAll(string(raw[:n]), "\r\n", ""), "\n", ""))
		if err != nil {
			t.Fatal(err)
		}
		kind, _, _ := mime.ParseMediaType(part.Header.Get("Content-Type"))
		parts[kind] = string(decoded)
	}
	if parts["text/plain"] != "Texto con ñ y tildes: aprobación" || parts["text/html"] != "<p>HTML con <b>ñ</b></p>" {
		t.Fatalf("partes = %#v", parts)
	}
	_ = textproto.MIMEHeader{}
}

func TestNoEnviaSiElServidorNoOfreceCifrado(t *testing.T) {
	server := startSMTP(t, false)

	err := server.mailer(t).Send(context.Background(), Message{To: "a@b.cl", Subject: "x", Body: "y"})
	if err == nil || !strings.Contains(err.Error(), "STARTTLS") {
		t.Fatalf("debía negarse a enviar sin cifrar: %v", err)
	}
	server.mu.Lock()
	defer server.mu.Unlock()
	if server.authLine != "" || server.data != "" {
		t.Fatal("se envió la clave o el mensaje sin cifrar")
	}
}

func TestRechazaDestinatarioInvalidoYResponderAInvalido(t *testing.T) {
	m, err := NewSMTPSender(SMTPConfig{Host: "smtp.test", From: "avisos@ejemplo.cl"})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Send(context.Background(), Message{To: "no-es-correo", Subject: "x"}); err == nil {
		t.Fatal("se esperaba error con destinatario inválido")
	}
	if err := m.Send(context.Background(), Message{To: "a@b.cl", Subject: "x", ReplyTo: "###"}); err == nil {
		t.Fatal("se esperaba error con Reply-To inválido")
	}
}

func TestElTipoDeCorreoNoPuedeInyectarEncabezados(t *testing.T) {
	built, err := buildTest(mail.Address{Address: "a@ejemplo.cl"}, mail.Address{Address: "b@x.cl"},
		Message{Subject: "x", Tag: "ok\r\nBcc: otro@x.cl", Body: "y"})
	if err != nil {
		t.Fatal(err)
	}
	head, _, _ := strings.Cut(string(built), "\r\n\r\n")
	if strings.Contains(head, "\r\nBcc:") {
		t.Fatalf("se coló un encabezado:\n%s", head)
	}
}

func TestUnQuitQueFallaTrasEntregarNoEsError(t *testing.T) {
	server := startSMTPQuit(t, true, "421 se cae")
	var logged strings.Builder
	var logMu sync.Mutex
	m := server.mailer(t)
	m.cfg.Logger = slog.New(slog.NewTextHandler(lockedWriter{&logMu, &logged}, nil))
	err := m.Send(context.Background(), Message{To: "ana@ejemplo.cl", Subject: "Hola", Body: "cuerpo"})
	if err != nil {
		t.Fatalf("el servidor aceptó el DATA y Send devolvió %v", err)
	}
	<-server.done
	server.mu.Lock()
	data := server.data
	server.mu.Unlock()
	if data == "" {
		t.Fatal("el servidor no recibió el mensaje")
	}
	logMu.Lock()
	defer logMu.Unlock()
	if !strings.Contains(logged.String(), "QUIT") {
		t.Fatalf("no avisó del QUIT fallido; log = %q", logged.String())
	}
}

type lockedWriter struct {
	mu *sync.Mutex
	w  *strings.Builder
}

func (l lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}
