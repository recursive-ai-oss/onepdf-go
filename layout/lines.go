package layout

import (
	"sort"
	"strings"
	"sync"
	"unicode/utf8"
)

// Line is one line of a laid-out paragraph. All lengths are in points and
// positions are relative to the paragraph box's top-left corner.
type Line struct {
	// Start and End are the byte range of the line's text in the normalised
	// paragraph text, without the spaces that hang at its end.
	Start, End int
	// Top is the line box's top edge, Height its height and Baseline the
	// distance from Top to the baseline.
	Top, Height, Baseline float64
	// Width is the width of the content, the hyphen of a hyphenated break
	// included and the extra width of justification too.
	Width float64
	// X is the left edge of the content within the box.
	X float64
	// Hyphen is true when the line ends at a hyphenation point and a hyphen
	// is drawn after it.
	Hyphen bool
	// ParagraphEnd is true for the last line of a '\n'-separated line of
	// text.
	ParagraphEnd bool
	// Overflows is true when one unbreakable piece is wider than the box.
	Overflows bool

	h           int // hard line
	a, t        int // item range of the content (trailing spaces excluded)
	spaceExtra  float64
	letterExtra float64
}

// ParagraphLayout is a shaped paragraph broken into lines at one width.
type ParagraphLayout struct {
	sp *Shaped
	// Lines are in order from the top.
	Lines []Line
	// Width is the box width the lines were broken for and Height the sum of
	// the line heights.
	Width, Height float64

	lineBuf [1]Line // the usual one-line paragraph, with no allocation of its own
}

// offset returns the shaper's offset of the glyph at index g of the paragraph's glyphs.
func (sp *Shaped) offset(g int) (dx, dy float64) {
	i := sort.Search(len(sp.offs), func(k int) bool { return int(sp.offs[k].g) >= g })
	if i < len(sp.offs) && int(sp.offs[i].g) == g {
		return sp.offs[i].dx, sp.offs[i].dy
	}
	return 0, 0
}

// Text returns the text of line i (without hanging spaces).
func (pl *ParagraphLayout) Text(i int) string {
	l := &pl.Lines[i]
	return pl.sp.text[l.Start:l.End]
}

// HeightOf is the summed height of count lines starting at first.
func (pl *ParagraphLayout) HeightOf(first, count int) float64 {
	if count <= 0 || first >= len(pl.Lines) {
		return 0
	}
	last := min(first+count, len(pl.Lines)) - 1
	return pl.Lines[last].Top + pl.Lines[last].Height - pl.Lines[first].Top
}

// Split returns the first n lines and a continuation holding the rest exactly
// as the unsplit layout set them, moved to the top. Drawing the two parts
// draws the same lines. n is clamped to [0, len(Lines)].
func (pl *ParagraphLayout) Split(n int) (first, rest *ParagraphLayout) {
	n = max(0, min(n, len(pl.Lines)))
	first = &ParagraphLayout{sp: pl.sp, Lines: pl.Lines[:n:n], Width: pl.Width}
	if n > 0 {
		first.Height = pl.HeightOf(0, n)
	}
	rest = &ParagraphLayout{sp: pl.sp, Width: pl.Width}
	if n < len(pl.Lines) {
		shift := pl.Lines[n].Top
		rest.Lines = make([]Line, len(pl.Lines)-n)
		copy(rest.Lines, pl.Lines[n:])
		for i := range rest.Lines {
			rest.Lines[i].Top -= shift
		}
		rest.Height = pl.Height - shift
	}
	return first, rest
}

// Layout breaks the paragraph into lines for a box of the given width, by
// first fit over the UAX #14 opportunities (plus soft hyphens and hyphenator
// points where UAX #14 offers none). A line takes the last opportunity at
// which its content, without trailing spaces, fits; trailing spaces hang.
// At a hyphenation point the hyphen's width counts. A piece that fits no
// opportunity stays whole on its own line, which then has Overflows set.
// A width that is infinite (math.Inf(1)) sets every hard line on one line.
func (sp *Shaped) Layout(width float64) *ParagraphLayout {
	return sp.layoutFrom(width, 0)
}

