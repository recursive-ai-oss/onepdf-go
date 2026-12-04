package layout

import (
	"math"
	"slices"
)

// The usual cell, label or heading is one short line of plain text in one font. Running it through
// the whole paragraph pipeline (items, break opportunities, prefix sums, a line table, a draw pass
// that puts items in display order) costs several times what shaping it does. simpleText takes
// that case directly and gives the answer the pipeline would: the same glyphs at the same
// positions in one run, with the same line box. Anything it cannot vouch for returns false and
// the paragraph goes the long way:
//
//   - one plain span of printable ASCII, no leading or trailing space, no inline object,
//     hyphenator, indent, letter spacing, language, features, script position, decoration, link
//     or palette, greedy breaking, left-to-right;
//   - a face that is not a standard font and has no colour glyphs, and whose shaper gave one
//     glyph per character (no ligature, mark or missing glyph);
//   - a finite width that holds the line, and a height that holds the line box.
//
// The width of the line is summed glyph by glyph where the pipeline sums words, so the two can
// differ in the last bit of a float. A paragraph that only just fits at a width is the one place
// where that could matter, and it still lays out as one line either way.
func (t *TextBlock) simpleText(ctx *Context, c Constraint) (Result, bool) {
	if disableSimpleText || !finite(c.W) || c.W <= 0 {
		return Result{}, false
	}
	p := &t.Paragraph
	text, st, face, ok := t.plainStart(ctx)
	if !ok {
		return Result{}, false
	}
	e := ctx.Engine
	if ctx.texts[t] != nil || (len(ctx.tags) > 0 && ctx.tags[t] != nil) {
		return Result{}, false
	}
	// Too long for the width however it is kerned: leave it to the pipeline before shaping it.
	if lo := face.minASCIIAdvance(); lo > 0 && float64(len(text))*0.5*lo*st.Size > c.W+fitEps {
		return Result{}, false
	}
	if err := e.shaper.Shape(&e.run, text, face.Font, dirOptions[0]...); err != nil {
		return Result{}, false
	}
	run := &e.run
	ng := run.Len()
	if ng != len(text) {
		return Result{}, false
	}
	upem := float64(face.Font.UnitsPerEm())
	size := st.Size
	glyphs := carve(&e.glyphArena, ng, ng, 1024)
	width := 0.0
	for i := 0; i < ng; i++ {
		if run.Glyphs[i] == 0 || run.Clusters[i] != i || run.OffsetX[i] != 0 || run.OffsetY[i] != 0 {
			return Result{}, false
		}
		adv := float64(run.AdvanceX[i]) * size / upem
		glyphs[i] = glyphRec{id: uint16(run.Glyphs[i]), adv: adv}
		width += adv
	}
	if !(width <= c.W+fitEps) {
		return Result{}, false
	}
	// The line box: the font's ascent and descent, spread out to the line height when the style sets one.
	asc, desc := faceBox(face, size)
	if st.LineHeight > 0 {
		extra := (float64(st.LineHeight*size) - (asc + desc)) / 2
		asc, desc = asc+float64(extra), desc+float64(extra)
	} else {
		desc = max(0, desc)
	}
	height := asc + desc
	if finite(c.H) && height > c.H+fitEps {
		return Result{}, false
	}
	x := 0.0
	switch p.Align {
	case AlignRight, AlignEnd:
		x = c.W - width
	case AlignCenter:
		x = float64((c.W - width) / 2)
	}
	var tg *Tag
	if !(ctx.noPara > 0 && t.Role == 0) {
		if tg = ctx.newTag(t.role()); tg != nil && t.Lang != "" {
			tg.Lang = t.Lang
		}
	}
	node := ctx.allocText(Node{W: c.W, H: height, Name: "Text", Tag: tg, Text: text},
		simpleLine{glyphs: glyphs, text: text, face: face, size: size, color: *st.Color, x: x, baseline: asc})
	return Result{Status: Complete, W: c.W, H: height, Node: node}, true
}

