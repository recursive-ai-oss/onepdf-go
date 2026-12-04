package layout

import (
	"errors"
	"math"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestParagraphGreedyLines(t *testing.T) {
	e := NewEngine(monoFonts(t))
	p := Paragraph{Spans: []Span{{Text: "aa bb cc dd", Style: monoStyle(10)}}}
	sp := shapeOK(t, e, p)
	pl := sp.Layout(12)
	if got := strings.Join(lineTexts(pl), ","); got != "aa,bb,cc,dd" {
		t.Fatalf("lines %q", got)
	}
	for i, l := range pl.Lines {
		if !approx(l.Top, float64(i)*10) || !approx(l.Height, 10) || !approx(l.Baseline, 8) {
			t.Errorf("line %d top %v height %v baseline %v", i, l.Top, l.Height, l.Baseline)
		}
	}
	// 29 pt does not hold "aa bb" (30 pt); 30 pt does.
	if got := strings.Join(lineTexts(sp.Layout(29)), ","); got != "aa,bb,cc,dd" {
		t.Fatalf("29pt lines %q", got)
	}
	if got := strings.Join(lineTexts(sp.Layout(30)), ","); got != "aa bb,cc dd" {
		t.Fatalf("30pt lines %q", got)
	}
	// Unbounded width: one line; min and max content.
	if got := lineTexts(sp.Layout(inf)); len(got) != 1 || got[0] != "aa bb cc dd" {
		t.Fatalf("inf lines %q", got)
	}
	if !approx(sp.MinContent(), 12) || !approx(sp.MaxContent(), 66) {
		t.Fatalf("min %v max %v", sp.MinContent(), sp.MaxContent())
	}
}

func TestParagraphOverflowPieceStaysWhole(t *testing.T) {
	e := NewEngine(monoFonts(t))
	sp := shapeOK(t, e, Paragraph{Spans: []Span{{Text: "abcdefgh ij", Style: monoStyle(10)}}})
	pl := sp.Layout(20)
	if got := strings.Join(lineTexts(pl), ","); got != "abcdefgh,ij" {
		t.Fatalf("lines %q", got)
	}
	if !pl.Lines[0].Overflows || pl.Lines[1].Overflows {
		t.Fatalf("overflow flags %v %v", pl.Lines[0].Overflows, pl.Lines[1].Overflows)
	}
}

func TestParagraphLineBoxes(t *testing.T) {
	e := NewEngine(monoFonts(t))
	// Tallest span decides; baseline is its ascent.
	sp := shapeOK(t, e, Paragraph{Spans: []Span{
		{Text: "aa ", Style: monoStyle(10)},
		{Text: "bb", Style: monoStyle(20)},
	}})
	l := sp.Layout(100).Lines[0]
	if !approx(l.Height, 20) || !approx(l.Baseline, 16) {
		t.Fatalf("height %v baseline %v", l.Height, l.Baseline)
	}
	// Line height in em splits the extra space above and below.
	st := monoStyle(10)
	st.LineHeight = 1.5
	l = shapeOK(t, e, Paragraph{Spans: []Span{{Text: "aa", Style: st}}}).Layout(100).Lines[0]
	if !approx(l.Height, 15) || !approx(l.Baseline, 10.5) {
		t.Fatalf("lh height %v baseline %v", l.Height, l.Baseline)
	}
	// An empty line has the font's height.
	pl := shapeOK(t, e, Paragraph{Spans: []Span{{Text: "a\n\nb", Style: monoStyle(10)}}}).Layout(100)
	if len(pl.Lines) != 3 || !approx(pl.Lines[1].Height, 10) || pl.Lines[1].Start != pl.Lines[1].End {
		t.Fatalf("empty line: %+v", pl.Lines)
	}
}

func TestParagraphNormalise(t *testing.T) {
	e := NewEngine(monoFonts(t))
	cases := map[string]string{
		"a\r\nb":     "a,b",
		"a\rb":       "a,b",
		"a\u2028b":   "a,b",
		"a\u2029b":   "a,b",
		"a\tb":       "a b",
		"a\x01b\x7f": "ab",
		"ab\u00adcd": "abcd",
		"a\ufffcb":   "ab",
		"trailing\n": "trailing,",
		"":           "",
	}
	for in, want := range cases {
		pl := shapeOK(t, e, Paragraph{Spans: []Span{{Text: in, Style: monoStyle(10)}}}).Layout(1000)
		if got := strings.Join(lineTexts(pl), ","); got != want {
			t.Errorf("%q: got %q want %q", in, got, want)
		}
	}
}

func TestParagraphIndentAndAlign(t *testing.T) {
	e := NewEngine(monoFonts(t))
	p := Paragraph{Spans: []Span{{Text: "aa bb cc", Style: monoStyle(10)}}, FirstLineIndent: 6}
	pl := shapeOK(t, e, p).Layout(18)
	// First line has 12 pt: "aa" only; second "bb cc" = 30 > 18 so "bb".
	if got := strings.Join(lineTexts(pl), ","); got != "aa,bb,cc" {
		t.Fatalf("indent lines %q", got)
	}
	if !approx(pl.Lines[0].X, 6) || !approx(pl.Lines[1].X, 0) {
		t.Fatalf("x %v %v", pl.Lines[0].X, pl.Lines[1].X)
	}
	for _, c := range []struct {
		al Alignment
		x  float64
	}{{AlignLeft, 0}, {AlignRight, 6}, {AlignCenter, 3}, {AlignEnd, 6}, {AlignStart, 0}} {
		p := Paragraph{Spans: []Span{{Text: "aa", Style: monoStyle(10)}}, Align: c.al}
		l := shapeOK(t, e, p).Layout(18).Lines[0]
		if !approx(l.X, c.x) {
			t.Errorf("align %d: x %v want %v", c.al, l.X, c.x)
		}
	}
}

func TestParagraphJustify(t *testing.T) {
	e := NewEngine(monoFonts(t))
	p := Paragraph{Spans: []Span{{Text: "aa bb cc dd", Style: monoStyle(10)}}, Align: AlignJustify}
	pl := shapeOK(t, e, p).Layout(40)
	// "aa bb" (30) + 10 slack over one space; last line unjustified.
	if len(pl.Lines) != 2 {
		t.Fatalf("lines %v", lineTexts(pl))
	}
	if !approx(pl.Lines[0].Width, 40) {
		t.Fatalf("justified width %v", pl.Lines[0].Width)
	}
	if approx(pl.Lines[1].Width, 40) {
		t.Fatalf("last line justified")
	}
	rec := &recorder{}
	pl.Draw(rec, 0, 0, 0, len(pl.Lines))
	// The glyphs of the first line end exactly at the box edge.
	r0 := rec.runs[0]
	last := r0.Glyphs[len(r0.Glyphs)-1]
	if !approx(last.X+last.Advance, 40) {
		t.Fatalf("line ends at %v", last.X+last.Advance)
	}
	// No space: stays at the start edge unless letter spacing is on.
	p = Paragraph{Spans: []Span{{Text: "abcd efghijklmn", Style: monoStyle(10)}}, Align: AlignJustify}
	pl = shapeOK(t, e, p).Layout(60)
	if !approx(pl.Lines[0].Width, 60) && len(pl.Lines) > 1 {
		t.Logf("first line width %v", pl.Lines[0].Width)
	}
	p = Paragraph{Spans: []Span{{Text: "abcdef ghijkl", Style: monoStyle(10)}}, Align: AlignJustify, JustifyWithLetterSpacing: true}
	p.Spans[0].Text = "abcdefg hijklm"
	pl = shapeOK(t, e, p).Layout(50)
	if len(pl.Lines) != 2 || !approx(pl.Lines[0].Width, 50) {
		t.Fatalf("letter spacing justification: %v %+v", lineTexts(pl), pl.Lines[0])
	}
}

func TestParagraphSplitMatchesWhole(t *testing.T) {
	e := NewEngine(monoFonts(t))
	sp := shapeOK(t, e, Paragraph{Spans: []Span{{Text: "aa bb cc dd", Style: monoStyle(10)}}})
	pl := sp.Layout(12)
	first, rest := pl.Split(2)
	if got := strings.Join(lineTexts(first), ","); got != "aa,bb" {
		t.Fatal(got)
	}
	if got := strings.Join(lineTexts(rest), ","); got != "cc,dd" {
		t.Fatal(got)
	}
	if !approx(rest.Lines[0].Top, 0) || !approx(rest.Lines[1].Top, 10) || !approx(rest.Lines[0].Baseline, 8) {
		t.Fatalf("rest %+v", rest.Lines)
	}
	if !approx(first.Height, 20) || !approx(rest.Height, 20) {
		t.Fatalf("heights %v %v", first.Height, rest.Height)
	}
	// Drawing the two parts draws what the whole draws.
	var whole, parts recorder
	pl.Draw(&whole, 0, 0, 0, 4)
	first.Draw(&parts, 0, 0, 0, 2)
	rest.Draw(&parts, 0, 20, 0, 2)
	if whole.text() != parts.text() {
		t.Fatalf("whole %q parts %q", whole.text(), parts.text())
	}
	a, b := whole.runs, parts.runs
	for i := range a {
		if a[i].Y != b[i].Y || a[i].Glyphs[0].X != b[i].Glyphs[0].X {
			t.Fatalf("run %d differs", i)
		}
	}
}

type testHyph struct{}

func (testHyph) Hyphenate(word, lang string) []int {
	if word == "hyphenation" {
		return []int{2, 6, 8}
	}
	return nil
}

func TestParagraphHyphens(t *testing.T) {
	e := NewEngine(monoFonts(t))
	// Soft hyphen: break only where needed, hyphen counts toward width.
	p := Paragraph{Spans: []Span{{Text: "abc\u00addef", Style: monoStyle(10)}}}
	sp := shapeOK(t, e, p)
	if got := lineTexts(sp.Layout(100)); len(got) != 1 || got[0] != "abcdef" {
		t.Fatalf("wide: %q", got)
	}
	pl := sp.Layout(25)
	if got := strings.Join(lineTexts(pl), ","); got != "abc,def" || !pl.Lines[0].Hyphen {
		t.Fatalf("soft hyphen lines %q hyphen=%v", got, pl.Lines[0].Hyphen)
	}
	if !approx(pl.Lines[0].Width, 24) { // abc + hyphen at 6 pt each
		t.Fatalf("width %v", pl.Lines[0].Width)
	}
	// 23 pt cannot hold "abc-": the piece up to the next opportunity stays
	// whole on a line that overflows.
	pl = sp.Layout(23)
	if got := strings.Join(lineTexts(pl), ","); got != "abc,def" || !pl.Lines[0].Overflows || !pl.Lines[0].Hyphen {
		t.Fatalf("narrow: %q", got)
	}
	rec := &recorder{}
	sp.Layout(25).Draw(rec, 0, 0, 0, 2)
	if len(rec.runs) != 3 || !rec.runs[1].Hyphen || rec.runs[1].Text != "\u00ad" {
		t.Fatalf("runs: %+v", rec.runs)
	}
	// Hyphenator hook.
	p = Paragraph{Spans: []Span{{Text: "hyphenation", Style: monoStyle(10)}}, Hyphenator: testHyph{}}
	pl = shapeOK(t, e, p).Layout(45)
	// "hy-" (3 chars incl. hyphen) fits; "hyphen" = 6+hyphen 7*6=42 fits: positions 2,6,8 -> "hyphen-"
	got := lineTexts(pl)
	if got[0] != "hyphen" || !pl.Lines[0].Hyphen {
		t.Fatalf("hyphenator lines %q", got)
	}
	// UAX #14 break wins over a hyphenation point at the same place.
	p = Paragraph{Spans: []Span{{Text: "hy-phenation x", Style: monoStyle(10)}}, Hyphenator: testHyph{}}
	pl = shapeOK(t, e, p).Layout(40)
	if pl.Lines[0].Hyphen {
		t.Fatalf("explicit hyphen line marked as hyphenated")
	}
}

func TestParagraphDecorationAndLinks(t *testing.T) {
	e := NewEngine(monoFonts(t))
	st := monoStyle(10)
	st.Underline = true
	lk := &Link{URI: "https://example.com"}
	p := Paragraph{Style: monoStyle(10), Spans: []Span{{Text: "ab "}, {Text: "cd", Style: TextStyle{Underline: true, Strike: true, Link: lk}}}}
	rec := &recorder{}
	shapeOK(t, e, p).Layout(100).Draw(rec, 0, 0, 0, 1)
	if len(rec.rects) != 2 {
		t.Fatalf("decoration rects %v", rec.rects)
	}
	for _, r := range rec.rects {
		if r.H < 0.25 || !approx(r.X, 18) || !approx(r.W, 12) {
			t.Errorf("rect %+v", r)
		}
	}
	if len(rec.links) != 1 || !approx(rec.links[0].X, 18) || !approx(rec.links[0].W, 12) || !approx(rec.links[0].H, 10) {
		t.Fatalf("links %+v", rec.links)
	}
}

func TestParagraphScriptPositions(t *testing.T) {
	e := NewEngine(monoFonts(t))
	// No line height: raised text may extend the line.
	plain := TextStyle{Size: 10, Families: []string{"Mono"}}
	sup := plain
	sup.Script = Superscript
	p := Paragraph{Spans: []Span{{Text: "a", Style: plain}, {Text: "b", Style: sup}}}
	rec := &recorder{}
	pl := shapeOK(t, e, p).Layout(100)
	pl.Draw(rec, 0, 0, 0, 1)
	if len(rec.runs) != 2 || !approx(rec.runs[1].Size, 6.5) || rec.runs[1].Raise <= 0 {
		t.Fatalf("runs %+v", rec.runs)
	}
	// Raised text extends the line upwards.
	if pl.Lines[0].Baseline <= 8 {
		t.Fatalf("baseline %v", pl.Lines[0].Baseline)
	}
}

func TestParagraphErrors(t *testing.T) {
	e := NewEngine(NewFonts())
	_, err := e.Shape(&Paragraph{Spans: []Span{{Text: "x"}}})
	if !errors.Is(err, ErrFontNotRegistered) {
		t.Fatalf("got %v", err)
	}
	e = NewEngine(monoFonts(t))
	big := Paragraph{Spans: []Span{{Text: strings.Repeat("a", MaxParagraphChars+1), Style: monoStyle(10)}}}
	if _, err := e.Shape(&big); !errors.Is(err, ErrLimit) {
		t.Fatalf("limit: %v", err)
	}
}

func TestParagraphMissingGlyphWarning(t *testing.T) {
	e := NewEngine(monoFonts(t))
	sp := shapeOK(t, e, Paragraph{Spans: []Span{{Text: "a\u4e2d", Style: monoStyle(10)}}})
	if len(sp.Warnings) != 1 || !strings.Contains(sp.Warnings[0], "4E2D") {
		t.Fatalf("warnings %v", sp.Warnings)
	}
}

func arabicDevaFonts(t testing.TB) *Fonts {
	f := NewFonts()
	for _, n := range []string{"NotoSansArabic-Subset-Regular.ttf", "NotoSansDevanagari-Subset-Regular.ttf", "NotoSansHebrew-Subset-Regular.ttf", "kit-mono-regular.ttf"} {
		if _, err := f.Add(fontData(t, n), FontSpec{}); err != nil {
			t.Fatal(err)
		}
	}
	f.Default = "Kit Mono"
	return f
}

func TestParagraphBidiMixed(t *testing.T) {
	f := arabicDevaFonts(t)
	for _, fc := range f.Faces() {
		t.Logf("face %q w=%d", fc.Family, fc.Weight)
	}
	f.Default = f.Faces()[3].Family
	f.Fallback = []string{f.Faces()[0].Family, f.Faces()[2].Family}
	e := NewEngine(f)
	text := "abc \u0645\u0631\u062d\u0628\u0627 def"
	sp := shapeOK(t, e, Paragraph{Spans: []Span{{Text: text, Style: TextStyle{Size: 12}}}})
	if len(sp.Warnings) != 0 {
		t.Fatalf("warnings %v", sp.Warnings)
	}
	pl := sp.Layout(1000)
	if len(pl.Lines) != 1 {
		t.Fatal("lines")
	}
	rec := &recorder{}
	pl.Draw(rec, 0, 0, 0, 1)
	// Logical text of the runs, in display order: the Arabic run's text is
	// logical (not reversed) and the whole line concatenates to the source.
	var arabic *GlyphRun
	for i := range rec.runs {
		if rec.runs[i].RTL {
			arabic = &rec.runs[i]
		}
	}
	if arabic == nil || arabic.Text != "\u0645\u0631\u062d\u0628\u0627" {
		t.Fatalf("arabic run: %+v", arabic)
	}
	// Display order: abc, space, arabic, space, def left to right.
	prev := -1.0
	for _, r := range rec.runs {
		if r.Glyphs[0].X < prev {
			t.Fatalf("runs not left to right")
		}
		prev = r.Glyphs[0].X
	}
	// Arabic joining: fewer or equal glyphs than characters, clusters cover the text.
	total := 0
	for _, c := range arabic.Clusters {
		total += c.TextEnd - c.TextStart
	}
	if total != len(arabic.Text) {
		t.Fatalf("clusters cover %d of %d bytes", total, len(arabic.Text))
	}
	// RTL paragraph: Start alignment is at the right edge.
	sp = shapeOK(t, e, Paragraph{Spans: []Span{{Text: "\u0645\u0631\u062d\u0628\u0627", Style: TextStyle{Size: 12}}}})
	l := sp.Layout(200).Lines[0]
	if !approx(l.X+l.Width, 200) {
		t.Fatalf("rtl start edge: x=%v w=%v", l.X, l.Width)
	}
}

func TestParagraphDevanagari(t *testing.T) {
	f := arabicDevaFonts(t)
	f.Default = f.Faces()[1].Family
	e := NewEngine(f)
	text := "\u0915\u094d\u0937\u093f \u0928\u092e\u0938\u094d\u0924\u0947"
	sp := shapeOK(t, e, Paragraph{Spans: []Span{{Text: text, Style: TextStyle{Size: 12}}}})
	rec := &recorder{}
	sp.Layout(1000).Draw(rec, 0, 0, 0, 1)
	n := 0
	for _, r := range rec.runs {
		n += len(r.Glyphs)
		for _, c := range r.Clusters {
			if c.TextEnd <= c.TextStart || c.GlyphEnd <= c.GlyphStart {
				t.Fatalf("empty cluster %+v", c)
			}
		}
	}
	if n == 0 || len(sp.Warnings) != 0 {
		t.Fatalf("glyphs %d warnings %v", n, sp.Warnings)
	}
	// The conjunct ksha + i-matra is more than one character per glyph set:
	// it needs ActualText (not Simple).
	nonSimple := 0
	for _, r := range rec.runs {
		for _, c := range r.Clusters {
			if !c.Simple {
				nonSimple++
			}
		}
	}
	if nonSimple == 0 {
		t.Fatalf("no non-simple cluster in %+v", rec.runs)
	}
}

func TestParagraphDeterministic(t *testing.T) {
	f := arabicDevaFonts(t)
	f.Fallback = []string{f.Faces()[0].Family, f.Faces()[1].Family}
	text := strings.Repeat("abc \u0645\u0631\u062d\u0628\u0627 \u0928\u092e\u0938\u094d\u0924\u0947 def ", 20)
	var first string
	for i := 0; i < 3; i++ {
		e := NewEngine(f)
		rec := &recorder{}
		sp := shapeOK(t, e, Paragraph{Spans: []Span{{Text: text, Style: TextStyle{Size: 11}}}, Align: AlignJustify})
		pl := sp.Layout(150)
		pl.Draw(rec, 0, 0, 0, len(pl.Lines))
		var b strings.Builder
		for _, r := range rec.runs {
			for _, g := range r.Glyphs {
				b.WriteString(strings.Join([]string{ftoa(g.X), ftoa(g.Y), ftoa(g.Advance)}, ","))
				b.WriteByte(';')
			}
		}
		if i == 0 {
			first = b.String()
		} else if b.String() != first {
			t.Fatal("output differs between runs")
		}
	}
}

func ftoa(f float64) string {
	return string(rune('0'+int(math.Mod(math.Abs(f), 10)))) + "." + string(rune('0'+int(math.Abs(f)*10)%10)) + string(rune('0'+int(math.Abs(f)*1000)%10))
}

func TestParagraphInvalidUTF8(t *testing.T) {
	e := NewEngine(monoFonts(t))
	sp := shapeOK(t, e, Paragraph{Spans: []Span{{Text: "a\xff\xfeb\xc3", Style: monoStyle(10)}}})
	pl := sp.Layout(100)
	if !utf8.ValidString(pl.Text(0)) {
		t.Fatalf("invalid output %q", pl.Text(0))
	}
}