// layoutFrom lays out from the line that starts at text offset from; the
// first line gets the first-line indent only when from is the start of a hard
// line.
func (sp *Shaped) layoutFrom(width float64, from int) *ParagraphLayout {
	pl := &ParagraphLayout{sp: sp, Width: width}
	pl.Lines = pl.lineBuf[:0]
	h0 := 0
	for h0 < len(sp.hls) && sp.hls[h0].end < from {
		h0++
	}
	top := 0.0
	for h := h0; h < len(sp.hls); h++ {
		hl := &sp.hls[h]
		a := hl.i0
		first := true
		if h == h0 && from > hl.start {
			a = sort.Search(hl.i1-hl.i0, func(k int) bool { return int(sp.items[hl.i0+k].start) >= from }) + hl.i0
			first = false
		}
		if hl.i0 == hl.i1 {
			l := Line{Start: hl.start, End: hl.start, h: h, a: a, t: a, ParagraphEnd: true, Top: top}
			asc, desc := sp.emptyBox(hl)
			l.Height, l.Baseline = asc+desc, asc
			sp.place(&l, hl, width, first)
			top += l.Height
			pl.Lines = append(pl.Lines, l)
			continue
		}
		opPtr := hl.o0
		var plan []int
		if sp.p.Breaking == BreakKnuthPlass && !isInf(width) {
			if plan = sp.kpBreak(h, a, first, width); plan == nil {
				sp.warnOnce("Knuth-Plass breaking not possible for a paragraph; broken greedily")
			}
		}
		pi := 0
		for a < hl.i1 {
			for opPtr < hl.o1 && int(sp.opps[opPtr].item) <= a {
				opPtr++
			}
			ind := 0.0
			if first {
				ind = sp.indent
			}
			avail := width - ind
			best := -1
			planned := pi < len(plan)
			if planned {
				best = plan[pi]
				pi++
			}
			for k := opPtr; !planned && k < hl.o1; k++ {
				o := sp.opps[k]
				w := sp.contentWidth(h, a, int(o.item), o.hyph)
				if w <= avail+fitEps {
					best = k
				} else {
					break
				}
			}
			over := false
			if best >= 0 {
				o := sp.opps[best]
				w := sp.contentWidth(h, a, int(o.item), o.hyph)
				if sp.align == AlignJustify {
					// Spaces may shrink by a third of their width.
					for i := a; i < int(o.item); i++ {
						if sp.items[i].flags&itemStretch != 0 && i < max(a, int(sp.trim[int(o.item)+h])) {
							w -= sp.items[i].adv / 3
						}
					}
				}
				over = w > avail+fitEps
			}
			if best < 0 {
				best = opPtr
				over = true
			}
			o := sp.opps[best]
			n := int(o.item)
			t := max(a, int(sp.trim[n+h]))
			if o.hyph {
				t = n
			}
			l := Line{h: h, a: a, t: t, Hyphen: o.hyph, Overflows: over, ParagraphEnd: n == hl.i1, Top: top}
			if t > a {
				// Items of a right-to-left run are in display order, so the
				// text range is the extent of all of them.
				l.Start, l.End = int(sp.items[a].start), int(sp.items[a].end)
				for k := a + 1; k < t; k++ {
					l.Start = min(l.Start, int(sp.items[k].start))
					l.End = max(l.End, int(sp.items[k].end))
				}
			} else {
				l.Start = int(sp.items[a].start)
				l.End = l.Start
			}
			l.Width = sp.cum[t+h] - sp.cum[a+h]
			if o.hyph {
				l.Width += sp.hyphenWidth(n)
			}
			sp.box(&l)
			sp.place(&l, hl, width, first)
			top += l.Height
			pl.Lines = append(pl.Lines, l)
			a = n
			first = false
		}
	}
	pl.Height = top
	return pl
}

