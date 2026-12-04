package onepdf

import (
	"math"
	"sort"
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
	if gid >= 0 && gid < len(f.advances) {
		if a := f.advances[gid]; a >= 0 {
			return float64(a)
		}
	} else if gid >= 0 && gid < f.file.GlyphCount() {
		f.advances = make([]int32, f.file.GlyphCount())
		for i := range f.advances {
			f.advances[i] = -1
		}
	}
	a := f.emb.Advance(gid)
	if gid >= 0 && gid < len(f.advances) {
		f.advances[gid] = int32(a)
	}
	return a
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
	clusterText, ok := glyphClusterText(glyphs, text)
	if !ok {
		b.fail(argErr("a cluster index lies outside the text"))
		return 0
	}
	size := b.ts.size
	b.w.op("BT")
	b.w.nums(1, 0, 0, 1, x, y)
	b.w.op("Tm")
	pen, cur, total := x, x, 0.0
	open := false
	var run []byte
	var codeBuf [4][]byte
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
		codes := codeBuf[:0]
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

// glyphClusterText validates the cluster indexes of glyphs against text and
// returns the function that gives the text of the cluster starting at a UTF-16
// index: from there to the next cluster start. ok is false when an index lies
// outside the text. Text that is all ASCII, the usual case, is sliced without
// converting it.
func glyphClusterText(glyphs []ShapedGlyph, text string) (func(c int) string, bool) {
	ascii := true
	for i := 0; i < len(text); i++ {
		if text[i] >= 0x80 {
			ascii = false
			break
		}
	}
	var units []uint16
	n := len(text)
	if !ascii {
		units = utf16.Encode([]rune(text))
		n = len(units)
	}
	starts := make([]int, 0, 16)
	for _, g := range glyphs {
		if g.Cluster < 0 || g.Cluster >= n && n > 0 || n == 0 && g.Cluster != 0 {
			return nil, false
		}
		if len(starts) == 0 || starts[len(starts)-1] != g.Cluster {
			starts = append(starts, g.Cluster)
		}
	}
	sort.Ints(starts)
	return func(c int) string {
		end := n
		if k := sort.SearchInts(starts, c+1); k < len(starts) {
			end = starts[k]
		}
		if ascii {
			return text[c:end]
		}
		return string(utf16.Decode(units[c:end]))
	}, true
}
