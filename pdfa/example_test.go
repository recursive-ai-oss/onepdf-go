package pdfa_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/pdfa"
)

// examplePDF is a small file with no output intent and no PDF/A identification.
func examplePDF() []byte {
	var b bytes.Buffer
	b.WriteString("%PDF-1.7\n")
	offs := map[int]int{}
	obj := func(n int, body string) {
		offs[n] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", n, body)
	}
	obj(1, "<</Type /Catalog/Pages 2 0 R/Lang (en)>>")
	obj(2, "<</Type /Pages/Kids [3 0 R]/Count 1>>")
	obj(3, "<</Type /Page/Parent 2 0 R/MediaBox [0 0 612 792.5]>>")
	first := b.Len()
	fmt.Fprintf(&b, "xref\n0 4\n0000000000 65535 f \n%010d 00000 n \n%010d 00000 n \n%010d 00000 n \ntrailer\n<</Size 4/Root 1 0 R>>\nstartxref\n%d\n%%%%EOF\n", offs[1], offs[2], offs[3], first)
	obj(2, "<</Type /Pages/Kids [3 0 R 4 0 R]/Count 2>>")
	obj(4, "<</Type /Page/Parent 2 0 R/MediaBox [0 0 100 100]>>")
	second := b.Len()
	fmt.Fprintf(&b, "xref\n2 1\n%010d 00000 n \n4 1\n%010d 00000 n \ntrailer\n<</Size 5/Root 1 0 R/Prev %d>>\nstartxref\n%d\n%%%%EOF\n", offs[2], offs[4], first, second)
	return b.Bytes()
}

// Check lists what stands between a file and PDF/A-2b, without changing it. A file straight from a writer that
// knows nothing of PDF/A lacks the output intent and the identification in its metadata.
func ExampleCheck() {
	doc, _ := onepdf.OpenBytes(examplePDF())
	for _, v := range pdfa.Check(doc) {
		fmt.Println(v.Clause)
	}
	// Output:
	// 6.1.3
	// 6.6.2.1
}

// Prepare makes the repairs that need no judgement and returns what is still wrong.
func ExamplePrepare() {
	doc, _ := onepdf.OpenBytes(examplePDF(), onepdf.WithEditing())
	left, err := pdfa.Prepare(doc)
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
	err := doc.Save(&out, pdfa.WithPDFA(pdfa.WithPart(pdfa.Part3)), onepdf.WithDocumentID(bytes.Repeat([]byte{1}, 16)))
	fmt.Println("save:", err)
	saved, _ := onepdf.OpenBytes(out.Bytes())
	x := saved.XMP()
	fmt.Printf("claims PDF/A-%d%s, %d violations left\n", x.PDFAPart, x.PDFAConformance, len(pdfa.Check(saved, pdfa.WithPart(pdfa.Part3))))

	// A file the save cannot repair is refused and nothing is written.
	var refused bytes.Buffer
	err = doc.Save(&refused, pdfa.WithPDFA(pdfa.WithConformance(pdfa.ConformanceA)))
	var pe *pdfa.Error
	fmt.Println(errors.As(err, &pe), errors.Is(err, pdfa.ErrViolation), refused.Len())
	// Output:
	// save: <nil>
	// claims PDF/A-3B, 0 violations left
	// true true 0
}

// Name gives the flavour the options select, as the standard writes it.
func ExampleName() {
	fmt.Println(pdfa.Name(), pdfa.Name(pdfa.WithPart(pdfa.Part3), pdfa.WithConformance(pdfa.ConformanceU)))
	// Output: PDF/A-2b PDF/A-3u
}

// Convert takes any file and writes PDF/A-2b, reporting what it changed; it refuses a file it cannot make
// conform and writes nothing for it.
func ExampleConvert() {
	src := examplePDF()
	var out bytes.Buffer
	res, err := pdfa.Convert(context.Background(), &out, bytes.NewReader(src), int64(len(src)),
		pdfa.WithDocumentID(bytes.Repeat([]byte{2}, 16)))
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

// A conversion stops when the context is done and writes nothing.
func ExampleConvertDocument() {
	doc, _ := onepdf.OpenBytes(examplePDF(), onepdf.WithEditing())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var out bytes.Buffer
	_, err := pdfa.ConvertDocument(ctx, doc, &out)
	fmt.Println(errors.Is(err, context.Canceled), out.Len())
	// Output: true 0
}
