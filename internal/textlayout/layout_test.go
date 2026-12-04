package textlayout

import (
	"fmt"
	"math"
	"strings"
	"testing"
)

// --- helpers ----------------------------------------------------------------

// glyphAt makes one glyph of the given advance (em) with its origin at x, y.
func glyphAt(text string, x, y, size, adv float64) Glyph {
	return Glyph{Text: text, M: [6]float64{size, 0, 0, size, x, y}, Advance: adv, Color: 0, MCID: -1, FontID: 0}
}

// run sets text left to right from x, y: 0.5 em per letter, 0.25 em per space.
func run(text string, x, y, size float64) []Glyph {
	var out []Glyph
	for _, r := range text {
		adv := 0.5
		if r == ' ' {
			adv = 0.25
		}
		out = append(out, glyphAt(string(r), x, y, size, adv))
		x += adv * size
	}
	return out
}

// endX is where run(text, x, ...) ends.
func endX(text string, x, size float64) float64 {
	for _, r := range text {
		if r == ' ' {
			x += 0.25 * size
		} else {
			x += 0.5 * size
		}
	}
	return x
}

func lines(x, y, size, leading float64, texts ...string) []Glyph {
	var out []Glyph
	for i, t := range texts {
		out = append(out, run(t, x, y-float64(i)*leading, size)...)
	}
	return out
}

func analyze(gs []Glyph, o Options) *Page {
	return Analyze(Input{Width: 500, Height: 400, Glyphs: gs}, o)
}

func defaults() Options { return DefaultOptions() }

func blockTexts(p *Page) []string {
	var out []string
	for _, b := range p.Blocks {
		var ls []string
		for i := range b.Lines {
			ls = append(ls, b.Lines[i].Text())
		}
		out = append(out, strings.Join(ls, "\n"))
	}
	return out
}

func eq(t *testing.T, got, want []string) {
	t.Helper()
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
}

// --- words, lines, blocks ----------------------------------------------------

func TestWordsLinesAndParagraphs(t *testing.T) {
	var gs []Glyph
	gs = append(gs, lines(20, 380, 12, 14.4, "first paragraph line", "second line here")...)
	gs = append(gs, lines(20, 380-2*14.4-9, 12, 14.4, "another paragraph")...)
	p := analyze(gs, defaults())
	eq(t, blockTexts(p), []string{"first paragraph line\nsecond line here", "another paragraph"})
	w := p.Blocks[0].Lines[0].Words
	if len(w) != 3 || w[1].Text != "paragraph" {
		t.Fatalf("words %+v", w)
	}
	if p.Blocks[0].Lines[0].Cells[0] != 0 || len(p.Blocks[0].Lines[0].Cells) != 1 {
		t.Fatalf("cells %v", p.Blocks[0].Lines[0].Cells)
	}
}

func TestWordBreaksAtGapWithoutSpaceGlyph(t *testing.T) {
	// "ab" then "cd" 0.3 em later: a gap over 0.15 em breaks the word without a space glyph.
	gs := append(run("ab", 20, 300, 10), run("cd", 20+10+3, 300, 10)...)
	p := analyze(gs, defaults())
	eq(t, blockTexts(p), []string{"ab cd"})
	// 0.1 em is inside one word.
	gs = append(run("ab", 20, 300, 10), run("cd", 20+10+1, 300, 10)...)
	p = analyze(gs, defaults())
	eq(t, blockTexts(p), []string{"abcd"})
}

func TestScriptJoinsItsLine(t *testing.T) {
	gs := run("x", 20, 300, 12)
	gs = append(gs, glyphAt("2", 26, 305, 7, 0.5)) // raised, smaller: a superscript
	gs = append(gs, run(" y", 29.5, 300, 12)...)
	p := analyze(gs, defaults())
	if len(p.Blocks) != 1 || len(p.Blocks[0].Lines) != 1 {
		t.Fatalf("blocks %q", blockTexts(p))
	}
	eq(t, blockTexts(p), []string{"x2 y"})
}

