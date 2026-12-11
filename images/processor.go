// Package images valida y convierte las fotos que sube una persona. Lo único que sale de acá son dos WebP generados
// desde los pixeles: nada del archivo original (EXIF, GPS, perfiles ICC, bloques ocultos) se conserva.
//
// El formato se decide por el contenido (no por el nombre ni el tipo declarado): solo JPEG, PNG y WebP; HEIC se rechaza
// con un mensaje que explica qué hacer. Las dimensiones se leen de la cabecera antes de decodificar, así que una «bomba»
// de pocos KB que declara 60000×60000 se rechaza sin reservar memoria. La orientación EXIF de un JPEG se aplica a los
// pixeles. Las conversiones simultáneas se limitan con un semáforo propio de cada Processor.
//
// WebP usa github.com/gen2brain/webp, que NO necesita cgo: trae libwebp compilada a WebAssembly y transpilada a Go
// puro (wasm2go). Si encuentra una libwebp del sistema la carga con purego (tampoco usa cgo). Con la etiqueta
// «nodynamic» (go build -tags nodynamic) usa siempre la versión en Go puro, que da el mismo resultado en todas partes.
// Funciona con CGO_ENABLED=0 (p. ej. CGO_ENABLED=0 go build -tags musl,nodynamic en Alpine).
//
// Errores: un archivo que no sirve devuelve *InvalidError (errors.Is(err, ErrInvalid)) con un Message en español
// listo para mostrar; uno que pasa los topes, ErrTooLarge; uno de codificación, un error envuelto; ctx cancelado, ctx.Err().
package images

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"net/http"

	"github.com/gen2brain/webp"
	"golang.org/x/image/draw"
)

// Limits son los topes de una subida. Un campo en cero (salvo Method, donde 0 es válido) toma el valor de DefaultLimits.
// Los valores por defecto salen de medir: una foto de 12 MP convierte en ~3 s y usa ~400 MB de memoria; 36 MP llega a
// ~600 MB. Con un contenedor de 512 MB caben una sola conversión a la vez y 24 MP;
// subir uno de los dos exige subir antes la memoria del contenedor.
type Limits struct {
	MaxBytes      int // tamaño del archivo
	MaxMegapixels int // pixeles de la imagen decodificada; protege la memoria, no el disco
	Concurrent    int // conversiones a la vez
	DisplayMax    int // lado mayor de la versión que se muestra
	OriginalMax   int // lado mayor de la versión «original»
	DisplayQ      int
	OriginalQ     int
	Method        int // esfuerzo de compresión de libwebp, 0 (rápido) a 6 (lento)
}

// DefaultLimits: 15 MB, 24 MP, una conversión a la vez, 800 px (calidad 80) y 2048 px (calidad 85), método 2.
func DefaultLimits() Limits {
	return Limits{
		MaxBytes: 15 << 20, MaxMegapixels: 24, Concurrent: 1,
		DisplayMax: 800, OriginalMax: 2048, DisplayQ: 80, OriginalQ: 85, Method: 2,
	}
}

// ErrTooLarge: el archivo pesa más que Limits.MaxBytes o la imagen tiene más de Limits.MaxMegapixels.
var ErrTooLarge = errors.New("images: la imagen es demasiado grande")

// ErrInvalid es la causa de todo *InvalidError: errors.Is(err, ErrInvalid) dice si el archivo no sirve.
var ErrInvalid = errors.New("images: archivo no válido")

// InvalidError dice por qué el archivo no sirve. Message va en español, listo para mostrar a quien subió el archivo.
type InvalidError struct {
	Message string
}

func (e *InvalidError) Error() string { return e.Message }

// Unwrap permite errors.Is(err, ErrInvalid).
func (e *InvalidError) Unwrap() error { return ErrInvalid }

// File es una imagen ya convertida a WebP.
type File struct {
	Data          []byte
	Width, Height int
}

// Result son las dos versiones: Display (lado mayor Limits.DisplayMax) para mostrar y Original (lado mayor
// Limits.OriginalMax) para ampliar. Ninguna se agranda si la foto ya era más chica.
type Result struct {
	Display  File
	Original File
}

// withDefaults completa con DefaultLimits los campos en cero o negativos.
func (l Limits) withDefaults() Limits {
	d := DefaultLimits()
	fill := func(v *int, def int) {
		if *v <= 0 {
			*v = def
		}
	}
	fill(&l.MaxBytes, d.MaxBytes)
	fill(&l.MaxMegapixels, d.MaxMegapixels)
	fill(&l.Concurrent, d.Concurrent)
	fill(&l.DisplayMax, d.DisplayMax)
	fill(&l.OriginalMax, d.OriginalMax)
	fill(&l.DisplayQ, d.DisplayQ)
	fill(&l.OriginalQ, d.OriginalQ)
	if l.Method < 0 || l.Method > 6 {
		l.Method = d.Method
	}
	return l
}

// Processor convierte subidas. Es seguro para usar en paralelo; a lo más Limits.Concurrent conversiones corren a la vez
// y las demás esperan su turno (o a que se cancele su ctx).
type Processor struct {
	limits Limits
	slots  chan struct{}
}

