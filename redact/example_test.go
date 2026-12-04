package redact_test

import (
	"bytes"
	"errors"
	"fmt"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/device"
	"recursiveai.org/go/onepdf/redact"
)

// Apply removes what the pages draw under the areas. The text is gone from
// the saved file, not hidden under a box.
func ExampleApply() {
	doc, err := onepdf.OpenBytes(secretPDF(), onepdf.WithEditing())
	if err != nil {
		fmt.Println(err)
		return
	}
	// "1234" is at x 58..82 on the line at y 60 (Courier, 10 pt: 6 pt per glyph).
	res, err := redact.Apply(doc, []redact.Region{{Page: 0, Rect: device.Rect{X0: 59, Y0: 59, X1: 81, Y1: 71}}})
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

// ApplyAnnotations carries out the Redact annotations that the file holds, and
// removes the annotations.
func ExampleApplyAnnotations() {
	data := pdfWith(
		"BT /F1 10 Tf 10 80 Td (public line) Tj 0 -20 Td (account 1234) Tj ET",
		"/Resources <</Font <</F1 5 0 R>>>>/Annots [6 0 R]",
		"<</Type /Font/Subtype /Type1/BaseFont /Courier>>",
		"<</Type /Annot/Subtype /Redact/Rect [59 59 81 71]/IC [0 0 0]/P 3 0 R>>")
	doc, err := onepdf.OpenBytes(data, onepdf.WithEditing())
	if err != nil {
		fmt.Println(err)
		return
	}
	res, err := redact.ApplyAnnotations(doc)
	if err != nil {
		fmt.Println(err)
		return
	}
	var out bytes.Buffer
	if err := doc.Save(&out); err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(res.AnnotationsApplied, "annotation applied,", res.GlyphsRemoved, "glyphs removed")
	fmt.Printf("%q\n", pageText(out.Bytes()))
	// Output:
	// 1 annotation applied, 4 glyphs removed
	// "public lineaccount "
}

// A page whose content cannot be read stops the whole redaction and leaves
// the document unchanged; the error says which page and why.
func ExampleError() {
	data := pdfWith("BT /F1 10 Tf (x) Tj ET", "/Resources <</Font <</F1 5 0 R>>>>",
		"<</Type /Font/Subtype /Type1/BaseFont /Courier>>")
	data = bytes.Replace(data, []byte("/Length 22"), []byte("/Length 22/Filter /FlateDecode"), 1)
	doc, err := onepdf.OpenBytes(data, onepdf.WithEditing())
	if err != nil {
		fmt.Println(err)
		return
	}
	_, err = redact.Apply(doc, []redact.Region{{Page: 0, Rect: device.Rect{X0: 0, Y0: 0, X1: 100, Y1: 100}}})
	var re *redact.Error
	fmt.Println(errors.Is(err, redact.ErrRedaction), errors.As(err, &re))
	if re != nil {
		fmt.Println(re.Page, re.Reason)
	}
	fmt.Println(doc.IsRedacted())
	// Output:
	// true true
	// 0 PageUnreadable
	// false
}
