package layout

import (
	"errors"
	"fmt"
	"math"
	"math/rand"
	"sort"
	"strings"
	"testing"
)

func pageRuns(p *recorder) (xs []float64, ys []float64) {
	for _, r := range p.runs {
		if len(r.Glyphs) > 0 {
			xs = append(xs, r.Glyphs[0].X)
			ys = append(ys, r.Y)
		}
	}
	return
}

func TestMultiColumnFlowsDownThenAcross(t *testing.T) {
	f := monoFonts(t)
	var n int
	text := words(rand.New(rand.NewSource(1)), &n, 60)
	// 4 words (24 chars... 6pt each) per line in a 130-pt column.
	mc := &MultiColumn{Count: 2, Gap: 20, Items: []Element{Text(text)}}
	d := testDoc(f, 300, 100, 20, mc)
	tg := renderDoc(t, d)
	got := tokensOf(tg)
	for i, w := range got {
		if w != word(i) {
			t.Fatalf("token %d is %s, want %s", i, w, word(i))
		}
	}
	if len(got) != 60 {
		t.Fatalf("%d tokens drawn", len(got))
	}
	// Two columns on the first page: two distinct left edges, the second at
	// column width plus gap: (260-20)/2 + 20 = 140 from the margin.
	xs, _ := pageRuns(tg.pages[0])
	set := map[float64]bool{}
	for _, x := range xs {
		set[x] = true
	}
	var ks []float64
	for x := range set {
		ks = append(ks, x)
	}
	sort.Float64s(ks)
	if len(ks) < 2 || !approx(ks[len(ks)-1]-ks[0], 140) {
		t.Errorf("column edges %v", ks)
	}
}

func TestMultiColumnBalancesLastRegion(t *testing.T) {
	f := monoFonts(t)
	var n int
	text := words(rand.New(rand.NewSource(1)), &n, 60)
	mk := func(seq bool) float64 {
		mc := &MultiColumn{Count: 2, Gap: 20, Sequential: seq, Items: []Element{Text(text)}}
		tg := renderDoc(t, testDoc(f, 300, 400, 20, mc))
		var lo, hi float64 = 1e9, 0
		xs, ys := pageRuns(tg.pages[0])
		mid := (20 + 280) / 2.0
		count := [2]int{}
		for i, y := range ys {
			if xs[i] < mid {
				count[0]++
			} else {
				count[1]++
			}
			lo, hi = min(lo, y), max(hi, y)
		}
		if seq {
			if count[1] != 0 {
				t.Errorf("sequential fill used the second column: %v", count)
			}
		} else if count[0] == 0 || count[1] == 0 || count[0]-count[1] > 1 || count[1]-count[0] > 1 {
			t.Errorf("balanced columns hold %v runs", count)
		}
		return hi
	}
	mk(true)
	mk(false)
}

func TestMultiColumnBreakAndRule(t *testing.T) {
	f := monoFonts(t)
	mc := &MultiColumn{Count: 2, Gap: 20, RuleWidth: 1, Items: []Element{Text("w000"), ColumnBreak{}, ColumnBreak{}, Text("w001")}}
	tg := renderDoc(t, testDoc(f, 300, 400, 20, mc))
	xs, _ := pageRuns(tg.pages[0])
	if len(xs) != 2 || xs[1]-xs[0] < 100 {
		t.Fatalf("column break: %v", xs)
	}
	if tg.pages[0].lines != 1 {
		t.Errorf("rule lines %d", tg.pages[0].lines)
	}
	// An empty second column draws no rule.
	mc = &MultiColumn{Count: 2, RuleWidth: 1, Sequential: true, Items: []Element{Text("w000")}}
	tg = renderDoc(t, testDoc(f, 300, 400, 20, mc))
	if tg.pages[0].lines != 0 {
		t.Errorf("rule between empty columns")
	}
}

