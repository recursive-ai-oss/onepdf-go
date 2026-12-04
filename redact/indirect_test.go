package redact_test

import (
	"bytes"
	"strings"
	"testing"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/device"
	"recursiveai.org/go/onepdf/redact"
)

// Streams a page uses through another object (a tiling cell, a soft-mask group, a Type 3 procedure) are never
// rewritten: the operator that paints with one is removed whole when it lies under a redaction area, so nothing
// of it survives. The state operators that selected it (scn, gs) stay; they paint nothing.
func TestIndirectPaintRemovedWhole(t *testing.T) {
	cell := "<</Type /Pattern/PatternType 1/PaintType 1/TilingType 1/BBox [0 0 5 5]/XStep 5/YStep 5/Resources <<>>/Length 21>>\nstream\n0 0 5 5 re 1 0 0 rg f\nendstream"
	mask := "<</Type /XObject/Subtype /Form/BBox [0 0 100 100]/Group <</S /Transparency/CS /DeviceGray>>/Length 24>>\nstream\n0 g 20 20 40 40 re f\nendstream"
	glyph := "<</Length 24>>\nstream\n1000 0 d0 0 0 700 700 re f\nendstream"
	font := "<</Type /Font/Subtype /Type3/FontBBox [0 0 1000 1000]/FontMatrix [0.001 0 0 0.001 0 0]/CharProcs <</sq 8 0 R>>/Encoding <</Type /Encoding/Differences [97 /sq]>>/FirstChar 97/LastChar 97/Widths [1000]/Resources <<>>>>"
	res := "/Resources <</Pattern <</P1 5 0 R>>/ExtGState <</GS1 <</SMask <</S /Luminosity/G 6 0 R>>>>>>/Font <</F3 7 0 R>>>>"
	for name, c := range map[string]struct{ content, marker string }{
		"tiling pattern": {"/Pattern cs /P1 scn 20 20 40 40 re f", "20 20 40 40 re"},
		"soft mask":      {"q /GS1 gs 0 0 1 rg 20 20 40 40 re f Q", "20 20 40 40 re"},
		"type 3 glyph":   {"BT /F3 40 Tf 25 25 Td (a) Tj ET", "(a) Tj"},
	} {
		data := pdfWith(c.content, res, cell, mask, font, glyph)
		doc, err := onepdf.OpenBytes(data, onepdf.WithEditing())
		if err != nil {
			t.Fatal(name, err)
		}
		if got := pageContent(t, data); !strings.Contains(got, c.marker) {
			t.Fatalf("%s: fixture lacks %q: %s", name, c.marker, got)
		}
		if _, err := redact.Apply(doc, []redact.Region{{Page: 0, Rect: device.Rect{X0: 30, Y0: 30, X1: 50, Y1: 50}}}); err != nil {
			t.Fatal(name, err)
		}
		var out bytes.Buffer
		if err := doc.Save(&out); err != nil {
			t.Fatal(name, err)
		}
		if got := pageContent(t, out.Bytes()); strings.Contains(got, c.marker) {
			t.Errorf("%s: %q survived redaction: %s", name, c.marker, got)
		}
	}
}

// pageContent returns the decoded content of the first page.
func pageContent(t *testing.T, data []byte) string {
	t.Helper()
	doc, err := onepdf.OpenBytes(data)
	if err != nil {
		t.Fatal(err)
	}
	p, err := doc.Page(0)
	if err != nil {
		t.Fatal(err)
	}
	b, err := p.Dict().Stream("Contents").Decode()
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
