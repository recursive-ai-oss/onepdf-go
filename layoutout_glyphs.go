package onepdf

import (
	"math"
	"unicode/utf16"
)

// glyphAdvancer is implemented by fonts that know a glyph's advance in
// thousandths of an em, as the /W array records it.
type glyphAdvancer interface {
	glyphAdvance(gid int) float64
}

func (f *embeddedFont) glyphAdvance(gid int) float64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.emb.Advance(gid)
}

// ShowGlyphRun draws shaped glyphs like DrawGlyphRun, but writes the run as
// one text object with one TJ operator, where kerning, mark offsets and
// justification become TJ adjustments. A run is then one text-showing
// operation to a reader, as a line of text is to a person. The font must be
// embedded (AddFont); glyph advances, offsets and clusters mean what they mean
// for DrawGlyphRun, with the pen starting at x.
//
// A run that raises or lowers glyphs (a DY other than 0), or that is drawn
// with character or word spacing set, falls back to DrawGlyphRun's one
// text object per glyph. It returns the total advance in text units.
func (b *ContentBuilder) ShowGlyphRun(x, y float64, glyphs []ShapedGlyph, text string) float64 {
	if !b.okNums(x, y) || !b.needFont() {
		return 0
	}
	adv, ok := b.ts.font.(glyphAdvancer)
	if !ok || b.ts.charSp != 0 || b.ts.wordSp != 0 || b.ts.size == 0 {
		return b.DrawGlyphRun(x, y, glyphs, text)
	}
	for _, g := range glyphs {
		if g.DY != 0 {
			return b.DrawGlyphRun(x, y, glyphs, text)
		}
		if !contentFinite(g.Advance, g.DX) {
			b.fail(argErr("a glyph advance or offset is not finite"))
			return 0
		}
	}
	units := utf16.Encode([]rune(text))
	starts := map[int]bool{}
	for _, g := range glyphs {
		if g.Cluster < 0 || g.Cluster >= len(units) && len(units) > 0 || len(units) == 0 && g.Cluster != 0 {
			b.fail(argErr("a cluster index lies outside the text"))
			return 0
		}
		starts[g.Cluster] = true
	}
	clusterText := func(c int) string {
		end := len(units)
		for k := c + 1; k < len(units); k++ {
			if starts[k] {
				end = k
				break
			}
		}
		return string(utf16.Decode(units[c:end]))
	}
	size := b.ts.size
	b.w.op("BT")
	b.w.nums(1, 0, 0, 1, x, y)
	b.w.op("Tm")
	pen, cur, total := x, x, 0.0
	open := false
	var run []byte
	flushRun := func() {
		if len(run) > 0 {
			b.w.str(run)
			b.w.raw(" ")
			run = run[:0]
		}
	}
	for i := 0; i < len(glyphs); {
		j := i + 1
		for j < len(glyphs) && glyphs[j].Cluster == glyphs[i].Cluster {
			j++
		}
		ctext := clusterText(glyphs[i].Cluster)
		codes := make([][]byte, 0, j-i)
		wrap := j-i > 1
		for k := i; k < j; k++ {
			t := ctext
			if j-i > 1 {
				t = ""
			}
			c, mapped, err := b.ts.font.encodeGlyph(glyphs[k].GID, t)
			if err != nil {
				b.fail(err)
				return 0
			}
			if t != "" && !mapped {
				wrap = true
			}
			codes = append(codes, c)
		}
		if wrap {
			// A marked-content sequence inside the text object ends the array.
			if open {
				flushRun()
				b.w.raw("] ")
				b.w.op("TJ")
				open = false
			}
			b.BeginSpan(SpanOptions{ActualText: ctext})
		}
		for k := i; k < j; k++ {
			g := glyphs[k]
			want := pen + float64(g.DX*size/1000)
			// The text cursor sits where the last shown glyph's /W advance left it.
			if gap := want - cur; math.Abs(gap) > 5e-5 {
				if !open {
					b.w.raw("[")
					open = true
				}
				flushRun()
				b.w.num(math.Round(float64(-gap*1000/size)*1000) / 1000)
				cur = want
			} else if !open {
				b.w.raw("[")
				open = true
			}
			run = append(run, codes[k-i]...)
			cur += float64(adv.glyphAdvance(g.GID) * size / 1000)
			a := float64(g.Advance * size / 1000)
			pen += a
			total += a
		}
		if wrap {
			flushRun()
			b.w.raw("] ")
			b.w.op("TJ")
			open = false
			b.EndMarkedContent()
		}
		i = j
	}
	if open {
		flushRun()
		b.w.raw("] ")
		b.w.op("TJ")
	}
	b.w.op("ET")
	if math.IsNaN(total) {
		total = 0
	}
	return total
}
