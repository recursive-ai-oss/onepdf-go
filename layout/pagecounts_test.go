package layout

import (
	"bytes"
	"strings"
	"testing"

	"recursiveai.org/go/onepdf"
)

// footerDoc is a three page document with a footer made of one element.
func footerDoc(t testing.TB, footer Element) *Document {
	d := testDoc(monoFonts(t), 200, 100, 0, &Column{Items: []Element{Text("a"), PageBreak{}, Text("b"), PageBreak{}, Text("c")}})
	d.Sections[0].Footer = footer
	return d
}

// runTexts lists the text of the glyph runs drawn on a page.
func runTexts(r *recorder) []string {
	var out []string
	for _, g := range r.runs {
		out = append(out, g.Text)
	}
	return out
}

func TestPageNumberTotalAndCurrent(t *testing.T) {
	d := footerDoc(t, &Row{Items: []RowItem{
		{Element: &PageNumber{Kind: CurrentPage}, Kind: WidthConstant, Width: 12},
		{Element: Text("of "), Kind: WidthConstant, Width: 18},
		{Element: &PageNumber{Kind: DocumentPages, ReservedDigits: 2}},
	}})
	tg := renderDoc(t, d)
	if len(tg.pages) != 3 {
		t.Fatalf("%d pages", len(tg.pages))
	}
	for i, p := range tg.pages {
		got := strings.Join(runTexts(p), "|")
		if !strings.HasSuffix(got, "of|3") || !strings.Contains(got, string(rune('1'+i))) {
			t.Errorf("page %d shows %q", i, got)
		}
	}
}

// A count is right-aligned in a box of its reserved digits, so the box, not
// the number, is what the row measures.
func TestPageNumberReservedBox(t *testing.T) {
	ctx := newCtx(t, monoFonts(t))
	ctx.page = PageInfo{Number: 1}
	for digits, want := range map[int]float64{0: 24, 1: 6, 3: 18} {
		r := (&PageNumber{Kind: DocumentPages, ReservedDigits: digits, Style: monoStyle(10)}).Layout(ctx, Constraint{W: Inf, H: Inf})
		if r.W != want {
			t.Errorf("%d reserved digits: width %g, want %g", digits, r.W, want)
		}
	}
}

// Without a deferred target the page that shows a count waits for the last
// page; with one it is drawn at once and the count is filled in at the end.
type deferTarget struct {
	recTarget
	counts    [2]int
	sections  []int
	deferred  int
	filledAt  int
	pagesSeen int
}

type deferCanvas struct {
	recorder
	t *deferTarget
}

func (c *deferCanvas) Deferred(key string, r Rect, paint func(cv Canvas, total int, sections []int)) {
	c.t.deferred++
	rec := &recorder{}
	paint(rec, 7, []int{5})
	c.t.recTarget.infos = append(c.t.recTarget.infos, PageInfo{Label: strings.Join(runTexts(rec), "")})
}

func (t *deferTarget) BeginPage(p PageInfo) Canvas {
	t.pagesSeen++
	return &deferCanvas{t: t}
}
func (t *deferTarget) EndPage() error { return nil }
func (t *deferTarget) SetCounts(total int, sections []int) error {
	t.counts = [2]int{total, len(sections)}
	t.filledAt = t.pagesSeen
	return nil
}

func TestDeferredCountsAreDrawnAtOnce(t *testing.T) {
	d := footerDoc(t, &PageNumberText{Format: "{page}/{total}"})
	tg := &deferTarget{}
	if _, err := d.Render(tg); err != nil {
		t.Fatal(err)
	}
	if tg.deferred != 3 || tg.counts != [2]int{3, 1} || tg.filledAt != 3 {
		t.Errorf("deferred %d, counts %v, filled after %d pages", tg.deferred, tg.counts, tg.filledAt)
	}
	// The drawing handed over shows the counts it is given: page 1 of 7.
	if got := tg.infos[0].Label; got != "1/7" {
		t.Errorf("deferred drawing %q", got)
	}
}

func TestPageCountsInPDFFormShared(t *testing.T) {
	d := footerDoc(t, &PageNumber{Kind: DocumentPages})
	var out bytes.Buffer
	if _, err := d.WritePDF(&out); err != nil {
		t.Fatal(err)
	}
	forms := strings.Count(out.String(), "/Subtype /Form") + strings.Count(out.String(), "/Subtype/Form")
	if forms != 1 {
		t.Errorf("%d forms for the count, want 1", forms)
	}
}

func TestInlinePageNumbersExactInOneLine(t *testing.T) {
	// "Page " + number + " of " + total: on one line the numbers are as wide as their digits.
	text := &TextBlock{Paragraph: Paragraph{Spans: []Span{
		{Text: "Page "}, {Inline: &InlineObject{Number: &PageNumberSlot{}}},
		{Text: " of "}, {Inline: &InlineObject{Number: &PageNumberSlot{Kind: DocumentPages}}},
	}}}
	d := footerDoc(t, text)
	tg := renderDoc(t, d)
	for i, p := range tg.pages {
		var xs []float64
		for _, g := range p.runs {
			if g.Text == string(rune('1'+i)) {
				xs = append(xs, g.Glyphs[0].X)
			}
		}
		if len(xs) == 0 || xs[0] != 30 {
			t.Errorf("page %d: the number is at %v, want x=30", i, xs)
		}
	}
	// " of " follows the one-digit number at once: 30 + 6.
	for _, g := range tg.pages[0].runs {
		if strings.HasPrefix(g.Text, "of") && g.Glyphs[0].X != 42 {
			t.Errorf("text after the number starts at %g, want 42", g.Glyphs[0].X)
		}
	}
}

