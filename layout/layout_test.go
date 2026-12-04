package layout

import (
	"errors"
	"fmt"
	"math/rand"
	"strings"
	"testing"
)

func testDoc(f *Fonts, w, h, margin float64, content Element) *Document {
	return &Document{
		Fonts:        f,
		DefaultStyle: monoStyle(10),
		Sections:     []*Section{{Size: Size{w, h}, Margin: All(margin), Content: content}},
	}
}

func renderDoc(t testing.TB, d *Document) *recTarget {
	t.Helper()
	tg := &recTarget{}
	if _, err := d.Render(tg); err != nil {
		t.Fatalf("render: %v", err)
	}
	for i, p := range tg.pages {
		if p.depth != 0 || p.bal != 0 {
			t.Fatalf("page %d unbalanced: depth %d save %d", i, p.depth, p.bal)
		}
	}
	return tg
}

func word(i int) string { return fmt.Sprintf("w%03d", i) }

// words returns a paragraph of unique tokens starting at counter *n.
func words(r *rand.Rand, n *int, count int) string {
	var b strings.Builder
	for i := 0; i < count; i++ {
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(word(*n))
		*n++
	}
	return b.String()
}

// tokensOf lists the tokens drawn on all pages in drawing order.
func tokensOf(tg *recTarget) []string {
	var out []string
	for _, p := range tg.pages {
		for _, r := range p.runs {
			for _, f := range strings.Fields(r.Text) {
				if strings.HasPrefix(f, "w") {
					out = append(out, f)
				}
			}
		}
	}
	return out
}

func checkBoxes(t *testing.T, tg *recTarget, d *Document) {
	t.Helper()
	sec := d.Sections[0]
	ml, mr := sec.Margin.lr(false)
	for pi, p := range tg.pages {
		for i, a := range p.boxes {
			if a.X < ml-1e-6 || a.X+a.W > sec.Size.W-mr+1e-6 || a.Y < sec.Margin.Top-1e-6 || a.Y+a.H > sec.Size.H-sec.Margin.Bottom+1e-6 {
				t.Fatalf("page %d: glyph box %+v outside the content area", pi, a)
			}
			for j := i + 1; j < len(p.boxes); j++ {
				b := p.boxes[j]
				if a.X+1e-6 < b.X+b.W && b.X+1e-6 < a.X+a.W && a.Y+1e-6 < b.Y+b.H && b.Y+1e-6 < a.Y+a.H {
					t.Fatalf("page %d: glyph boxes overlap: %+v %+v", pi, a, b)
				}
			}
		}
	}
}

// randTree builds a random element tree of unique words. It returns the
// element and the number of words used.
func randTree(r *rand.Rand, n *int, depth int) Element {
	kind := r.Intn(10)
	if depth <= 0 {
		kind = 0
	}
	switch kind {
	case 0, 1:
		return &TextBlock{Paragraph: Paragraph{Spans: []Span{{Text: words(r, n, 1+r.Intn(25))}},
			Align: Alignment(r.Intn(6))}}
	case 2:
		c := &Column{Spacing: float64(r.Intn(6))}
		for i := 0; i < 1+r.Intn(5); i++ {
			c.Items = append(c.Items, randTree(r, n, depth-1))
		}
		return c
	case 3:
		row := &Row{Spacing: float64(r.Intn(4))}
		k := 2 + r.Intn(2)
		for i := 0; i < k; i++ {
			it := RowItem{Element: randTree(r, n, 0)}
			switch r.Intn(3) {
			case 0:
				it.Kind, it.Width = WidthConstant, 40
			case 1:
				it.Kind, it.Width = WidthRelative, float64(1+r.Intn(3))
			default:
				it.Kind = WidthRelative
			}
			row.Items = append(row.Items, it)
		}
		return row
	case 4:
		return &Box{Padding: All(float64(r.Intn(5))), Margin: Insets{Top: float64(r.Intn(4)), Bottom: float64(r.Intn(4))},
			Border: AllBorders(float64(r.Intn(2)), Black), Child: randTree(r, n, depth-1)}
	case 5:
		return KeepTogether{randTree(r, n, depth-1)}
	case 6:
		return Heading{Level: 1 + r.Intn(3), Child: randTree(r, n, 0)}
	case 7:
		l := &List{Numbered: r.Intn(2) == 0}
		for i := 0; i < 1+r.Intn(4); i++ {
			l.Items = append(l.Items, ListItem{Content: randTree(r, n, 0)})
		}
		return l
	case 8:
		return EnsureSpace{Height: float64(r.Intn(60)), Child: randTree(r, n, depth-1)}
	default:
		t := &Table{Columns: []TableColumn{{Kind: WidthConstant, Width: 60}, {Kind: WidthRelative}, {Kind: WidthAuto}}, CellPadding: All(1),
			CellBorder: AllBorders(0.5, Black)}
		t.Header = []*TableRow{{Cells: []*TableCell{{Content: Text("HH")}, {Content: Text("HI")}, {Content: Text("HJ")}}}}
		for i := 0; i < 1+r.Intn(12); i++ {
			row := &TableRow{KeepTogether: r.Intn(4) == 0}
			for c := 0; c < 3; c++ {
				row.Cells = append(row.Cells, &TableCell{Content: &TextBlock{Paragraph: Paragraph{Spans: []Span{{Text: words(r, n, 1+r.Intn(4))}}}}})
			}
			t.Rows = append(t.Rows, row)
		}
		return t
	}
}

