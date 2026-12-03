package fonts_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"slices"
	"testing"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/device"
	"recursiveai.org/go/onepdf/fonts"
)

// buildPDF writes a one-page file whose fonts are described by dicts (the
// text after "<< /Type /Font "), each shown once as the character "m".
func buildPDF(dicts []string) []byte {
	var b bytes.Buffer
	var offs []int
	obj := func(s string) {
		offs = append(offs, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", len(offs), s)
	}
	b.WriteString("%PDF-1.7\n")
	obj("<< /Type /Catalog /Pages 2 0 R >>")
	obj("<< /Type /Pages /Kids [3 0 R] /Count 1 >>")
	res := ""
	content := ""
	for i := range dicts {
		res += fmt.Sprintf("/F%d %d 0 R ", i, 5+i)
		content += fmt.Sprintf("BT /F%d 20 Tf 10 %d Td (m) Tj ET\n", i, 200-i*25)
	}
	obj("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 4 0 R /Resources << /Font << " + res + ">> >> >>")
	obj(fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", len(content), content))
	for _, d := range dicts {
		obj("<< /Type /Font " + d + " >>")
	}
	x := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(offs)+1)
	for _, o := range offs {
		fmt.Fprintf(&b, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offs)+1, x)
	return b.Bytes()
}

type glyphCatcher struct {
	device.Base
	outlines [][]device.Point
}

func (g *glyphCatcher) ShowText(run *device.GlyphRun, _ *device.State) {
	var pts []device.Point
	if len(run.Glyphs) > 0 && run.Glyphs[0].Outline != nil {
		pts = slices.Clone(run.Glyphs[0].Outline.Points)
	}
	g.outlines = append(g.outlines, pts)
}

func outlinesOf(t *testing.T, dicts []string) [][]device.Point {
	t.Helper()
	doc, err := onepdf.OpenBytes(buildPDF(dicts))
	if err != nil {
		t.Fatal(err)
	}
	doc.SetFontProvider(fonts.Provider())
	pg, err := doc.Page(0)
	if err != nil {
		t.Fatal(err)
	}
	c := &glyphCatcher{}
	if err := pg.Interpret(c); err != nil {
		t.Fatal(err)
	}
	return c.outlines
}

// A font with an unknown name and no embedded program is drawn with the face
// its descriptor flags ask for: serif, fixed pitch, else sans serif.
func TestDescriptorFlagsPickTheFace(t *testing.T) {
	const w = "/FirstChar 109 /LastChar 109 /Widths [600]"
	desc := func(flags int) string {
		return fmt.Sprintf("/FontDescriptor << /Type /FontDescriptor /FontName /Quux /Flags %d /ItalicAngle 0 /Ascent 800 /Descent -200 /CapHeight 700 /StemV 80 /FontBBox [0 -200 1000 800] >> ", flags)
	}
	dicts := []string{
		"/Subtype /TrueType /BaseFont /Quux /Encoding /WinAnsiEncoding " + w + " " + desc(32|2), // serif
		"/Subtype /Type1 /BaseFont /Times-Roman /Encoding /WinAnsiEncoding " + w,                // the serif face
		"/Subtype /TrueType /BaseFont /Quux /Encoding /WinAnsiEncoding " + w + " " + desc(32|1), // fixed pitch
		"/Subtype /Type1 /BaseFont /Courier /Encoding /WinAnsiEncoding " + w,                    // the mono face
		"/Subtype /TrueType /BaseFont /Quux /Encoding /WinAnsiEncoding " + w + " " + desc(32),   // neither
		"/Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding " + w,                  // the sans face
	}
	got := outlinesOf(t, dicts)
	if len(got) != len(dicts) {
		t.Fatalf("%d runs, want %d", len(got), len(dicts))
	}
	for i := 0; i < len(got); i += 2 {
		if len(got[i]) == 0 {
			t.Errorf("font %d drew nothing", i)
		} else if !slices.Equal(got[i], got[i+1]) {
			t.Errorf("font %d does not draw as its flags ask", i)
		}
	}
	if slices.Equal(got[0], got[4]) || slices.Equal(got[2], got[4]) {
		t.Error("the three faces draw alike: the test proves nothing")
	}
}

// A symbolic font with an unknown name gets no stand-in.
func TestSymbolicUnknownFontHasNoFace(t *testing.T) {
	d := "/Subtype /TrueType /BaseFont /Quux /FirstChar 109 /LastChar 109 /Widths [600] /FontDescriptor << /Type /FontDescriptor /FontName /Quux /Flags 4 /ItalicAngle 0 /Ascent 800 /Descent -200 /CapHeight 700 /StemV 80 /FontBBox [0 -200 1000 800] >>"
	if got := outlinesOf(t, []string{d}); len(got) != 1 || len(got[0]) != 0 {
		t.Errorf("a symbolic font drew %d points", len(got[0]))
	}
}

// Every face is the upstream file: its hash is the one SOURCE.md lists.
func TestFacesMatchSource(t *testing.T) {
	src, err := os.ReadFile("SOURCE.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range fonts.Faces() {
		sum := sha256.Sum256(f.Data())
		line := "| `" + f.Name + ".ttf` | `" + hex.EncodeToString(sum[:]) + "` |"
		if !bytes.Contains(src, []byte(line)) {
			t.Errorf("SOURCE.md has no line %s", line)
		}
	}
}