func TestRealLinesBesideLargeGlyphStayApart(t *testing.T) {
	// A small line under a large glyph is a line of its own, not its script.
	gs := run("W", 20, 300, 24)
	gs = append(gs, run("small", 20, 288, 7)...)
	gs = append(gs[:0:0], run("W", 20, 300, 24)...)
	gs = append(gs, run("small", 20, 278, 7)...)
	p := analyze(gs, defaults())
	n := 0
	for _, b := range p.Blocks {
		n += len(b.Lines)
	}
	if n != 2 {
		t.Fatalf("lines: %d", n)
	}
}

func TestFragmentGapAndSpaceBridge(t *testing.T) {
	// Two runs 3 em apart are two cells.
	gs := append(run("left", 20, 300, 10), run("right", 20+20+30, 300, 10)...)
	p := analyze(gs, defaults())
	l := p.Blocks[0].Lines[0]
	if len(l.Cells) != 2 || l.Cells[1] != 1 || l.Text() != "left\tright" {
		t.Fatalf("line %q cells %v", l.Text(), l.Cells)
	}
	// Space glyphs that span the same gap end to end keep one cell.
	gs = run("left", 20, 300, 10)
	for x := 40.0; x < 70; x += 2.5 {
		gs = append(gs, glyphAt(" ", x, 300, 10, 0.25))
	}
	gs = append(gs, run("right", 70, 300, 10)...)
	p = analyze(gs, defaults())
	if l := p.Blocks[0].Lines[0]; len(l.Cells) != 1 || l.Text() != "left right" {
		t.Fatalf("line %q cells %v", l.Text(), l.Cells)
	}
}

func TestTableBlock(t *testing.T) {
	var gs []Glyph
	for r := 0; r < 4; r++ {
		y := 380 - float64(r)*14
		gs = append(gs, run("Name", 20, y, 10)...)
		gs = append(gs, run("Qty", 120, y, 10)...)
		gs = append(gs, run("Price", 200, y, 10)...)
	}
	p := analyze(gs, defaults())
	if len(p.Blocks) != 1 || !p.Blocks[0].Table || len(p.Blocks[0].Lines) != 4 {
		t.Fatalf("blocks %d table %v", len(p.Blocks), p.Blocks[0].Table)
	}
	if got := p.Blocks[0].Lines[0].Text(); got != "Name\tQty\tPrice" {
		t.Fatalf("row %q", got)
	}
}

// columnText fills n lines of a column with words.
func columnText(x, top, size, leading float64, n int, tag string) []Glyph {
	var gs []Glyph
	for i := 0; i < n; i++ {
		gs = append(gs, run(fmt.Sprintf("%s line %02d of running text, longer", tag, i), x, top-float64(i)*leading, size)...)
	}
	return gs
}

func TestTwoColumnsReadColumnByColumn(t *testing.T) {
	gs := columnText(20, 380, 10, 12, 6, "L")
	gs = append(gs, columnText(200, 380, 10, 12, 6, "R")...)
	// Content order interleaves them: the layout must not.
	p := analyze(gs, defaults())
	if len(p.Blocks) != 2 || !strings.HasPrefix(p.Blocks[0].Lines[0].Text(), "L line 00") || !strings.HasPrefix(p.Blocks[1].Lines[0].Text(), "R line 00") {
		t.Fatalf("%q", blockTexts(p))
	}
}

func TestTitleAboveColumnsIsItsOwnBlock(t *testing.T) {
	gs := run("A full width title above the columns", 20, 390, 14)
	gs = append(gs, columnText(20, 360, 10, 12, 5, "L")...)
	gs = append(gs, columnText(200, 360, 10, 12, 5, "R")...)
	p := analyze(gs, defaults())
	if len(p.Blocks) != 3 || p.Blocks[0].Lines[0].Text() != "A full width title above the columns" {
		t.Fatalf("%q", blockTexts(p))
	}
}