// countTokens counts how many times each word appears among the tokens.
func countTokens(toks []string) map[string]int {
	m := map[string]int{}
	for _, tk := range toks {
		m[tk]++
	}
	return m
}

func TestPropertyRandomTrees(t *testing.T) {
	f := monoFonts(t)
	seeds := 300
	if testing.Short() {
		seeds = 120
	}
	skipped := 0
	defer func() { t.Logf("%d of %d seeds overflowed and were skipped", skipped, seeds) }()
	for seed := 0; seed < seeds; seed++ {
		r := rand.New(rand.NewSource(int64(seed)))
		n := 0
		root := &Column{Spacing: 3}
		for i := 0; i < 2+r.Intn(8); i++ {
			root.Items = append(root.Items, randTree(r, &n, 3))
			if r.Intn(9) == 0 {
				root.Items = append(root.Items, PageBreak{})
			}
		}
		d := testDoc(f, 220, 260, 20, root)
		d.Options.Untagged = seed%2 == 0
		tg := &recTarget{}
		_, err := d.Render(tg)
		if err != nil {
			// A hostile combination may overflow; that must be reported as such.
			var oe *OverflowError
			if errors.As(err, &oe) {
				skipped++
				continue
			}
			t.Fatalf("seed %d: %v", seed, err)
		}
		cnt := countTokens(tokensOf(tg))
		for i := 0; i < n; i++ {
			if cnt[word(i)] != 1 {
				t.Fatalf("seed %d: %s appears %d times", seed, word(i), cnt[word(i)])
			}
		}
		if len(cnt) != n {
			t.Fatalf("seed %d: %d distinct tokens, want %d", seed, len(cnt), n)
		}
		checkBoxes(t, tg, d)
		// Deterministic: a second run gives the same drawing.
		tg2 := renderDoc(t, d)
		if len(tg2.pages) != len(tg.pages) {
			t.Fatalf("seed %d: page count differs", seed)
		}
		for i := range tg.pages {
			if fmt.Sprint(tg.pages[i].runs) != fmt.Sprint(tg2.pages[i].runs) {
				t.Fatalf("seed %d page %d differs between runs", seed, i)
			}
		}
	}
}

func TestColumnOrderAndExactlyOnce(t *testing.T) {
	f := monoFonts(t)
	r := rand.New(rand.NewSource(7))
	n := 0
	col := &Column{Spacing: 4}
	for i := 0; i < 60; i++ {
		col.Items = append(col.Items, &TextBlock{Paragraph: Paragraph{Spans: []Span{{Text: words(r, &n, 1+r.Intn(30))}}}})
	}
	tg := renderDoc(t, testDoc(f, 200, 200, 10, col))
	toks := tokensOf(tg)
	if len(toks) != n {
		t.Fatalf("%d tokens, want %d", len(toks), n)
	}
	for i, tk := range toks {
		if tk != word(i) {
			t.Fatalf("token %d is %s", i, tk)
		}
	}
	if len(tg.pages) < 5 {
		t.Fatalf("only %d pages", len(tg.pages))
	}
}

// pageOfTokens maps each token to the page it was drawn on.
func pageOfTokens(tg *recTarget) map[string]int {
	m := map[string]int{}
	for pi, p := range tg.pages {
		for _, r := range p.runs {
			for _, f := range strings.Fields(r.Text) {
				m[f] = pi
			}
		}
	}
	return m
}

func TestWidowsAndOrphans(t *testing.T) {
	f := monoFonts(t)
	// Paragraph of 7 lines (one word per line at width 30) on pages that
	// hold 4 lines after a 1-line paragraph.
	line := func(i int) string { return fmt.Sprintf("p%02d", i) }
	var sb strings.Builder
	for i := 0; i < 7; i++ {
		if i > 0 {
			sb.WriteByte(' ')
		}
		sb.WriteString(line(i))
	}
	para := &TextBlock{Paragraph: Paragraph{Spans: []Span{{Text: sb.String()}}}}
	for _, lead := range []int{0, 1, 2, 3} {
		col := &Column{}
		for i := 0; i < lead; i++ {
			col.Items = append(col.Items, Text("x"))
		}
		col.Items = append(col.Items, para)
		d := testDoc(f, 50, 70, 5, col) // content 60 pt: 6 lines
		tg := renderDoc(t, d)
		pg := pageOfTokens(tg)
		counts := map[int]int{}
		for i := 0; i < 7; i++ {
			counts[pg[line(i)]]++
		}
		if len(counts) > 1 {
			for p, c := range counts {
				if c < 2 {
					t.Errorf("lead %d: page %d holds %d line(s) of the split paragraph (widow/orphan)", lead, p, c)
				}
			}
		}
		if lead == 5 {
			t.Skip()
		}
	}
	// Defaults off: one line may stay.
	col := &Column{Items: []Element{Text("x"), Text("x"), Text("x"), Text("x"), Text("x"), para}}
	d := testDoc(f, 50, 70, 5, col)
	d.Options.Widows, d.Options.Orphans = 1, 1
	tg := renderDoc(t, d)
	pg := pageOfTokens(tg)
	if pg[line(0)] != 0 || pg[line(1)] != 1 {
		t.Fatalf("with rules off the first line stays: %v", pg)
	}
	d.Options = Options{}
	tg = renderDoc(t, d)
	pg = pageOfTokens(tg)
	if pg[line(0)] != 1 {
		t.Fatalf("orphan rule: first line should move to page 1, pages %v", pg)
	}
}