// NewProcessor crea un Processor. Los campos en cero o negativos de limits (y un Method fuera de 0..6) toman el valor de
// DefaultLimits.
func NewProcessor(limits Limits) *Processor {
	limits = limits.withDefaults()
	return &Processor{limits: limits, slots: make(chan struct{}, limits.Concurrent)}
}

func bad(message string) error { return &InvalidError{Message: message} }

// Process valida por el contenido real (no por el nombre ni por el tipo que declare el cliente) y devuelve las dos versiones.
func (p *Processor) Process(ctx context.Context, raw []byte) (*Result, error) {
	if len(raw) == 0 {
		return nil, bad("El archivo está vacío.")
	}
	if len(raw) > p.limits.MaxBytes {
		return nil, ErrTooLarge
	}
	kind, err := sniff(raw)
	if err != nil {
		return nil, err
	}
	// Las dimensiones se leen de la cabecera, ANTES de decodificar: una «bomba» de pocos KB que declara
	// 60000×60000 se rechaza sin reservar memoria.
	config, err := decodeConfig(kind, raw)
	if err != nil {
		return nil, bad("No pudimos leer la imagen. Prueba con otro archivo.")
	}
	if config.Width <= 0 || config.Height <= 0 {
		return nil, bad("La imagen no tiene tamaño.")
	}
	if int64(config.Width)*int64(config.Height) > int64(p.limits.MaxMegapixels)*1_000_000 {
		return nil, ErrTooLarge
	}

	select {
	case p.slots <- struct{}{}:
		defer func() { <-p.slots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	orientation := 1
	if kind == "jpeg" {
		orientation = jpegOrientation(raw)
	}
	src, err := decode(kind, raw)
	if err != nil {
		return nil, bad("No pudimos leer la imagen. Prueba con otro archivo.")
	}
	original, err := p.render(ctx, src, orientation, p.limits.OriginalMax, p.limits.OriginalQ)
	if err != nil {
		return nil, err
	}
	display, err := p.render(ctx, src, orientation, p.limits.DisplayMax, p.limits.DisplayQ)
	if err != nil {
		return nil, err
	}
	return &Result{Display: *display, Original: *original}, nil
}

// render reduce (sin agrandar nunca), gira según la orientación y codifica. Reduce primero y gira después: girar
// una imagen ya chica es barato.
func (p *Processor) render(ctx context.Context, src image.Image, orientation, maxSide, quality int) (*File, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	// Para decidir el tamaño final se mide la imagen ya girada.
	viewW, viewH := w, h
	if orientation >= 5 {
		viewW, viewH = h, w
	}
	scale := 1.0
	if longest := max(viewW, viewH); longest > maxSide {
		scale = float64(maxSide) / float64(longest)
	}
	outW, outH := max(1, int(float64(w)*scale+0.5)), max(1, int(float64(h)*scale+0.5))

	scaled := image.NewNRGBA(image.Rect(0, 0, outW, outH))
	draw.CatmullRom.Scale(scaled, scaled.Bounds(), src, b, draw.Src, nil)
	final := orient(scaled, orientation)

	var buf bytes.Buffer
	if err := webp.Encode(&buf, final, webp.Options{Quality: quality, Method: p.limits.Method}); err != nil {
		return nil, fmt.Errorf("codificar WebP: %w", err)
	}
	return &File{Data: buf.Bytes(), Width: final.Bounds().Dx(), Height: final.Bounds().Dy()}, nil
}

// sniff decide el formato por los primeros bytes. Solo JPG, PNG y WebP; todo lo demás se rechaza con el motivo.
func sniff(raw []byte) (string, error) {
	head := raw
	if len(head) > 512 {
		head = head[:512]
	}
	switch http.DetectContentType(head) {
	case "image/jpeg":
		return "jpeg", nil
	case "image/png":
		return "png", nil
	case "image/webp":
		return "webp", nil
	}
	if isHEIC(raw) {
		return "", bad("Las fotos HEIC no se admiten. Sube un JPG, PNG o WebP (en el iPhone: Ajustes → Cámara → Formatos → Más compatible).")
	}
	return "", bad("El archivo no es una imagen válida. Sube un JPG, PNG o WebP.")
}

// isHEIC reconoce el contenedor ISO-BMFF de HEIC/HEIF (la caja ftyp con esas marcas).
func isHEIC(raw []byte) bool {
	if len(raw) < 12 || string(raw[4:8]) != "ftyp" {
		return false
	}
	switch string(raw[8:12]) {
	case "heic", "heix", "hevc", "hevx", "heim", "heis", "mif1", "msf1":
		return true
	}
	return false
}

func decodeConfig(kind string, raw []byte) (image.Config, error) {
	r := bytes.NewReader(raw)
	switch kind {
	case "jpeg":
		return jpeg.DecodeConfig(r)
	case "png":
		return png.DecodeConfig(r)
	default:
		return webp.DecodeConfig(r)
	}
}

func decode(kind string, raw []byte) (image.Image, error) {
	r := bytes.NewReader(raw)
	switch kind {
	case "jpeg":
		return jpeg.Decode(r)
	case "png":
		return png.Decode(r)
	default:
		return webp.Decode(r)
	}
}
