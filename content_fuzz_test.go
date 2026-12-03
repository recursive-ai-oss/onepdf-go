package onepdf

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"
)

func fuzzPNGSeeds() [][]byte {
	var seeds [][]byte
	enc := func(img image.Image, e *png.Encoder) {
		var b bytes.Buffer
		e.Encode(&b, img)
		seeds = append(seeds, b.Bytes())
	}
	g := image.NewGray(image.Rect(0, 0, 5, 4))
	enc(g, &png.Encoder{})
	n := image.NewNRGBA(image.Rect(0, 0, 5, 4))
	for i := range n.Pix {
		n.Pix[i] = uint8(i * 7)
	}
	enc(n, &png.Encoder{})
	g16 := image.NewGray16(image.Rect(0, 0, 3, 3))
	g16.SetGray16(1, 1, color.Gray16{0x1234})
	enc(g16, &png.Encoder{CompressionLevel: png.BestSpeed})
	p := image.NewPaletted(image.Rect(0, 0, 4, 4), color.Palette{color.NRGBA{0, 0, 0, 0}, color.NRGBA{255, 0, 0, 255}, color.NRGBA{0, 0, 255, 128}})
	p.SetColorIndex(1, 1, 1)
	p.SetColorIndex(2, 2, 2)
	enc(p, &png.Encoder{})
	return seeds
}

// FuzzPNGImage: no panic on any bytes, the image limits hold, and reading twice gives the same result.
func FuzzPNGImage(f *testing.F) {
	for _, s := range fuzzPNGSeeds() {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		const pixels, decoded = 1 << 16, 1 << 20
		a, errA := newPNGImage(data, pixels, decoded, func(string) {})
		b, errB := newPNGImage(data, pixels, decoded, func(string) {})
		if (errA == nil) != (errB == nil) {
			t.Fatal("the result changed between two reads")
		}
		if errA != nil {
			return
		}
		if !bytes.Equal(a.stored, b.stored) || a.width != b.width || a.height != b.height {
			t.Fatal("two reads gave different images")
		}
		if int64(a.width)*int64(a.height) > pixels {
			t.Fatalf("a %dx%d image passed the pixel limit", a.width, a.height)
		}
		if a.smask != nil && len(a.smask.stored) > decoded*2 {
			t.Fatal("the soft mask outgrew the limit")
		}
	})
}

// FuzzJPEGImage: no panic on any bytes, and the file is stored unchanged.
func FuzzJPEGImage(f *testing.F) {
	for _, c := range []color.Color{color.Gray{9}, color.RGBA{1, 2, 3, 255}} {
		var img image.Image
		if _, ok := c.(color.Gray); ok {
			g := image.NewGray(image.Rect(0, 0, 8, 8))
			img = g
		} else {
			img = image.NewRGBA(image.Rect(0, 0, 8, 8))
		}
		var b bytes.Buffer
		jpeg.Encode(&b, img, nil)
		f.Add(b.Bytes())
	}
	f.Add([]byte{0xff, 0xd8, 0xff, 0xee, 0, 14, 'A', 'd', 'o', 'b', 'e', 0, 100, 0, 0, 0, 0, 2, 0xff, 0xc0, 0, 20, 8, 0, 2, 0, 2, 4, 1, 0x11, 0, 2, 0x11, 0, 3, 0x11, 0, 4, 0x11, 0})
	f.Fuzz(func(t *testing.T, data []byte) {
		s, err := newJPEGImage(data, 1<<20)
		if err != nil {
			return
		}
		if !bytes.Equal(s.stored, data) {
			t.Fatal("the JPEG file was changed")
		}
		if int64(s.width)*int64(s.height) > 1<<20 {
			t.Fatal("the pixel limit did not hold")
		}
	})
}

// FuzzContentSaves: the lexical scan that decides how many Q a page needs never panics
// and never reports more open saves than the stream has q operators.
func FuzzContentSaves(f *testing.F) {
	f.Add([]byte("q q 1 0 0 1 0 0 cm Q"))
	f.Add([]byte("BI /W 1 /H 1 /BPC 8 /CS /G ID q Q EI q"))
	f.Add([]byte("Q Q Q q"))
	f.Fuzz(func(t *testing.T, data []byte) {
		n := contentOpenSaves(data)
		if n < 0 || n > bytes.Count(data, []byte("q")) {
			t.Fatalf("open saves %d in %q", n, data)
		}
		if contentOpenSaves(data) != n {
			t.Fatal("not deterministic")
		}
	})
}

// FuzzBuilderText: any text through wrap and box layout keeps the builder valid and the output balanced.
func FuzzBuilderText(f *testing.F) {
	f.Add("hello world, this wraps\nand breaks", 40.0)
	f.Add("\u65e5\u672c\u8a9e   spaced   \r\n\r\n", 7.0)
	f.Fuzz(func(t *testing.T, text string, width float64) {
		d := newCreateDoc(t, 1)
		fnt, _ := d.AddStandardFont(FontHelvetica)
		pc, _ := d.BeginContent(0, PlaceOver)
		pc.SetFont(fnt, 10)
		lines := pc.WrapText(text, width)
		rest := pc.DrawTextBox(text, 0, 0, width, 100, AlignJustify, 1.2)
		if pc.Err() == nil && len(text) > 0 && len(lines) == 0 {
			t.Fatalf("no lines for %q", text)
		}
		if len(rest) > len(text) {
			t.Fatal("the leftover is longer than the text")
		}
		pc.Close()
	})
}
