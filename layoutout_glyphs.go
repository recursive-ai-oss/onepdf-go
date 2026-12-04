package onepdf

import (
	"math"
	"sort"
	"unicode/utf16"
)

// glyphGapTolerance is how far, in text units, a glyph may sit from where the shaper put
// it before the run says so with a TJ adjustment. A font's /W array holds whole
// thousandths of an em, so a shaped advance almost always differs from the one a reader
// uses by a fraction of a thousandth; an adjustment for each of those would double the
// size of the run and say nothing a reader could show. The cursor is compared with the
// shaped position, not with the last glyph, so the difference never builds up.
const glyphGapTolerance = 0.003

// glyphGapEm is the same tolerance in ems: a quarter of the 1/1000 em a /W entry rounds to.
const glyphGapEm = 0.25 / 1000

// glyphAdvancer is implemented by fonts that know a glyph's advance in
// thousandths of an em, as the /W array records it.
type glyphAdvancer interface {
	glyphAdvance(gid int) float64
	// lockFont and unlockFont bracket a run, so that the font's lock is taken once for
	// all of its glyphs; encodeGlyphAdvance is encodeGlyph and glyphAdvance in one call
	// and needs the lock held.
	lockFont()
	unlockFont()
	encodeGlyphAdvance(gid int, text string) (code []byte, mapped bool, adv float64, err error)
}

func (f *embeddedFont) lockFont()   { f.mu.Lock() }
func (f *embeddedFont) unlockFont() { f.mu.Unlock() }

func (f *embeddedFont) glyphAdvance(gid int) float64 {
	f.mu.Lock()
	a := f.advanceLocked(gid)
	f.mu.Unlock()
	return a
}

func (f *embeddedFont) encodeGlyphAdvance(gid int, text string) ([]byte, bool, float64, error) {
	// A glyph shown before, with its text and advance already in the tables, is answered
	// from them: this is nearly every glyph of a long document.
	if uint(gid) < uint(len(f.knownSet)) && f.knownSet[gid] && uint(gid) < uint(len(f.advances)) && f.codes != nil {
		old, adv := f.knownText[gid], f.advances[gid]
		if adv >= 0 && (old != "" || text == "") {
			return f.codes[2*gid : 2*gid+2 : 2*gid+2], text != "" && old == text, float64(adv), nil
		}
	}
	if gid < 0 || gid >= f.file.GlyphCount() {
		return nil, false, 0, argErr("glyph %d is not in the font (it has %d)", gid, f.file.GlyphCount())
	}
	mapped := f.use(gid, text)
	code := f.codeLocked(gid)
	a := f.advanceLocked(gid)
	return code, mapped, a, nil
}