// contentWidth is the width of items [a, n) of hard line h as a line ends
// before item n: trailing hanging spaces are dropped and a hyphen added.
func (sp *Shaped) contentWidth(h, a, n int, hyph bool) float64 {
	t := n
	if !hyph {
		t = max(a, int(sp.trim[n+h]))
	}
	w := sp.cum[t+h] - sp.cum[a+h]
	if hyph {
		w += sp.hyphenWidth(n)
	}
	return w
}

// metricsAt returns the ascent and descent boxes of a font at a size, in
// points: hhea (or the typographic values with USE_TYPO_METRICS) plus half
// the line gap on each side.
func faceBox(f *FontFace, size float64) (asc, desc float64) {
	m := f.metrics()
	upem := float64(f.Font.UnitsPerEm())
	a, d, g := float64(m.Ascender), float64(m.Descender), float64(m.LineGap)
	if m.UseTypoMetrics {
		a, d, g = float64(m.TypoAscent), float64(m.TypoDescent), float64(m.TypoLineGap)
	}
	return float64((a+float64(g/2))*size) / upem, float64((-d+float64(g/2))*size) / upem
}

func (sp *Shaped) emptyBox(hl *hardLine) (asc, desc float64) {
	st := &sp.styles[hl.emptySpan]
	asc, desc = faceBox(hl.emptyFace, st.Size)
	if st.LineHeight > 0 {
		extra := (float64(st.LineHeight*st.Size) - (asc + desc)) / 2
		asc, desc = asc+float64(extra), desc+float64(extra)
	}
	return
}

// box computes the line box of a line from its items.
func (sp *Shaped) box(l *Line) {
	var asc, desc float64
	set := false
	add := func(a, d float64) {
		if !set || a > asc {
			asc = a
		}
		if !set || d > desc {
			desc = d
		}
		set = true
	}
	var topH, bottomH float64
	for i := l.a; i < l.t; i++ {
		it := &sp.items[i]
		st := &sp.styles[it.span]
		if it.flags&itemInline != 0 {
			obj := sp.p.Spans[it.span].Inline
			// The line always holds the strut of the text the object is in.
			fa, fd := faceBox(it.face, it.size)
			sa, sd := fa, fd
			if st.LineHeight > 0 {
				extra := (float64(st.LineHeight*it.size) - (fa + fd)) / 2
				sa, sd = fa+float64(extra), fd+float64(extra)
			}
			add(sa, sd)
			if obj.FixedLine {
				continue
			}
			above, below, ok := obj.extent(fa, fd)
			switch {
			case !ok && obj.Align == InlineTop:
				topH = max(topH, obj.Height)
			case !ok:
				bottomH = max(bottomH, obj.Height)
			default:
				add(above, below)
			}
			continue
		}
		a, d := faceBox(it.face, it.size)
		if st.LineHeight > 0 {
			extra := (float64(st.LineHeight*it.size) - (a + d)) / 2
			a, d = a+float64(extra), d+float64(extra)
		} else {
			a += it.raise
			d = max(0, d-it.raise)
		}
		add(a, d)
	}
	if topH > 0 || bottomH > 0 {
		if !set {
			if hl := &sp.hls[l.h]; hl.emptyFace != nil {
				asc, desc = sp.emptyBox(hl)
				set = true
			}
		}
		if t := asc + desc; topH > t {
			desc += topH - t
		} else if bottomH > t {
			asc += bottomH - t
		}
	}
	if l.Hyphen && l.t > l.a {
		it := &sp.items[l.t-1]
		st := &sp.styles[it.span]
		a, d := faceBox(it.face, it.size)
		if st.LineHeight > 0 {
			extra := (float64(st.LineHeight*it.size) - (a + d)) / 2
			a, d = a+float64(extra), d+float64(extra)
		}
		add(a, d)
	}
	if !set {
		hl := &sp.hls[l.h]
		if hl.emptyFace != nil {
			asc, desc = sp.emptyBox(hl)
		}
	}
	l.Height, l.Baseline = asc+desc, asc
}

