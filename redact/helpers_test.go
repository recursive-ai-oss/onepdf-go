package redact_test

import (
	"bytes"
	"fmt"
	"strings"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/device"
)

// textDevice collects the text a page shows.
type textDevice struct {
	device.Base
	sb strings.Builder
}

func (t *textDevice) ShowText(run *device.GlyphRun, _ *device.State) {
	for _, g := range run.Glyphs {
		t.sb.WriteString(g.Unicode)
	}
}

// pdfWith builds a one-page file whose content stream is content; extra objects start at number 5.
func pdfWith(content, pageEntries string, extra ...string) []byte {
	var b bytes.Buffer
	b.WriteString("%PDF-1.7\n")
	offs := make([]int, 5+len(extra))
	obj := func(n int, body string) {
		offs[n] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", n, body)
	}
	obj(1, "<</Type /Catalog/Pages 2 0 R>>")
	obj(2, "<</Type /Pages/Kids [3 0 R]/Count 1>>")
	obj(3, "<</Type /Page/Parent 2 0 R/MediaBox [0 0 100 100]/Contents 4 0 R"+pageEntries+">>")
	obj(4, fmt.Sprintf("<</Length %d>>\nstream\n%s\nendstream", len(content), content))
	for i, body := range extra {
		obj(5+i, body)
	}
	x := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(offs))
	for _, o := range offs[1:] {
		fmt.Fprintf(&b, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&b, "trailer\n<</Size %d/Root 1 0 R>>\nstartxref\n%d\n%%%%EOF\n", len(offs), x)
	return b.Bytes()
}

// secretPDF is one page with two lines in Courier: a public one and a secret one.
func secretPDF() []byte {
	return pdfWith(
		"BT /F1 10 Tf 10 80 Td (public line) Tj 0 -20 Td (account 1234) Tj ET",
		"/Resources <</Font <</F1 5 0 R>>>>",
		"<</Type /Font/Subtype /Type1/BaseFont /Courier>>")
}

// pageText reads back the text the first page of a saved file shows.
func pageText(data []byte) string {
	doc, err := onepdf.OpenBytes(data)
	if err != nil {
		return err.Error()
	}
	page, _ := doc.Page(0)
	dev := &textDevice{}
	if err := page.Interpret(dev); err != nil {
		return err.Error()
	}
	return dev.sb.String()
}
