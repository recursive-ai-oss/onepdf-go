package layout

import (
	"errors"
	"math"
	"math/rand"
	"testing"
	"unicode/utf8"
)

// fuzzTree builds an element tree from fuzz bytes: the first bytes seed the
// shape, the rest is hostile text.
func fuzzTree(r *rand.Rand, text string, depth int) Element {
	pick := r.Intn(28)
	if depth <= 0 {
		pick = 0
	}
	sub := func() string {
		if len(text) == 0 {
			return ""
		}
		a := r.Intn(len(text) + 1)
		b := a + r.Intn(len(text)-a+1)
		for a > 0 && a < len(text) && !utf8.RuneStart(text[a]) {
			a--
		}
		for b < len(text) && !utf8.RuneStart(text[b]) {
			b++
		}
		return text[a:b]
	}
	switch pick {
	case 0, 1, 2:
		st := TextStyle{Size: float64(r.Intn(30)), Underline: r.Intn(4) == 0, Script: ScriptPosition(r.Intn(3)), LetterSpacing: float64(r.Intn(3))}
		return &TextBlock{Paragraph: Paragraph{Spans: []Span{{Text: sub(), Style: st}, {Text: sub()}}, Align: Alignment(r.Intn(6)),
			Direction: Direction(r.Intn(3)), FirstLineIndent: float64(r.Intn(40)), JustifyWithLetterSpacing: r.Intn(2) == 0}}
	case 3:
		c := &Column{Spacing: float64(r.Intn(8))}
		for i := 0; i < r.Intn(5); i++ {
			c.Items = append(c.Items, fuzzTree(r, text, depth-1))
		}
		return c
	case 4:
		row := &Row{Spacing: float64(r.Intn(5))}
		for i := 0; i < r.Intn(4); i++ {
			row.Items = append(row.Items, RowItem{Element: fuzzTree(r, text, depth-1), Kind: WidthKind(r.Intn(3)), Width: float64(r.Intn(80))})
		}
		return row
	case 5:
		return &Box{Padding: All(float64(r.Intn(8))), Margin: All(float64(r.Intn(8))), Border: AllBorders(float64(r.Intn(3)), Black),
			Width: float64(r.Intn(2) * r.Intn(150)), MaxHeight: float64(r.Intn(2) * r.Intn(100)), AspectRatio: float64(r.Intn(2)) * r.Float64() * 3,
			AlignH: HAlign(r.Intn(6)), AlignV: VAlign(r.Intn(3)), Radius: float64(r.Intn(5)), Child: fuzzTree(r, text, depth-1)}
	case 6:
		return KeepTogether{fuzzTree(r, text, depth-1)}
	case 7:
		return Heading{Level: r.Intn(9), Child: fuzzTree(r, text, depth-1)}
	case 8:
		l := &List{Numbered: r.Intn(2) == 0, Style: NumberStyle(r.Intn(5)), Start: r.Intn(40) - 5}
		for i := 0; i < r.Intn(4); i++ {
			l.Items = append(l.Items, ListItem{Content: fuzzTree(r, text, depth-1)})
		}
		return l
	case 9:
		t := &Table{CellPadding: All(float64(r.Intn(4))), CellBorder: AllBorders(float64(r.Intn(3)), Black), MeasuredRows: r.Intn(3)}
		nc := 1 + r.Intn(4)
		for i := 0; i < nc; i++ {
			t.Columns = append(t.Columns, TableColumn{Kind: WidthKind(r.Intn(3)), Width: float64(r.Intn(60))})
		}
		mk := func() []*TableRow {
			var rows []*TableRow
			for i := 0; i < r.Intn(6); i++ {
				row := &TableRow{KeepTogether: r.Intn(3) == 0}
				for c := 0; c < r.Intn(nc+1); c++ {
					row.Cells = append(row.Cells, &TableCell{Content: fuzzTree(r, text, depth-1), ColSpan: r.Intn(3), RowSpan: r.Intn(3), VAlign: VAlign(r.Intn(3)), Header: r.Intn(5) == 0})
				}
				rows = append(rows, row)
			}
			return rows
		}
		hd, ft := mk(), mk()
		t.Header, t.Rows, t.Footer = hd[:min(len(hd), r.Intn(3))], mk(), ft[:min(len(ft), r.Intn(2))]
		return t
	case 10:
		return Rotate{Degrees: float64(r.Intn(360)), Child: fuzzTree(r, text, depth-1)}
	case 11:
		return Scale{SX: float64(r.Intn(5)) - 1, SY: float64(r.Intn(3)), Child: fuzzTree(r, text, depth-1)}
	case 12:
		return &Layers{Items: []Element{fuzzTree(r, text, depth-1), fuzzTree(r, text, depth-1)}, Primary: r.Intn(3)}
	case 13:
		mc := &MultiColumn{Count: r.Intn(5), Gap: float64(r.Intn(20)), Spacing: float64(r.Intn(4)), Sequential: r.Intn(2) == 0, RuleWidth: float64(r.Intn(2))}
		for i := 0; i < r.Intn(4); i++ {
			mc.Items = append(mc.Items, fuzzTree(r, text, depth-1))
			if r.Intn(4) == 0 {
				mc.Items = append(mc.Items, ColumnBreak{})
			}
		}
		return mc
	case 14:
		return ShowIf{Cond: func(p PageInfo) bool { return p.Index%2 == 0 }, Child: fuzzTree(r, text, depth-1)}
	case 15:
		return Shrink{Child: fuzzTree(r, text, depth-1)}
	case 16:
		return ScaleToFit{Child: fuzzTree(r, text, depth-1), MinScale: r.Float64() * 0.5}
	case 17:
		return Unconstrained{Child: fuzzTree(r, text, depth-1), Space: UnconstrainedSpace(r.Intn(2))}
	case 18:
		return &Barcode{Symbology: Symbology(r.Intn(8)), Value: sub(), ModuleSize: float64(r.Intn(3)), HumanReadable: r.Intn(2) == 0}
	case 19:
		st := DefaultKnuthPlass()
		st.Looseness = r.Intn(3) - 1
		st.PreTolerance = r.Intn(300) - 50
		return &TextBlock{Paragraph: Paragraph{Spans: []Span{{Text: sub()}, {Text: sub() + "-\u00ad" + sub()}}, Align: Alignment(r.Intn(6)),
			Breaking: BreakKnuthPlass, KnuthPlass: &st, FirstLineIndent: float64(r.Intn(20))}}
	case 20:
		return &Bookmark{Title: sub(), Level: r.Intn(4), Child: fuzzTree(r, text, depth-1)}
	case 21:
		return Anchor{Name: sub(), Child: Linked{Link: Link{Anchor: sub()}, Child: fuzzTree(r, text, depth-1)}}
	case 22:
		g := &Gradient{Kind: GradientKind(r.Intn(2)), Angle: float64(r.Intn(360)), Stops: []GradientStop{{Pos: 0, Color: Black}, {Pos: 1, Color: Color{255, 255, 255}}}}
		return &Box{Gradient: g, Padding: All(2), Child: fuzzTree(r, text, depth-1)}
	case 23:
		return &PageNumber{Kind: PageNumberKind(r.Intn(3)), ReservedDigits: r.Intn(7) - 1, Align: Alignment(r.Intn(6)), Style: TextStyle{Size: float64(r.Intn(20))}}
	case 24:
		return &TocEntry{Title: sub(), Level: r.Intn(7) - 1, Child: fuzzTree(r, text, depth-1)}
	case 25:
		return DynamicText{Make: func(p PageInfo) string { return sub() + "x" }, Sample: sub(), Align: Alignment(r.Intn(6))}
	case 26:
		return &TextBlock{Paragraph: Paragraph{Spans: []Span{{Text: sub()}, {Inline: &InlineObject{Number: &PageNumberSlot{Kind: PageNumberKind(r.Intn(3)), ReservedDigits: r.Intn(6) - 1}}},
			{Text: sub()}, {Inline: &InlineObject{Width: float64(r.Intn(30)), Height: float64(r.Intn(30)), Alt: sub(), AltAsText: true}}}, Align: Alignment(r.Intn(6))}}
	default:
		if r.Intn(2) == 0 {
			return PageBreak{}
		}
		return EnsureSpace{Height: float64(r.Intn(300)), Child: Spacer{H: float64(r.Intn(100))}}
	}
}

