package onepdf_test

import (
	"fmt"

	"recursiveai.org/go/onepdf"
)

// pagesOfWidths returns an editable document whose pages are as wide as the arguments say, which makes
// the page order visible.
func pagesOfWidths(widths ...float64) *onepdf.Document {
	doc, err := onepdf.New()
	if err != nil {
		panic(err)
	}
	for i, w := range widths {
		if err := doc.InsertBlankPage(i, w, 100); err != nil {
			panic(err)
		}
	}
	return doc
}

func widths(doc *onepdf.Document) []float64 {
	var out []float64
	for p := range doc.Pages() {
		out = append(out, p.MediaBox().Width())
	}
	return out
}

func ExampleDocument_MovePage() {
	doc := pagesOfWidths(100, 200, 300, 400)
	// The cover goes to the back: it is page 3 afterwards.
	if err := doc.MovePage(0, 3); err != nil {
		fmt.Println(err)
	}
	fmt.Println(widths(doc))
	// Output: [200 300 400 100]
}

func ExampleDocument_ReorderPages() {
	doc := pagesOfWidths(100, 200, 300)
	// order[i] is the current index of the page that becomes page i.
	if err := doc.ReorderPages([]int{2, 0, 1}); err != nil {
		fmt.Println(err)
	}
	fmt.Println(widths(doc))
	// Output: [300 100 200]
}

func ExampleDocument_RemovePages() {
	doc := pagesOfWidths(100, 200, 300, 400)
	// Links, outline items and names that led to these pages are repaired.
	if err := doc.RemovePages(3, 1); err != nil {
		fmt.Println(err)
	}
	fmt.Println(widths(doc))
	// Output: [100 300]
}

func ExampleDocument_DuplicatePage() {
	doc := pagesOfWidths(100, 200)
	if err := doc.DuplicatePage(0); err != nil {
		fmt.Println(err)
	}
	fmt.Println(widths(doc))
	// Output: [100 100 200]
}

func ExampleDocument_RotatePage() {
	doc := pagesOfWidths(100, 200)
	// Rotation is added to the page's own; SetPageRotation sets it.
	doc.RotatePage(0, 90)
	doc.RotatePage(0, 90)
	doc.SetPageRotation(1, -90)
	p0, _ := doc.Page(0)
	p1, _ := doc.Page(1)
	fmt.Println(p0.Rotate(), p1.Rotate())
	// Output: 180 270
}

func ExampleDocument_ImportPages() {
	dst := pagesOfWidths(100)
	src := pagesOfWidths(10, 20, 30)
	// Pages 2 and 0 of src, in that order, placed first.
	if err := dst.ImportPages(src, []int{2, 0}, onepdf.ImportAt(0)); err != nil {
		fmt.Println(err)
	}
	fmt.Println(widths(dst))
	// Output: [30 10 100]
}

func ExampleMerge() {
	a, b := pagesOfWidths(100, 200), pagesOfWidths(300)
	merged, err := onepdf.Merge([]*onepdf.Document{a, b, a})
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(widths(merged))
	// Output: [100 200 300 100 200]
}

func ExampleSplitEvery() {
	doc := pagesOfWidths(100, 200, 300, 400, 500)
	parts, err := onepdf.SplitEvery(doc, 2)
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, part := range parts {
		fmt.Println(widths(part))
	}
	// Output:
	// [100 200]
	// [300 400]
	// [500]
}

func ExampleSplit() {
	doc := pagesOfWidths(100, 200, 300, 400)
	// Ranges may come in any order and overlap.
	parts, err := onepdf.Split(doc, onepdf.PageRange{Start: 2, Count: 2}, onepdf.PageRange{Start: 1, Count: 2})
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(widths(parts[0]), widths(parts[1]))
	// Output: [300 400] [200 300]
}

func ExamplePage_SetPrintGeometry() {
	doc := pagesOfWidths(200)
	p, _ := doc.Page(0)
	trim := onepdf.Rect{Left: 36, Bottom: 36, Right: 164, Top: 164}
	// 9 pt of bleed and 20 pt of slug around the trim box, with crop marks in the slug.
	err := p.SetPrintGeometry(trim, onepdf.UniformMargins(9), onepdf.UniformMargins(20), &onepdf.PrinterMarks{Crop: true})
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println("media", p.MediaBox(), "bleed", p.BleedBox(), "trim", p.TrimBox())
	// Output: media {7 7 193 193} bleed {27 27 173 173} trim {36 36 164 164}
}

func ExamplePage_SetBox() {
	doc := pagesOfWidths(200)
	p, _ := doc.Page(0)
	// Any two opposite corners do; an empty rectangle is refused.
	p.SetBox(onepdf.TrimBox, onepdf.Rect{Left: 170, Bottom: 90, Right: 30, Top: 30})
	fmt.Println(p.TrimBox())
	fmt.Println(p.SetBox(onepdf.ArtBox, onepdf.Rect{Left: 5, Bottom: 5, Right: 5, Top: 50}) != nil)
	// Output:
	// {30 30 170 90}
	// true
}

func ExampleDocument_SetViewerPreferences() {
	doc := pagesOfWidths(100, 100, 100)
	err := doc.SetViewerPreferences(onepdf.ViewerPreferences{
		PrintScaling:   onepdf.Opt[string]{Value: onepdf.PrintScalingNone, Valid: true},
		NumCopies:      onepdf.Opt[int]{Value: 2, Valid: true},
		PrintPageRange: [][2]int{{1, 1}, {3, 3}}, // pages 1 and 3, counted from 1 as the file stores them
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	vp := doc.ViewerPreferences()
	fmt.Println(vp.PrintScaling.Value, vp.NumCopies.Value, vp.PrintPageRange)
	// Output: None 2 [[1 1] [3 3]]
}
