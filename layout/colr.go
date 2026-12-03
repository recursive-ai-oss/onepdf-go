package layout

import (
	"encoding/binary"
	"sort"
	"sync"

	"recursiveai.org/go/onefont"
)

// colorLayer is one layer of a COLR version 0 colour glyph: an outline glyph
// painted in a palette colour, or in the text colour when fg is set
// (palette index 0xFFFF).
type colorLayer struct {
	glyph uint16
	color Color
	fg    bool
}

// colorTable is the colour glyphs of a font: COLR version 0 with the first
// palette of CPAL (OpenType COLR and CPAL tables).
type colorTable struct {
	bases    []byte    // base glyph records, 6 bytes each, sorted by glyph
	layers   []byte    // layer records, 4 bytes each
	palette  []Color   // palette 0
	palettes [][]Color // every palette
	types    []uint32  // CPAL version 1 palette types, one per palette, or nil
}

// parseColorTable reads COLR and CPAL, or returns nil when the font has no
// usable colour glyphs. Every offset and count is checked against the data.
func parseColorTable(colr, cpal []byte) *colorTable {
	if len(colr) < 14 || len(cpal) < 14 {
		return nil
	}
	if binary.BigEndian.Uint16(colr) != 0 {
		return nil // version 1 has paint tables: not drawn
	}
	nBase := int(binary.BigEndian.Uint16(colr[2:]))
	baseOff := int(binary.BigEndian.Uint32(colr[4:]))
	layerOff := int(binary.BigEndian.Uint32(colr[8:]))
	nLayer := int(binary.BigEndian.Uint16(colr[12:]))
	if baseOff < 0 || layerOff < 0 || baseOff > len(colr) || layerOff > len(colr) ||
		nBase*6 > len(colr)-baseOff || nLayer*4 > len(colr)-layerOff {
		return nil
	}
	t := &colorTable{bases: colr[baseOff : baseOff+nBase*6], layers: colr[layerOff : layerOff+nLayer*4]}
	nEntries := int(binary.BigEndian.Uint16(cpal[2:]))
	nPalettes := int(binary.BigEndian.Uint16(cpal[4:]))
	nRecords := int(binary.BigEndian.Uint16(cpal[6:]))
	recOff := int(binary.BigEndian.Uint32(cpal[8:]))
	if nPalettes < 1 || len(cpal) < 12+2*nPalettes || recOff < 0 || recOff > len(cpal) || nRecords*4 > len(cpal)-recOff {
		return nil
	}
	for p := 0; p < nPalettes; p++ {
		first := int(binary.BigEndian.Uint16(cpal[12+2*p:]))
		if first+nEntries > nRecords {
			return nil
		}
		cols := make([]Color, 0, nEntries)
		for i := 0; i < nEntries; i++ {
			r := cpal[recOff+(first+i)*4:]
			cols = append(cols, Color{R: r[2], G: r[1], B: r[0]}) // stored as BGRA
		}
		t.palettes = append(t.palettes, cols)
	}
	t.palette = t.palettes[0]
	// Version 1 adds an array of palette types after the index array: bit 0
	// marks a palette for light backgrounds, bit 1 for dark ones.
	if binary.BigEndian.Uint16(cpal) >= 1 {
		hdr := 12 + 2*nPalettes
		if len(cpal) >= hdr+12 {
			if off := int(binary.BigEndian.Uint32(cpal[hdr:])); off > 0 && off <= len(cpal) && 4*nPalettes <= len(cpal)-off {
				for p := 0; p < nPalettes; p++ {
					t.types = append(t.types, binary.BigEndian.Uint32(cpal[off+4*p:]))
				}
			}
		}
	}
	return t
}

// layersOf returns the layers of glyph g, or nil when g is not a colour glyph.
func (t *colorTable) layersOf(g uint16) []colorLayer { return t.layersIn(g, 0) }

// layersIn is layersOf with the colours of palette pal.
func (t *colorTable) layersIn(g uint16, pal int) []colorLayer {
	colors := t.palettes[pal]
	n := len(t.bases) / 6
	i := sort.Search(n, func(i int) bool { return binary.BigEndian.Uint16(t.bases[i*6:]) >= g })
	if i >= n || binary.BigEndian.Uint16(t.bases[i*6:]) != g {
		return nil
	}
	first := int(binary.BigEndian.Uint16(t.bases[i*6+2:]))
	cnt := int(binary.BigEndian.Uint16(t.bases[i*6+4:]))
	nl := len(t.layers) / 4
	if first > nl || cnt > nl-first {
		return nil
	}
	out := make([]colorLayer, 0, cnt)
	for k := first; k < first+cnt; k++ {
		l := colorLayer{glyph: binary.BigEndian.Uint16(t.layers[k*4:])}
		switch pi := int(binary.BigEndian.Uint16(t.layers[k*4+2:])); {
		case pi == 0xFFFF:
			l.fg = true
		case pi < len(colors):
			l.color = colors[pi]
		default:
			l.fg = true
		}
		out = append(out, l)
	}
	return out
}