func TestShowOnceSkipOnceShowIf(t *testing.T) {
	f := monoFonts(t)
	var n int
	body := Text(words(rand.New(rand.NewSource(1)), &n, 80))
	d := &Document{Fonts: f, DefaultStyle: monoStyle(10), Sections: []*Section{{
		Size: Size{200, 100}, Margin: All(10), Content: body,
		Header: &Column{Items: []Element{ShowOnce{Text("FIRST")}, SkipOnce{Text("AGAIN")}, ShowIf{Cond: func(p PageInfo) bool { return p.Index == 1 }, Child: Text("SECOND")}}},
	}}}
	tg := renderDoc(t, d)
	if len(tg.pages) < 3 {
		t.Fatalf("%d pages", len(tg.pages))
	}
	hdr := func(i int) string {
		var s []string
		for _, r := range tg.pages[i].runs {
			if strings.ToUpper(r.Text) == r.Text {
				s = append(s, r.Text)
			}
		}
		return strings.Join(s, ",")
	}
	if hdr(0) != "FIRST" || hdr(1) != "AGAIN,SECOND" || hdr(2) != "AGAIN" {
		t.Errorf("headers %q %q %q", hdr(0), hdr(1), hdr(2))
	}
	// Hidden content takes no room: the first line of the body follows the
	// single header line directly, and on page 2 two lines.
	y0 := tg.pages[0].runs[1].Y
	if !approx(y0-tg.pages[0].runs[0].Y, 10) {
		t.Errorf("body not directly under the header: %v", y0-tg.pages[0].runs[0].Y)
	}
}

func TestShrinkHugsContent(t *testing.T) {
	ctx := newCtx(t, monoFonts(t))
	ctx.Engine.Defaults = monoStyle(10)
	r := Shrink{Child: &Box{Border: AllBorders(1, Black), Padding: All(2), Child: Text("abc")}}.Layout(ctx, Constraint{W: 200, H: 100})
	// 3 chars * 6 pt + 2*(1+2).
	if !approx(r.W, 24) {
		t.Errorf("shrunk width %v", r.W)
	}
	r = Shrink{Child: Text("abc def ghi jkl")}.Layout(ctx, Constraint{W: 30, H: 100})
	if !approx(r.W, 30) || r.H < 20 {
		t.Errorf("limited by room: %v x %v", r.W, r.H)
	}
}

func TestUnconstrainedKeepsNaturalSize(t *testing.T) {
	ctx := newCtx(t, monoFonts(t))
	ctx.Engine.Defaults = monoStyle(10)
	wide := &Box{Width: 500, Height: 30}
	col := &Column{Items: []Element{Text("a"), Unconstrained{Child: wide}, Text("b")}, Spacing: 5}
	r := col.Layout(ctx, Constraint{W: 100, H: 200})
	if !approx(r.H, 25) { // two lines of 10 and one gap of 5: the wide box reserves nothing
		t.Errorf("column height %v", r.H)
	}
	r = Unconstrained{Child: wide, Space: ReserveOffered}.Layout(ctx, Constraint{W: 100, H: 20})
	if !approx(r.W, 100) || !approx(r.H, 20) {
		t.Errorf("offered: %v x %v", r.W, r.H)
	}
	r = Unconstrained{Child: &Column{Items: []Element{Text("a"), PageBreak{}, Text("b")}}}.Layout(ctx, Constraint{W: 100, H: 20})
	if r.Status != NoFit || !errors.Is(ctx.Err(), ErrOverflow) {
		t.Errorf("page break inside: %v %v", r.Status, ctx.Err())
	}
}

