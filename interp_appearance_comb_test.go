package onepdf

import (
	"strings"
	"testing"
)

// combFieldPDF is one page with a 64 x 32 comb field (four cells, value "II") whose
// dictionary carries extra, and no stored appearance.
func combFieldPDF(extra string) []byte {
	b := newPDF("1.7")
	offs := map[int]int{0: 0}
	offs[1] = b.obj(1, 0, "<</Type /Catalog/Pages 2 0 R/AcroForm <</Fields [4 0 R]/NeedAppearances true/DA (/Helv 0 Tf 0 g)/DR <</Font <</Helv 5 0 R>>>>>>>>")
	offs[2] = b.obj(2, 0, "<</Type /Pages/Kids [3 0 R]/Count 1>>")
	offs[3] = b.obj(3, 0, "<</Type /Page/Parent 2 0 R/MediaBox [0 0 64 32]/Annots [4 0 R]>>")
	offs[4] = b.obj(4, 0, "<</Type /Annot/Subtype /Widget/FT /Tx/T (f)/V (II)/DA (/Helv 12 Tf 0 g)/Ff 16777216/MaxLen 4/Rect [0 0 64 32]/F 4"+extra+">>")
	offs[5] = b.obj(5, 0, "<</Type /Font/Subtype /Type1/BaseFont /Helvetica/Encoding /WinAnsiEncoding>>")
	b.table(offs, "/Size 6/Root 1 0 R")
	return b.bytes()
}

func combList(t *testing.T, extra string) string {
	t.Helper()
	d, err := OpenBytes(combFieldPDF(extra))
	if err != nil {
		t.Fatal(err)
	}
	p, err := d.Page(0)
	if err != nil {
		t.Fatal(err)
	}
	l, err := p.InterpretToList()
	if err != nil {
		t.Fatal(err)
	}
	return l.Text()
}

// ISO 32000-2 12.5.6.19 and 12.7.4.3: with no /MK /BC the field has no border, so a comb
// field draws no cell separators and its text clip is the whole widget.
func TestCombWithoutBorderColour(t *testing.T) {
	txt := combList(t, "")
	if strings.Contains(txt, "\n          stroke ") || strings.Contains(txt, "\n      stroke ") {
		t.Fatalf("a borderless comb field was stroked:\n%s", txt)
	}
	if !strings.Contains(txt, "clip nonzero M 0 0 L 64 0 L 64 32 L 0 32 Z\n      begin-mc /Tx") ||
		!strings.Contains(txt, "begin-mc /Tx props=null\n        clip nonzero M 0 0 L 64 0 L 64 32 L 0 32 Z") {
		t.Fatalf("the text clip is inset:\n%s", txt)
	}
	// One character per cell, centred: the 'I' advance is 0.278 em, 3.336 pt at size 12.
	for _, want := range []string{"tm=[1 0 0 1 6.332 11.68]", "tm=[1 0 0 1 22.332 11.68]"} {
		if !strings.Contains(txt, want) {
			t.Fatalf("missing %s:\n%s", want, txt)
		}
	}
}

// With /MK /BC the border is drawn at the /BS width, the text clip and the cells sit inside it
// and the separators are strokes in the border colour.
func TestCombWithBorderColour(t *testing.T) {
	txt := combList(t, "/MK <</BC [1 0 0]>>/BS <</W 3>>")
	for _, want := range []string{
		"stroke=rgb(1 0 0) lw=3",
		"stroke M 1.5 1.5 L 62.5 1.5 L 62.5 30.5 L 1.5 30.5 Z",
		"clip nonzero M 3 3 L 61 3 L 61 29 L 3 29 Z",
		"stroke M 17.5 3 L 17.5 29 M 32 3 L 32 29 M 46.5 3 L 46.5 29",
		"tm=[1 0 0 1 8.582 11.68]",
		"tm=[1 0 0 1 23.082 11.68]",
	} {
		if !strings.Contains(txt, want) {
			t.Fatalf("missing %q:\n%s", want, txt)
		}
	}
}