func TestNarrowGutterColumns(t *testing.T) {
	// Columns 0.8 em apart: one wide fragment per line, no 1.25-em stripe.
	var gs []Glyph
	for i := 0; i < 12; i++ {
		y := 380 - float64(i)*12
		l := fmt.Sprintf("left column line %02d running text", i)
		gs = append(gs, run(l, 20, y, 10)...)
		w := endX(l, 20, 10)
		gs = append(gs, run(fmt.Sprintf("right column line %02d running text", i), w+8, y, 10)...)
	}
	p := analyze(gs, defaults())
	if len(p.Blocks) != 2 || !strings.HasPrefix(p.Blocks[0].Lines[11].Text(), "left column line 11") {
		t.Fatalf("%d blocks: %q", len(p.Blocks), blockTexts(p)[0][:40])
	}
}

func TestGutterCrossedByAFewGlyphs(t *testing.T) {
	var gs []Glyph
	for i := 0; i < 34; i++ {
		y := 390 - float64(i)*11
		l := fmt.Sprintf("left column line %02d running text", i)
		gs = append(gs, run(l, 20, y, 9)...)
		w := endX(l, 20, 9)
		gs = append(gs, run(fmt.Sprintf("right column line %02d running text", i), w+7, y, 9)...)
		if i == 3 || i == 17 {
			// A run-on word reaches over the gutter.
			gs = append(gs, run("xx", w-1, y, 9)...)
		}
	}
	p := analyze(gs, defaults())
	if len(p.Blocks) != 2 {
		t.Fatalf("%d blocks", len(p.Blocks))
	}
	if !strings.HasPrefix(p.Blocks[1].Lines[0].Text(), "right column line 00") {
		t.Fatalf("second block starts %q", p.Blocks[1].Lines[0].Text())
	}
}

func TestColumnContinuationStaysWithItsColumn(t *testing.T) {
	gs := run("A spanning title over both columns", 20, 395, 12)
	gs = append(gs, columnText(20, 370, 10, 12, 2, "A")...)
	gs = append(gs, columnText(200, 370, 10, 12, 2, "a")...)
	gs = append(gs, columnText(20, 370-2*12-6, 10, 12, 2, "B")...)
	gs = append(gs, columnText(200, 370-2*12-6, 10, 12, 2, "b")...)
	// The first column goes on after the second ended.
	gs = append(gs, columnText(20, 370-4*12-12, 10, 12, 3, "C")...)
	p := analyze(gs, defaults())
	var order []string
	for _, b := range p.Blocks {
		order = append(order, b.Lines[0].Words[0].Text)
	}
	got := strings.Join(blockTexts(p), "|")
	left := strings.Index(got, "C line 02")
	right := strings.Index(got, "a line 00")
	if left < 0 || right < 0 || left > right {
		t.Fatalf("column 1 continuation reads after column 2: %q", got)
	}
	_ = order
}

func TestMixedCutHeadingTightAboveColumns(t *testing.T) {
	// A heading set tight above two columns (no band gap) is its own block.
	gs := run("Heading that spans both of the columns below it", 20, 390, 10)
	for i := 0; i < 4; i++ {
		gs = append(gs, run(fmt.Sprintf("column one running text %d", i), 20, 378-float64(i)*12, 10)...)
		gs = append(gs, run(fmt.Sprintf("column two running text %d", i), 170, 378-float64(i)*12, 10)...)
	}
	p := analyze(gs, defaults())
	if len(p.Blocks) != 3 || p.Blocks[0].Lines[0].Text() != "Heading that spans both of the columns below it" {
		t.Fatalf("%q", blockTexts(p))
	}
}

// --- clean-up -----------------------------------------------------------------

