package layout

import (
	"strings"
	"testing"
)

// A line is cut, measured and drawn by words: plain text makes one item per word and per
// space, not one per character, while every character is still a cluster of its own in
// the run handed to the canvas.
func TestItemsAreWordsAndClustersAreCharacters(t *testing.T) {
	e := NewEngine(monoFonts(t))
	e.Defaults = TextStyle{Size: 10}
	text := "hello big world"
	sp, err := e.Shape(&Paragraph{Spans: []Span{{Text: text}}})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := len(sp.items), 5; got != want {
		t.Errorf("%d items for %q, want %d (words and spaces)", got, text, want)
	}
	rec := &recorder{}
	pl := sp.Layout(1000)
	pl.Draw(rec, 0, 0, 0, len(pl.Lines))
	if len(rec.runs) != 1 {
		t.Fatalf("%d runs", len(rec.runs))
	}
	r := rec.runs[0]
	if r.Text != text || len(r.Clusters) != len(text) || len(r.Glyphs) != len(text) {
		t.Fatalf("run %q: %d clusters, %d glyphs", r.Text, len(r.Clusters), len(r.Glyphs))
	}
	for i, c := range r.Clusters {
		if c.TextStart != i || c.TextEnd != i+1 || c.GlyphStart != i || c.GlyphEnd != i+1 || !c.Simple {
			t.Fatalf("cluster %d: %+v", i, c)
		}
	}
}

// Items and glyph records are allocated per paragraph, not per character: a paragraph ten
// times as long costs about as many allocations.
func TestShapeAllocationsDoNotGrowWithLength(t *testing.T) {
	e := NewEngine(monoFonts(t))
	e.Defaults = TextStyle{Size: 10}
	allocs := func(words int) float64 {
		p := &Paragraph{Spans: []Span{{Text: strings.TrimSpace(strings.Repeat("word ", words))}}}
		if _, err := e.Shape(p); err != nil {
			t.Fatal(err)
		}
		return testing.AllocsPerRun(20, func() { e.Shape(p) })
	}
	small, large := allocs(10), allocs(100)
	if large > small+4 {
		t.Errorf("%v allocations for 10 words, %v for 100", small, large)
	}
}
