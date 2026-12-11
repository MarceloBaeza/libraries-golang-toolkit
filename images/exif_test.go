package images

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"testing"
)

// exifSegment arma un bloque APP1 con una sola etiqueta de orientación, en el orden de bytes pedido.
func exifSegment(order binary.ByteOrder, orientation uint16) []byte {
	tiff := &bytes.Buffer{}
	if order == binary.LittleEndian {
		tiff.WriteString("II")
	} else {
		tiff.WriteString("MM")
	}
	_ = binary.Write(tiff, order, uint16(42))
	_ = binary.Write(tiff, order, uint32(8)) // IFD0 justo después de la cabecera
	_ = binary.Write(tiff, order, uint16(1)) // una entrada
	_ = binary.Write(tiff, order, uint16(0x0112))
	_ = binary.Write(tiff, order, uint16(3)) // SHORT
	_ = binary.Write(tiff, order, uint32(1))
	_ = binary.Write(tiff, order, orientation)
	_ = binary.Write(tiff, order, uint16(0))
	_ = binary.Write(tiff, order, uint32(0)) // sin otro IFD

	body := append([]byte("Exif\x00\x00"), tiff.Bytes()...)
	seg := []byte{0xFF, 0xE1}
	seg = binary.BigEndian.AppendUint16(seg, uint16(len(body)+2))
	return append(seg, body...)
}

// withExif inserta el bloque justo después de SOI, que es donde lo ponen las cámaras.
func withExif(t *testing.T, plain []byte, segment []byte) []byte {
	t.Helper()
	out := append([]byte{}, plain[:2]...)
	out = append(out, segment...)
	return append(out, plain[2:]...)
}

func plainJPEG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func solid(w, h int, c color.Color) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, c)
		}
	}
	return img
}

func TestOrientacionSeLeeEnAmbosOrdenesDeBytes(t *testing.T) {
	plain := plainJPEG(t, solid(8, 8, color.White))
	for _, order := range []binary.ByteOrder{binary.LittleEndian, binary.BigEndian} {
		for want := uint16(1); want <= 8; want++ {
			got := jpegOrientation(withExif(t, plain, exifSegment(order, want)))
			if got != int(want) {
				t.Errorf("%v orientación %d: se leyó %d", order, want, got)
			}
		}
	}
}

func TestOrientacionSinExifOCorruptaEsNormal(t *testing.T) {
	plain := plainJPEG(t, solid(8, 8, color.White))
	good := withExif(t, plain, exifSegment(binary.LittleEndian, 6))
	cases := map[string][]byte{
		"sin EXIF":             plain,
		"vacío":                nil,
		"no es JPEG":           []byte("GIF89a......"),
		"valor fuera de rango": withExif(t, plain, exifSegment(binary.LittleEndian, 9)),
		"valor cero":           withExif(t, plain, exifSegment(binary.LittleEndian, 0)),
		"truncado a la mitad":  good[:20],
		"solo SOI":             {0xFF, 0xD8},
	}
	for name, data := range cases {
		if got := jpegOrientation(data); got != 1 {
			t.Errorf("%s: orientación %d, se esperaba 1", name, got)
		}
	}
	// Un IFD que apunta fuera del bloque no debe hacer entrar en pánico.
	bad := append([]byte{}, good...)
	for i := 0; i+12 < len(bad); i++ {
		bad[i] = 0xFF
		_ = jpegOrientation(bad)
	}
}

func TestGirosDe90CambianAnchoYAlto(t *testing.T) {
	// 4×2 con un pixel rojo arriba a la izquierda: sirve para seguir a dónde va cada giro.
	src := solid(4, 2, color.NRGBA{0, 0, 255, 255})
	red := color.NRGBA{255, 0, 0, 255}
	src.Set(0, 0, red)

	want := map[int][3]int{ // orientación → {ancho, alto, x del rojo} y alto; se verifica abajo con la posición exacta
		1: {4, 2, 0}, 2: {4, 2, 3}, 3: {4, 2, 3}, 4: {4, 2, 0}, 5: {2, 4, 0}, 6: {2, 4, 1}, 7: {2, 4, 1}, 8: {2, 4, 0},
	}
	wantY := map[int]int{1: 0, 2: 0, 3: 1, 4: 1, 5: 0, 6: 0, 7: 3, 8: 3}
	for orientation, dims := range want {
		out := orient(src, orientation)
		if out.Bounds().Dx() != dims[0] || out.Bounds().Dy() != dims[1] {
			t.Errorf("orientación %d: %dx%d, se esperaba %dx%d", orientation, out.Bounds().Dx(), out.Bounds().Dy(), dims[0], dims[1])
			continue
		}
		if got := out.NRGBAAt(dims[2], wantY[orientation]); got != red {
			t.Errorf("orientación %d: el pixel rojo no quedó en (%d,%d)", orientation, dims[2], wantY[orientation])
		}
	}
}