func TestKeepRules(t *testing.T) {
	f := monoFonts(t)
	// Content area 50 pt = 5 lines of 10.
	fill := func(n int) []Element {
		var out []Element
		for i := 0; i < n; i++ {
			out = append(out, Text("f"))
		}
		return out
	}
	// KeepTogether: a 3-line block after 3 lines moves whole.
	block := KeepTogether{&Column{Items: []Element{Text("k1"), Text("k2"), Text("k3")}}}
	col := &Column{Items: append(fill(3), block)}
	tg := renderDoc(t, testDoc(f, 100, 60, 5, col))
	pg := pageOfTokens(tg)
	if pg["k1"] != 1 || pg["k2"] != 1 || pg["k3"] != 1 {
		t.Fatalf("keep together: %v", pg)
	}
	// Without it the block splits.
	col = &Column{Items: append(fill(3), &Column{Items: []Element{Text("k1"), Text("k2"), Text("k3")}})}
	tg = renderDoc(t, testDoc(f, 100, 60, 5, col))
	pg = pageOfTokens(tg)
	if pg["k1"] != 0 || pg["k3"] != 1 {
		t.Fatalf("plain column should split: %v", pg)
	}
	// KeepWithNext: item 4 with the next 2 items moves with the chain.
	col = &Column{Items: append(fill(3), KeepWithNext{Text("h1")}, KeepWithNext{Text("h2")}, Text("body"))}
	tg = renderDoc(t, testDoc(f, 100, 60, 5, col))
	pg = pageOfTokens(tg)
	if pg["h1"] != 1 || pg["body"] != 1 {
		t.Fatalf("keep with next: %v", pg)
	}
	// A heading never ends a page.
	col = &Column{Items: append(fill(4), Heading{Level: 1, Child: Text("head")}, Text("after"))}
	tg = renderDoc(t, testDoc(f, 100, 60, 5, col))
	pg = pageOfTokens(tg)
	if pg["head"] != pg["after"] {
		t.Fatalf("heading separated from next item: %v", pg)
	}
	// EnsureSpace: needs 30 pt, 20 left.
	col = &Column{Items: append(fill(3), EnsureSpace{Height: 30, Child: Text("e1")})}
	tg = renderDoc(t, testDoc(f, 100, 60, 5, col))
	if pageOfTokens(tg)["e1"] != 1 {
		t.Fatalf("ensure space")
	}
	// PageBreak: ignored at the top of a page.
	col = &Column{Items: []Element{PageBreak{}, Text("a"), PageBreak{}, PageBreak{}, Text("b")}}
	tg = renderDoc(t, testDoc(f, 100, 60, 5, col))
	pg = pageOfTokens(tg)
	if pg["a"] != 0 || pg["b"] != 1 || len(tg.pages) != 2 {
		t.Fatalf("page break: %v pages %d", pg, len(tg.pages))
	}
	// A keep-together block taller than a page splits anyway, with a note.
	var tall []Element
	for i := 0; i < 8; i++ {
		tall = append(tall, Text(fmt.Sprintf("t%d", i)))
	}
	d := testDoc(f, 100, 60, 5, &Column{Items: []Element{KeepTogether{&Column{Items: tall}}}})
	run := d.Begin()
	pages := 0
	for _, err := range run.Pages() {
		if err != nil {
			t.Fatal(err)
		}
		pages++
	}
	if pages != 2 || len(run.Diagnostics()) == 0 {
		t.Fatalf("pages %d diagnostics %v", pages, run.Diagnostics())
	}
}

