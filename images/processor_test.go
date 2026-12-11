package images

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"runtime"
	"testing"
	"time"

	"github.com/gen2brain/webp"
)

var ctx = context.Background()

func newTestProcessor() *Processor { return NewProcessor(DefaultLimits()) }

// gradient es una imagen con detalle (no un color plano), para que la compresión haga trabajo real.
func gradient(w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetNRGBA(x, y, color.NRGBA{uint8(x * 255 / w), uint8(y * 255 / h), uint8((x ^ y) & 0xFF), 255})
		}
	}
	return img
}

func encodePNG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func encodeWebP(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := webp.Encode(&buf, img, webp.Options{Quality: 80}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func decodeOut(t *testing.T, file []byte) image.Image {
	t.Helper()
	img, err := webp.Decode(bytes.NewReader(file))
	if err != nil {
		t.Fatalf("la salida no es un WebP válido: %v", err)
	}
	return img
}

func mustProcess(t *testing.T, raw []byte) (display, original image.Image, width, height int) {
	t.Helper()
	out, err := newTestProcessor().Process(ctx, raw)
	if err != nil {
		t.Fatalf("Process: %v", err)
	}
	if !bytes.HasPrefix(out.Display.Data, []byte("RIFF")) || string(out.Display.Data[8:12]) != "WEBP" {
		t.Fatal("la versión que se muestra no es WebP")
	}
	return decodeOut(t, out.Display.Data), decodeOut(t, out.Original.Data), out.Display.Width, out.Display.Height
}

func isValidation(err error) bool {
	var invalid *InvalidError
	return errors.As(err, &invalid) && errors.Is(err, ErrInvalid) && invalid.Message != ""
}

func TestJPGyPNGySalenComoDosWebPValidos(t *testing.T) {
	src := gradient(2400, 1600)
	for name, raw := range map[string][]byte{"jpeg": plainJPEG(t, src), "png": encodePNG(t, src), "webp": encodeWebP(t, src)} {
		display, original, w, h := mustProcess(t, raw)
		if display.Bounds().Dx() != 800 || display.Bounds().Dy() != 533 || w != 800 || h != 533 {
			t.Errorf("%s: la versión que se muestra mide %v (informó %dx%d), se esperaba 800x533", name, display.Bounds(), w, h)
		}
		// El original conserva el tamaño mientras no pase del tope (2048 px de lado mayor).
		if original.Bounds().Dx() != 2048 || original.Bounds().Dy() != 1365 {
			t.Errorf("%s: el original mide %v, se esperaba 2048x1365", name, original.Bounds())
		}
	}
}

func TestNuncaAgrandaUnaFotoChica(t *testing.T) {
	display, original, w, h := mustProcess(t, plainJPEG(t, gradient(300, 200)))
	if w != 300 || h != 200 || display.Bounds().Dx() != 300 || original.Bounds().Dx() != 300 {
		t.Fatalf("una foto de 300x200 no debe agrandarse: %dx%d", w, h)
	}
}

func TestElOriginalTieneTope(t *testing.T) {
	_, original, _, _ := mustProcess(t, plainJPEG(t, gradient(4000, 3000)))
	if original.Bounds().Dx() != 2048 || original.Bounds().Dy() != 1536 {
		t.Fatalf("el original de 4000x3000 debe quedar en 2048x1536: %v", original.Bounds())
	}
	// Una foto que no pasa del tope conserva su tamaño exacto.
	_, same, _, _ := mustProcess(t, plainJPEG(t, gradient(1500, 1000)))
	if same.Bounds().Dx() != 1500 || same.Bounds().Dy() != 1000 {
		t.Fatalf("1500x1000 no debe cambiar de tamaño: %v", same.Bounds())
	}
}

// El celular guarda la foto en el sentido del sensor y anota el giro en EXIF. Sin corregirlo, las fotos quedan de lado.
func TestLaOrientacionEXIFSeCorrige(t *testing.T) {
	// 600x400 con un bloque rojo arriba a la izquierda; orientación 6 = girar 90° a la derecha.
	src := gradient(600, 400)
	for y := range 80 {
		for x := range 80 {
			src.SetNRGBA(x, y, color.NRGBA{255, 0, 0, 255})
		}
	}
	raw := withExif(t, plainJPEG(t, src), exifSegment(binary.LittleEndian, 6))
	display, _, w, h := mustProcess(t, raw)
	if w != 400 || h != 600 || display.Bounds().Dx() != 400 || display.Bounds().Dy() != 600 {
		t.Fatalf("girada 90°, 600x400 debe quedar 400x600: %dx%d", w, h)
	}
	// El rojo estaba arriba a la izquierda: tras girar 90° a la derecha queda arriba a la derecha.
	r, g, b, _ := display.At(380, 20).RGBA()
	if r>>8 < 200 || g>>8 > 80 || b>>8 > 80 {
		t.Errorf("el bloque rojo no quedó arriba a la derecha: %d,%d,%d", r>>8, g>>8, b>>8)
	}
	r, _, _, _ = display.At(20, 20).RGBA()
	if r>>8 > 150 {
		t.Error("arriba a la izquierda ya no debe ser rojo")
	}
}

// El GPS del celular va en EXIF. El resultado se genera desde los pixeles: nada del archivo original puede sobrevivir.
func TestNoQuedaNingunMetadatoNiElGPS(t *testing.T) {
	marker := []byte("GPS-LAT-33.4489S-LON-70.6693W")
	segment := exifSegment(binary.LittleEndian, 1)
	// Se agrega la marca dentro del bloque APP1, como haría una etiqueta GPS.
	body := append(append([]byte{}, segment[4:]...), marker...)
	seg := []byte{0xFF, 0xE1}
	seg = binary.BigEndian.AppendUint16(seg, uint16(len(body)+2))
	seg = append(seg, body...)
	raw := withExif(t, plainJPEG(t, gradient(800, 600)), seg)
	if !bytes.Contains(raw, marker) {
		t.Fatal("la prueba debe partir con la marca dentro del archivo")
	}
	out, err := newTestProcessor().Process(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	for name, file := range map[string][]byte{"display": out.Display.Data, "original": out.Original.Data} {
		for _, leftover := range [][]byte{marker, []byte("GPS"), []byte("Exif"), []byte("EXIF"), []byte("XMP "), []byte("ICCP")} {
			if bytes.Contains(file, leftover) {
				t.Errorf("%s conserva %q del archivo original", name, leftover)
			}
		}
	}
}

func TestPNGConTransparenciaLaConserva(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 200, 200))
	for y := 50; y < 150; y++ {
		for x := 50; x < 150; x++ {
			src.SetNRGBA(x, y, color.NRGBA{10, 120, 200, 255})
		}
	}
	display, _, _, _ := mustProcess(t, encodePNG(t, src))
	if _, _, _, a := display.At(5, 5).RGBA(); a != 0 {
		t.Errorf("la esquina era transparente y quedó con alfa %d", a>>8)
	}
	if _, _, _, a := display.At(100, 100).RGBA(); a>>8 < 250 {
		t.Error("el centro era opaco")
	}
}

func TestRechazaLoQueNoEsImagenAunqueSeVistaDeJPG(t *testing.T) {
	cases := map[string][]byte{
		"texto":               []byte("esto no es una imagen, solo un .txt renombrado a .jpg"),
		"SVG":                 []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`),
		"HTML":                []byte("<html><script>alert(1)</script></html>"),
		"PDF":                 []byte("%PDF-1.4\n1 0 obj\n<<>>\nendobj"),
		"ejecutable":          append([]byte("MZ"), make([]byte, 600)...),
		"GIF":                 []byte("GIF89a\x01\x00\x01\x00\x00\x00\x00;"),
		"vacío":               {},
		"JPG truncado":        plainJPEG(t, gradient(400, 300))[:300],
		"cabecera sin cuerpo": {0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0},
	}
	for name, raw := range cases {
		_, err := newTestProcessor().Process(ctx, raw)
		if err == nil || !isValidation(err) {
			t.Errorf("%s: se esperaba un rechazo con motivo, dio %v", name, err)
		}
	}
}

func TestHEICSeRechazaConUnMensajeQueExplicaQueHacer(t *testing.T) {
	heic := append([]byte{0, 0, 0, 24}, []byte("ftypheic")...)
	heic = append(heic, make([]byte, 64)...)
	_, err := newTestProcessor().Process(ctx, heic)
	var invalid *InvalidError
	if !errors.As(err, &invalid) || !bytes.Contains([]byte(invalid.Message), []byte("HEIC")) || !bytes.Contains([]byte(invalid.Message), []byte("Más compatible")) {
		t.Fatalf("el rechazo de HEIC debe explicar cómo arreglarlo: %v", err)
	}
}

// pngHeader arma un PNG que solo declara sus dimensiones: pesa unos bytes y pide miles de millones de pixeles.
func pngHeader(w, h uint32) []byte {
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:], w)
	binary.BigEndian.PutUint32(ihdr[4:], h)
	ihdr[8], ihdr[9] = 8, 2 // 8 bits, RGB
	chunk := binary.BigEndian.AppendUint32(nil, 13)
	chunk = append(chunk, "IHDR"...)
	chunk = append(chunk, ihdr...)
	chunk = binary.BigEndian.AppendUint32(chunk, crc32.ChecksumIEEE(append([]byte("IHDR"), ihdr...)))
	return append([]byte("\x89PNG\r\n\x1a\n"), chunk...)
}

func TestUnaBombaDeImagenSeRechazaSinReservarMemoria(t *testing.T) {
	bomb := pngHeader(60000, 60000) // 3.600 millones de pixeles en ~33 bytes
	if len(bomb) > 64 {
		t.Fatal("la bomba debe ser diminuta")
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err := newTestProcessor().Process(ctx, bomb)
	runtime.ReadMemStats(&after)
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("una bomba debe dar ErrImageTooLarge: %v", err)
	}
	if grew := after.TotalAlloc - before.TotalAlloc; grew > 8<<20 {
		t.Errorf("rechazar la bomba reservó %d MB: debe rechazarse leyendo solo la cabecera", grew>>20)
	}
	// También con el máximo exacto: 40 MP pasa, 40 MP + 1 pixel no.
	limits := DefaultLimits()
	limits.MaxMegapixels = 1
	if _, err := NewProcessor(limits).Process(ctx, pngHeader(1000, 1001)); !errors.Is(err, ErrTooLarge) {
		t.Errorf("1000x1001 con tope de 1 MP: %v", err)
	}
}

func TestUnArchivoMasPesadoQueElTopeSeRechaza(t *testing.T) {
	limits := DefaultLimits()
	limits.MaxBytes = 1024
	_, err := NewProcessor(limits).Process(ctx, plainJPEG(t, gradient(500, 500)))
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("más pesado que el tope: %v", err)
	}
}

func TestCancelarMientrasEsperaTurnoNoConvierte(t *testing.T) {
	limits := DefaultLimits()
	limits.Concurrent = 1
	p := NewProcessor(limits)
	p.slots <- struct{}{} // el único turno está ocupado
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := p.Process(cancelled, plainJPEG(t, gradient(300, 200))); !errors.Is(err, context.Canceled) {
		t.Fatalf("esperando turno con el contexto cancelado: %v", err)
	}
}

func TestSoloConvierteLasSimultaneasPermitidas(t *testing.T) {
	limits := DefaultLimits()
	limits.Concurrent = 2
	p := NewProcessor(limits)
	if DefaultLimits().Concurrent != 1 {
		t.Error("por defecto, una conversión a la vez: cada una usa unos 400 MB")
	}
	if cap(p.slots) != 2 {
		t.Fatalf("turnos %d", cap(p.slots))
	}
	if NewProcessor(Limits{}).limits.Concurrent != 1 {
		t.Error("sin configurar, al menos una conversión a la vez")
	}
}

// Medición con fotos grandes: TOOLKIT_MEDIR_FOTOS=1 go test -tags nodynamic -run TestMedicion -v ./images/
// Informa el tiempo de cada fase y el máximo de memoria del montón mientras se convierte (muestreado cada 5 ms).
func TestMedicionFotoGrande(t *testing.T) {
	if os.Getenv("TOOLKIT_MEDIR_FOTOS") == "" {
		t.Skip("solo con TOOLKIT_MEDIR_FOTOS=1")
	}
	for _, size := range [][2]int{{4000, 3000}, {6900, 5190}} {
		raw := plainJPEG(t, gradient(size[0], size[1]))
		runtime.GC()
		peak := uint64(0)
		stop := make(chan struct{})
		done := make(chan struct{})
		go func() {
			defer close(done)
			var m runtime.MemStats
			for {
				runtime.ReadMemStats(&m)
				peak = max(peak, m.HeapInuse)
				select {
				case <-stop:
					return
				case <-time.After(5 * time.Millisecond):
				}
			}
		}()
		p := newTestProcessor()
		start := time.Now()
		src, err := decode("jpeg", raw)
		decoded := time.Since(start)
		if err != nil {
			t.Fatal(err)
		}
		mark := time.Now()
		original, _ := p.render(ctx, src, 1, p.limits.OriginalMax, p.limits.OriginalQ)
		originalTime := time.Since(mark)
		mark = time.Now()
		display, _ := p.render(ctx, src, 1, p.limits.DisplayMax, p.limits.DisplayQ)
		displayTime := time.Since(mark)
		close(stop)
		<-done
		t.Logf("%dx%d (%.1f MP, JPEG de %d KB): decodificar %v, original %v (%d KB), display %v (%d KB), total %v, montón máximo %d MB",
			size[0], size[1], float64(size[0]*size[1])/1e6, len(raw)/1024, decoded.Round(time.Millisecond),
			originalTime.Round(time.Millisecond), len(original.Data)/1024, displayTime.Round(time.Millisecond), len(display.Data)/1024,
			time.Since(start).Round(time.Millisecond), peak>>20)
	}
}

var _ = jpeg.DefaultQuality

func TestLimitesEnCeroTomanLosPorDefecto(t *testing.T) {
	got := NewProcessor(Limits{}).limits
	want := DefaultLimits()
	want.Method = 0 // 0 es un método válido (el más rápido)
	if got != want {
		t.Fatalf("limits = %+v, se esperaba %+v", got, want)
	}
	if got := NewProcessor(Limits{Method: 9, Concurrent: -1}).limits; got.Method != DefaultLimits().Method || got.Concurrent != 1 {
		t.Fatalf("limits = %+v", got)
	}
	if cap(NewProcessor(Limits{Concurrent: 3}).slots) != 3 {
		t.Fatal("el semáforo no respeta Concurrent")
	}
}

func TestVacioEsInvalido(t *testing.T) {
	if _, err := newTestProcessor().Process(ctx, nil); !isValidation(err) {
		t.Fatalf("err = %v", err)
	}
}
