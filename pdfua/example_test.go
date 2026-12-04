package pdfua_test

import (
	"bytes"
	"errors"
	"fmt"
	"log"
	"os"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/pdfua"
)

func openUA(name string, opts ...onepdf.Option) *onepdf.Document {
	b, err := os.ReadFile("../testdata/pdfua/" + name + ".pdf")
	if err != nil {
		log.Fatal(err)
	}
	d, err := onepdf.Open(bytes.NewReader(b), int64(len(b)), opts...)
	if err != nil {
		log.Fatal(err)
	}
	return d
}

// Check reports every violation with its clause, the object and the page. It changes nothing.
func ExampleCheck() {
	doc := openUA("figure-no-alt")
	for _, v := range pdfua.Check(doc, pdfua.Part1) {
		fmt.Println(v.Clause, "object", v.Object)
	}
	// Output:
	// 7.3 object 4
}

// Prepare makes the repairs that need no judgement and returns what is left. The language is never guessed:
// the caller supplies it.
func ExamplePrepare() {
	doc := openUA("lang-missing", onepdf.WithEditing())
	left, _ := pdfua.Prepare(doc)
	fmt.Println("without a language:", len(left), "left,", left[0].Clause)
	left, _ = pdfua.Prepare(doc, pdfua.WithLanguage("en-US"))
	fmt.Println("with one:", len(left), "left")
	// Output:
	// without a language: 1 left, 7.2
	// with one: 0 left
}

// WithPDFUA turns a full save into a conformance save: it repairs, checks, and writes only a file that passes.
func ExampleWithPDFUA() {
	var out bytes.Buffer
	doc := openUA("clerical", onepdf.WithEditing())
	if err := doc.Save(&out, pdfua.WithPDFUA(pdfua.WithLanguage("fr"))); err != nil {
		log.Fatal(err)
	}
	fmt.Println(string(out.Bytes()[:8]))

	var refused bytes.Buffer
	bad := openUA("untagged", onepdf.WithEditing())
	err := bad.Save(&refused, pdfua.WithPDFUA())
	var ue *pdfua.Error
	fmt.Println(errors.As(err, &ue), errors.Is(err, pdfua.ErrViolation), refused.Len())
	// Output:
	// %PDF-1.7
	// true true 0
}