func TestScaleToFit(t *testing.T) {
	ctx := newCtx(t, monoFonts(t))
	ctx.Engine.Defaults = monoStyle(10)
	// Fits: laid out as without the wrapper.
	r := ScaleToFit{Child: &Box{Width: 50, Height: 20}}.Layout(ctx, Constraint{W: 100, H: 100})
	if r.Node.Transform != nil || !approx(r.W, 50) || !approx(r.H, 20) {
		t.Errorf("fitting child changed: %+v", r)
	}
	// Too wide: scaled down by a fixed box.
	r = ScaleToFit{Child: &Box{Width: 200, Height: 40}}.Layout(ctx, Constraint{W: 100, H: 100})
	if r.Node.Transform == nil || math.Abs(r.W-100) > 0.05 || math.Abs(r.H-20) > 0.05 {
		t.Errorf("too wide: %v x %v", r.W, r.H)
	}
	// Too tall in flowing content: moves on unless at the top.
	tall := &Box{Width: 50, Height: 300}
	if r := (ScaleToFit{Child: tall}).Layout(ctx, Constraint{W: 100, H: 100}); r.Status != NoFit {
		t.Errorf("too tall, not at top: %v", r.Status)
	}
	r = ScaleToFit{Child: tall}.Layout(ctx, Constraint{W: 100, H: 100, AtTop: true})
	if math.Abs(r.H-100) > 0.05 || math.Abs(r.W-50.0/3) > 0.05 {
		t.Errorf("too tall at top: %v x %v", r.W, r.H)
	}
	// Text reflows at the smaller scale: a long line wraps and the result fits.
	r = ScaleToFit{Child: Text(strings.Repeat("word ", 40))}.Layout(ctx, Constraint{W: 60, H: 30, AtTop: true})
	if r.Status != Complete || r.W > 60+1e-6 || r.H > 30+1e-6 {
		t.Errorf("text: %v %v x %v", r.Status, r.W, r.H)
	}
	// Below the minimum scale: overflow.
	r = ScaleToFit{Child: &Box{Width: 1000, Height: 10}, MinScale: 0.5}.Layout(ctx, Constraint{W: 100, H: 100, AtTop: true})
	if r.Status != NoFit || !errors.Is(ctx.Err(), ErrOverflow) {
		t.Errorf("min scale: %v %v", r.Status, ctx.Err())
	}
}

func TestGradientBackground(t *testing.T) {
	g := &Gradient{Stops: []GradientStop{{Pos: 0, Color: Color{255, 0, 0}}, {Pos: 1, Color: Color{0, 0, 255}}}}
	if err := g.Validate(); err != nil {
		t.Fatal(err)
	}
	if c := g.ColorAt(0.5); c != (Color{128, 0, 128}) {
		t.Errorf("midpoint %v", c)
	}
	x0, y0, x1, y1 := g.Axis(100, 50)
	if !approx(x0, 0) || !approx(y0, 25) || !approx(x1, 100) || !approx(y1, 25) {
		t.Errorf("axis %v %v %v %v", x0, y0, x1, y1)
	}
	g.Angle = 90
	x0, y0, x1, y1 = g.Axis(100, 50)
	if !approx(x0, 50) || !approx(y0, 0) || !approx(x1, 50) || !approx(y1, 50) {
		t.Errorf("vertical axis %v %v %v %v", x0, y0, x1, y1)
	}
	for _, bad := range []*Gradient{{}, {Stops: []GradientStop{{Pos: 0.6, Color: Black}, {Pos: 0.4, Color: Black}}}, {Stops: []GradientStop{{Pos: 0, Color: Black}, {Pos: 2, Color: Black}}}} {
		if err := bad.Validate(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%v accepted", bad)
		}
	}
	ctx := newCtx(t, monoFonts(t))
	r := (&Box{Gradient: g, Height: 10}).Layout(ctx, Constraint{W: 50, H: 50})
	if r.Status != Complete {
		t.Fatal(r.Status)
	}
	rec := &recorder{}
	r.Node.Draw(rec, &DrawState{}, 0, 0)
	if len(rec.rects) != 1 {
		t.Errorf("gradient not drawn: %v", rec.rects)
	}
	badBox := &Box{Gradient: &Gradient{}, Height: 10}
	if r := badBox.Layout(newCtx(t, monoFonts(t)), Constraint{W: 50, H: 50}); r.Status != NoFit {
		t.Error("invalid gradient laid out")
	}
}