// place aligns a line within its box and spreads justification.
func (sp *Shaped) place(l *Line, hl *hardLine, width float64, first bool) {
	ind := 0.0
	if first {
		ind = sp.indent
	}
	r0, r1 := 0.0, width
	if hl.rtl {
		r1 -= ind
	} else {
		r0 += ind
	}
	avail := r1 - r0
	al := sp.align
	switch al {
	case AlignStart, AlignJustify:
		if hl.rtl {
			al = AlignRight
		} else {
			al = AlignLeft
		}
	case AlignEnd:
		if hl.rtl {
			al = AlignLeft
		} else {
			al = AlignRight
		}
	}
	if sp.align == AlignJustify && !l.ParagraphEnd && !l.Overflows && !isInf(avail) {
		extra := avail - l.Width
		// A negative extra is a line the optimal breaker squeezed.
		if extra != 0 {
			n := 0
			for i := l.a; i < l.t; i++ {
				if sp.items[i].flags&itemStretch != 0 {
					n++
				}
			}
			switch {
			case n > 0:
				l.spaceExtra = extra / float64(n)
				l.Width = avail
			case sp.jls && l.t-l.a > 1:
				gaps := l.t - l.a - 1
				if l.Hyphen {
					gaps++
				}
				l.letterExtra = extra / float64(gaps)
				l.Width = avail
			}
		}
	}
	if l.Overflows || isInf(avail) {
		if hl.rtl && !isInf(avail) {
			l.X = r1 - l.Width
		} else {
			l.X = r0
		}
		return
	}
	switch al {
	case AlignLeft:
		l.X = r0
	case AlignRight:
		l.X = r1 - l.Width
	case AlignCenter:
		l.X = r0 + float64((avail-l.Width)/2)
	}
}

func isInf(f float64) bool { return f > 1e300 }

// MinContent is the width of the widest piece between break opportunities,
// counting the hyphen where a piece ends at a hyphenation point. MaxContent is
// the width of the longest line with nothing wrapped, first-line indent
// included. Trailing spaces do not count.
func (sp *Shaped) MinContent() float64 { sp.content(); return sp.minContent }

// MaxContent: see [Shaped.MinContent].
func (sp *Shaped) MaxContent() float64 { sp.content(); return sp.maxContent }

func (sp *Shaped) content() {
	if sp.haveContent {
		return
	}
	sp.haveContent = true
	for h := range sp.hls {
		hl := &sp.hls[h]
		if hl.i0 == hl.i1 {
			continue
		}
		mw := sp.contentWidth(h, hl.i0, hl.i1, false) + sp.indent
		if mw > sp.maxContent {
			sp.maxContent = mw
		}
		a := hl.i0
		for k := hl.o0; k < hl.o1; k++ {
			o := sp.opps[k]
			if int(o.item) <= a {
				continue
			}
			w := sp.contentWidth(h, a, int(o.item), o.hyph)
			if w > sp.minContent {
				sp.minContent = w
			}
			a = int(o.item)
		}
	}
}

// Draw paints count lines starting at first onto c with the box's top-left
// corner at (x, y), in page coordinates. Per line the items are put in
// display order (UAX #9 rule L2 on the items' levels) and neighbours of one
// font, size, colour and level become one [GlyphRun], with the letter
// spacing and justification already in the glyph advances. Underline and
// strike-through are filled rectangles; links are reported with
// [Canvas.Link], one rectangle per line the link covers.
func (pl *ParagraphLayout) Draw(c Canvas, x, y float64, first, count int) {
	if count <= 0 {
		return
	}
	for i := first; i < min(first+count, len(pl.Lines)); i++ {
		pl.sp.drawLine(c, &pl.Lines[i], x, y)
	}
}

var orderPool = sync.Pool{New: func() any { return new([]drawItem) }}

// lineSlabs is the backing storage for the glyphs and clusters of one line's runs.
type lineSlabs struct {
	g []Glyph
	c []Cluster
}

var slabPool = sync.Pool{New: func() any { return new(lineSlabs) }}

type drawItem struct {
	it    *item
	hyph  bool
	hg    hyphGlyph
	level uint8
}

