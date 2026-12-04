package onepdf_test

import (
	"bytes"
	"fmt"

	"recursiveai.org/go/onepdf"
)

// markupPDF is one page with two lines of Courier text.
func markupPDF() []byte {
	return drawingPDF(
		"BT /F1 10 Tf 10 80 Td (public line) Tj 0 -20 Td (account 1234) Tj ET",
		"/Resources <</Font <</F1 5 0 R>>>>",
		"<</Type /Font/Subtype /Type1/BaseFont /Courier>>")
}

// AddMarkup writes a highlight with its appearance. SaveIncremental appends
// the change and leaves the original bytes as they were.
func ExamplePage_AddMarkup() {
	original := markupPDF()
	doc, err := onepdf.OpenBytes(original, onepdf.WithEditing())
	if err != nil {
		fmt.Println(err)
		return
	}
	page, _ := doc.Page(0)
	quad := onepdf.QuadFromRect(onepdf.NewRect(10, 78, 70, 90))
	ann, err := page.AddMarkup(onepdf.MarkupHighlight, []onepdf.Quad{quad},
		onepdf.WithMarkupColor(1, 1, 0), onepdf.WithMarkupContents("check this"))
	if err != nil {
		fmt.Println(err)
		return
	}
	var out bytes.Buffer
	if err := doc.SaveIncremental(&out); err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(ann.Subtype, ann.Contents)
	fmt.Println(bytes.HasPrefix(out.Bytes(), original))
	reread, _ := onepdf.OpenBytes(out.Bytes())
	p, _ := reread.Page(0)
	for _, a := range p.Annotations() {
		fmt.Println(a.Subtype, a.HasAppearance())
	}
	// Output:
	// Highlight check this
	// true
	// Highlight true
}
