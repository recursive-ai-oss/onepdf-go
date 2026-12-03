package onepdf_test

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

// redactionPDF is one page with two lines in Courier: a public one and a secret one.
func redactionPDF() []byte {
	return drawingPDF(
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

// Redact removes what the pages draw under the areas. The text is gone from
// the saved file, not hidden under a box.
func ExampleDocument_Redact() {
	doc, err := onepdf.OpenBytes(redactionPDF(), onepdf.WithEditing())
	if err != nil {
		fmt.Println(err)
		return
	}
	// "1234" is at x 58..82 on the line at y 60 (Courier, 10 pt: 6 pt per glyph).
	res, err := doc.Redact([]onepdf.RedactRegion{{Page: 0, Rect: onepdf.NewRect(59, 59, 81, 71)}})
	if err != nil {
		fmt.Println(err)
		return
	}
	var out bytes.Buffer
	if err := doc.Save(&out); err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(res.GlyphsRemoved, "glyphs removed")
	fmt.Printf("%q\n", pageText(out.Bytes()))
	fmt.Println(bytes.Contains(out.Bytes(), []byte("1234")))
	// Output:
	// 4 glyphs removed
	// "public lineaccount "
	// false
}

// ApplyRedactAnnotations carries out the Redact annotations were marked
// in the file and removes the annotations.
func ExampleDocument_ApplyRedactAnnotations() {
	data := drawingPDF(
		"BT /F1 10 Tf 10 80 Td (public line) Tj 0 -20 Td (account 1234) Tj ET",
		"/Resources <</Font <</F1 5 0 R>>>>/Annots [6 0 R]",
		"<</Type /Font/Subtype /Type1/BaseFont /Courier>>",
		"<</Type /Annot/Subtype /Redact/Rect [59 59 81 71]/IC [0 0 0]/P 3 0 R>>")
	doc, err := onepdf.OpenBytes(data, onepdf.WithEditing())
	if err != nil {
		fmt.Println(err)
		return
	}
	res, err := doc.ApplyRedactAnnotations()
	if err != nil {
		fmt.Println(err)
		return
	}
	var out bytes.Buffer
	if err := doc.Save(&out); err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(res.RedactAnnotationsApplied, "annotation applied,", res.GlyphsRemoved, "glyphs removed")
	fmt.Printf("%q\n", pageText(out.Bytes()))
	// Output:
	// 1 annotation applied, 4 glyphs removed
	// "public lineaccount "
}

// AddMarkup writes a highlight with its appearance. SaveIncremental appends
// the change and leaves the original bytes as they were.
func ExamplePage_AddMarkup() {
	original := redactionPDF()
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