// disableSimpleText turns the direct path off, for the test that compares it with the pipeline.
var disableSimpleText bool

// disablePlainPaint makes a line drawn on a PDF page take the general glyph-run path, for the
// test that compares the two.
var disablePlainPaint bool

// negZero is what the pipeline writes as the vertical offset of a glyph the shaper did not move.
var negZero = math.Copysign(0, -1)

// simpleLine is the one line simpleText placed, kept until it is drawn.
type simpleLine struct {
	glyphs   []glyphRec
	text     string
	face     *FontFace
	size     float64
	color    Color
	x        float64
	baseline float64
}

func (s *simpleLine) paint(cv Canvas, d *DrawState, ox, oy float64) {
	if pc, ok := cv.(*pdfCanvas); ok && !disablePlainPaint && s.face.Standard == "" && s.size > 0 && len(s.glyphs) > 0 {
		pc.plainRun(s, ox+s.x, oy+s.baseline)
		return
	}
	n := len(s.glyphs)
	slabs := slabPool.Get().(*lineSlabs)
	if cap(slabs.g) < n {
		slabs.g = make([]Glyph, n, n+n/4)
	}
	if cap(slabs.c) < n {
		slabs.c = make([]Cluster, n, n+n/4)
	}
	gl, cl := slabs.g[:n:n], slabs.c[:n:n]
	pen := ox + s.x
	for i := range s.glyphs {
		g := &s.glyphs[i]
		gl[i] = Glyph{ID: g.id, X: pen, Y: negZero, Advance: g.adv}
		pen += g.adv
		cl[i] = Cluster{TextStart: i, TextEnd: i + 1, GlyphStart: i, GlyphEnd: i + 1, Simple: true}
	}
	r := GlyphRun{Font: s.face, Size: s.size, Color: s.color, Y: oy + s.baseline, Glyphs: gl, Text: s.text, Clusters: cl}
	cv.GlyphRun(&r)
	slabPool.Put(slabs)
}

// plainStart checks what a plain line needs whatever its width, and returns its text, resolved
// style and first face.
func (t *TextBlock) plainStart(ctx *Context) (text string, st TextStyle, face *FontFace, ok bool) {
	p := &t.Paragraph
	if len(p.Spans) != 1 || p.Spans[0].Inline != nil || p.Hyphenator != nil || p.FirstLineIndent != 0 || p.Breaking != 0 || ctx.dir == RTL {
		return
	}
	if p.Direction != Auto && p.Direction != LTR {
		return
	}
	text = p.Spans[0].Text
	if len(text) == 0 || text[0] == ' ' || text[len(text)-1] == ' ' || len(text) > 4096 || !isPlainText(text) {
		return
	}
	e := ctx.Engine
	var ce *chainEntry
	// Most plain text sets no style of its own, so what the defaults make of it is the same
	// answer every time: keep it while the defaults stay as they were.
	unstyled := styleEqual(&p.Style, &TextStyle{}) && styleEqual(&p.Spans[0].Style, &TextStyle{})
	if c := &ctx.plain; unstyled && c.ce != nil && styleEqual(&e.Defaults, &c.defaults) {
		st, ce, face = c.st, c.ce, c.face
	} else {
		base := e.Defaults.merge(&p.Style)
		if p.Style.LineHeight == 0 && e.Defaults.LineHeight == 0 {
			base.LineHeight = DefaultLineHeight
		}
		st = base.merge(&p.Spans[0].Style)
		if st.Palette != nil || st.Script != ScriptNormal || st.Language != "" || len(st.Features) > 0 || st.LetterSpacing != 0 || st.Underline || st.Strike || st.Link != nil {
			return
		}
		st.finish()
		var err error
		ce, err = e.chainFor(&st)
		if err != nil {
			return
		}
		face = ce.faces[0]
		if face.Standard != "" || face.colors() != nil {
			return
		}
		if unstyled {
			*c = plainCache{defaults: e.Defaults, st: st, ce: ce, face: face}
		}
	}
	if len(ce.faces) > 1 {
		// With fallback fonts the text may be split between faces; only one run is simple.
		n := 0
		for fr := range ce.chain.Runs(text) {
			if fr.Font != 0 || fr.Start != 0 || fr.End != len(text) {
				return
			}
			n++
		}
		if n != 1 {
			return
		}
	}
	return text, st, face, true
}

