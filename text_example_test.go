package onepdf_test

import (
	"fmt"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/device"
)

// run sets text from x with 0.5 em per letter and 0.25 em per space.
func glyphsOf(text string, x, y, size float64) []onepdf.TextGlyph {
	var gs []onepdf.TextGlyph
	for _, r := range text {
		adv := 0.5
		if r == ' ' {
			adv = 0.25
		}
		gs = append(gs, onepdf.TextGlyph{Text: string(r), Matrix: device.Matrix{A: size, D: size, E: x, F: y}, Advance: adv, MCID: -1})
		x += adv * size
	}
	return gs
}

// AnalyzeGlyphs lays out glyphs you supply, in upright page space, the way
// extraction lays out a page.
func ExampleAnalyzeGlyphs() {
	var gs []onepdf.TextGlyph
	// Two columns, drawn row by row; the reading order follows the columns.
	for i, l := range []string{"left column one of text", "left column two of text", "left column three of text"} {
		y := 700 - float64(i)*14
		gs = append(gs, glyphsOf(l, 72, y, 10)...)
		gs = append(gs, glyphsOf(map[int]string{0: "right column one of text", 1: "right column two of text", 2: "right column three of text"}[i], 320, y, 10)...)
	}
	page := onepdf.AnalyzeGlyphs(onepdf.GlyphPage{Width: 612, Height: 792, Glyphs: gs})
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
	var gs []onepdf.TextGlyph
	gs = append(gs, glyphsOf("Name", 72, 700, 10)...)
	gs = append(gs, glyphsOf("Qty", 72+10*5, 700, 10)...)
	gs = append(gs, glyphsOf("Pears", 72, 686, 10)...)
	gs = append(gs, glyphsOf("7", 72+10*5, 686, 10)...)
	page := onepdf.AnalyzeGlyphs(onepdf.GlyphPage{Width: 612, Height: 792, Glyphs: gs})
	fmt.Printf("%q\n", page.TextIn(onepdf.TextContentOrder))
	fmt.Printf("%q\n", page.TextIn(onepdf.TextLayout))
	// Output:
	// "Name Qty\nPears 7"
	// "Name      Qty\nPears     7"
}

// WithRemoveBidiControls drops directional formatting characters, which a
// document you do not trust can use to make text display out of order.
func ExampleWithRemoveBidiControls() {
	gs := glyphsOf("pay ", 72, 700, 10)
	gs = append(gs, onepdf.TextGlyph{Text: "\u200e", Matrix: device.Matrix{A: 10, D: 10, E: 92, F: 700}, MCID: -1})
	gs = append(gs, glyphsOf("100", 92, 700, 10)...)
	page := onepdf.AnalyzeGlyphs(onepdf.GlyphPage{Width: 612, Height: 792, Glyphs: gs}, onepdf.WithRemoveBidiControls(true))
	fmt.Printf("%q\n", page.Text())
	// Output:
	// "pay 100"
}
