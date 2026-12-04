package layout

import (
	"strings"
	"testing"
)

type countCanvas struct {
	CanvasBase
	runs, glyphs int
	text         strings.Builder
}

func (c *countCanvas) GlyphRun(r *GlyphRun) {
	c.runs++
	c.glyphs += len(r.Glyphs)
	c.text.WriteString(r.Text)
}

// Drawing a line allocates a fixed handful of objects, however many items the
// line has: the per-line slabs for glyphs, clusters and runs, and the run
// handed to the canvas. A regression to per-item or per-glyph allocation
// shows as a count that grows with the line.
func TestDrawLineAllocsDoNotGrowWithItems(t *testing.T) {
	f := NewFonts()
	if _, err := f.Add(fontData(t, "kit-serif.ttf"), FontSpec{Family: "Serif"}); err != nil {
		t.Fatal(err)
	}
	e := NewEngine(f)
	e.Defaults = TextStyle{Size: 10}
	allocs := func(words int) float64 {
		text := strings.TrimSpace(strings.Repeat("word ", words))
		sp, err := e.Shape(&Paragraph{Spans: []Span{{Text: text}}})
		if err != nil {
			t.Fatal(err)
		}
		pl := sp.Layout(1e6)
		if len(pl.Lines) != 1 {
			t.Fatalf("%d lines", len(pl.Lines))
		}
		cv := &countCanvas{}
		pl.Draw(cv, 0, 0, 0, 1)
		if cv.runs != 1 || cv.text.String() != text {
			t.Fatalf("%d runs, text %q", cv.runs, cv.text.String())
		}
		return testing.AllocsPerRun(20, func() { pl.Draw(&countCanvas{}, 0, 0, 0, 1) })
	}
	small, large := allocs(3), allocs(60)
	if large > small+1 || large > 8 {
		t.Fatalf("allocations per drawn line: %v for 3 words, %v for 60", small, large)
	}
}
