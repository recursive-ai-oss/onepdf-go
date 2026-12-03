package onepdf_test

import (
	"bytes"
	"fmt"
	"strings"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/device"
)

// drawingPDF is one 100 x 100 page whose content is the given operators.
func drawingPDF(content, pageEntries string, extra ...string) []byte {
	var b bytes.Buffer
	b.WriteString("%PDF-1.7\n")
	offs := make([]int, 5+len(extra))
	obj := func(n int, body string) {
		offs[n] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", n, body)
	}
	obj(1, "<</Type /Catalog/Pages 2 0 R>>")
	obj(2, "<</Type /Pages/Kids [3 0 R]/Count 1>>")
	obj(3, "<</Type /Page/Parent 2 0 R/MediaBox [0 0 100 100]/Contents 4 0 R"+pageEntries+">>")
	obj(4, fmt.Sprintf("<</Length %d>>\nstream\n%s\nendstream", len(content), content))
	for i, body := range extra {
		obj(5+i, body)
	}
	x := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(offs))
	for _, o := range offs[1:] {
		fmt.Fprintf(&b, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&b, "trailer\n<</Size %d/Root 1 0 R>>\nstartxref\n%d\n%%%%EOF\n", len(offs), x)
	return b.Bytes()
}

// boxDevice prints each filled path's colour and device-space bounds.
type boxDevice struct{ device.Base }

func (boxDevice) FillPath(p *device.Path, _ device.FillRule, st *device.State) {
	fmt.Printf("fill %v at %v\n", st.Fill.Comps[:3], p.Bounds().Transform(st.CTM))
}

func ExamplePage_Interpret() {
	doc, err := onepdf.OpenBytes(drawingPDF("1 0 0 rg 10 10 30 20 re f", ""))
	if err != nil {
		fmt.Println(err)
		return
	}
	page, err := doc.Page(0)
	if err != nil {
		fmt.Println(err)
		return
	}
	// The device sees paths in user space with the full matrix; the matrix
	// here flips y so that the origin is the top left of the page.
	if err := page.Interpret(boxDevice{}); err != nil {
		fmt.Println(err)
	}
	// Output:
	// fill [1 0 0] at {10 70 40 90}
}

func ExamplePage_InterpretToList() {
	doc, err := onepdf.OpenBytes(drawingPDF("0 0 1 rg 10 10 30 20 re f 0 g 5 w 0 0 m 100 100 l S", ""))
	if err != nil {
		fmt.Println(err)
		return
	}
	page, _ := doc.Page(0)
	list, err := page.InterpretToList(onepdf.WithScale(2))
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, line := range strings.Split(list.Text(), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "page ") || strings.HasPrefix(line, "fill ") || strings.HasPrefix(line, "stroke ") {
			fmt.Println(line)
		}
	}
	// Output:
	// page box=0 0 100 100 name=CropBox rotate=0 unit=1 scale=2 size=200 200 base=[2 0 0 -2 0 200]
	// fill nonzero M 10 10 L 40 10 L 40 30 L 10 30 Z
	// stroke M 0 0 L 100 100
}

func ExampleWithOptionalContent() {
	content := "/OC /L BDC 1 0 0 rg 0 0 10 10 re f EMC"
	doc, err := onepdf.OpenBytes(drawingPDF(content, "/Resources<</Properties<</L<</Type/OCG/Name(Notes)>>>>>>"))
	if err != nil {
		fmt.Println(err)
		return
	}
	page, _ := doc.Page(0)
	hide := onepdf.WithOptionalContent(func(group *onepdf.Dict) (visible, decided bool) {
		name, _ := group.String("Name")
		return false, string(name) == "Notes"
	})
	list, _ := page.InterpretToList(hide)
	fmt.Println(strings.Contains(list.Text(), "fill"))
	list, _ = page.InterpretToList()
	fmt.Println(strings.Contains(list.Text(), "fill"))
	// Output:
	// false
	// true
}

func ExampleWithBox() {
	doc, err := onepdf.OpenBytes(drawingPDF("0 0 10 10 re f", "/CropBox [10 10 60 40]"))
	if err != nil {
		fmt.Println(err)
		return
	}
	page, _ := doc.Page(0)
	for _, box := range []device.PageBox{device.CropBox, device.MediaBox} {
		rec := &sizeDevice{}
		if err := page.Interpret(rec, onepdf.WithBox(box)); err != nil {
			fmt.Println(err)
		}
		fmt.Println(box, rec.w, rec.h)
	}
	// Output:
	// CropBox 50 30
	// MediaBox 100 100
}

type sizeDevice struct {
	device.Base
	w, h float64
}

func (d *sizeDevice) BeginPage(p *device.Page) { d.w, d.h = p.Width, p.Height }

func ExampleWithAnnotations() {
	annot := "<</Type /Annot/Subtype /Square/Rect [10 10 30 30]/C [1 0 0]/F 4>>"
	doc, err := onepdf.OpenBytes(drawingPDF("0 0 5 5 re f", "/Annots [5 0 R]", annot))
	if err != nil {
		fmt.Println(err)
		return
	}
	page, _ := doc.Page(0)
	for _, mode := range []onepdf.AnnotationMode{onepdf.AnnotationsView, onepdf.AnnotationsNone} {
		list, _ := page.InterpretToList(onepdf.WithAnnotations(mode))
		fmt.Println(mode, strings.Contains(list.Text(), "begin-annot"))
	}
	// Output:
	// view true
	// none false
}