// disableSimpleMinMax makes MinMax shape every plain line through the paragraph pipeline, for the
// test that compares the two.
var disableSimpleMinMax bool

// simpleMinMax is MinMax for a line of letters, digits and single spaces, which the paragraph
// pipeline cuts into words and spaces with a break opportunity after each space and nowhere else
// (a full stop between digits does not break either). The widths are summed the way the
// pipeline sums them: a word's advance from its glyphs left to right, then prefix sums over words
// and spaces, and a word's width as the difference of two prefix sums, so the result is the same
// to the last bit.
func (t *TextBlock) simpleMinMax(ctx *Context) (mn, mx float64, ok bool) {
	if disableSimpleMinMax || disableSimpleText {
		return
	}
	if ctx.texts[t] != nil {
		return
	}
	text, st, face, ok := t.plainStart(ctx)
	if !ok {
		return
	}
	for i := 0; i < len(text); i++ {
		c := text[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case c == ' ':
			if text[i+1] == ' ' { // the text does not end in a space
				return 0, 0, false
			}
		case c == '.':
			if i == 0 || i+1 == len(text) || text[i-1] < '0' || text[i-1] > '9' || text[i+1] < '0' || text[i+1] > '9' {
				return 0, 0, false
			}
		default:
			return 0, 0, false
		}
	}
	e := ctx.Engine
	if err := e.shaper.Shape(&e.run, text, face.Font, dirOptions[0]...); err != nil {
		return 0, 0, false
	}
	run := &e.run
	if run.Len() != len(text) {
		return 0, 0, false
	}
	upem := float64(face.Font.UnitsPerEm())
	size := st.Size
	cum := 0.0    // prefix sum up to the current item
	wordAt := 0.0 // prefix sum where the current word began
	word := 0.0   // the current word's advance
	inWord := false
	flush := func() {
		if !inWord {
			return
		}
		cum += word
		if w := cum - wordAt; w > mn {
			mn = w
		}
		inWord, word = false, 0
	}
	for i := 0; i < len(text); i++ {
		if run.Glyphs[i] == 0 || run.Clusters[i] != i || run.OffsetX[i] != 0 || run.OffsetY[i] != 0 {
			return 0, 0, false
		}
		adv := float64(run.AdvanceX[i]) * size / upem
		if text[i] == ' ' {
			flush()
			cum += adv // the space is an item of its own
			continue
		}
		if !inWord {
			inWord, wordAt = true, cum
		}
		word += adv
	}
	flush()
	return mn, cum, true
}

// plainCache is the style, font chain and face an unstyled plain line gets from the defaults it
// was worked out for.
type plainCache struct {
	defaults TextStyle
	st       TextStyle
	ce       *chainEntry
	face     *FontFace
}

// styleEqual reports whether two styles are the same in every field. Pointers are compared by
// identity, which can only make it say no more often than it must.
func styleEqual(a, b *TextStyle) bool {
	return a.Size == b.Size && a.Weight == b.Weight && a.Width == b.Width && a.Italic == b.Italic &&
		a.Color == b.Color && a.LetterSpacing == b.LetterSpacing && a.LineHeight == b.LineHeight &&
		a.Underline == b.Underline && a.Strike == b.Strike && a.Script == b.Script && a.Language == b.Language &&
		a.Link == b.Link && a.Palette == b.Palette &&
		slices.Equal(a.Families, b.Families) && slices.Equal(a.Features, b.Features)
}
