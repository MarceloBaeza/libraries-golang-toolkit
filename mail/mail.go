// Package mail envía correos transaccionales por SMTP (cualquier proveedor: Mailjet, Brevo, Gmail, SES...), con texto,
// HTML opcional y adjuntos, siempre en UTF-8.
//
//   - SMTPSender exige cifrado: con el puerto 465 usa TLS directo; con cualquier otro (587 por defecto) exige STARTTLS y
//     se niega a enviar si el servidor no lo ofrece, para no mandar la clave ni el mensaje en claro. Cada envío tiene un
//     tope de 15 s (además del ctx de quien llama), para que un proveedor lento no cuelgue la petición.
//   - Los encabezados salen de net/mail y del codificador MIME, que no dejan pasar saltos de línea: ni el asunto, ni el
//     Reply-To, ni el Tag, ni el nombre o el tipo de un adjunto pueden inyectar encabezados. El cuerpo va en base64.
//   - Sin HTML el cuerpo es text/plain; con HTML, multipart/alternative (texto y HTML); con adjuntos, multipart/mixed
//     con ese cuerpo como primera parte.
//   - LogSender no envía nada: escribe en el log el destinatario, el asunto, el cuerpo y el nombre y tamaño de los
//     adjuntos (nunca su contenido). Es para desarrollo; New lo elige cuando no hay servidor SMTP configurado.
//     ADVERTENCIA: el cuerpo completo (con enlaces de un solo uso: verificar correo, restablecer contraseña) queda en el
//     log, y quien lea el log puede tomar la cuenta. En producción hay que exigir Host (o usar NewSMTPSender, que falla
//     sin él) en vez de dejar que New caiga a LogSender.
//   - Si el servidor ya aceptó el mensaje (respondió al DATA) y después falla QUIT, Send devuelve nil y solo avisa en el
//     log (SMTPConfig.Logger): el correo se entregó y un reintento lo duplicaría.
//
// Para Mailjet, Mailjet(cfg) agrega los encabezados que apagan el seguimiento de clics y aperturas (reescribir enlaces
// rompe los enlaces de un solo uso) y manda Message.Tag como X-MJ-CustomID.
//
// El paquete no tiene estado global: cada SMTPSender guarda su propia configuración.
package mail

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
)

// Attachment es un archivo adjunto. ContentType debe ser un tipo MIME simple («application/pdf»); cualquier otra cosa
// se envía como application/octet-stream. Del nombre solo quedan letras ASCII, dígitos, «-», «_» y «.» (máx. 80).
type Attachment struct {
	Name        string
	ContentType string
	Data        []byte
}

// Message es un correo para una sola persona.
type Message struct {
	To      string
	Subject string
	// Body es el texto plano. Siempre va, aunque haya HTML.
	Body string
	// HTML es opcional: con él se envía una versión con diseño junto al texto.
	HTML string
	// ReplyTo es opcional; sin él se usa el de SMTPConfig.
	ReplyTo string
	// Tag identifica el tipo de correo. Se envía en el encabezado SMTPConfig.TagHeader (si lo hay) y siempre aparece
	// en el log de LogSender.
	Tag string
	// Attachments son archivos adjuntos. Opcional.
	Attachments []Attachment
}

// Sender envía correos. Lo implementan SMTPSender y LogSender.
type Sender interface {
	Send(ctx context.Context, msg Message) error
}

// New elige el Sender: con cfg.Host envía por SMTP (ver NewSMTPSender); sin él devuelve un LogSender y avisa en el log.
// logger puede ser nil (usa slog.Default()); si cfg.Logger va vacío, el SMTPSender usa este logger.
//
// ADVERTENCIA: sin Host, New NO falla: devuelve un LogSender que escribe el cuerpo completo de cada correo en el log,
// incluidos los enlaces de un solo uso (restablecer contraseña, verificar correo). Un Host vacío por error de
// configuración en producción filtra esos enlaces a cualquiera que lea los logs. En producción, valida que Host venga
// configurado antes de llamar a New, o usa NewSMTPSender directamente.
func New(cfg SMTPConfig, logger *slog.Logger) (Sender, error) {
	if logger == nil {
		logger = slog.Default()
	}
	if strings.TrimSpace(cfg.Host) == "" {
		logger.Warn("mail: sin servidor SMTP; los correos solo se escriben en el log")
		return LogSender{Logger: logger}, nil
	}
	if cfg.Logger == nil {
		cfg.Logger = logger
	}
	return NewSMTPSender(cfg)
}

// LogSender no envía nada: deja el correo en el log (sin el contenido de los adjuntos). Solo para desarrollo.
//
// ADVERTENCIA: escribe el cuerpo completo en el log, con los enlaces de un solo uso (restablecer contraseña, verificar
// correo); quien lea el log puede usarlos. Nunca en producción: ahí hay que exigir SMTPConfig.Host.
type LogSender struct {
	// Logger recibe el aviso; nil usa slog.Default().
	Logger *slog.Logger
}

// Send escribe el correo en el log y devuelve nil.
func (s LogSender) Send(ctx context.Context, msg Message) error {
	logger := s.Logger
	if logger == nil {
		logger = slog.Default()
	}
	files := make([]string, 0, len(msg.Attachments))
	for _, file := range msg.Attachments {
		files = append(files, fmt.Sprintf("%s (%d bytes)", attachmentName(file.Name), len(file.Data)))
	}
	logger.InfoContext(ctx, "correo no enviado (sin SMTP configurado)", "to", msg.To, "tag", msg.Tag, "subject", msg.Subject,
		"attachments", strings.Join(files, ", "), "body", msg.Body)
	return nil
}

var (
	_ Sender = (*SMTPSender)(nil)
	_ Sender = LogSender{}
)