func TestCleanUp(t *testing.T) {
	g := run("fake bold", 20, 300, 12)
	dup := append([]Glyph(nil), g...)
	for i := range dup {
		dup[i].M[4] += 0.3 // 0.025 em: drawn again slightly right
	}
	far := run("x", 20, 200, 12)
	farCopy := run("x", 20, 200+5, 12) // 0.4 em away: a different glyph
	all := append(append(append(append([]Glyph(nil), g...), dup...), far...), farCopy...)
	p := analyze(all, defaults())
	if got := len(p.Glyphs); got != len(g)+2 {
		t.Fatalf("kept %d glyphs, want %d", got, len(g)+2)
	}
	o := defaults()
	o.CollapseDuplicates = false
	if got := len(analyze(all, o).Glyphs); got != len(all) {
		t.Fatalf("with collapse off kept %d, want %d", got, len(all))
	}
}

func TestClippedAndOffPageGlyphs(t *testing.T) {
	gs := run("kept", 20, 300, 12)
	clipped := run("gone", 20, 200, 12)
	for i := range clipped {
		clipped[i].Clipped = true
	}
	off := run("off", 20, 500, 12) // far above a 400-high page
	all := append(append(append([]Glyph(nil), gs...), clipped...), off...)
	if p := analyze(all, defaults()); len(p.Glyphs) != 4 {
		t.Fatalf("kept %d", len(p.Glyphs))
	}
	o := defaults()
	o.IncludeClippedAndOffPage = true
	if p := analyze(all, o); len(p.Glyphs) != len(all) {
		t.Fatalf("kept %d, want %d", len(p.Glyphs), len(all))
	}
}

func TestLigaturesFoldingAndActualText(t *testing.T) {
	gs := []Glyph{glyphAt("\ufb01", 20, 300, 12, 0.5), glyphAt("\ufb03", 26, 300, 12, 0.7), glyphAt("\u2f00", 40, 300, 12, 1), glyphAt("\ufeb1", 60, 300, 12, 0.5)}
	p := analyze(gs, defaults())
	got := []string{p.Glyphs[0].Text, p.Glyphs[1].Text, p.Glyphs[2].Text, p.Glyphs[3].Text}
	eq(t, got, []string{"fi", "ffi", "\u4e00", "\u0633"})
	o := defaults()
	o.DecomposeLigatures, o.FoldCompatibilityForms = false, false
	p = analyze(gs, o)
	if p.Glyphs[0].Text != "\ufb01" || p.Glyphs[2].Text != "\u2f00" {
		t.Fatalf("%+v", p.Glyphs)
	}
	// /ActualText replaces its span; the ligature rule then applies to the replacement.
	span := run("abc", 20, 300, 12)
	for i := range span {
		span[i].Span = 1
	}
	span[0].Actual = 1
	p = Analyze(Input{Width: 500, Height: 400, Glyphs: span, Side: &Side{Actuals: []string{"\ufb01x"}}}, defaults())
	eq(t, []string{p.Glyphs[0].Text, p.Glyphs[1].Text, p.Glyphs[2].Text}, []string{"fix", "", ""})
	eq(t, blockTexts(p), []string{"fix"})
}

func TestNonFiniteGlyphsAreDropped(t *testing.T) {
	gs := run("ok", 20, 300, 12)
	bad := glyphAt("x", math.NaN(), 300, 12, 0.5)
	inf := glyphAt("y", 30, 300, 12, math.Inf(1))
	p := analyze(append(gs, bad, inf), defaults())
	if len(p.Glyphs) != 2 {
		t.Fatalf("kept %d", len(p.Glyphs))
	}
}

// --- direction and bidi ---------------------------------------------------------

func visualRTL(text string, x, y, size float64) []Glyph {
	// Hebrew letters placed left to right as drawn: the stream shows them in visual order.
	return run(text, x, y, size)
}