func TestPageNumberLettersRepeat(t *testing.T) {
	for n, want := range map[int]string{1: "a", 26: "z", 27: "aa", 28: "bb", 53: "aaa"} {
		if got := formatPageNumber(n, LowerAlpha); got != want {
			t.Errorf("%d: %q, want %q", n, got, want)
		}
	}
	if got := formatPageNumber(28, UpperAlpha); got != "BB" {
		t.Errorf("upper: %q", got)
	}
}

func TestDynamicTextIsOneLine(t *testing.T) {
	// A text wider than its box is condensed, not wrapped, and noted.
	d := testDoc(monoFonts(t), 200, 100, 0, &Column{Items: []Element{
		&Box{Width: 30, Child: DynamicText{Make: func(PageInfo) string { return "a long dynamic text" }}},
	}})
	tg := &recTarget{}
	diags, err := d.Render(tg)
	if err != nil {
		t.Fatal(err)
	}
	if len(tg.pages[0].runs) != 1 {
		t.Errorf("%d runs: the text wrapped", len(tg.pages[0].runs))
	}
	found := false
	for _, x := range diags {
		found = found || strings.Contains(x.Message, "condensed")
	}
	if !found {
		t.Errorf("no note: %v", diags)
	}
	// In a slot with no width the sample sizes the line.
	ctx := newCtx(t, monoFonts(t))
	r := DynamicText{Make: func(PageInfo) string { return "wider than the sample" }, Sample: "0000", Style: monoStyle(10)}.Layout(ctx, Constraint{W: Inf, H: Inf})
	if r.W != 24 {
		t.Errorf("width %g, want 24 (the sample)", r.W)
	}
}

func TestContentsListing(t *testing.T) {
	var items []Element
	items = append(items, &TableOfContents{}, PageBreak{})
	items = append(items,
		Heading{Level: 1, Child: Text("One")},
		Heading{Level: 1, NoContents: true, Child: Text("Hidden")},
		Heading{Level: 2, ListedAs: "Two, short", Child: Text("Two, a very long heading")},
		&TocEntry{Title: "Entry", Level: 1, Child: Text("x")},
		Heading{Level: 4, Child: Text("Deep")},
		&Table{Columns: []TableColumn{{Kind: WidthConstant, Width: 50}}, Rows: []*TableRow{{Cells: []*TableCell{{Content: Heading{Level: 1, Child: Text("InCell")}}}}}},
	)
	d := testDoc(monoFonts(t), 300, 200, 0, &Column{Items: items})
	d.ResolveContents = true
	tg := renderDoc(t, d)
	var got []string
	for _, r := range tg.pages[0].runs {
		if !strings.HasPrefix(r.Text, ".") && len(r.Text) > 1 {
			got = append(got, r.Text)
		}
	}
	want := "One,Two, short,Entry"
	if !strings.HasPrefix(strings.Join(got, ","), want) || strings.Contains(strings.Join(got, ","), "Hidden") ||
		strings.Contains(strings.Join(got, ","), "Deep") || strings.Contains(strings.Join(got, ","), "InCell") {
		t.Errorf("contents %q, want %q only (levels 1 to 3, no hidden, deep or cell headings)", got, want)
	}
}

type famProvider map[string][]byte

func (p famProvider) FindFont(r onepdf.FontRequest) (*onepdf.Substitute, bool) {
	d, ok := p[strings.ToLower(r.Family)]
	return &onepdf.Substitute{Name: r.Family, Data: d}, ok
}

func TestFontsProviderAnswersOnce(t *testing.T) {
	data := fontData(t, "kit-serif.ttf")
	f := NewFonts()
	f.UseProvider(famProvider{"provided": data})
	a, err := f.resolve([]string{"Provided"}, 400, 5, false)
	if err != nil || len(a) != 1 || a[0].Family != "Provided" {
		t.Fatalf("resolve: %v %v", a, err)
	}
	b, _ := f.resolve([]string{"provided"}, 400, 5, false)
	if len(b) != 1 || b[0] != a[0] || len(f.faces) != 1 {
		t.Errorf("the provider was asked twice: %d faces", len(f.faces))
	}
	// A family the provider does not have falls back as before and registers nothing.
	if c, err := f.resolve([]string{"unknown"}, 400, 5, false); err != nil || c[0] != a[0] || len(f.faces) != 1 {
		t.Errorf("unknown family: %v %v, %d faces", c, err, len(f.faces))
	}
}

func TestInlinePictureAltIsText(t *testing.T) {
	obj := &InlineObject{Width: 8, Height: 8, Alt: "Company logo", AltAsText: true, Paint: func(Canvas, Rect) {}}
	d := footerDoc(t, &TextBlock{Paragraph: Paragraph{Spans: []Span{{Text: "AB"}, {Inline: obj}}}})
	tg := renderDoc(t, d)
	found := false
	for _, g := range tg.pages[0].runs {
		found = found || g.Text == "Company logo"
	}
	if !found {
		t.Errorf("no run with the alternate text: %v", runTexts(tg.pages[0]))
	}
}
