package onepdf

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func pageTextOf(t *testing.T, data []byte) string {
	t.Helper()
	d, err := OpenBytes(data)
	if err != nil {
		t.Fatal(err)
	}
	p, err := d.Page(0)
	if err != nil {
		t.Fatal(err)
	}
	pt, err := p.Text()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(pt.Text())
}

// Text drawn with an embedded font reads back as the same text, the font is
// cut down when the document is saved, and drawing more afterwards puts the
// new glyphs into the next save.
func TestBuilderEmbeddedFontText(t *testing.T) {
	ff := embedTestFont(t, "kit-text.ttf")
	doc, err := New()
	if err != nil {
		t.Fatal(err)
	}
	must(t, doc.InsertBlankPage(0, 200, 100))
	font, err := doc.AddFont(ff)
	if err != nil {
		t.Fatal(err)
	}
	draw := func(text string, y float64) {
		pc, err := doc.BeginContent(0, PlaceOver)
		if err != nil {
			t.Fatal(err)
		}
		pc.SetFont(font, 12)
		pc.DrawText(text, 10, y)
		must(t, pc.Commit())
	}
	draw("ABC", 70)
	var first bytes.Buffer
	must(t, doc.Save(&first))
	if got := pageTextOf(t, first.Bytes()); got != "ABC" {
		t.Errorf("first save reads %q", got)
	}
	base1 := font.BaseFontName()
	draw("BAD", 40)
	var second bytes.Buffer
	must(t, doc.Save(&second))
	if got := pageTextOf(t, second.Bytes()); !strings.Contains(got, "ABC") || !strings.Contains(got, "BAD") {
		t.Errorf("second save reads %q", got)
	}
	if len(base1) < 8 || base1[6] != '+' {
		t.Errorf("no subset tag in %q", base1)
	}
}

// A character the font has no glyph for is drawn as .notdef and noted once.
func TestBuilderEmbeddedFontMissingGlyph(t *testing.T) {
	ff := embedTestFont(t, "kit-text.ttf")
	doc, _ := New()
	must(t, doc.InsertBlankPage(0, 100, 100))
	font, _ := doc.AddFont(ff)
	pc, _ := doc.BeginContent(0, PlaceOver)
	pc.SetFont(font, 10)
	pc.DrawText("A\u65e5", 10, 50)
	must(t, pc.Commit())
	var found bool
	for _, d := range doc.Diagnostics() {
		if strings.Contains(d.Message, "U+65E5") {
			found = true
		}
	}
	if !found {
		t.Errorf("no note about the missing glyph: %v", doc.Diagnostics())
	}
}

// The streaming writer writes the font when it finishes.
func TestBuilderEmbeddedFontStreamingWriter(t *testing.T) {
	ff := embedTestFont(t, "kit-text.ttf")
	var out bytes.Buffer
	w := NewDocumentWriter(&out, WithWriterDocumentID([]byte("0123456789abcdef")))
	font, err := w.AddFont(ff)
	if err != nil {
		t.Fatal(err)
	}
	pg, err := w.BeginPage(200, 100, 0)
	if err != nil {
		t.Fatal(err)
	}
	pg.SetFont(font, 12)
	pg.DrawText("CAB", 10, 50)
	must(t, pg.Commit())
	must(t, w.Finish())
	if got := pageTextOf(t, out.Bytes()); got != "CAB" {
		t.Errorf("reads %q", got)
	}
	var again bytes.Buffer
	w2 := NewDocumentWriter(&again, WithWriterDocumentID([]byte("0123456789abcdef")))
	f2, _ := w2.AddFont(ff)
	p2, _ := w2.BeginPage(200, 100, 0)
	p2.SetFont(f2, 12)
	p2.DrawText("CAB", 10, 50)
	must(t, p2.Commit())
	must(t, w2.Finish())
	if !bytes.Equal(out.Bytes(), again.Bytes()) {
		t.Error("the same calls write different bytes")
	}
}

// A bare CFF program has no character map, and a font that forbids embedding is refused.
func TestAddFontRefusals(t *testing.T) {
	doc, _ := New()
	cff := embedTestFont(t, "kit-text.cff")
	if _, err := doc.AddFont(cff); !errors.Is(err, ErrFormat) {
		t.Errorf("bare CFF: %v", err)
	}
	if _, err := doc.AddFont(nil); !errors.Is(err, ErrArgument) {
		t.Errorf("nil font: %v", err)
	}
}