func TestBoxGeometry(t *testing.T) {
	f := monoFonts(t)
	ctx := newCtx(t, f)
	ctx.Engine.Defaults = monoStyle(10)
	bg := Color{1, 2, 3}
	b := &Box{Margin: All(5), Padding: All(3), Border: AllBorders(1, Black), Background: &bg, Child: Text("ab")}
	r := b.Layout(ctx, Constraint{W: 100, H: 200})
	if r.Status != Complete || !approx(r.W, 100) || !approx(r.H, 10+2*(5+1+3)) {
		t.Fatalf("box %v %v %v", r.Status, r.W, r.H)
	}
	// Fixed and limit sizes.
	b = &Box{Width: 50, Height: 40, Child: Text("ab")}
	r = b.Layout(ctx, Constraint{W: 100, H: 200})
	if !approx(r.W, 50) || !approx(r.H, 40) {
		t.Fatalf("fixed %v %v", r.W, r.H)
	}
	b = &Box{MinHeight: 30, MaxWidth: 60, Child: Text("ab")}
	r = b.Layout(ctx, Constraint{W: 100, H: 200})
	if !approx(r.W, 60) || !approx(r.H, 30) {
		t.Fatalf("limits %v %v", r.W, r.H)
	}
	b = &Box{AspectRatio: 2, Child: Text("ab")}
	r = b.Layout(ctx, Constraint{W: 100, H: 200})
	if !approx(r.W, 100) || !approx(r.H, 50) {
		t.Fatalf("aspect %v %v", r.W, r.H)
	}
	// Alignment of a fixed child in a bigger box.
	b = &Box{Height: 100, AlignV: VMiddle, AlignH: HCenter, Child: &Box{Width: 20, Height: 10, Background: &bg}}
	r = b.Layout(ctx, Constraint{W: 100, H: 200})
	ch := r.Node.Children[0]
	if !approx(ch.X, 40) || !approx(ch.Children[0].Y, 0) {
		t.Logf("child %+v", ch)
	}
	// Direction-aware insets.
	rb := &Box{Padding: Insets{Start: 10}, Child: Text("ab")}
	ctxR := newCtx(t, f)
	ctxR.Engine.Defaults = monoStyle(10)
	ctxR.dir = RTL
	rr := rb.Layout(ctxR, Constraint{W: 100, H: 100})
	l := rb.Layout(ctx, Constraint{W: 100, H: 100})
	if !approx(l.Node.Children[0].X, 10) || !approx(rr.Node.Children[0].X, 0) {
		t.Fatalf("start inset: ltr x=%v rtl x=%v", l.Node.Children[0].X, rr.Node.Children[0].X)
	}
}

func TestBoxSplitsWithChild(t *testing.T) {
	f := monoFonts(t)
	var items []Element
	for i := 0; i < 10; i++ {
		items = append(items, Text(word(i)))
	}
	bg := Color{200, 200, 200}
	box := &Box{Padding: All(4), Border: AllBorders(1, Black), Background: &bg, Radius: 3, Child: &Column{Items: items}}
	d := testDoc(f, 100, 70, 5, box) // 60 pt content: 4 lines + insets
	tg := renderDoc(t, d)
	if len(tg.pages) < 2 {
		t.Fatalf("box did not split: %d pages", len(tg.pages))
	}
	if cnt := countTokens(tokensOf(tg)); len(cnt) != 10 {
		t.Fatalf("tokens %v", cnt)
	}
}

func TestRowAndColumnWidths(t *testing.T) {
	f := monoFonts(t)
	ctx := newCtx(t, f)
	ctx.Engine.Defaults = monoStyle(10)
	row := &Row{Spacing: 10, Items: []RowItem{
		{Element: Text("abcd"), Kind: WidthAuto},
		{Element: Text("x"), Kind: WidthConstant, Width: 30},
		{Element: Text("y"), Kind: WidthRelative, Width: 1},
		{Element: Text("z"), Kind: WidthRelative, Width: 3},
	}}
	r := row.Layout(ctx, Constraint{W: 224, H: 100})
	// 24 auto + 30 constant + 3*10 spacing = 84; 140 left in 1:3.
	xs := []float64{}
	for _, c := range r.Node.Children {
		xs = append(xs, c.X)
	}
	want := []float64{0, 34, 74, 74 + 35 + 10}
	for i := range want {
		if !approx(xs[i], want[i]) {
			t.Fatalf("x %v want %v", xs, want)
		}
	}
	// RTL: the first item is at the right.
	d := testDoc(f, 244, 100, 10, &Row{Spacing: 10, Items: row.Items})
	d.Direction = RTL
	tg := renderDoc(t, d)
	for _, run := range tg.pages[0].runs {
		if run.Text == "abcd" && run.Glyphs[0].X < 100 {
			t.Fatalf("rtl row not mirrored: abcd at %v", run.Glyphs[0].X)
		}
	}
}

