// Package requestid pone un identificador a cada petición HTTP para seguirla
// en los logs, con net/http estándar y sin dependencias externas.
//
// Middleware (o New con Options) toma el X-Request-ID entrante solo si es
// válido (Valid: 1..MaxLength bytes de [A-Za-z0-9._:-]); si falta, es inválido
// o el servidor no confía en el proxy (Options.TrustIncoming = false), genera
// uno nuevo. Antes de llamar al siguiente handler escribe el id en la
// respuesta (así sale también en errores y pánicos manejados más abajo), en
// el header de una copia de la petición y en el contexto (FromContext).
//
// NewHandler envuelve un slog.Handler para que todo registro hecho con un
// contexto que trae el id (slog.InfoContext(ctx, ...)) lleve el atributo
// LogKey. El paquete no tiene estado global.
package requestid

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net/http"
)

// Header es el header por omisión.
const Header = "X-Request-ID"

// LogKey es la clave del atributo que agrega NewHandler.
const LogKey = "request_id"

// MaxLength es el largo máximo, en bytes, de un id aceptado.
const MaxLength = 128

// Options configura New. El valor cero equivale a Middleware.
type Options struct {
	// Header es el header que se lee y se escribe; "" usa Header.
	Header string
	// Generate crea un id nuevo; nil usa 16 bytes de crypto/rand en hex
	// (32 caracteres). Si devuelve un id inválido se usa el de omisión.
	Generate func() string
	// TrustIncoming dice si se respeta el id entrante; nil equivale a true.
	// Con false siempre se genera uno nuevo: para servidores de cara a
	// Internet que no confían en el proxy.
	TrustIncoming *bool
}

type ctxKey struct{}

// Middleware es New(Options{})(next).
func Middleware(next http.Handler) http.Handler {
	return New(Options{})(next)
}

// New devuelve un middleware configurado con opts.
func New(opts Options) func(http.Handler) http.Handler {
	header := opts.Header
	if header == "" {
		header = Header
	}
	trust := opts.TrustIncoming == nil || *opts.TrustIncoming
	gen := opts.Generate
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			id := ""
			if trust {
				if in := r.Header.Get(header); Valid(in) {
					id = in
				}
			}
			if id == "" && gen != nil {
				if g := gen(); Valid(g) {
					id = g
				}
			}
			if id == "" {
				id = defaultID()
			}
			w.Header().Set(header, id)
			r2 := r.WithContext(NewContext(r.Context(), id))
			// WithContext copia el mapa de headers por referencia: se clona
			// para no tocar la petición original.
			r2.Header = r.Header.Clone()
			if r2.Header == nil {
				r2.Header = make(http.Header)
			}
			r2.Header.Set(header, id)
			next.ServeHTTP(w, r2)
		})
	}
}

func defaultID() string {
	var b [16]byte
	// crypto/rand.Read no falla en las plataformas soportadas (Go 1.24+
	// termina el programa si el sistema no entrega aleatoriedad).
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// Valid dice si id es aceptable: 1..MaxLength bytes, solo [A-Za-z0-9._:-]
// (sin espacios, controles ni unicode). Revisa el largo antes de recorrerlo.
func Valid(id string) bool {
	if len(id) == 0 || len(id) > MaxLength {
		return false
	}
	for i := 0; i < len(id); i++ {
		if !allowed(id[i]) {
			return false
		}
	}
	return true
}

func allowed(c byte) bool {
	switch {
	case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9':
		return true
	case c == '.', c == '_', c == ':', c == '-':
		return true
	}
	return false
}

// FromContext devuelve el id guardado en ctx, o "" si no hay.
func FromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	id, _ := ctx.Value(ctxKey{}).(string)
	return id
}

// NewContext devuelve una copia de ctx que lleva id.
func NewContext(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, ctxKey{}, id)
}

// NewHandler envuelve inner: cada registro cuyo contexto trae un id recibe el
// atributo slog.String(LogKey, id). Después de WithGroup el atributo queda
// dentro de ese grupo, como cualquier otro atributo del registro.
func NewHandler(inner slog.Handler) slog.Handler {
	return handler{inner: inner}
}

type handler struct {
	inner slog.Handler
}

func (h handler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.inner.Enabled(ctx, level)
}

func (h handler) Handle(ctx context.Context, rec slog.Record) error {
	if id := FromContext(ctx); id != "" {
		rec = rec.Clone()
		rec.AddAttrs(slog.String(LogKey, id))
	}
	return h.inner.Handle(ctx, rec)
}

func (h handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return handler{inner: h.inner.WithAttrs(attrs)}
}

func (h handler) WithGroup(name string) slog.Handler {
	return handler{inner: h.inner.WithGroup(name)}
}
