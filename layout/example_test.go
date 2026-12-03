package layout_test

import (
	"fmt"
	"log"
	"os"
	"strings"

	"recursiveai.org/go/onepdf/layout"
)

func loadFonts() *layout.Fonts {
	data, err := os.ReadFile("testdata/fonts/kit-mono-regular.ttf")
	if err != nil {
		log.Fatal(err)
	}
	fonts := layout.NewFonts()
	if _, err := fonts.Add(data, layout.FontSpec{Family: "Mono"}); err != nil {
		log.Fatal(err)
	}
	return fonts
}

// textCanvas prints the text of every page it is given.
type textCanvas struct {
	layout.CanvasBase
	lines []string
}

func (c *textCanvas) GlyphRun(r *layout.GlyphRun) {
	c.lines = append(c.lines, fmt.Sprintf("%q at y=%.0f", r.Text, r.Y))
}

type textTarget struct{ c *textCanvas }

func (t *textTarget) BeginPage(p layout.PageInfo) layout.Canvas {
	t.c = &textCanvas{}
	fmt.Printf("page %d (%s)\n", p.Index+1, p.Label)
	return t.c
}

func (t *textTarget) EndPage() error {
	for _, l := range t.c.lines {
		fmt.Println("  " + l)
	}
	return nil
}

func ExampleEngine() {
	e := layout.NewEngine(loadFonts())
	e.Defaults = layout.TextStyle{Size: 10}
	sp, err := e.Shape(&layout.Paragraph{Spans: []layout.Span{{Text: "aa bb cc dd"}}})
	if err != nil {
		log.Fatal(err)
	}
	pl := sp.Layout(30) // 30 pt holds five characters of 6 pt
	for i := range pl.Lines {
		l := pl.Lines[i]
		fmt.Printf("%q top=%.0f height=%.0f baseline=%.0f\n", pl.Text(i), l.Top, l.Height, l.Baseline)
	}
	// Output:
	// "aa bb" top=0 height=10 baseline=8
	// "cc dd" top=10 height=10 baseline=8
}

func ExampleParagraphLayout_Split() {
	e := layout.NewEngine(loadFonts())
	e.Defaults = layout.TextStyle{Size: 10}
	sp, _ := e.Shape(&layout.Paragraph{Spans: []layout.Span{{Text: "aa bb cc dd"}}})
	first, rest := sp.Layout(12).Split(3)
	fmt.Println(first.Lines[2].Start, rest.Lines[0].Top, len(rest.Lines))
	// Output: 6 0 1
}

func ExampleDocument_Render() {
	var items []layout.Element
	for _, w := range strings.Fields("one two three four five six") {
		items = append(items, layout.Text(w))
	}
	doc := &layout.Document{
		Fonts:        loadFonts(),
		DefaultStyle: layout.TextStyle{Size: 10, LineHeight: 1},
		Sections: []*layout.Section{{
			Size:    layout.Size{W: 100, H: 60},
			Margin:  layout.All(10),
			Footer:  &layout.PageNumberText{Format: "{page}/{total}"},
			Content: &layout.Column{Items: items},
		}},
	}
	if _, err := doc.Render(&textTarget{}); err != nil {
		log.Fatal(err)
	}
	// Output:
	// page 1 (1)
	//   "1/2" at y=48
	//   "one" at y=18
	//   "two" at y=28
	//   "three" at y=38
	// page 2 (2)
	//   "2/2" at y=48
	//   "four" at y=18
	//   "five" at y=28
	//   "six" at y=38
}

func ExampleTable() {
	table := &layout.Table{
		Columns: []layout.TableColumn{{Kind: layout.WidthConstant, Width: 30}, {Kind: layout.WidthRelative}},
		Header:  []*layout.TableRow{{Cells: []*layout.TableCell{{Content: layout.Text("No")}, {Content: layout.Text("Item")}}}},
	}
	for _, name := range []string{"apple", "pear", "plum", "fig"} {
		table.Rows = append(table.Rows, &layout.TableRow{Cells: []*layout.TableCell{{Content: layout.Text("#")}, {Content: layout.Text(name)}}})
	}
	doc := &layout.Document{Fonts: loadFonts(), DefaultStyle: layout.TextStyle{Size: 10, LineHeight: 1},
		Sections: []*layout.Section{{Size: layout.Size{W: 100, H: 50}, Margin: layout.All(5), Content: table}}}
	run := doc.Start()
	for page, err := range run.Pages() {
		if err != nil {
			log.Fatal(err)
		}
		c := &textCanvas{}
		page.Draw(c, run.Total(), 0)
		fmt.Println(page.Info.Index+1, strings.Join(c.lines, " "))
	}
	// Output:
	// 1 "No" at y=13 "Item" at y=13 "#" at y=23 "apple" at y=23 "#" at y=33 "pear" at y=33 "#" at y=43 "plum" at y=43
	// 2 "No" at y=13 "Item" at y=13 "#" at y=23 "fig" at y=23
}

func ExampleOverflowError() {
	doc := &layout.Document{Fonts: loadFonts(), DefaultStyle: layout.TextStyle{Size: 10, LineHeight: 1},
		Sections: []*layout.Section{{Size: layout.Size{W: 100, H: 100}, Margin: layout.All(5),
			Content: &layout.Column{Items: []layout.Element{&layout.Box{Name: "Banner", Child: layout.Spacer{W: 10, H: 500}}}}}}}
	_, err := doc.Render(&textTarget{})
	fmt.Println(err)
	// Output:
	// layout: Page[0] > Content > Column > Item 0 > Banner does not fit: offered 90.00 x 90.00 pt, needs 10.00 x 500.00 pt
}

func ExampleFormatNumber() {
	fmt.Println(layout.FormatNumber(4, layout.LowerRoman), layout.FormatNumber(28, layout.UpperAlpha), layout.FormatNumber(7, layout.Decimal))
	// Output: iv AB 7
}