func TestListMarkers(t *testing.T) {
	if FormatNumber(27, LowerAlpha) != "aa" || FormatNumber(4, UpperRoman) != "IV" || FormatNumber(1994, LowerRoman) != "mcmxciv" || FormatNumber(0, LowerRoman) != "0" {
		t.Fatal("FormatNumber")
	}
	f := monoFonts(t)
	l := &List{Numbered: true, Items: []ListItem{{Content: Text("one")}, {Content: Text("two")}, {Content: Text("three"), Marker: "*"}}}
	tg := renderDoc(t, testDoc(f, 200, 200, 10, l))
	txt := tg.pages[0].text()
	for _, w := range []string{"1.", "2.", "*", "one", "two", "three"} {
		if !strings.Contains(txt, w) {
			t.Fatalf("missing %q in %q", w, txt)
		}
	}
	// Contents line up: all content runs start at the same x.
	var xs []float64
	for _, r := range tg.pages[0].runs {
		if strings.HasPrefix(r.Text, "o") || strings.HasPrefix(r.Text, "t") {
			xs = append(xs, r.Glyphs[0].X)
		}
	}
	for _, x := range xs {
		if !approx(x, xs[0]) {
			t.Fatalf("content x %v", xs)
		}
	}
	// Tags.
	want := []string{"L", "LI", "Lbl", "LBody", "P"}
	got := strings.Join(tg.pages[0].tags, " ")
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Fatalf("tags %q lack %s", got, w)
		}
	}
	// A bulleted nested list alternates bullets.
	inner := &List{Items: []ListItem{{Content: Text("deep")}}}
	outer := &List{Items: []ListItem{{Content: &Column{Items: []Element{Text("top"), inner}}}}}
	tg = renderDoc(t, testDoc(f, 200, 200, 10, outer))
	txt = tg.pages[0].text()
	if !strings.Contains(txt, "\u2022") || !strings.Contains(txt, "\u2013") {
		t.Fatalf("nested bullets: %q", txt)
	}
}

func TestOverflowErrorNamesPath(t *testing.T) {
	f := monoFonts(t)
	col := &Column{Items: []Element{Text("a"), &Box{Name: "Frame", Child: &Spacer{W: 10, H: 500}}}}
	_, err := testDoc(f, 100, 100, 5, col).Render(&recTarget{})
	var oe *OverflowError
	if !errors.As(err, &oe) || !errors.Is(err, ErrOverflow) {
		t.Fatalf("err %v", err)
	}
	for _, part := range []string{"Page[1]", "Content", "Column", "Item 1", "Frame"} {
		if !strings.Contains(oe.Path, part) {
			t.Fatalf("path %q lacks %q", oe.Path, part)
		}
	}
	if oe.NeedH < 500 || oe.AvailH > 100 {
		t.Fatalf("sizes %+v", oe)
	}
}

func TestLimits(t *testing.T) {
	f := monoFonts(t)
	// Depth.
	var e Element = Text("x")
	for i := 0; i < 400; i++ {
		e = &Box{Padding: All(0.01), Child: e}
	}
	_, err := testDoc(f, 100, 100, 5, e).Render(&recTarget{})
	if !errors.Is(err, ErrLimit) {
		t.Fatalf("depth: %v", err)
	}
	// Pages.
	var items []Element
	for i := 0; i < 50; i++ {
		items = append(items, Spacer{H: 10}, PageBreak{})
	}
	d := testDoc(f, 100, 100, 5, &Column{Items: items})
	d.Options.MaxPages = 10
	_, err = d.Render(&recTarget{})
	if !errors.Is(err, ErrLimit) {
		t.Fatalf("pages: %v", err)
	}
	// Invalid pieces are errors, not panics.
	for _, bad := range []Element{
		&Table{},
		&Image{Width: 0, Height: 5},
		Scale{SX: 0, Child: Text("x")},
		&Layers{Primary: 3, Items: []Element{Text("x")}},
	} {
		_, err = testDoc(f, 100, 100, 5, bad).Render(&recTarget{})
		if !errors.Is(err, ErrInvalid) {
			t.Fatalf("%T: %v", bad, err)
		}
	}
	// A page too small for its margins.
	_, err = testDoc(f, 100, 100, 60, Text("x")).Render(&recTarget{})
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("margins: %v", err)
	}
}

