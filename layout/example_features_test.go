package layout_test

import (
	"fmt"
	"log"
	"strings"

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
	// Output: 30 15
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

func ExamplePageNumber() {
	fonts := loadFonts()
	// A row with "of " and the page count: the count is right-aligned in a
	// box of two digits, so the line is the same width on every page.
	footer := &layout.Row{Items: []layout.RowItem{
		{Element: layout.Text("page "), Kind: layout.WidthAuto},
		{Element: &layout.PageNumber{Kind: layout.CurrentPage}, Kind: layout.WidthAuto},
		{Element: layout.Text(" of "), Kind: layout.WidthAuto},
		{Element: &layout.PageNumber{Kind: layout.DocumentPages, ReservedDigits: 2}, Kind: layout.WidthAuto},
	}}
	doc := &layout.Document{Fonts: fonts, DefaultStyle: layout.TextStyle{Size: 10, LineHeight: 1},
		Sections: []*layout.Section{{Size: layout.Size{W: 100, H: 40}, Margin: layout.All(5), Footer: footer,
			Content: &layout.Column{Items: []layout.Element{layout.Text("a"), layout.PageBreak{}, layout.Text("b")}}}}}
	run := doc.Start()
	var pages []*layout.Page
	for page, err := range run.Pages() {
		if err != nil {
			log.Fatal(err)
		}
		pages = append(pages, page)
	}
	for _, page := range pages {
		c := &textCanvas{}
		page.Draw(c, run.Total(), 0)
		fmt.Println(strings.Join(c.lines, " "))
	}
	// Output:
	// "a" at y=13 "page" at y=33 "1" at y=33 " of" at y=33 "2" at y=33
	// "b" at y=13 "page" at y=33 "2" at y=33 " of" at y=33 "2" at y=33
}

func ExampleDynamicText() {
	doc := &layout.Document{Fonts: loadFonts(), DefaultStyle: layout.TextStyle{Size: 10, LineHeight: 1},
		Sections: []*layout.Section{{Size: layout.Size{W: 100, H: 40}, Margin: layout.All(5),
			Content: &layout.Column{Items: []layout.Element{
				layout.Accumulate{Account: "total", Amount: mustAmount("12.50"), Child: layout.Text("a")},
				layout.Marker{Key: "item", Text: "apple", Child: layout.Text("b")},
			}},
			Header: layout.DynamicText{MakeValues: func(v layout.PageValues) string {
				first, _ := v.First("item")
				return "total " + v.Total("total").String() + " " + first
			}}}}}
	if _, err := doc.Render(&textTarget{}); err != nil {
		log.Fatal(err)
	}
	// Output:
	// page 1 (1)
	//   "total 12.50 apple" at y=13
	//   "a" at y=23
	//   "b" at y=33
}

func mustAmount(s string) layout.Amount {
	a, err := layout.ParseAmount(s)
	if err != nil {
		log.Fatal(err)
	}
	return a
}

func ExampleTableOfContents() {
	toc := &layout.TableOfContents{Style: layout.TextStyle{Size: 10, LineHeight: 1}}
	doc := &layout.Document{Fonts: loadFonts(), DefaultStyle: layout.TextStyle{Size: 10, LineHeight: 1}, ResolveContents: true,
		Sections: []*layout.Section{{Size: layout.Size{W: 120, H: 60}, Margin: layout.All(5),
			Content: &layout.Column{Items: []layout.Element{
				toc, layout.PageBreak{},
				layout.Heading{Level: 1, Child: layout.Text("One")},
				layout.PageBreak{},
				layout.Heading{Level: 2, ListedAs: "Two", Child: layout.Text("Second chapter")},
				&layout.TocEntry{Title: "Extra", Level: 1, Child: layout.Text("x")},
			}}}}}
	run := doc.Start()
	for page, err := range run.Pages() {
		if err != nil {
			log.Fatal(err)
		}
		if page.Info.Index > 0 {
			break
		}
		c := &textCanvas{}
		page.Draw(c, run.Total(), 0)
		fmt.Println(strings.Join(c.lines, " "))
	}
	// Output: "One" at y=13 "2" at y=13 "............" at y=13 "Two" at y=26 "3" at y=26 ".........." at y=26 "Extra" at y=39 "3" at y=39 ".........." at y=39
}
