package onepdf_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"

	"recursiveai.org/go/onepdf"
)

func ExampleOpenContext() {
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // the caller gave up before the file was read
	data := examplePDF()
	_, err := onepdf.OpenContext(ctx, bytes.NewReader(data), int64(len(data)))
	fmt.Println(errors.Is(err, context.Canceled))
	// Output: true
}

func ExampleWithObjectCacheBytes() {
	// Keep at most about 1 MiB of parsed objects and decoded streams; the least
	// recently used go first. A negative value would remove the bound.
	doc, err := onepdf.OpenBytes(examplePDF(), onepdf.WithObjectCacheBytes(1<<20))
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(doc.PageCount())
	// Output: 2
}

func ExampleAnnotation_GenerateAppearance() {
	pdf := []byte("%PDF-1.7\n" +
		"1 0 obj\n<</Type /Catalog/Pages 2 0 R>>\nendobj\n" +
		"2 0 obj\n<</Type /Pages/Kids [3 0 R]/Count 1>>\nendobj\n" +
		"3 0 obj\n<</Type /Page/Parent 2 0 R/MediaBox [0 0 100 100]/Annots [4 0 R]>>\nendobj\n" +
		"4 0 obj\n<</Type /Annot/Subtype /Square/Rect [10 10 60 40]/C [1 0 0]>>\nendobj\n" +
		"trailer\n<</Root 1 0 R>>\n")
	doc, err := onepdf.OpenBytes(pdf)
	if err != nil {
		fmt.Println(err)
		return
	}
	page, _ := doc.Page(0)
	ap, err := page.Annotations()[0].GenerateAppearance()
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(ap.Rect.Left, ap.Rect.Bottom, ap.Rect.Right, ap.Rect.Top)
	fmt.Println(ap.Dict.Name("Subtype"))
	fmt.Println(len(ap.Content) > 0)
	// Output:
	// 9.5 9.5 60.5 40.5
	// Form true
	// true
}

func ExampleStream_IsExternal() {
	pdf := []byte("%PDF-1.7\n" +
		"1 0 obj\n<</Type /Catalog/Pages 2 0 R>>\nendobj\n" +
		"2 0 obj\n<</Type /Pages/Kids []/Count 0>>\nendobj\n" +
		"5 0 obj\n<</F (data.bin)/Length 0>>\nstream\n\nendstream\nendobj\n" +
		"trailer\n<</Root 1 0 R>>\n")
	doc, err := onepdf.OpenBytes(pdf)
	if err != nil {
		fmt.Println(err)
		return
	}
	o, _ := doc.Object(5)
	s := o.(*onepdf.Stream)
	off, _, ok := doc.SourceOffset(s)
	fmt.Println(s.IsExternal(), ok, bytes.HasPrefix(pdf[off:], []byte("5 0 obj")))
	// Output: true true true
}

func ExampleStreamPage_SetBoxColor() {
	var out bytes.Buffer
	w := onepdf.NewDocumentWriter(&out)
	p, _ := w.BeginPage(200, 200, 0)
	// Trim box outlined in orange with a dashed line.
	err := p.SetBoxColor(onepdf.TrimBox, onepdf.BoxColor{R: 1, G: 0.5, LineWidth: 1, Style: onepdf.BoxDashed, Dash: []float64{3, 2}})
	if err != nil {
		fmt.Println(err)
		return
	}
	p.Commit()
	if err := w.Finish(); err != nil {
		fmt.Println(err)
		return
	}
	doc, _ := onepdf.OpenBytes(out.Bytes())
	page, _ := doc.Page(0)
	c, _ := page.BoxColor(onepdf.TrimBox)
	fmt.Println(c.Style == onepdf.BoxDashed, c.Dash)
	// Output: true [3 2]
}

func ExampleDocumentWriter_FinishContext() {
	var out bytes.Buffer
	w := onepdf.NewDocumentWriter(&out)
	p, _ := w.BeginPage(100, 100, 0)
	p.Commit()
	err := w.FinishContext(context.Background())
	fmt.Println(err)
	// Output: <nil>
}

func ExampleSubstitute_Bytes() {
	loads := 0
	s := &onepdf.Substitute{Name: "Lazy", Load: func() ([]byte, error) {
		loads++
		return []byte("font program"), nil
	}}
	fmt.Println("loads before use:", loads)
	fmt.Println(string(s.Bytes()), string(s.Bytes()), "loads:", loads)
	// Output:
	// loads before use: 0
	// font program font program loads: 1
}

func ExampleSplitEveryContext() {
	doc, _ := onepdf.OpenBytes(examplePDF())
	parts, err := onepdf.SplitEveryContext(context.Background(), doc, 1)
	fmt.Println(len(parts), err)
	// Output: 2 <nil>
}
