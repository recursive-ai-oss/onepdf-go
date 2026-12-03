package onepdf_test

import (
	"fmt"

	"recursiveai.org/go/onepdf"
)

// modelExamplePDF is a two-page file with an Info title, a rotated page, an
// outline with a child, and Roman page labels.
func modelExamplePDF() []byte {
	objs := []string{
		"<</Type /Catalog/Pages 2 0 R/Outlines 5 0 R/PageLabels <</Nums [0 <</S /r>>]>>>>",
		"<</Type /Pages/Kids [3 0 R 4 0 R]/Count 2/MediaBox [0 0 612 792]>>",
		"<</Type /Page/Parent 2 0 R>>",
		"<</Type /Page/Parent 2 0 R/Rotate 90/CropBox [0 0 300 200]>>",
		"<</Type /Outlines/First 6 0 R/Last 6 0 R/Count 2>>",
		"<</Title (Chapter 1)/Parent 5 0 R/First 7 0 R/Last 7 0 R/Count 1/Dest [3 0 R /Fit]>>",
		"<</Title (Section 1.1)/Parent 6 0 R/Dest [4 0 R /XYZ 0 200 null]>>",
		"<</Title (Example)/Author (Ada)>>",
	}
	out := []byte("%PDF-1.7\n")
	offs := make([]int, len(objs))
	for i, o := range objs {
		offs[i] = len(out)
		out = append(out, fmt.Sprintf("%d 0 obj\n%s\nendobj\n", i+1, o)...)
	}
	xref := len(out)
	out = append(out, fmt.Sprintf("xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)...)
	for _, o := range offs {
		out = append(out, fmt.Sprintf("%010d 00000 n \n", o)...)
	}
	out = append(out, fmt.Sprintf("trailer\n<</Size %d/Root 1 0 R/Info 8 0 R>>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, xref)...)
	return out
}

func ExampleDocument_Info() {
	doc, _ := onepdf.OpenBytes(modelExamplePDF())
	fmt.Println(doc.PageCount(), doc.Info().Title(), doc.Info().Author())
	// Output: 2 Example Ada
}

func ExampleDocument_Page() {
	doc, _ := onepdf.OpenBytes(modelExamplePDF())
	for p := range doc.Pages() {
		label, _ := p.Label()
		fmt.Println(p.Index(), label, p.CropBox(), p.Rotate())
	}
	// Output:
	// 0 i {0 0 612 792} 0
	// 1 ii {0 0 300 200} 90
}

func ExampleDocument_OutlineItems() {
	doc, _ := onepdf.OpenBytes(modelExamplePDF())
	for depth, it := range doc.OutlineItems() {
		fmt.Printf("%*s%s -> page %d\n", depth*2, "", it.Title, it.Destination.Page)
	}
	// Output:
	// Chapter 1 -> page 0
	//   Section 1.1 -> page 1
}

func ExampleParseDate() {
	t, err := onepdf.ParseDate("D:20200317093045+05'30'")
	fmt.Println(t.Format("2006-01-02 15:04:05 MST"), err)
	_, err = onepdf.ParseDate("D:20201301")
	fmt.Println(err)
	// Output:
	// 2020-03-17 04:00:45 UTC <nil>
	// onepdf: not a PDF date
}
