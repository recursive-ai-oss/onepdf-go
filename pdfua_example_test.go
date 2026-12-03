package onepdf_test

import (
	"bytes"
	"fmt"
	"log"
	"os"

	"recursiveai.org/go/onepdf"
)

func openUA(name string, opts ...onepdf.Option) *onepdf.Document {
	b, err := os.ReadFile("testdata/pdfua/" + name + ".pdf")
	if err != nil {
		log.Fatal(err)
	}
	d, err := onepdf.Open(bytes.NewReader(b), int64(len(b)), opts...)
	if err != nil {
		log.Fatal(err)
	}
	return d
}

// CheckPDFUA reports every violation with its clause, the object and the page. It changes nothing.
func ExampleDocument_CheckPDFUA() {
	doc := openUA("figure-no-alt")
	for _, v := range doc.CheckPDFUA(onepdf.PDFUA1) {
		fmt.Println(v.Clause, "object", v.Object)
	}
	// Output:
	// 7.3 object 4
}

// PreparePDFUA makes the repairs that need no judgement and returns what is left. The language is never guessed:
// the caller supplies it.
func ExampleDocument_PreparePDFUA() {
	doc := openUA("lang-missing", onepdf.WithEditing())
	left, _ := doc.PreparePDFUA(onepdf.PDFUAOptions{})
	fmt.Println("without a language:", len(left), "left,", left[0].Clause)
	left, _ = doc.PreparePDFUA(onepdf.PDFUAOptions{Language: "en-US"})
	fmt.Println("with one:", len(left), "left")
	// Output:
	// without a language: 1 left, 7.2
	// with one: 0 left
}

// WithPDFUA turns a full save into a conformance save: it repairs, checks, and writes only a file that passes.
func ExampleWithPDFUA() {
	var out bytes.Buffer
	doc := openUA("clerical", onepdf.WithEditing())
	if err := doc.Save(&out, onepdf.WithPDFUA(onepdf.PDFUAOptions{Language: "fr"})); err != nil {
		log.Fatal(err)
	}
	fmt.Println(string(out.Bytes()[:8]))

	var refused bytes.Buffer
	bad := openUA("untagged", onepdf.WithEditing())
	err := bad.Save(&refused, onepdf.WithPDFUA(onepdf.PDFUAOptions{}))
	fmt.Println(err != nil, refused.Len())
	// Output:
	// %PDF-1.7
	// true 0
}

// An XMPPacket is built, or read from a document's metadata, changed and written again.
func ExampleXMPPacket() {
	p := onepdf.NewXMPPacket()
	p.Set(onepdf.XMPNSDublinCore, "title", onepdf.XMPLangAlt("x-default", "Annual report"))
	p.Set(onepdf.XMPNSPDFUA, "part", onepdf.XMPText("1"))
	back, err := onepdf.ParseXMPPacket(p.Bytes())
	if err != nil {
		log.Fatal(err)
	}
	back.Set(onepdf.XMPNSPDFUA, "part", onepdf.XMPText("2"))
	title, _ := back.Text(onepdf.XMPNSDublinCore, "title")
	part, _ := back.Text(onepdf.XMPNSPDFUA, "part")
	fmt.Println(title, part)
	// Output:
	// Annual report 2
}