func TestHebrewVisualStreamComesOutLogical(t *testing.T) {
	logical := "\u05e9\u05dc\u05d5\u05dd \u05e2\u05d5\u05dc\u05dd" // shalom olam
	rs := []rune(logical)
	for i, j := 0, len(rs)-1; i < j; i, j = i+1, j-1 {
		rs[i], rs[j] = rs[j], rs[i]
	}
	p := analyze(visualRTL(string(rs), 20, 300, 12), defaults())
	l := p.Blocks[0].Lines[0]
	if !l.RTL || l.Text() != logical {
		t.Fatalf("rtl=%v text %q", l.RTL, l.Text())
	}
	if l.Words[0].Text != "\u05e9\u05dc\u05d5\u05dd" {
		t.Fatalf("first word %q", l.Words[0].Text)
	}
}

func TestLatinQuotingHebrewKeepsDirectionLTR(t *testing.T) {
	// "see ABC def" in a left-to-right line, the Hebrew run reversed as it is drawn.
	heb := "\u05d0\u05d1\u05d2"
	rev := "\u05d2\u05d1\u05d0"
	p := analyze(visualRTL("see "+rev+" and more text", 20, 300, 12), defaults())
	l := p.Blocks[0].Lines[0]
	if l.RTL || l.Text() != "see "+heb+" and more text" {
		t.Fatalf("rtl=%v %q", l.RTL, l.Text())
	}
}

func TestRemoveBidiControls(t *testing.T) {
	gs := []Glyph{glyphAt("a", 20, 300, 12, 0.5), glyphAt("\u202e", 26, 300, 12, 0), glyphAt("b", 26, 300, 12, 0.5)}
	p := analyze(gs, defaults())
	if !strings.Contains(p.Blocks[0].Lines[0].Text(), "\u202e") {
		t.Fatalf("control dropped by default: %q", blockTexts(p))
	}
	o := defaults()
	o.RemoveBidiControls = true
	p = analyze(gs, o)
	if strings.Contains(p.Blocks[0].Lines[0].Text(), "\u202e") {
		t.Fatalf("control kept: %q", blockTexts(p))
	}
}

func TestRotatedPageReadsAlongItsLines(t *testing.T) {
	// Text running up the page (rotated 90 degrees): one line.
	var gs []Glyph
	y := 50.0
	for _, r := range "upward text" {
		gs = append(gs, Glyph{Text: string(r), M: [6]float64{0, 12, -12, 0, 100, y}, Advance: 0.5, MCID: -1, FontID: 0})
		y += 6
	}
	p := analyze(gs, defaults())
	eq(t, blockTexts(p), []string{"upward text"})
}

func TestSkewedLinesStayWhole(t *testing.T) {
	// Two paragraphs on a page turned by 1.5 degrees: measured along and across the
	// lines they stay two blocks; in the axis frame the slant closes the gap between them.
	ang := 1.5 * math.Pi / 180
	cs, sn := math.Cos(ang), math.Sin(ang)
	var gs []Glyph
	put := func(text string, ox, oy float64) {
		x := 0.0
		for _, r := range text {
			adv := 0.5
			if r == ' ' {
				adv = 0.25
			}
			gs = append(gs, Glyph{Text: string(r), M: [6]float64{12 * cs, 12 * sn, -12 * sn, 12 * cs, ox + x*cs, oy + x*sn}, Advance: adv, MCID: -1})
			x += adv * 12
		}
	}
	text := "a long enough line of text to slant across the page"
	for i := 0; i < 3; i++ {
		put(text, 20, 380-float64(i)*14.4)
	}
	for i := 0; i < 3; i++ {
		put(text, 20, 380-3*14.4-12-float64(i)*14.4)
	}
	p := analyze(gs, defaults())
	if len(p.Blocks) != 2 {
		t.Fatalf("%d blocks, want 2", len(p.Blocks))
	}
}

