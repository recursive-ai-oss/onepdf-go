package onepdf_test

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"fmt"
	"log"
	"math/big"
	"os"
	"time"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/layout"
	"recursiveai.org/go/onepdf/pdfa"
	"recursiveai.org/go/onepdf/redact"
	"recursiveai.org/go/onepdf/sign"
	"recursiveai.org/go/onepdf/tag"
	"recursiveai.org/go/onepdf/text"
)

// The examples below are the snippets of the README, run against a small
// document made in memory so that they have output to check.

// readmeDocument lays out a one-page letter. With untagged set, the PDF
// carries no structure tree, like most files in the wild.
func readmeDocument(untagged bool) []byte {
	data, err := os.ReadFile("layout/testdata/fonts/kit-mono-regular.ttf")
	if err != nil {
		log.Fatal(err)
	}
	fonts := layout.NewFonts()
	if _, err := fonts.Add(data, layout.FontSpec{Family: "Mono"}); err != nil {
		log.Fatal(err)
	}
	doc := &layout.Document{
		Fonts:        fonts,
		DefaultStyle: layout.TextStyle{Size: 12},
		Options:      layout.Options{Untagged: untagged},
		Sections: []*layout.Section{{
			Size:   layout.A6,
			Margin: layout.All(20),
			Content: &layout.Column{Items: []layout.Element{
				layout.Heading{Level: 1, Child: layout.Text("Letter")},
				layout.Spacer{H: 24},
				layout.Text("Account 1234 is secret."),
			}},
		}},
	}
	var buf bytes.Buffer
	if _, err := doc.WritePDF(&buf, layout.WithTitle("Letter"), layout.WithLanguage("en")); err != nil {
		log.Fatal(err)
	}
	return buf.Bytes()
}

func Example_extractText() {
	doc, err := onepdf.OpenBytes(readmeDocument(false))
	if err != nil {
		log.Fatal(err)
	}
	s, err := text.Plain(doc)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(s)
	// Output:
	// Letter
	//
	// Account 1234 is secret.
}

func Example_fillForm() {
	doc, err := onepdf.OpenBytes([]byte(exampleFormPDF), onepdf.WithEditing())
	if err != nil {
		log.Fatal(err)
	}
	if err := doc.Form().Fill(map[string]any{"name": "Ada", "agree": true}); err != nil {
		log.Fatal(err)
	}
	var out bytes.Buffer
	if err := doc.Save(&out); err != nil {
		log.Fatal(err)
	}
	saved, _ := onepdf.OpenBytes(out.Bytes())
	name, _ := saved.Form().Find("name").Value()
	fmt.Println(name)
	// Output: Ada
}

func Example_sign() {
	// A self-signed certificate stands in for the signer's own.
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Signer"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		log.Fatal(err)
	}
	cert, _ := x509.ParseCertificate(der)
	cred, err := sign.NewCredential(cert, key)
	if err != nil {
		log.Fatal(err)
	}

	doc, err := onepdf.OpenBytes(readmeDocument(false), onepdf.WithEditing())
	if err != nil {
		log.Fatal(err)
	}
	var out bytes.Buffer
	res, err := sign.Sign(doc, &out, cred, sign.WithReason("I approve"))
	if err != nil {
		log.Fatal(err)
	}
	signed, _ := onepdf.OpenBytes(out.Bytes())
	report, _ := sign.Verify(signed)
	fmt.Println(res.FieldName != "", len(report.Signatures))
	// Output: true 1
}

func Example_convertToPDFA() {
	src := readmeDocument(false)
	var out bytes.Buffer
	res, err := pdfa.Convert(context.Background(), &out, bytes.NewReader(src), int64(len(src)))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(res.Profile)
	// Output: PDF/A-2b
}

func Example_tag() {
	doc, err := onepdf.OpenBytes(readmeDocument(true), onepdf.WithEditing())
	if err != nil {
		log.Fatal(err)
	}
	pages, err := text.Extract(doc, text.WithRetainGlyphs(true))
	if err != nil {
		log.Fatal(err)
	}
	// You decide each block's role; the package builds the structure tree.
	_, err = tag.Tag(doc, pages, func(b tag.BlockInfo) tag.BlockRole {
		if b.BlockIndex == 0 {
			return tag.BlockHeading(1)
		}
		return tag.BlockParagraph()
	}, tag.WithLanguage("en"))
	if err != nil {
		log.Fatal(err)
	}
	for e := range tag.Structure(doc).Elements() {
		fmt.Println(e.StandardType)
	}
	// Output:
	// Document
	// H1
	// P
}

func Example_redact() {
	doc, err := onepdf.OpenBytes(readmeDocument(false), onepdf.WithEditing())
	if err != nil {
		log.Fatal(err)
	}
	pages, _ := text.Extract(doc)
	var regions []redact.Region
	for w := range pages[0].Words() {
		if w.Text == "1234" {
			regions = append(regions, redact.Region{Page: 0, Rect: w.Bounds})
		}
	}
	if _, err := redact.Apply(doc, regions); err != nil {
		log.Fatal(err)
	}
	var out bytes.Buffer
	if err := doc.Save(&out); err != nil {
		log.Fatal(err)
	}
	saved, _ := onepdf.OpenBytes(out.Bytes())
	s, _ := text.Plain(saved)
	fmt.Printf("%v %q\n", bytes.Contains(out.Bytes(), []byte("1234")), s)
	// Output: false "Letter\n\nAccount\tis secret."
}

func Example_layout() {
	data, err := os.ReadFile("layout/testdata/fonts/kit-mono-regular.ttf")
	if err != nil {
		log.Fatal(err)
	}
	fonts := layout.NewFonts()
	if _, err := fonts.Add(data, layout.FontSpec{Family: "Mono"}); err != nil {
		log.Fatal(err)
	}
	doc := &layout.Document{
		Fonts:        fonts,
		DefaultStyle: layout.TextStyle{Size: 12},
		Sections: []*layout.Section{{
			Size:    layout.A4,
			Margin:  layout.All(layout.Mm(20)),
			Content: layout.Text("Hello from layout."),
		}},
	}
	var out bytes.Buffer
	if _, err := doc.WritePDF(&out, layout.WithTitle("Hello"), layout.WithLanguage("en")); err != nil {
		log.Fatal(err)
	}
	pdf, _ := onepdf.OpenBytes(out.Bytes())
	fmt.Println(pdf.PageCount())
	// Output: 1
}
