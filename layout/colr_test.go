package layout

import (
	"encoding/binary"
	"testing"
)

func u16(b []byte, v int) []byte { return binary.BigEndian.AppendUint16(b, uint16(v)) }
func u32(b []byte, v int) []byte { return binary.BigEndian.AppendUint32(b, uint32(v)) }

// testColorTables builds COLR v0 and CPAL for one colour glyph, 10, with
// layers 11 (palette 0, red) and 12 (the text colour).
func testColorTables() (colr, cpal []byte) {
	colr = u16(colr, 0)
	colr = u16(colr, 1)
	colr = u32(colr, 14)
	colr = u32(colr, 20)
	colr = u16(colr, 2)
	colr = u16(colr, 10)
	colr = u16(colr, 0)
	colr = u16(colr, 2)
	colr = u16(colr, 11)
	colr = u16(colr, 0)
	colr = u16(colr, 12)
	colr = u16(colr, 0xFFFF)
	cpal = u16(cpal, 0)
	cpal = u16(cpal, 1)
	cpal = u16(cpal, 1)
	cpal = u16(cpal, 1)
	cpal = u32(cpal, 14)
	cpal = u16(cpal, 0)
	cpal = append(cpal, 0, 0, 255, 255) // B G R A: red
	return
}

func TestColorGlyphLayers(t *testing.T) {
	colr, cpal := testColorTables()
	tab := parseColorTable(colr, cpal)
	if tab == nil {
		t.Fatal("tables rejected")
	}
	l := tab.layersOf(10)
	if len(l) != 2 || l[0].glyph != 11 || l[0].color != (Color{255, 0, 0}) || !l[1].fg {
		t.Fatalf("layers %+v", l)
	}
	if tab.layersOf(9) != nil || tab.layersOf(11) != nil {
		t.Error("layers for a plain glyph")
	}
	f := &FontFace{}
	f.colr.once.Do(func() {})
	f.colr.tab = tab
	gr := &GlyphRun{Font: f, Size: 10, Color: Color{1, 2, 3}, Text: "ab",
		Glyphs:   []Glyph{{ID: 10, X: 0, Advance: 5}, {ID: 20, X: 5, Advance: 5}},
		Clusters: []Cluster{{TextStart: 0, TextEnd: 1, GlyphStart: 0, GlyphEnd: 1}, {TextStart: 1, TextEnd: 2, GlyphStart: 1, GlyphEnd: 2}}}
	parts := splitColorLayers(gr)
	// Layer 0: the colour glyph in red, then the plain glyph in the text
	// colour; layer 1: the colour glyph again in the text colour.
	if len(parts) != 3 {
		t.Fatalf("%d runs", len(parts))
	}
	if p := parts[0]; p.Color != (Color{255, 0, 0}) || p.Glyphs[0].ID != 11 || p.Text != "a" || p.Layer || len(p.Clusters) != 1 {
		t.Errorf("run 0: %+v", p)
	}
	if p := parts[1]; p.Color != gr.Color || p.Glyphs[0].ID != 20 || p.Glyphs[0].X != 5 || p.Text != "b" || p.Clusters[0].GlyphStart != 0 {
		t.Errorf("run 1: %+v", p)
	}
	if p := parts[2]; !p.Layer || p.Text != "" || p.Glyphs[0].ID != 12 || p.Color != gr.Color || len(p.Glyphs) != 1 {
		t.Errorf("run 2: %+v", p)
	}
	// A font without colour tables passes through.
	plain := &FontFace{}
	plain.colr.once.Do(func() {})
	if got := splitColorLayers(&GlyphRun{Font: plain, Glyphs: gr.Glyphs}); len(got) != 1 {
		t.Error("plain font split")
	}
}

func FuzzColorTable(f *testing.F) {
	colr, cpal := testColorTables()
	f.Add(colr, cpal)
	f.Fuzz(func(t *testing.T, colr, cpal []byte) {
		tab := parseColorTable(colr, cpal)
		if tab == nil {
			return
		}
		for g := 0; g < 64; g++ {
			tab.layersOf(uint16(g))
		}
	})
}

func TestColorTableRejectsBadOffsets(t *testing.T) {
	colr, cpal := testColorTables()
	bad := append([]byte(nil), colr...)
	bad[11] = 0xFF // layer record offset past the table
	if parseColorTable(bad, cpal) != nil {
		t.Error("accepted a layer offset past the table")
	}
	if parseColorTable(colr[:10], cpal) != nil || parseColorTable(colr, cpal[:10]) != nil {
		t.Error("accepted truncated tables")
	}
}