func TestStackedIdeographsReadAsColumns(t *testing.T) {
	// A horizontal producer sets each ideograph on its own, one below the other.
	var gs []Glyph
	col := func(x float64, chars string) {
		y := 350.0
		for _, r := range chars {
			gs = append(gs, glyphAt(string(r), x, y, 12, 1))
			y -= 14
		}
	}
	col(200, "日本語")
	col(186, "文字列")
	p := analyze(gs, defaults())
	got := blockTexts(p)
	eq(t, got, []string{"日本語\n文字列"})
	if !p.Blocks[0].Lines[0].Vertical {
		t.Fatalf("not vertical")
	}
}

// --- plain text -----------------------------------------------------------------

func TestHyphenJoin(t *testing.T) {
	gs := lines(20, 300, 10, 12, "a hyphen-", "ated word here")
	o := defaults()
	if got := ReadingText(analyze(gs, o).Blocks, &o); got != "a hyphen-\nated word here" {
		t.Fatalf("%q", got)
	}
	o.JoinHyphenatedWords = true
	if got := ReadingText(analyze(gs, o).Blocks, &o); got != "a hyphenated word here" {
		t.Fatalf("%q", got)
	}
	// An upper-case continuation keeps its hyphen and line.
	gs = lines(20, 300, 10, 12, "a hyphen-", "Ated word here")
	if got := ReadingText(analyze(gs, o).Blocks, &o); got != "a hyphen-\nAted word here" {
		t.Fatalf("%q", got)
	}
}

func TestContentOrderText(t *testing.T) {
	gs := append(run("Hello", 20, 300, 10), run("world", 20+5*5+4, 300, 10)...) // 0.4 em gap
	gs = append(gs, run("next", 20, 280, 10)...)
	gs = append(gs, run("close", 20+4*5, 280, 10)...) // no gap
	gs = append(gs, run("back", 20, 280, 10)...)      // jumped back 6 em
	if got := contentText(analyze(gs, defaults()).Glyphs, &Options{}); got != "Hello world\nnextclose\nback" {
		t.Fatalf("%q", got)
	}
}

func TestLayoutText(t *testing.T) {
	var gs []Glyph
	gs = append(gs, run("Name", 20, 300, 10)...)
	gs = append(gs, run("Qty", 20+20*5, 300, 10)...) // column 20: cell is 0.5 x 10 = 5
	gs = append(gs, run("Apples", 20, 288, 10)...)
	gs = append(gs, run("12", 20+20*5, 288, 10)...)
	gs = append(gs, run("third", 20, 276, 10)...)
	gs = append(gs, run("fourth", 20, 264, 10)...)
	gs = append(gs, run("after two pitches", 20, 264-24, 10)...)
	p := analyze(gs, defaults())
	want := "Name                Qty\nApples              12\nthird\nfourth\n\nafter two pitches"
	if p.Layout != want {
		t.Fatalf("%q", p.Layout)
	}
}

func TestFlagHeadersAndFooters(t *testing.T) {
	var pages []*Page
	for i := 0; i < 4; i++ {
		var gs []Glyph
		gs = append(gs, run(fmt.Sprintf("Annual report page %d", i+1), 20, 385, 10)...)
		gs = append(gs, run(fmt.Sprintf("body text of page %d", i+1), 20, 200, 10)...)
		gs = append(gs, run(fmt.Sprintf("Confidential %d", i+1), 20, 15, 10)...)
		pages = append(pages, analyze(gs, defaults()))
	}
	FlagHeadersAndFooters(pages)
	for _, p := range pages {
		if p.Blocks[0].Role != Header || p.Blocks[1].Role != Body || p.Blocks[2].Role != Footer {
			t.Fatalf("roles %v %v %v", p.Blocks[0].Role, p.Blocks[1].Role, p.Blocks[2].Role)
		}
	}
	o := defaults()
	o.ExcludeHeadersAndFooters = true
	if got := ReadingText(pages[1].Blocks, &o); got != "body text of page 2" {
		t.Fatalf("%q", got)
	}
	// A single page flags nothing.
	one := []*Page{analyze(append(run("Title", 20, 385, 10), run("x", 20, 100, 10)...), defaults())}
	FlagHeadersAndFooters(one)
	if one[0].Blocks[0].Role != Body {
		t.Fatalf("single page flagged")
	}
}

