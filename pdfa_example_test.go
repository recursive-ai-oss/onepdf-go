package onepdf_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"

	"recursiveai.org/go/onepdf"
)

// CheckPDFA lists what stands between a file and PDF/A-2b, without changing it. A file straight from a
// writer that knows nothing of PDF/A lacks the output intent and the identification in its metadata.
func ExampleDocument_CheckPDFA() {
	doc, _ := onepdf.OpenBytes(examplePDF())
	for _, v := range doc.CheckPDFA(onepdf.PDFAOptions{}) {
		fmt.Println(v.Clause)
	}
	// Output:
	// 6.1.3
	// 6.6.2.1
}

// PreparePDFA makes the repairs that need no judgement and returns what is still wrong.
func ExampleDocument_PreparePDFA() {
	doc, _ := onepdf.OpenBytes(examplePDF(), onepdf.WithEditing())
	left, err := doc.PreparePDFA(onepdf.PDFAOptions{})
	fmt.Println(err, len(left))
	for _, v := range left {
		fmt.Println(v.Clause)
	}
	// Output:
	// <nil> 1
	// 6.1.3
}

// WithPDFA turns a full save into a PDF/A save: it repairs, checks, and writes a file only when nothing is left.
// The identifier is fixed here so the output is the same every time.
func ExampleWithPDFA() {
	doc, _ := onepdf.OpenBytes(examplePDF(), onepdf.WithEditing())
	var out bytes.Buffer
	err := doc.Save(&out, onepdf.WithPDFA(onepdf.PDFAOptions{Part: onepdf.PDFAPart3}), onepdf.WithDocumentID(bytes.Repeat([]byte{1}, 16)))
	fmt.Println("save:", err)
	saved, _ := onepdf.OpenBytes(out.Bytes())
	x := saved.XMP()
	fmt.Printf("claims PDF/A-%d%s, %d violations left\n", x.PDFAPart, x.PDFAConformance, len(saved.CheckPDFA(onepdf.PDFAOptions{Part: onepdf.PDFAPart3})))

	// A file the save cannot repair is refused and nothing is written.
	var refused bytes.Buffer
	err = doc.Save(&refused, onepdf.WithPDFA(onepdf.PDFAOptions{Conformance: onepdf.PDFAConformanceA}))
	var pe *onepdf.PDFAError
	fmt.Println(errors.As(err, &pe), errors.Is(err, onepdf.ErrPDFA), refused.Len())
	// Output:
	// save: <nil>
	// claims PDF/A-3B, 0 violations left
	// true true 0
}

// ConvertPDFA takes any file and writes PDF/A-2b, reporting what it changed; it refuses a file it cannot make
// conform and writes nothing for it.
func ExampleConvertPDFA() {
	var out bytes.Buffer
	res, err := onepdf.ConvertPDFA(&out, examplePDF(), onepdf.ConvertDocumentID(bytes.Repeat([]byte{2}, 16)))
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(res.Profile)
	for _, c := range res.Changes {
		fmt.Println(c.Kind, c.Count)
	}
	// Output:
	// PDF/A-2b
	// OutputIntentAdded 1
	// MetadataWritten 1
}

// ConvertPDFAContext stops when the context is done and writes nothing.
func ExampleConvertPDFAContext() {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var out bytes.Buffer
	_, err := onepdf.ConvertPDFAContext(ctx, &out, examplePDF())
	fmt.Println(errors.Is(err, context.Canceled), out.Len())
	// Output: true 0
}
