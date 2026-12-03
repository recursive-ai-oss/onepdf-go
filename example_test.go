package onepdf_test

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"recursiveai.org/go/onepdf"
)

// examplePDF writes a two-page file with an incremental update that adds the second page.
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

func ExampleOpenBytes() {
	doc, err := onepdf.OpenBytes(examplePDF())
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println("version", doc.Version())
	fmt.Println("pages", doc.PageCount())
	fmt.Println("objects", doc.ObjectCount())
	fmt.Println("revisions", len(doc.Revisions()))
	// Output:
	// version 1.7
	// pages 2
	// objects 5
	// revisions 2
}

func ExampleOpenFile() {
	path := filepath.Join(os.TempDir(), "onepdf-example.pdf")
	if err := os.WriteFile(path, examplePDF(), 0o600); err != nil {
		fmt.Println(err)
		return
	}
	defer os.Remove(path)
	doc, err := onepdf.OpenFile(path)
	if err != nil {
		fmt.Println(err)
		return
	}
	defer doc.Close()
	fmt.Println(doc.PageCount())
	// Output: 2
}

func ExampleDict_Get() {
	doc, _ := onepdf.OpenBytes(examplePDF())
	page, _ := doc.Object(3)
	box := page.(*onepdf.Dict).Array("MediaBox")
	fmt.Println(box.Len(), box.Int(2, 0), box.Real(3, 0))
	// A reference is followed by Get and kept by Raw.
	fmt.Printf("%T %T\n", page.(*onepdf.Dict).Get("Parent"), page.(*onepdf.Dict).Raw("Parent"))
	// Output:
	// 4 612 792.5
	// *onepdf.Dict onepdf.Ref
}

func ExampleDocument_Revisions() {
	doc, _ := onepdf.OpenBytes(examplePDF())
	for _, rev := range doc.Revisions() {
		fmt.Println(rev.Index(), "pages:", rev.PageCount())
	}
	// Output:
	// 0 pages: 1
	// 1 pages: 2
}

func ExampleErrFormat() {
	_, err := onepdf.OpenBytes([]byte("not a pdf"))
	fmt.Println(errors.Is(err, onepdf.ErrFormat))
	// Output: true
}

func ExampleTextString() {
	s := onepdf.TextString("café – 日本")
	fmt.Println(s.Text())
	fmt.Println(onepdf.TextString("plain") == "plain")
	// Output:
	// café – 日本
	// true
}

func ExampleWithLimits() {
	_, err := onepdf.OpenBytes(examplePDF(), onepdf.WithLimits(onepdf.Limits{MaxObjects: 3}))
	var le *onepdf.LimitError
	fmt.Println(errors.As(err, &le), le.Limit)
	// Output: true MaxObjects
}