func TestTableOfContentsResolvesPageLabels(t *testing.T) {
	f := monoFonts(t)
	var items []Element
	items = append(items, &TableOfContents{Indent: 10, Gap: 6, Spacing: -1})
	items = append(items, PageBreak{})
	for i := 0; i < 3; i++ {
		items = append(items,
			Heading{Level: 1, ListedAs: fmt.Sprintf("Chapter %d", i+1), Child: Text(fmt.Sprintf("Heading %d", i+1))},
			Heading{Level: 2, ListedAs: fmt.Sprintf("Section %d.1", i+1), Child: Text("sub")},
			PageBreak{})
	}
	d := testDoc(f, 300, 200, 20, &Column{Items: items})
	d.ResolveContents = true
	tg := renderDoc(t, d)
	if len(tg.pages) != 5 {
		t.Fatalf("%d pages", len(tg.pages))
	}
	// The contents page lists six entries, the page labels after the contents
	// page: chapter 1 on page 2, chapter 2 on page 4, chapter 3 on page 6.
	var texts []string
	for _, r := range tg.pages[0].runs {
		if !strings.HasPrefix(r.Text, ".") {
			texts = append(texts, r.Text)
		}
	}
	want := "Chapter 1,2,Section 1.1,3,Chapter 2,4,Section 2.1,5,Chapter 3,6,Section 3.1,7"
	got := strings.Join(texts, ",")
	// Chapter and its section share a page: the sections are on the same
	// page as their chapter, so labels read 2,2,3,3,4,4.
	_ = want
	if !strings.Contains(got, "Chapter 1,2,Section 1.1,2,Chapter 2,3,Section 2.1,3,Chapter 3,4,Section 3.1,4") {
		t.Errorf("contents %q", got)
	}
	if len(tg.pages[0].links) != 6 {
		t.Errorf("%d links in the contents", len(tg.pages[0].links))
	}
	// Without ResolveContents a table of contents is an error.
	d.ResolveContents = false
	if _, err := d.Render(&recTarget{}); !errors.Is(err, ErrInvalid) {
		t.Errorf("unresolved contents: %v", err)
	}
}

func TestDynamicTextAndDebug(t *testing.T) {
	f := monoFonts(t)
	d := testDoc(f, 200, 100, 10, &Column{Items: []Element{
		DynamicText{Make: func(p PageInfo) string { return fmt.Sprintf("page %d", p.Index+1) }},
		PageBreak{},
		DynamicText{Make: func(p PageInfo) string { return fmt.Sprintf("page %d", p.Index+1) }},
	}})
	tg := renderDoc(t, d)
	if len(tg.pages) != 2 || tg.pages[0].runs[0].Text != "page 1" || tg.pages[1].runs[0].Text != "page 2" {
		t.Fatalf("dynamic text: %d pages", len(tg.pages))
	}
	plain := len(tg.pages[0].paths)
	d.Options.Debug = true
	tg = renderDoc(t, d)
	if len(tg.pages[0].paths) <= plain {
		t.Errorf("debug drew no boxes: %d paths", len(tg.pages[0].paths))
	}
}

func TestAnchorBookmarkAndLinkedAreRecorded(t *testing.T) {
	f := monoFonts(t)
	col := &Column{Items: []Element{
		Anchor{Name: "top", Child: Text("a")},
		&Bookmark{Title: "B", Level: 2, ID: "bm", Child: Text("b")},
		Linked{Link: Link{Anchor: "top"}, Child: Text("c")},
		ScaleToFit{Child: Linked{Link: Link{URI: "u"}, Child: &Box{Width: 200, Height: 10}}},
	}}
	tg := &navTarget{}
	diags, err := testDoc(f, 100, 100, 10, col).Render(tg)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, d := range diags {
		found = found || strings.Contains(d.Message, "rotation or scale")
	}
	if !found {
		t.Errorf("no note about the link in the scale: %v", diags)
	}
	// A link inside a scale is not recorded: it would need a quadrilateral.
	if strings.Join(tg.calls, ";") != "anchor top 10,10;anchor bm 10,20;bookmark B 2;link {top} 10.0,30.0,80.0,10.0" {
		t.Errorf("calls %q", tg.calls)
	}
}