func FuzzLayout(f *testing.F) {
	f.Add([]byte("\x01\x02\x03\x04\x05\x06\x07\x08hello world, this is a test"))
	f.Add([]byte("\x09\x00\x00\x00\x00\x00\x00\x00abc \u0645\u0631\u062d\u0628\u0627 \u0928\u092e\u0938\u094d\u0924\u0947\n\n\xff\xfe\u00ad"))
	f.Add([]byte("\x11\x22\x33\x44\x55\x66\x77\x88\r\n\t\x00\u202e\u2066 x\u200d\u200c"))
	fonts := NewFonts()
	for _, n := range []string{"kit-mono-regular.ttf", "NotoSansArabic-Subset-Regular.ttf", "NotoSansDevanagari-Subset-Regular.ttf"} {
		if _, err := fonts.Add(fontData(f, n), FontSpec{}); err != nil {
			f.Fatal(err)
		}
	}
	fonts.Default = fonts.Faces()[0].Family
	fonts.Fallback = []string{fonts.Faces()[1].Family, fonts.Faces()[2].Family}
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) < 8 {
			return
		}
		var seed int64
		for _, b := range data[:8] {
			seed = seed<<8 | int64(b)
		}
		text := string(data[8:])
		if len(text) > 3000 {
			text = text[:3000]
		}
		build := func() *Document {
			r := rand.New(rand.NewSource(seed))
			return &Document{Fonts: fonts, DefaultStyle: TextStyle{Size: 10}, Direction: Direction(r.Intn(3)),
				Options:  Options{MaxPages: 60, MaxDepth: 32},
				Sections: []*Section{{Size: Size{200, 250}, Margin: All(10), Content: fuzzTree(r, text, 4), Header: Text("h"), Footer: &PageNumberText{Format: "{page}/{total}"}}}}
		}
		run := func() ([]string, error) {
			tg := &recTarget{}
			_, err := build().Render(tg)
			var sig []string
			for _, p := range tg.pages {
				for _, r := range p.runs {
					sig = append(sig, r.Text)
					for _, g := range r.Glyphs {
						if math.IsNaN(g.X) || math.IsInf(g.X, 0) || math.IsNaN(g.Advance) {
							t.Fatalf("bad glyph position %+v", g)
						}
					}
				}
				for _, rc := range p.rects {
					if math.IsNaN(rc.X) || math.IsNaN(rc.W) || math.IsNaN(rc.H) || math.IsNaN(rc.Y) {
						t.Fatalf("bad rect %+v", rc)
					}
				}
				if p.depth != 0 || p.bal != 0 {
					t.Fatalf("unbalanced page")
				}
			}
			return sig, err
		}
		a, err1 := run()
		b, err2 := run()
		if (err1 == nil) != (err2 == nil) || len(a) != len(b) {
			t.Fatalf("not deterministic: %v / %v", err1, err2)
		}
		for i := range a {
			if a[i] != b[i] {
				t.Fatal("not deterministic: text differs")
			}
		}
		if err1 != nil && !errors.Is(err1, ErrOverflow) && !errors.Is(err1, ErrLimit) && !errors.Is(err1, ErrInvalid) && !errors.Is(err1, ErrNoProgress) && !errors.Is(err1, ErrFontNotRegistered) {
			t.Fatalf("unclassified error %v", err1)
		}
	})
}

// FuzzImageSize reads the header of a hostile image: it must not panic and
// must answer the same twice.
func FuzzImageSize(f *testing.F) {
	f.Add([]byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x10\x00\x00\x00\x08\x08\x02\x00\x00\x00"))
	f.Add([]byte("\xff\xd8\xff\xc0\x00\x11\x08\x00\x10\x00\x20\x03\x01\x11\x00\x02\x11\x01\x03\x11\x01"))
	f.Add([]byte("\xff\xd8\xff\xe0\x00\x02\xff\xff\xff"))
	f.Fuzz(func(t *testing.T, data []byte) {
		w1, h1, e1 := ImageSize(data)
		w2, h2, e2 := ImageSize(data)
		if w1 != w2 || h1 != h2 || (e1 == nil) != (e2 == nil) {
			t.Fatal("not deterministic")
		}
		if e1 == nil && (w1 <= 0 || h1 <= 0 || w1 > 1<<30 || h1 > 1<<30) {
			t.Fatalf("size %d x %d", w1, h1)
		}
	})
}