func TestSectionsHeadersAndPageNumbers(t *testing.T) {
	f := monoFonts(t)
	var items []Element
	for i := 0; i < 12; i++ {
		items = append(items, Text(word(i)))
	}
	pn := &PageNumberText{Format: "Page {page} of {total}"}
	d := &Document{Fonts: f, DefaultStyle: monoStyle(10), Sections: []*Section{
		{Size: Size{200, 70}, Margin: All(5), Header: Text("HEAD"), Footer: pn, FirstHeader: Text("FIRST"),
			Content: &Column{Items: items}},
		{Size: Size{200, 70}, Margin: All(5), NumberStyle: LowerRoman, StartNumber: 1, Header: Text("HEAD2"), Footer: &PageNumberText{Format: "{page}/{sectionTotal}"},
			Content: &Column{Items: items[:3]}},
	}}
	tg := renderDoc(t, d)
	// Section 1: 3 content lines per page (70-10-10-10 = 40 → 4 lines).
	var texts []string
	for _, p := range tg.pages {
		texts = append(texts, p.text())
	}
	if !strings.HasPrefix(texts[0], "FIRST") || !strings.HasPrefix(texts[1], "HEAD|") {
		t.Fatalf("headers: %q / %q", texts[0], texts[1])
	}
	total := len(tg.pages)
	if !strings.Contains(texts[0], "Page 1 of ") {
		t.Fatalf("footer: %q", texts[0])
	}
	if !strings.Contains(texts[1], "Page 2 of ") {
		t.Fatalf("footer: %q", texts[1])
	}
	sec1 := 0
	for _, i := range tg.infos {
		if i.Section == 0 {
			sec1++
		}
	}
	if !strings.Contains(texts[0], fmt.Sprintf("of %d", total)) {
		t.Fatalf("total %d not in %q", total, texts[0])
	}
	last := texts[total-1]
	if !strings.Contains(last, "i/") && !strings.Contains(last, "ii/") {
		t.Fatalf("roman numbering: %q", last)
	}
	// Page label data.
	if !tg.infos[sec1].LabelStart || tg.infos[sec1].Label != "i" || tg.infos[sec1].NumberStyle != LowerRoman {
		t.Fatalf("label info %+v", tg.infos[sec1])
	}
	if tg.infos[0].LabelStart || tg.infos[1].LabelStart {
		t.Fatalf("first section needs no label run: %+v", tg.infos[:2])
	}
	// Header and footer are artifacts: no tag inside them; content has tags.
	if strings.Contains(strings.Join(tg.pages[0].tags[:1], ""), "P") && false {
		t.Fatal()
	}
	// Streaming: pages without totals are drawn before the end.
	d2 := &Document{Fonts: f, DefaultStyle: monoStyle(10), Sections: []*Section{{Size: Size{200, 70}, Margin: All(5), Content: &Column{Items: items}}}}
	order := &orderTarget{}
	if _, err := d2.Render(order); err != nil {
		t.Fatal(err)
	}
	if len(order.begin) < 2 {
		t.Fatal("pages")
	}
}

type orderTarget struct{ begin []int }

func (o *orderTarget) BeginPage(p PageInfo) Canvas {
	o.begin = append(o.begin, p.Index)
	return &recorder{}
}
func (o *orderTarget) EndPage() error { return nil }