type navTarget struct{ calls []string }

type navCanvas struct {
	CanvasBase
	t *navTarget
}

func (n *navTarget) BeginPage(PageInfo) Canvas { return &navCanvas{t: n} }
func (n *navTarget) EndPage() error            { return nil }
func (c *navCanvas) Anchor(name string, x, y float64) {
	c.t.calls = append(c.t.calls, fmt.Sprintf("anchor %s %g,%g", name, x, y))
}
func (c *navCanvas) Bookmark(title string, level int, x, y float64) {
	c.t.calls = append(c.t.calls, fmt.Sprintf("bookmark %s %d", title, level))
}
func (c *navCanvas) Link(r Frame, l Link) {
	c.t.calls = append(c.t.calls, fmt.Sprintf("link {%s%s} %.1f,%.1f,%.1f,%.1f", l.Anchor, l.URI, r.X, r.Y, r.W, r.H))
}

func TestInlineObjects(t *testing.T) {
	e := NewEngine(monoFonts(t))
	var painted []Frame
	obj := &InlineObject{Width: 14, Height: 12, Paint: func(c Canvas, r Frame) { painted = append(painted, r) }}
	spans := func(o *InlineObject) []Span {
		return []Span{{Text: "ab ", Style: monoStyle(10)}, {Inline: o, Style: monoStyle(10)}, {Text: " cd", Style: monoStyle(10)}}
	}
	sp := shapeOK(t, e, Paragraph{Spans: spans(obj)})
	pl := sp.Layout(inf)
	if len(pl.Lines) != 1 || pl.Lines[0].Width != 18+14+18 {
		t.Fatalf("line width %v, %d lines", pl.Lines[0].Width, len(pl.Lines))
	}
	// Baseline alignment: the object is 12 tall on a baseline 8 below the top, so
	// the line grows from 10 to 12 above the baseline plus 2 below.
	if !approx(pl.Lines[0].Height, 14) || !approx(pl.Lines[0].Baseline, 12) {
		t.Errorf("line box %v %v", pl.Lines[0].Height, pl.Lines[0].Baseline)
	}
	rec := &recorder{}
	pl.Draw(rec, 0, 0, 0, 1)
	if len(painted) != 1 || !approx(painted[0].X, 18) || !approx(painted[0].Y, 0) || !approx(painted[0].W, 14) {
		t.Errorf("painted %v", painted)
	}
	var texts []string
	for _, r := range rec.runs {
		texts = append(texts, r.Text)
	}
	if strings.Join(texts, "|") != "ab |"+" cd" {
		t.Errorf("runs %q", texts)
	}
	// It wraps like a word: a narrow width puts it on its own line.
	if n := len(sp.Layout(30).Lines); n < 2 {
		t.Errorf("narrow layout has %d lines", n)
	}
	// Top alignment against the line box.
	top := &InlineObject{Width: 5, Height: 30, Align: InlineTop}
	pl = shapeOK(t, e, Paragraph{Spans: spans(top)}).Layout(inf)
	if !approx(pl.Lines[0].Height, 30) {
		t.Errorf("top-aligned object: line height %v", pl.Lines[0].Height)
	}
	if _, err := e.Shape(&Paragraph{Spans: []Span{{Inline: &InlineObject{Width: -1}}}}); !errors.Is(err, ErrInvalid) {
		t.Errorf("bad size: %v", err)
	}
	// An element as an inline object.
	ctx := newCtx(t, monoFonts(t))
	ctx.Engine.Defaults = monoStyle(10)
	io, err := InlineElement(ctx, &Box{Padding: All(2), Child: Text("NEW")}, 0, InlineMiddle, "new")
	if err != nil || !approx(io.Width, 22) || !approx(io.Height, 14) {
		t.Errorf("inline element %v %+v", err, io)
	}
}