// advanceLocked is a glyph's /W advance in thousandths of an em; f.mu is held.
func (f *embeddedFont) advanceLocked(gid int) float64 {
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
	if ef, ok := adv.(*embeddedFont); ok && !noPlainShow {
		if total, done := b.showPlain(ef, x, y, glyphs, text); done {
			return total
		}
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
	// ASCII text with clusters that never step back, the usual case, needs no lookup
	// table: a cluster's text runs to the next glyph group's cluster.
	fast, ok := ascendingASCIIClusters(glyphs, text)
	if !ok {
		b.fail(argErr("a cluster index lies outside the text"))
		return 0
	}
	var clusterText func(c int) string
	if !fast {
		clusterText, ok = glyphClusterText(glyphs, text)
		if !ok {
			b.fail(argErr("a cluster index lies outside the text"))
			return 0
		}
	}
	size := b.ts.size
	// A quarter of a thousandth of an em, and never more than glyphGapTolerance.
	gapTol := math.Min(glyphGapTolerance, size*glyphGapEm)
	b.w.op("BT")
	b.w.raw("1 0 0 1 ")
	b.w.num(x)
	b.w.num(y)
	b.w.op("Tm")
	pen, cur, total := x, x, 0.0
	open := false
	run := b.runBuf[:0]
	defer func() { b.runBuf = run[:0] }()
	adv.lockFont()
	defer adv.unlockFont()
	var codeBuf [4][]byte
	var advBuf [4]float64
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
		var ctext string
		if fast {
			end := len(text)
			if j < len(glyphs) {
				end = glyphs[j].Cluster
			}
			ctext = text[glyphs[i].Cluster:end]
		} else {
			ctext = clusterText(glyphs[i].Cluster)
		}
		codes, advs := codeBuf[:0], advBuf[:0]
		wrap := j-i > 1
		for k := i; k < j; k++ {
			t := ctext
			if j-i > 1 {
				t = ""
			}
			c, mapped, ga, err := adv.encodeGlyphAdvance(glyphs[k].GID, t)
			if err != nil {
				b.fail(err)
				return 0
			}
			if t != "" && !mapped {
				wrap = true
			}
			codes = append(codes, c)
			advs = append(advs, ga)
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
			if gap := want - cur; math.Abs(gap) > gapTol {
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
			cur += float64(advs[k-i] * size / 1000)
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

// noPlainShow turns showPlain off, for the test that compares it with the general path.
var noPlainShow bool

// showPlain is ShowGlyphRun for the run a line of plain text makes: ASCII, one glyph for each
// byte with its own cluster, no offsets, and every glyph already in the font's tables with
// this very character. Nothing then needs a lookup, a span or a table update, and the run is
// written in one pass with the bytes the general path writes for it. done is false, with
// nothing written and nothing changed, for any run that is not of this kind; the general
// path then handles it, and records what it meets, so that the next run of the same text
// is plain.
func (b *ContentBuilder) showPlain(f *embeddedFont, x, y float64, glyphs []ShapedGlyph, text string) (total float64, done bool) {
	n := len(glyphs)
	if n == 0 || n != len(text) {
		return 0, false
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	known, texts, advs, codes := f.knownSet, f.knownText, f.advances, f.codes
	if codes == nil {
		return 0, false
	}
	for i := range glyphs {
		g := &glyphs[i]
		c := text[i]
		gid := g.GID
		if c >= 0x80 || g.Cluster != i || g.DX != 0 || g.DY != 0 || !contentFinite(g.Advance) ||
			uint(gid) >= uint(len(known)) || !known[gid] || uint(gid) >= uint(len(advs)) || advs[gid] < 0 ||
			len(texts[gid]) != 1 || texts[gid][0] != c || 2*gid+2 > len(codes) {
			return 0, false
		}
	}
	size := b.ts.size
	gapTol := math.Min(glyphGapTolerance, size*glyphGapEm)
	b.w.op("BT")
	b.w.raw("1 0 0 1 ")
	b.w.num(x)
	b.w.num(y)
	b.w.op("Tm")
	b.w.raw("[")
	pen, cur := x, x
	run := b.runBuf[:0]
	for i := range glyphs {
		g := &glyphs[i]
		gid := g.GID
		// DX is zero, so the glyph belongs where the pen is.
		want := pen + float64(g.DX*size/1000)
		if gap := want - cur; math.Abs(gap) > gapTol {
			if len(run) > 0 {
				b.w.str(run)
				b.w.raw(" ")
				run = run[:0]
			}
			b.w.num(math.Round(float64(-gap*1000/size)*1000) / 1000)
			cur = want
		}
		run = append(run, codes[2*gid], codes[2*gid+1])
		cur += float64(float64(advs[gid]) * size / 1000)
		a := float64(g.Advance * size / 1000)
		pen += a
		total += a
	}
	if len(run) > 0 {
		b.w.str(run)
		b.w.raw(" ")
	}
	b.runBuf = run[:0]
	b.w.raw("] ")
	b.w.op("TJ")
	b.w.op("ET")
	if math.IsNaN(total) {
		total = 0
	}
	return total, true
}

// ascendingASCIIClusters reports whether text is ASCII and the glyphs' cluster
// indexes never decrease, in which case each cluster's text is a slice of text
// that ends where the next cluster starts. ok is false, as for glyphClusterText,
// when an index lies outside the text.
func ascendingASCIIClusters(glyphs []ShapedGlyph, text string) (fast, ok bool) {
	n := len(text)
	prev := 0
	fast = true
	for _, g := range glyphs {
		if g.Cluster < 0 || g.Cluster >= n && n > 0 || n == 0 && g.Cluster != 0 {
			return false, false
		}
		if g.Cluster < prev {
			fast = false
		}
		prev = g.Cluster
	}
	if fast {
		for i := 0; i < n; i++ {
			if text[i] >= 0x80 {
				return false, true
			}
		}
	}
	return fast, true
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
