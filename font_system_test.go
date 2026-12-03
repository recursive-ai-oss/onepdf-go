package onepdf

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"recursiveai.org/go/onepdf/device"
)

func fontTestData(t testing.TB, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/fonts/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// Installed fonts are not read unless asked for, and then only the directories named.
func TestSystemFontProvider(t *testing.T) {
	if d, err := OpenBytes(minimalPDF()); err != nil || d.SystemFonts() {
		t.Fatalf("installed fonts are on by default: %v", err)
	}
	dir := t.TempDir()
	data, err := os.ReadFile("testdata/embed/kit-text.ttf")
	if err != nil {
		t.Fatal(err)
	}
	must(t, os.MkdirAll(filepath.Join(dir, "sub"), 0o755))
	must(t, os.WriteFile(filepath.Join(dir, "sub", "Kit.TTF"), data, 0o644))
	must(t, os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("not a font"), 0o644))
	must(t, os.WriteFile(filepath.Join(dir, "broken.ttf"), data[:40], 0o644))
	ff, err := OpenFontFile(data, 0)
	if err != nil {
		t.Fatal(err)
	}
	ps := ff.PostScriptName()
	p := SystemFontProvider(dir)
	sub, ok := p.FindFont(FontRequest{Name: ps})
	if !ok || !slices.Equal(sub.Bytes(), data) {
		t.Fatalf("the font is not found by its name %q", ps)
	}
	if _, ok := p.FindFont(FontRequest{Name: "NoSuchFamilyAnywhere"}); ok {
		t.Error("an unknown name found a face")
	}
	if again, _ := p.FindFont(FontRequest{Name: ps}); again == nil || again.CacheKey != sub.CacheKey {
		t.Error("the cache key changed between two requests")
	}
	empty := SystemFontProvider(filepath.Join(dir, "missing"))
	if _, ok := empty.FindFont(FontRequest{Name: ps, AnyFace: true}); ok {
		t.Error("a missing directory found a face")
	}
}

// glyphOutlineOf draws code in a font dictionary of a one-page file and returns the outline.
func outlineOfFirstGlyph(t *testing.T, doc *Document) []device.Point {
	t.Helper()
	p, err := doc.Page(0)
	if err != nil {
		t.Fatal(err)
	}
	c := &firstGlyphDevice{}
	if err := p.Interpret(c); err != nil {
		t.Fatal(err)
	}
	return c.pts
}

type firstGlyphDevice struct {
	device.Base
	pts []device.Point
}

func (c *firstGlyphDevice) ShowText(run *device.GlyphRun, _ *device.State) {
	if c.pts == nil && len(run.Glyphs) > 0 && run.Glyphs[0].Outline != nil {
		c.pts = slices.Clone(run.Glyphs[0].Outline.Points)
	}
}

func fontPage(t *testing.T, text string) *Document {
	t.Helper()
	pdf := "%PDF-1.7\n1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 >>\nendobj\n" +
		"3 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>\nendobj\n" +
		"4 0 obj\n<< /Length 40 >>\nstream\nBT /F1 20 Tf 10 50 Td (" + text + ") Tj ET\nendstream\nendobj\n" +
		"5 0 obj\n<< /Type /Font /Subtype /TrueType /BaseFont /Unembedded /Encoding /WinAnsiEncoding >>\nendobj\ntrailer\n<< /Root 1 0 R /Size 6 >>\n%%EOF\n"
	doc, err := OpenBytes([]byte(pdf))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

type oneProvider struct{ sub *Substitute }

func (p oneProvider) FindFont(FontRequest) (*Substitute, bool) { return p.sub, true }

// A stand-in's MapCodePoint is applied before its character map, and its
// Fallbacks are tried, in order, for characters it lacks.
func TestSubstituteMapAndFallbacks(t *testing.T) {
	tt := fontTestData(t, "kit-tt.ttf")
	text, err := os.ReadFile("testdata/embed/kit-text.ttf")
	if err != nil {
		t.Fatal(err)
	}
	draw := func(sub *Substitute, text string) []device.Point {
		doc := fontPage(t, text)
		doc.SetFontProvider(oneProvider{sub})
		return outlineOfFirstGlyph(t, doc)
	}
	wantA := draw(&Substitute{Name: "tt", Data: tt}, "A")
	if len(wantA) == 0 {
		t.Fatal("the test font draws nothing for A")
	}
	if slices.Equal(wantA, draw(&Substitute{Name: "tt", Data: tt}, "B")) {
		t.Fatal("A and B draw alike: the test proves nothing")
	}
	// Code point map: X is asked of the character map as A.
	mapped := draw(&Substitute{Name: "tt", Data: tt, MapCodePoint: func(cp int) int {
		if cp == 'X' {
			return 'A'
		}
		return cp
	}}, "X")
	if !slices.Equal(mapped, wantA) {
		t.Error("MapCodePoint was not applied")
	}
	// Fallbacks: the first face has no D, the second does.
	wantD := draw(&Substitute{Name: "text", Data: text}, "D")
	if len(wantD) == 0 {
		t.Fatal("the fallback font draws nothing for D")
	}
	primary := &Substitute{Name: "tt", Data: tt}
	if got := draw(primary, "D"); len(got) != 0 {
		t.Fatal("the primary face draws D itself: the test proves nothing")
	}
	with := &Substitute{Name: "tt", Data: tt, Fallbacks: []*Substitute{{Name: "text", Data: text}}}
	if got := draw(with, "D"); !slices.Equal(got, wantD) {
		t.Error("the fallback face was not used")
	}
}