// --- structure tree --------------------------------------------------------------

func TestStructureTreeOrder(t *testing.T) {
	var gs []Glyph
	// Drawn bottom first; the tree reads the lower one first.
	for i, r := range run("second in tree", 20, 380, 10) {
		r.MCID = 2
		_ = i
		gs = append(gs, r)
	}
	for _, r := range run("first in tree", 20, 200, 10) {
		r.MCID = 1
		gs = append(gs, r)
	}
	in := Input{Width: 300, Height: 400, Glyphs: gs, Tree: &TreeInfo{Group: map[int]int{1: 0, 2: 1}}}
	p := Analyze(in, defaults())
	if !p.UsedTree {
		t.Fatal("tree not used")
	}
	eq(t, blockTexts(p), []string{"first in tree", "second in tree"})
	o := defaults()
	o.UseStructureTree = false
	p = Analyze(in, o)
	eq(t, blockTexts(p), []string{"second in tree", "first in tree"})
	// A tree that lists too little falls back, with a note.
	in.Tree = &TreeInfo{Group: map[int]int{1: 0}}
	p = Analyze(in, defaults())
	if p.UsedTree || len(p.Diagnostics) == 0 {
		t.Fatalf("used %v diag %v", p.UsedTree, p.Diagnostics)
	}
}

func TestUnlistedGlyphsGoAboveOrBelowTheTree(t *testing.T) {
	var gs []Glyph
	for _, r := range lines(20, 250, 10, 12, "body copy text that runs on for quite a while", "and a second line of body copy text", "and a third line of body copy text", "and a fourth line of body copy text", "and a fifth line of body copy text", "and a sixth line of body copy text") {
		r.MCID = 1
		gs = append(gs, r)
	}
	listed := len(gs)
	gs = append(gs, run("running head", 20, 390, 10)...) // artifact in the top 24%
	gs = append(gs, run("footer", 20, 20, 10)...)
	for i := listed; i < len(gs); i++ {
		gs[i].MCID = -1
	}
	in := Input{Width: 300, Height: 400, Glyphs: gs, Tree: &TreeInfo{Group: map[int]int{1: 0}}}
	p := Analyze(in, defaults())
	if !p.UsedTree {
		t.Fatalf("tree not used: %v", p.Diagnostics)
	}
	got := blockTexts(p)
	if got[0] != "running head" || got[len(got)-1] != "footer" {
		t.Fatalf("%q", got)
	}
}

// --- limits and robustness --------------------------------------------------------

func TestLargePageIsBoundedAndFast(t *testing.T) {
	if testing.Short() {
		t.Skip("stress")
	}
	var gs []Glyph
	for i := 0; i < 1<<19/40; i++ {
		gs = append(gs, run("a line of running text of forty glyph", 10+float64(i%3)*0.001, 800-float64(i%60)*13, 10)...)
	}
	p := Analyze(Input{Width: 600, Height: 800, Glyphs: gs}, defaults())
	if len(p.Blocks) == 0 {
		t.Fatal("no blocks")
	}
}

func TestDeterministic(t *testing.T) {
	gs := columnText(20, 380, 10, 12, 8, "L")
	gs = append(gs, columnText(200, 380, 10, 12, 8, "R")...)
	a := analyze(gs, defaults())
	b := analyze(gs, defaults())
	if fmt.Sprint(a.Blocks) != fmt.Sprint(b.Blocks) || a.Layout != b.Layout || a.Content != b.Content {
		t.Fatal("results differ between runs")
	}
}