type colorState struct {
	once sync.Once
	tab  *colorTable
}

// colors returns the face's colour glyph table, nil when it has none.
func (f *FontFace) colors() *colorTable {
	f.colr.once.Do(func() {
		if f.Font == nil {
			return
		}
		f.colr.tab = parseColorTable(f.Font.Table(onefont.MakeTag("COLR")), f.Font.Table(onefont.MakeTag("CPAL")))
	})
	return f.colr.tab
}

// splitColorLayers expands a run that holds colour glyphs into runs, one
// layer after another. Layer 0 keeps the text and clusters (each colour
// glyph shows its first layer there); later layers have none and are marked
// [GlyphRun.Layer]. A run is cut where the paint colour changes, but never
// inside a cluster. A run without colour glyphs is returned as it is.
func splitColorLayers(gr *GlyphRun) []*GlyphRun { return splitColorLayersIn(gr, PaletteDefault) }

// splitColorLayersIn is splitColorLayers with the palette p chooses.
func splitColorLayersIn(gr *GlyphRun, p ColorPalette) []*GlyphRun {
	tab := gr.Font.colors()
	if tab == nil || gr.Hyphen {
		return []*GlyphRun{gr}
	}
	layers := make([][]colorLayer, len(gr.Glyphs))
	most := 0
	pal := tab.pick(p)
	for i, g := range gr.Glyphs {
		if l := tab.layersIn(g.ID, pal); len(l) > 0 {
			layers[i] = l
			most = max(most, len(l))
		}
	}
	if most == 0 {
		return []*GlyphRun{gr}
	}
	// A glyph index is a cut point when no cluster spans it.
	cut := make([]bool, len(gr.Glyphs)+1)
	for i := range cut {
		cut[i] = true
	}
	for _, c := range gr.Clusters {
		for i := c.GlyphStart + 1; i < c.GlyphEnd && i < len(cut); i++ {
			cut[i] = false
		}
	}
	var out []*GlyphRun
	for k := 0; k < most; k++ {
		type paint struct {
			glyph uint16
			color Color
			ok    bool
		}
		ps := make([]paint, len(gr.Glyphs))
		for i, g := range gr.Glyphs {
			switch l := layers[i]; {
			case len(l) == 0 && k == 0:
				ps[i] = paint{g.ID, gr.Color, true}
			case k < len(l):
				c := l[k].color
				if l[k].fg {
					c = gr.Color
				}
				ps[i] = paint{l[k].glyph, c, true}
			}
		}
		start := 0
		for i := 1; i <= len(ps); i++ {
			if i < len(ps) && (!cut[i] || ps[i].ok == ps[start].ok && (!ps[i].ok || ps[i].color == ps[start].color)) {
				continue
			}
			if ps[start].ok {
				part := *gr
				part.Color = ps[start].color
				part.Glyphs = make([]Glyph, 0, i-start)
				for j := start; j < i; j++ {
					g := gr.Glyphs[j]
					if ps[j].ok {
						g.ID = ps[j].glyph
						part.Glyphs = append(part.Glyphs, g)
					}
				}
				if k == 0 {
					part.Text, part.Clusters = sliceClusters(gr, start, i)
				} else {
					part.Text, part.Clusters, part.Layer = "", nil, true
				}
				if len(part.Glyphs) > 0 {
					out = append(out, &part)
				}
			}
			start = i
		}
	}
	return out
}

// sliceClusters returns the text and clusters of glyphs [a, b) of a run, with
// glyph indices relative to a. The cut points keep every cluster whole.
func sliceClusters(gr *GlyphRun, a, b int) (string, []Cluster) {
	if a == 0 && b == len(gr.Glyphs) {
		return gr.Text, gr.Clusters
	}
	var cl []Cluster
	var text []byte
	for _, c := range gr.Clusters {
		if c.GlyphStart < a || c.GlyphEnd > b || c.TextEnd > len(gr.Text) || c.TextStart > c.TextEnd {
			continue
		}
		n := Cluster{GlyphStart: c.GlyphStart - a, GlyphEnd: c.GlyphEnd - a, Simple: c.Simple, TextStart: len(text)}
		text = append(text, gr.Text[c.TextStart:c.TextEnd]...)
		n.TextEnd = len(text)
		cl = append(cl, n)
	}
	return string(text), cl
}
