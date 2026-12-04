package text_test

import (
	"bytes"
	"fmt"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/device"
	"recursiveai.org/go/onepdf/text"
)

// run sets text from x with 0.5 em per letter and 0.25 em per space.
func glyphsOf(s string, x, y, size float64) []text.Glyph {
	var gs []text.Glyph
	for _, r := range s {
		adv := 0.5
		if r == ' ' {
			adv = 0.25
		}
		gs = append(gs, text.Glyph{Text: string(r), Matrix: device.Matrix{A: size, D: size, E: x, F: y}, Advance: adv, MCID: -1})
		x += adv * size
	}
	return gs
}

// AnalyzeGlyphs lays out glyphs you supply, in upright page space, the way
// extraction lays out a page.
func ExampleAnalyzeGlyphs() {
	var gs []text.Glyph
	// Two columns, drawn row by row; the reading order follows the columns.
	for i, l := range []string{"left column one of text", "left column two of text", "left column three of text"} {
		y := 700 - float64(i)*14
		gs = append(gs, glyphsOf(l, 72, y, 10)...)
		gs = append(gs, glyphsOf(map[int]string{0: "right column one of text", 1: "right column two of text", 2: "right column three of text"}[i], 320, y, 10)...)
	}
	page := text.AnalyzeGlyphs(text.GlyphPage{Width: 612, Height: 792, Glyphs: gs})
	for _, b := range page.Blocks {
		fmt.Printf("%q\n", b.Lines[0].Text())
	}
	fmt.Println(page.Text())
	// Output:
	// "left column one of text"
	// "right column one of text"
	// left column one of text
	// left column two of text
	// left column three of text
	//
	// right column one of text
	// right column two of text
	// right column three of text
}

// TextIn gives the plain text of a page in each mode: reading order, the
// producer's content order, and a monospace layout.
func ExamplePageText_TextIn() {
	var gs []text.Glyph
	gs = append(gs, glyphsOf("Name", 72, 700, 10)...)
	gs = append(gs, glyphsOf("Qty", 72+10*5, 700, 10)...)
	gs = append(gs, glyphsOf("Pears", 72, 686, 10)...)
	gs = append(gs, glyphsOf("7", 72+10*5, 686, 10)...)
	page := text.AnalyzeGlyphs(text.GlyphPage{Width: 612, Height: 792, Glyphs: gs})
	fmt.Printf("%q\n", page.TextIn(text.ContentOrder))
	fmt.Printf("%q\n", page.TextIn(text.Layout))
	// Output:
	// "Name Qty\nPears 7"
	// "Name      Qty\nPears     7"
}

// WithRemoveBidiControls drops directional formatting characters, which a
// document you do not trust can use to make text display out of order.
func ExampleWithRemoveBidiControls() {
	gs := glyphsOf("pay ", 72, 700, 10)
	gs = append(gs, text.Glyph{Text: "\u200e", Matrix: device.Matrix{A: 10, D: 10, E: 92, F: 700}, MCID: -1})
	gs = append(gs, glyphsOf("100", 92, 700, 10)...)
	page := text.AnalyzeGlyphs(text.GlyphPage{Width: 612, Height: 792, Glyphs: gs}, text.WithRemoveBidiControls())
	fmt.Printf("%q\n", page.Text())
	// Output:
	// "pay 100"
}

// sample returns a two-page document with a line of Helvetica on each page.
func sample() *onepdf.Document {
	doc, _ := onepdf.New()
	font, _ := doc.AddStandardFont(onepdf.FontHelvetica)
	for i, line := range []string{"Hello world", "second page"} {
		doc.InsertBlankPage(i, 200, 100)
		pc, _ := doc.BeginContent(i, onepdf.PlaceOver)
		pc.SetFont(font, 12)
		pc.DrawText(line, 10, 50)
		pc.Commit()
	}
	var out bytes.Buffer
	doc.Save(&out)
	back, _ := onepdf.OpenBytes(out.Bytes())
	return back
}

// Plain is the whole document's text in one string.
func ExamplePlain() {
	s, err := text.Plain(sample())
	fmt.Printf("%q %v\n", s, err)
	// Output:
	// "Hello world\n\nsecond page" <nil>
}

// Extract keeps the structure: blocks, lines and words with their boxes.
func ExampleExtract() {
	pages, err := text.Extract(sample())
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, p := range pages {
		for w := range p.Words() {
			fmt.Println(p.Index, w.Text)
		}
	}
	// Output:
	// 0 Hello
	// 0 world
	// 1 second
	// 1 page
}

// Page reads one page; its glyphs are kept unless WithRetainGlyphs(false) says otherwise.
func ExamplePage() {
	page, _ := sample().Page(1)
	pt, err := text.Page(page)
	fmt.Println(pt.Text(), len(pt.Glyphs()), err)
	// Output:
	// second page 11 <nil>
}

// An Extractor reads the structure tree once and serves pages as they are asked for.
func ExampleNewExtractor() {
	x, _ := text.NewExtractor(sample(), text.WithMode(text.Layout))
	pt, _ := x.Page(0)
	fmt.Println(x.PageCount(), pt.Text())
	// Output:
	// 2 Hello world
}

// JSON writes the language-neutral form every OnePDF library shares.
func ExampleJSON() {
	pages, _ := text.Extract(sample())
	raw := text.JSON(pages, text.WithJSONGlyphs(false))
	fmt.Println(bytes.HasPrefix(raw, []byte(`{"format":"onepdf.extraction","version":1,"pageCount":2`)))
	// Output:
	// true
}
