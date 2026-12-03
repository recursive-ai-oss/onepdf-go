package layout_test

import (
	"fmt"

	"recursiveai.org/go/onepdf/layout"
)

func ExampleEncodeBarcode() {
	s, err := layout.EncodeBarcode(layout.EAN13, "400638133393", 0)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(s.Text, s.Width())
	// Output: 4006381333931 95
}

func ExampleParseSVG() {
	img, err := layout.ParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 40 20"><rect width="40" height="20" fill="#336699"/></svg>`), nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(img.Width, img.Height)
	// Output: 40 20
}

func ExampleGradient() {
	g := &layout.Gradient{Stops: []layout.GradientStop{
		{Pos: 0, Color: layout.Color{R: 255}},
		{Pos: 1, Color: layout.Color{B: 255}},
	}}
	if err := g.Validate(); err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(g.ColorAt(0.5))
	// Output: {128 0 128}
}

func ExampleDefaultKnuthPlass() {
	o := layout.DefaultKnuthPlass()
	p := layout.Paragraph{Breaking: layout.BreakKnuthPlass, KnuthPlass: &o, Align: layout.AlignJustify}
	fmt.Println(o.Tolerance, o.PreTolerance, o.EmergencyStretch, p.Breaking == layout.BreakKnuthPlass)
	// Output: 200 100 0.1 true
}

func ExampleMultiColumn() {
	m := &layout.MultiColumn{Count: 3, Gap: 10, RuleWidth: 0.5, Items: []layout.Element{layout.Text("flowing text"), layout.ColumnBreak{}}}
	fmt.Println(m.Count, len(m.Items))
	// Output: 3 2
}
