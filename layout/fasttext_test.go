package layout

import (
	"bytes"
	"math"
	"math/rand"
	"recursiveai.org/go/onepdf"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

// The direct path for one plain line must give what the paragraph pipeline gives: same result,
// same node, same glyph runs. Both run on random text, styles, widths and heights; a case the
// direct path declines is the pipeline against itself and passes trivially, so the test also
// checks that most cases were taken.
func TestSimpleTextMatchesPipeline(t *testing.T) {
	f := NewFonts()
	if _, err := f.Add(fontData(t, "kit-serif.ttf"), FontSpec{Family: "Serif", Weight: 400}); err != nil {
		t.Fatal(err)
	}
	f.Default = "Serif"
	const alphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789 .,-/AVTo"
	r := rand.New(rand.NewSource(7))
	aligns := []Alignment{AlignStart, AlignLeft, AlignRight, AlignCenter, AlignJustify, AlignEnd}
	taken := 0
	const cases = 600
	for n := 0; n < cases; n++ {
		b := make([]byte, 1+r.Intn(40))
		for i := range b {
			b[i] = alphabet[r.Intn(len(alphabet))]
		}
		blk := &TextBlock{Paragraph: NewParagraph(string(b))}
		blk.Paragraph.Align = aligns[r.Intn(len(aligns))]
		blk.Paragraph.Style.Size = float64(6 + r.Intn(12))
		if r.Intn(2) == 0 {
			blk.Paragraph.Style.LineHeight = 1 + float64(r.Intn(4))/4
		}
		c := Constraint{W: 20 + r.Float64()*300, H: inf}
		if r.Intn(4) == 0 {
			c.H = 5 + r.Float64()*20
		}
		ox, oy := r.Float64()*100, r.Float64()*100
		run := func(off bool) (Result, *recorder) {
			disableSimpleText = off
			defer func() { disableSimpleText = false }()
			ctx := newCtx(t, f)
			res := blk.Layout(ctx, c)
			rec := &recorder{}
			if res.Node != nil {
				res.Node.Draw(rec, &DrawState{}, ox, oy)
			}
			return res, rec
		}
		want, wrec := run(true)
		got, grec := run(false)
		if got.Node != nil && got.Node.Paint != nil && strings.Contains(runtime.FuncForPC(reflect.ValueOf(got.Node.Paint).Pointer()).Name(), "simpleLine") {
			taken++
		}
		same := func(a, b float64) bool { return math.Abs(a-b) <= 1e-9*(1+math.Abs(a)) }
		if got.Status != want.Status || !same(got.W, want.W) || !same(got.H, want.H) || (got.Node == nil) != (want.Node == nil) {
			t.Fatalf("case %d %q: result %+v, pipeline %+v", n, b, got, want)
		}
		if got.Node == nil {
			continue
		}
		if got.Node.Text != want.Node.Text || got.Node.Name != want.Node.Name || (got.Node.Tag == nil) != (want.Node.Tag == nil) || !same(got.Node.H, want.Node.H) {
			t.Fatalf("case %d %q: node differs", n, b)
		}
		if len(grec.runs) != len(wrec.runs) {
			t.Fatalf("case %d %q: %d runs, pipeline %d", n, b, len(grec.runs), len(wrec.runs))
		}
		for i := range grec.runs {
			g, w := &grec.runs[i], &wrec.runs[i]
			if g.Font != w.Font || g.Size != w.Size || g.Color != w.Color || !same(g.Y, w.Y) || g.Text != w.Text || g.RTL != w.RTL || g.Hyphen != w.Hyphen || g.Layer != w.Layer ||
				len(g.Glyphs) != len(w.Glyphs) || len(g.Clusters) != len(w.Clusters) {
				t.Fatalf("case %d %q: run %d differs:\n%+v\n%+v", n, b, i, g, w)
			}
			for k := range g.Glyphs {
				a, c := g.Glyphs[k], w.Glyphs[k]
				if a.ID != c.ID || !same(a.X, c.X) || !same(a.Y, c.Y) || !same(a.Advance, c.Advance) || math.Signbit(a.Y) != math.Signbit(c.Y) {
					t.Fatalf("case %d %q: glyph %d: %+v vs %+v", n, b, k, a, c)
				}
			}
			for k := range g.Clusters {
				if g.Clusters[k] != w.Clusters[k] {
					t.Fatalf("case %d %q: cluster %d: %+v vs %+v", n, b, k, g.Clusters[k], w.Clusters[k])
				}
			}
		}
	}
	if taken < cases/3 {
		t.Fatalf("the direct path took only %d of %d cases", taken, cases)
	}
	if testing.Verbose() {
		t.Logf("direct path took %d of %d", taken, cases)
	}
}

// The items and glyphs cut from a plain run must be those the general cluster code cuts.
func TestPlainRunItemsMatchGeneral(t *testing.T) {
	f := NewFonts()
	if _, err := f.Add(fontData(t, "kit-serif.ttf"), FontSpec{Family: "Serif", Weight: 400}); err != nil {
		t.Fatal(err)
	}
	f.Default = "Serif"
	const alphabet = "abcdefghij KLMNOP 0123 .,-/AVTo  "
	r := rand.New(rand.NewSource(11))
	for n := 0; n < 300; n++ {
		b := make([]byte, 1+r.Intn(120))
		for i := range b {
			b[i] = alphabet[r.Intn(len(alphabet))]
		}
		p := NewParagraph(string(b))
		if r.Intn(3) == 0 { // two spans of one style group: sizes differ, so a piece crosses spans
			p.Spans = []Span{{Text: string(b[:len(b)/2])}, {Text: string(b[len(b)/2:]), Style: TextStyle{Size: 14}}}
		}
		shape := func(off bool) *Shaped {
			disablePlainRun = off
			defer func() { disablePlainRun = false }()
			sp, err := NewEngine(f).Shape(&p)
			if err != nil {
				t.Fatal(err)
			}
			return sp
		}
		want, got := shape(true), shape(false)
		if len(got.items) != len(want.items) || len(got.glyphs) != len(want.glyphs) {
			t.Fatalf("case %d %q: %d items %d glyphs, general %d and %d", n, b, len(got.items), len(got.glyphs), len(want.items), len(want.glyphs))
		}
		for i := range got.items {
			if got.items[i] != want.items[i] {
				t.Fatalf("case %d %q: item %d: %+v vs %+v", n, b, i, got.items[i], want.items[i])
			}
		}
		for i := range got.glyphs {
			if got.glyphs[i] != want.glyphs[i] {
				t.Fatalf("case %d %q: glyph %d: %+v vs %+v", n, b, i, got.glyphs[i], want.glyphs[i])
			}
		}
	}
}

// Lines of plain text drawn in one pass must be the runs the cluster-by-cluster code draws, with
// justification and letter spacing included.
func TestPlainDrawMatchesGeneral(t *testing.T) {
	f := NewFonts()
	if _, err := f.Add(fontData(t, "kit-serif.ttf"), FontSpec{Family: "Serif", Weight: 400}); err != nil {
		t.Fatal(err)
	}
	f.Default = "Serif"
	const alphabet = "abcdefghij KLMNOP 0123 .,-/AVTo   "
	r := rand.New(rand.NewSource(13))
	aligns := []Alignment{AlignLeft, AlignRight, AlignCenter, AlignJustify}
	for n := 0; n < 200; n++ {
		b := make([]byte, 1+r.Intn(300))
		for i := range b {
			b[i] = alphabet[r.Intn(len(alphabet))]
		}
		p := NewParagraph(string(b))
		p.Align = aligns[r.Intn(len(aligns))]
		p.JustifyWithLetterSpacing = false
		if r.Intn(3) == 0 {
			p.Spans[0].Style.Color = &Color{R: 200}
		}
		draw := func(off bool) []GlyphRun {
			disablePlainRun = off
			defer func() { disablePlainRun = false }()
			sp, err := NewEngine(f).Shape(&p)
			if err != nil {
				t.Fatal(err)
			}
			pl := sp.Layout(60 + float64(n%7)*30)
			rec := &recorder{}
			pl.Draw(rec, 10, 20, 0, len(pl.Lines))
			return rec.runs
		}
		want, got := draw(true), draw(false)
		if len(got) != len(want) {
			t.Fatalf("case %d: %d runs, general %d", n, len(got), len(want))
		}
		for i := range got {
			g, w := got[i], want[i]
			if g.Text != w.Text || g.Y != w.Y || g.Size != w.Size || g.Color != w.Color || len(g.Glyphs) != len(w.Glyphs) || len(g.Clusters) != len(w.Clusters) {
				t.Fatalf("case %d run %d differs: %q vs %q", n, i, g.Text, w.Text)
			}
			for k := range g.Glyphs {
				if g.Glyphs[k] != w.Glyphs[k] || math.Signbit(g.Glyphs[k].Y) != math.Signbit(w.Glyphs[k].Y) {
					t.Fatalf("case %d run %d glyph %d: %+v vs %+v", n, i, k, g.Glyphs[k], w.Glyphs[k])
				}
			}
			for k := range g.Clusters {
				if g.Clusters[k] != w.Clusters[k] {
					t.Fatalf("case %d run %d cluster %d: %+v vs %+v", n, i, k, g.Clusters[k], w.Clusters[k])
				}
			}
		}
	}
}

// A page drawn through the direct line painter must be the same bytes as one drawn through the
// general glyph-run path, tagged and not, with text that kerns, repeats and is not ASCII.
func TestPlainPaintMatchesGeneralPDF(t *testing.T) {
	f := NewFonts()
	if _, err := f.Add(fontData(t, "kit-serif.ttf"), FontSpec{Family: "Serif", Weight: 400}); err != nil {
		t.Fatal(err)
	}
	f.Default = "Serif"
	r := rand.New(rand.NewSource(5))
	const alphabet = "abcdefghijklmnop AVTo.,-/0123456789"
	make1 := func() string {
		b := make([]byte, 1+r.Intn(30))
		for i := range b {
			b[i] = alphabet[r.Intn(len(alphabet))]
		}
		return strings.Trim(string(b), " ")
	}
	for _, untagged := range []bool{false, true} {
		col := &Column{Spacing: 3}
		for i := 0; i < 60; i++ {
			t := &Table{Columns: []TableColumn{{Kind: WidthConstant, Width: 60}, {Kind: WidthRelative}}, CellPadding: All(2), CellBorder: AllBorders(0.5, Black)}
			for k := 0; k < 8; k++ {
				t.Rows = append(t.Rows, &TableRow{Cells: []*TableCell{{Content: Text(make1())}, {Content: Text(make1() + " caf\u00e9")}}})
			}
			col.Items = append(col.Items, t, Text(make1()))
		}
		render := func(off bool) []byte {
			disablePlainPaint = off
			defer func() { disablePlainPaint = false }()
			doc := &Document{Fonts: f, Options: Options{Untagged: untagged}, DefaultStyle: TextStyle{Size: 10},
				Sections: []*Section{{Size: Size{W: 300, H: 400}, Margin: All(20), Content: col}}}
			var buf bytes.Buffer
			if _, err := doc.WritePDF(&buf, WithWriterOptions(onepdf.WithDocumentID([]byte("0123456789abcdef")))); err != nil {
				t.Fatal(err)
			}
			return buf.Bytes()
		}
		want, got := render(true), render(false)
		if !bytes.Equal(got, want) {
			t.Fatalf("untagged=%v: the direct painter wrote different bytes (%d against %d)", untagged, len(got), len(want))
		}
	}
}