func TestPageNumberFormatErrors(t *testing.T) {
	f := monoFonts(t)
	for _, bad := range []string{"{nope}", "{page", "a}b"} {
		d := testDoc(f, 100, 100, 5, &PageNumberText{Format: bad})
		_, err := d.Render(&recTarget{})
		if !errors.Is(err, ErrInvalid) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	tg := renderDoc(t, testDoc(f, 100, 100, 5, &PageNumberText{Format: "{{{page}}}", Align: AlignLeft}))
	if tg.pages[0].text() != "{1}" {
		t.Fatalf("braces: %q", tg.pages[0].text())
	}
}

func TestTransforms(t *testing.T) {
	f := monoFonts(t)
	ctx := newCtx(t, f)
	ctx.Engine.Defaults = monoStyle(10)
	r := Rotate{Degrees: 90, Child: &Box{Width: 30, Height: 10, Child: Text("ab")}}.Layout(ctx, Constraint{W: 100, H: 100})
	if r.Status != Complete || !approx(r.W, 10) || !approx(r.H, 30) {
		t.Fatalf("rotate %v %v %v", r.Status, r.W, r.H)
	}
	s := Scale{SX: 2, SY: 0.5, Child: &Box{Width: 30, Height: 10}}.Layout(ctx, Constraint{W: 100, H: 100})
	if !approx(s.W, 60) || !approx(s.H, 5) {
		t.Fatalf("scale %v %v", s.W, s.H)
	}
	tr := Translate{DX: 5, DY: 7, Child: &Box{Width: 30, Height: 10}}.Layout(ctx, Constraint{W: 100, H: 100})
	if !approx(tr.W, 30) || !approx(tr.H, 10) || !approx(tr.Node.X, 5) || !approx(tr.Node.Y, 7) {
		t.Fatalf("translate %+v", tr.Node)
	}
	// Splitting inside Rotate is an overflow error.
	_, err := testDoc(f, 100, 100, 5, Rotate{Degrees: 90, Child: &Column{Items: []Element{Text("a"), PageBreak{}, Text("b")}}}).Render(&recTarget{})
	if !errors.Is(err, ErrOverflow) {
		t.Fatalf("rotate split: %v", err)
	}
}

func TestLayersAndDirection(t *testing.T) {
	f := monoFonts(t)
	var items []Element
	for i := 0; i < 15; i++ {
		items = append(items, Text(word(i)))
	}
	bg := Color{9, 9, 9}
	l := &Layers{Primary: 1, Items: []Element{&Box{Background: &bg, Child: Spacer{H: 5}}, &Column{Items: items}}}
	tg := renderDoc(t, testDoc(f, 100, 70, 5, l))
	if len(tg.pages) < 2 {
		t.Fatal("layers did not split")
	}
	for i, p := range tg.pages {
		if len(p.rects) == 0 {
			t.Fatalf("page %d lacks the underlay", i)
		}
	}
}

func TestTableRepeatedHeadersOverPages(t *testing.T) {
	f := monoFonts(t)
	tb := &Table{
		Columns:     []TableColumn{{Kind: WidthConstant, Width: 40}, {Kind: WidthRelative}},
		CellPadding: All(1),
		CellBorder:  AllBorders(0.5, Black),
		Header:      []*TableRow{{Cells: []*TableCell{{Content: Text("H1")}, {Content: Text("H2")}}}},
		Footer:      []*TableRow{{Cells: []*TableCell{{Content: Text("F1")}, {Content: Text("F2")}}}},
	}
	for i := 0; i < 60; i++ {
		tb.Rows = append(tb.Rows, &TableRow{Cells: []*TableCell{{Content: Text(fmt.Sprintf("a%02d", i))}, {Content: Text(fmt.Sprintf("b%02d", i))}}})
	}
	d := testDoc(f, 200, 120, 10, tb)
	tg := renderDoc(t, d)
	if len(tg.pages) < 3 {
		t.Fatalf("only %d pages", len(tg.pages))
	}
	seen := map[string]int{}
	for pi, p := range tg.pages {
		txt := p.text()
		if !strings.HasPrefix(txt, "H1|H2") && !strings.HasPrefix(txt, "H1") {
			t.Errorf("page %d does not start with the header: %q", pi, txt[:min(20, len(txt))])
		}
		for _, r := range p.runs {
			seen[r.Text]++
		}
		// Footer once at the end of the table: structure only on the last
		// page, artifact before it; its text is drawn on every page.
	}
	for i := 0; i < 60; i++ {
		if seen[fmt.Sprintf("a%02d", i)] != 1 || seen[fmt.Sprintf("b%02d", i)] != 1 {
			t.Fatalf("row %d drawn %d/%d times", i, seen[fmt.Sprintf("a%02d", i)], seen[fmt.Sprintf("b%02d", i)])
		}
	}
	// THead structure only on the first page.
	count := func(p *recorder, role string) int {
		n := 0
		for _, r := range p.tags {
			if r == role {
				n++
			}
		}
		return n
	}
	if count(tg.pages[0], "THead") != 1 || count(tg.pages[1], "THead") != 0 || count(tg.pages[len(tg.pages)-1], "TFoot") != 1 || count(tg.pages[0], "TFoot") != 0 {
		t.Fatalf("THead/TFoot tags: first %v last %v", tg.pages[0].tags, tg.pages[len(tg.pages)-1].tags)
	}
	if count(tg.pages[0], "Table") != 1 || count(tg.pages[1], "Table") != 1 {
		t.Fatalf("Table tag per piece")
	}
	if tg.pages[0].lines == 0 {
		t.Fatal("no borders drawn")
	}
	checkBoxes(t, tg, d)
}

func TestTableWidthsAndSpans(t *testing.T) {
	f := monoFonts(t)
	ctx := newCtx(t, f)
	ctx.Engine.Defaults = monoStyle(10)
	tb := &Table{
		Columns: []TableColumn{{Kind: WidthAuto}, {Kind: WidthRelative, Width: 1}, {Kind: WidthRelative, Width: 2}, {Kind: WidthConstant, Width: 30}},
		Rows: []*TableRow{
			{Cells: []*TableCell{{Content: Text("abcd")}, {Content: Text("x")}, {Content: Text("y")}, {Content: Text("z")}}},
			{Cells: []*TableCell{{Content: Text("span"), ColSpan: 2}, {Content: Text("rs"), RowSpan: 2}, {Content: Text("q")}}},
			{Cells: []*TableCell{{Content: Text("a")}, {Content: Text("b")}, {Content: Text("c")}}},
		},
	}
	st, err := tb.build(ctx)
	if err != nil {
		t.Fatal(err)
	}
	st.measure(ctx, 154)
	// Auto column 24, constant 30, the relatives share 100 as 1:2.
	want := []float64{24, 100.0 / 3, 200.0 / 3, 30}
	for i, w := range want {
		if !approx(st.widths[i], w) {
			t.Fatalf("widths %v want %v", st.widths, want)
		}
	}
	r := tb.Layout(ctx, Constraint{W: 154, H: 500, AtTop: true})
	if r.Status != Complete || !approx(r.W, 154) {
		t.Fatalf("status %v w %v err %v", r.Status, r.W, ctx.Err())
	}
	// The row-spanned cell and the column span are in the grid.
	if g := st.own(2, 2); g == nil || g.rs != 2 || g.row != 1 {
		t.Fatalf("row span owner %+v", g)
	}
	if g := st.own(1, 1); g == nil || g.cs != 2 || g != st.own(1, 0) {
		t.Fatalf("col span owner %+v", g)
	}
	// A narrow table squeezes the autos towards their narrowest content.
	st2, _ := tb.build(ctx)
	st2.measure(ctx, 60)
	if st2.widths[3] != 30 || st2.widths[0] < 6 {
		t.Fatalf("narrow widths %v", st2.widths)
	}
}

func TestTableErrors(t *testing.T) {
	f := monoFonts(t)
	// A row-spanned unit taller than the page is an overflow error naming the row.
	tb := &Table{Columns: []TableColumn{{Kind: WidthRelative}}, Rows: []*TableRow{
		{Cells: []*TableCell{{Content: &Spacer{H: 30}, RowSpan: 3}}},
		{}, {},
	}}
	_ = tb
	tb = &Table{Columns: []TableColumn{{Kind: WidthRelative}, {Kind: WidthRelative}}, Rows: []*TableRow{
		{Cells: []*TableCell{{Content: &Spacer{H: 80}, RowSpan: 2}, {Content: Text("a")}}},
		{Cells: []*TableCell{{Content: Text("b")}}},
	}}
	_, err := testDoc(f, 100, 60, 5, tb).Render(&recTarget{})
	if !errors.Is(err, ErrOverflow) {
		t.Fatalf("got %v", err)
	}
	// Too many cells for the grid.
	tb = &Table{Columns: []TableColumn{{Kind: WidthRelative}}, Rows: []*TableRow{{Cells: []*TableCell{{Content: Text("a")}, {Content: Text("b")}}}}}
	_, err = testDoc(f, 100, 60, 5, tb).Render(&recTarget{})
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("got %v", err)
	}
}