func (sp *Shaped) drawLine(c Canvas, l *Line, ox, oy float64) {
	n := l.t - l.a
	// The line's items are ordered in a scratch slice taken from a pool: a line has about
	// as many items as characters, and drawing is where most allocation used to be.
	ob := orderPool.Get().(*[]drawItem)
	order := (*ob)[:0]
	defer func() {
		clear(order) // drop the item pointers
		*ob = order[:0]
		orderPool.Put(ob)
	}()
	nGlyphs := 0
	for i := l.a; i < l.t; i++ {
		order = append(order, drawItem{it: &sp.items[i], level: sp.items[i].level})
		nGlyphs += int(sp.items[i].g1 - sp.items[i].g0)
	}
	// One backing array per line serves every run's glyphs and clusters; a run
	// is cut to its own length when it ends, so appending to one never reaches
	// the next.
	// The slabs are pooled: the canvas may keep nothing past the GlyphRun call, so a line's
	// backing arrays are free again once the line is drawn. Stale contents are never read,
	// because every run appends over the slab from its start.
	slabs := slabPool.Get().(*lineSlabs)
	defer slabPool.Put(slabs)
	if cap(slabs.g) < nGlyphs+1 {
		slabs.g = make([]Glyph, nGlyphs+1, nGlyphs+1+nGlyphs/4)
	}
	// A cluster has at least one glyph, so the glyph count bounds the cluster count.
	if cap(slabs.c) < nGlyphs+1 {
		slabs.c = make([]Cluster, nGlyphs+1, nGlyphs+1+nGlyphs/4)
	}
	glyphSlab := slabs.g[:nGlyphs+1]
	clusterSlab := slabs.c[:nGlyphs+1]
	if l.Hyphen && n > 0 {
		last := &sp.items[l.t-1]
		hg := sp.hyphenFor(last.face, last.size)
		if hg.ok {
			order = append(order, drawItem{it: last, hyph: true, hg: hg, level: last.level})
		}
	}
	if len(order) == 0 {
		return
	}
	// Rule L2: from the highest level down to the lowest odd one, reverse
	// every maximal sequence at that level or higher.
	maxL, minOdd := uint8(0), uint8(255)
	for _, d := range order {
		if d.level > maxL {
			maxL = d.level
		}
		if d.level&1 == 1 && d.level < minOdd {
			minOdd = d.level
		}
	}
	for lv := maxL; lv >= minOdd && lv > 0; lv-- {
		for i := 0; i < len(order); {
			if order[i].level < lv {
				i++
				continue
			}
			j := i
			for j < len(order) && order[j].level >= lv {
				j++
			}
			for a, b := i, j-1; a < b; a, b = a+1, b-1 {
				order[a], order[b] = order[b], order[a]
			}
			i = j
		}
	}

	pen := ox + l.X
	if sp.single && sp.ds != nil {
		// A paragraph that is one line draws its page numbers as wide as their digits, so what
		// follows them closes up; a line aligned to the end or the centre moves by what was saved.
		saved := 0.0
		for _, d := range order {
			if o := sp.p.Spans[d.it.span].Inline; d.it.flags&itemInline != 0 && o != nil && o.Number != nil && sp.exactWidth(o.Number) {
				_, w := numberGlyphs(d.it.face, d.it.size, o.Number.Kind.text(sp.ds), 0)
				saved += d.it.adv - w
			}
		}
		switch sp.align {
		case AlignRight, AlignEnd:
			pen += saved
		case AlignCenter:
			pen += float64(saved / 2)
		}
	}
	baseY := oy + l.Top + l.Baseline
	lineTop := oy + l.Top

	type run struct {
		gr      GlyphRun
		pal     ColorPalette
		first   drawItem
		lastEnd int
		lastSt  int
		t0      int // where a left-to-right run's text starts in sp.text
	}
	var curBuf run
	var cur *run
	runs := make([]run, 0, 2)
	flush := func() {
		if cur == nil {
			return
		}
		if len(cur.gr.Glyphs) == 0 {
			cur = nil
			return
		}
		if cur.gr.RTL {
			// Clusters were gathered in display order.
			cl := cur.gr.Clusters
			for a, b := 0, len(cl)-1; a < b; a, b = a+1, b-1 {
				cl[a], cl[b] = cl[b], cl[a]
			}
		}
		ng, nc := len(cur.gr.Glyphs), len(cur.gr.Clusters)
		cur.gr.Glyphs = cur.gr.Glyphs[:ng:ng]
		cur.gr.Clusters = cur.gr.Clusters[:nc:nc]
		if ng <= len(glyphSlab) && nc <= len(clusterSlab) && ng > 0 && &cur.gr.Glyphs[0] == &glyphSlab[:1][0] {
			glyphSlab, clusterSlab = glyphSlab[ng:], clusterSlab[min(nc, len(clusterSlab)):]
		}
		runs = append(runs, *cur)
		cur = nil
	}
	type seg struct {
		x0, x1  float64
		st      *TextStyle
		it      *item
		linkKey *Link
		text    string
		// own is a link around an inline object: it covers the object's box.
		own    bool
		oy, oh float64
	}
	var decor []seg
	var links []seg
	extend := func(list *[]seg, key func(s *seg) bool, x0, x1 float64, st *TextStyle, it *item, lk *Link) {
		if n := len(*list); n > 0 {
			s := &(*list)[n-1]
			if key(s) && !s.own && absf(s.x1-x0) < 1e-6 {
				s.x1 = x1
				if lk != nil && it.flags&itemInline == 0 {
					s.text += sp.text[it.start:it.end]
				}
				return
			}
		}
		txt := ""
		if lk != nil && it.flags&itemInline == 0 {
			txt = sp.text[it.start:it.end]
		}
		*list = append(*list, seg{x0: x0, x1: x1, st: st, it: it, linkKey: lk, text: txt})
	}
	for di := range order {
		d := &order[di]
		it := d.it
		st := &sp.styles[it.span]
		rtl := d.level&1 == 1
		if it.flags&itemInline != 0 && cur != nil && !cur.gr.RTL && sp.p.Spans[it.span].Inline.Number != nil {
			// The space before a page number is room, not text: the run ends at the word.
			if g := &cur.gr; len(g.Glyphs) > 1 && len(g.Clusters) > 0 && strings.HasSuffix(g.Text, " ") {
				if cl := g.Clusters[len(g.Clusters)-1]; cl.GlyphEnd-cl.GlyphStart == 1 && cl.TextEnd-cl.TextStart == 1 && cl.GlyphEnd == len(g.Glyphs) {
					g.Glyphs, g.Clusters, g.Text = g.Glyphs[:len(g.Glyphs)-1], g.Clusters[:len(g.Clusters)-1], g.Text[:len(g.Text)-1]
				}
			}
		}
		same := cur != nil && cur.first.it.span == it.span && cur.first.it.face == it.face && cur.gr.Size == it.size && cur.gr.RTL == rtl &&
			cur.gr.Hyphen == d.hyph && cur.gr.Raise == it.raise && *sp.styles[cur.first.it.span].Color == *st.Color
		if same && !d.hyph {
			if rtl {
				same = int(it.end) == cur.lastSt
			} else {
				same = int(it.start) == cur.lastEnd
			}
		}
		if same && d.hyph {
			same = false
		}
		if !same {
			flush()
			curBuf = run{first: *d, t0: int(it.start)}
			cur = &curBuf
			if st.Palette != nil {
				cur.pal = *st.Palette
			}
			cur.gr = GlyphRun{Font: it.face, Size: it.size, Color: *st.Color, Y: baseY - it.raise, RTL: rtl, Hyphen: d.hyph, Raise: it.raise,
				Glyphs: glyphSlab[:0], Clusters: clusterSlab[:0]}
			cur.lastSt, cur.lastEnd = int(it.start), int(it.end)
			if d.hyph {
				cur.gr.Text = "\u00ad"
			}
		}
		x0 := pen
		if it.flags&itemInline != 0 {
			flush()
			obj := sp.p.Spans[it.span].Inline
			if obj.Number != nil {
				room := it.adv
				if sp.exactWidth(obj.Number) {
					_, room = numberGlyphs(it.face, it.size, obj.Number.Kind.text(sp.ds), 0)
				}
				sp.drawNumber(c, it, st, obj.Number, pen, baseY, room)
				pen += room
				continue
			}
			if obj.Number != nil {
				room := it.adv
				if sp.exactWidth(obj.Number) {
					_, room = numberGlyphs(it.face, it.size, obj.Number.Kind.text(sp.ds), 0)
				}
				sp.drawNumber(c, it, st, obj.Number, pen, baseY, room)
				pen += room
				continue
			}
			fa, fd := faceBox(it.face, it.size)
			top := obj.top(baseY, lineTop, l.Height, fa, fd)
			var alt *GlyphRun
			if obj.Alt != "" && !obj.Artifact && obj.AltAsText {
				if id := it.face.Font.GlyphIndex(' '); id != 0 {
					alt = &GlyphRun{Font: it.face, Size: it.size, Color: *st.Color, Y: baseY - it.raise, Raise: it.raise,
						Glyphs: []Glyph{{ID: uint16(id), X: pen}}}
				}
			}
			obj.draw(c, Frame{X: pen, Y: top, W: obj.Width, H: obj.Height}, alt)
			pen += it.adv
			if st.Link != nil {
				lk := st.Link
				links = append(links, seg{x0: x0, x1: pen, st: st, it: it, linkKey: lk, own: true, oy: top, oh: obj.Height})
			}
			continue
		}
		if d.hyph {
			cur.gr.Glyphs = append(cur.gr.Glyphs, Glyph{ID: d.hg.id, X: pen, Advance: d.hg.adv})
			cur.gr.Clusters = append(cur.gr.Clusters, Cluster{TextStart: 0, TextEnd: 2, GlyphStart: 0, GlyphEnd: 1, Simple: false})
			pen += d.hg.adv
		} else {
			gl := sp.glyphs[it.g0:it.g1]
			last := di == len(order)-1
			stretch := it.flags&itemStretch != 0
			pos := int(it.start)
			plainDone := false
			if sp.plain && !rtl && !disablePlainRun {
				// Plain text: a glyph is a character and a cluster is a glyph, so the item is drawn
				// in one pass and the run's text is cut once, at its end.
				ex := l.letterExtra
				if stretch {
					ex = l.spaceExtra + l.letterExtra
				}
				gs, t0 := len(cur.gr.Glyphs), cur.t0
				for k := range gl {
					e := ex
					if last && k == len(gl)-1 {
						e = 0 // the line's last cluster takes no extra
					}
					adv := gl[k].adv + e
					cur.gr.Glyphs = append(cur.gr.Glyphs, Glyph{ID: gl[k].id, X: pen, Y: negZero, Advance: adv})
					pen += adv
					cur.gr.Clusters = append(cur.gr.Clusters, Cluster{TextStart: pos - t0 + k, TextEnd: pos - t0 + k + 1, GlyphStart: gs + k, GlyphEnd: gs + k + 1, Simple: true})
				}
				if len(gl) > 0 {
					cur.gr.Text = sp.text[t0 : pos+len(gl)]
					cur.lastEnd = pos + len(gl)
				}
				plainDone = true
			}
			for gi := 0; !plainDone && gi < len(gl); {
				// One cluster: the glyph that starts it and those that follow with no length.
				gj := gi + 1
				for gj < len(gl) && gl[gj].clen == 0 {
					gj++
				}
				clen := int(gl[gi].clen)
				extra := 0.0
				if stretch {
					extra += l.spaceExtra
				}
				extra += l.letterExtra
				if last && gj == len(gl) {
					extra = 0
				}
				gs := len(cur.gr.Glyphs)
				for k := gi; k < gj; k++ {
					g := &gl[k]
					adv := g.adv
					if k == gj-1 {
						adv += extra
					}
					var dx, dy float64
					if g.off {
						dx, dy = sp.offset(int(it.g0) + k)
					}
					cur.gr.Glyphs = append(cur.gr.Glyphs, Glyph{ID: g.id, X: pen + dx, Y: -dy, Advance: adv})
					pen += adv
				}
				txt := sp.text[pos : pos+clen]
				cl := Cluster{GlyphStart: gs, GlyphEnd: len(cur.gr.Glyphs)}
				if rtl {
					// Text: logical order, so a right-to-left run is prepended.
					cl.TextStart, cl.TextEnd = 0, len(txt) // shifted below
					cur.gr.Text = txt + cur.gr.Text
					for k := range cur.gr.Clusters {
						cur.gr.Clusters[k].TextStart += len(txt)
						cur.gr.Clusters[k].TextEnd += len(txt)
					}
					cur.lastSt = int(it.start)
				} else {
					// A left-to-right run covers contiguous text, so its text is a slice of the paragraph's.
					cl.TextStart = pos - cur.t0
					cl.TextEnd = cl.TextStart + clen
					cur.gr.Text = sp.text[cur.t0 : pos+clen]
					cur.lastEnd = pos + clen
				}
				if len(txt) == 1 && txt[0] < utf8.RuneSelf {
					cl.Simple = gj-gi == 1
				} else {
					r, w := utf8.DecodeRuneInString(txt)
					cl.Simple = w == len(txt) && r != utf8.RuneError && gj-gi == 1
				}
				cur.gr.Clusters = append(cur.gr.Clusters, cl)
				pos += clen
				gi = gj
			}
		}
		if !d.hyph {
			if st.Underline || st.Strike {
				extend(&decor, func(s *seg) bool {
					return s.it.face == it.face && s.it.size == it.size && *sp.styles[s.it.span].Color == *st.Color &&
						sp.styles[s.it.span].Underline == st.Underline && sp.styles[s.it.span].Strike == st.Strike && s.it.raise == it.raise
				}, x0, pen, st, it, nil)
			}
			if st.Link != nil {
				lk := st.Link
				extend(&links, func(s *seg) bool { return s.linkKey == lk }, x0, pen, st, it, lk)
			}
		}
	}
	flush()
	for ri := range runs {
		r := &runs[ri]
		if r.gr.Hyphen || r.gr.Font.colors() == nil {
			c.GlyphRun(&r.gr) // nothing to split: no colour glyphs
			continue
		}
		for _, part := range splitColorLayersIn(&r.gr, r.pal) {
			c.GlyphRun(part)
		}
	}
	for _, s := range decor {
		m := s.it.face.metrics()
		k := s.it.size / float64(s.it.face.Font.UnitsPerEm())
		by := baseY - s.it.raise
		if s.st.Underline {
			th := float64(m.UnderlineThickness) * k
			if th <= 0 {
				th = 0.05 * s.it.size
			}
			th = max(th, 0.25)
			pos := float64(m.UnderlinePosition) * k
			if m.UnderlinePosition == 0 {
				pos = -0.1 * s.it.size
			}
			c.FillRect(Frame{X: s.x0, Y: by - pos, W: s.x1 - s.x0, H: th}, *s.st.Color)
		}
		if s.st.Strike {
			th := float64(m.StrikeoutSize) * k
			if th <= 0 {
				th = 0.05 * s.it.size
			}
			th = max(th, 0.25)
			pos := float64(m.StrikeoutPosition) * k
			if m.StrikeoutPosition == 0 {
				pos = 0.3 * s.it.size
			}
			c.FillRect(Frame{X: s.x0, Y: by - pos, W: s.x1 - s.x0, H: th}, *s.st.Color)
		}
	}
	for _, s := range links {
		lk := *s.linkKey
		lk.Contents = strings.TrimSpace(s.text)
		if s.own {
			c.Link(Frame{X: s.x0, Y: s.oy, W: s.x1 - s.x0, H: s.oh}, lk)
			continue
		}
		c.Link(Frame{X: s.x0, Y: lineTop, W: s.x1 - s.x0, H: l.Height}, lk)
	}
}

func absf(f float64) float64 {
	if f < 0 {
		return -f
	}
	return f
}

// words returns the text of every line joined by single spaces.
func (pl *ParagraphLayout) words() string {
	var b strings.Builder
	for i := range pl.Lines {
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(pl.Text(i))
	}
	return b.String()
}