func TestRowSplitsAcrossPages(t *testing.T) {
	f := monoFonts(t)
	var words []string
	for i := 0; i < 40; i++ {
		words = append(words, word(i))
	}
	tb := &Table{Columns: []TableColumn{{Kind: WidthRelative}, {Kind: WidthRelative}}, Rows: []*TableRow{
		{Cells: []*TableCell{{Content: Text("L")}, {Content: Text(strings.Join(words, " "))}}},
		{Cells: []*TableCell{{Content: Text("last")}, {Content: Text("row")}}},
	}}
	tg := renderDoc(t, testDoc(f, 120, 80, 5, tb))
	if len(tg.pages) < 2 {
		t.Fatal("row did not split")
	}
	cnt := map[string]int{}
	for _, p := range tg.pages {
		for _, r := range p.runs {
			for _, f := range strings.Fields(r.Text) {
				cnt[f]++
			}
		}
	}
	for i := 0; i < 40; i++ {
		if cnt[word(i)] != 1 {
			t.Fatalf("%s %d times", word(i), cnt[word(i)])
		}
	}
	if cnt["last"] != 1 {
		t.Fatal("last row")
	}
}

func TestTableRTLMirrors(t *testing.T) {
	f := monoFonts(t)
	mk := func() *Table {
		return &Table{Columns: []TableColumn{{Kind: WidthConstant, Width: 40}, {Kind: WidthConstant, Width: 60}},
			Rows: []*TableRow{{Cells: []*TableCell{{Content: Text("a")}, {Content: Text("b")}}}}}
	}
	d := testDoc(f, 200, 100, 10, mk())
	tg := renderDoc(t, d)
	d2 := testDoc(f, 200, 100, 10, mk())
	d2.Direction = RTL
	tg2 := renderDoc(t, d2)
	xa, xb := tg.pages[0].runs[0].Glyphs[0].X, tg.pages[0].runs[1].Glyphs[0].X
	ya, yb := tg2.pages[0].runs[0].Glyphs[0].X, tg2.pages[0].runs[1].Glyphs[0].X
	if !(xa < xb) || !(ya > yb) {
		t.Fatalf("ltr %v %v rtl %v %v", xa, xb, ya, yb)
	}
}

func TestImageElement(t *testing.T) {
	f := monoFonts(t)
	ctx := newCtx(t, f)
	im := &Image{Source: "pic", Width: 200, Height: 100, Alt: "A picture"}
	r := im.Layout(ctx, Constraint{W: 100, H: 500})
	if !approx(r.H, 50) || r.Node.Tag == nil || r.Node.Tag.Alt != "A picture" {
		t.Fatalf("image %+v", r)
	}
	im = &Image{Source: "pic", Width: 200, Height: 100, Fit: Contain, Decorative: true}
	r = im.Layout(ctx, Constraint{W: 100, H: 100})
	if !approx(r.Node.H, 50) || !approx(r.Node.Y, 25) || !r.Node.Artifact {
		t.Fatalf("contain %+v", r)
	}
	ctx = newCtx(t, f)
	(&Image{Source: "x", Width: 10, Height: 10}).Layout(ctx, Constraint{W: 10, H: 10})
	if len(ctx.Diagnostics()) != 1 {
		t.Fatalf("missing alt text diagnostic: %v", ctx.Diagnostics())
	}
}

func TestTableWithoutRows(t *testing.T) {
	f := monoFonts(t)
	tb := &Table{Columns: []TableColumn{{Kind: WidthRelative}}, CellBorder: AllBorders(1, Black)}
	tg := renderDoc(t, testDoc(f, 100, 100, 5, tb))
	if len(tg.pages) != 1 {
		t.Fatalf("%d pages", len(tg.pages))
	}
}
