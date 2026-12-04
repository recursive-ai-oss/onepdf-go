package onepdf

import (
	"math"
	"strings"
	"unicode/utf16"

	"recursiveai.org/go/onepdf/device"
)

// TextRenderMode says how glyphs are painted (ISO 32000-2 9.3.6).
type TextRenderMode int

// The text rendering modes. The clip modes add the glyph outlines to the
// clipping region when the text object ends.
const (
	TextFill TextRenderMode = iota
	TextStroke
	TextFillStroke
	TextInvisible
	TextFillClip
	TextStrokeClip
	TextFillStrokeClip
	TextClip
)

// TextAlignment places a line of text in a span or box.
type TextAlignment int

// The alignments. Justify widens the gaps between words so a line fills the
// width; the last line of a paragraph stays left aligned.
const (
	AlignLeft TextAlignment = iota
	AlignCenter
	AlignRight
	AlignJustify
)

// ShapedGlyph is one glyph a shaping engine has chosen and placed, for
// DrawGlyphRun. Advance, DX and DY are in thousandths of the font size.
type ShapedGlyph struct {
	// GID is the glyph index in the font.
	GID int
	// Cluster is the UTF-16 index in the run's text of the first character the
	// glyph stands for. A cluster's text runs to the next larger cluster index
	// present in the run, or to the end of the text.
	Cluster int
	// Advance is how far the pen moves after the glyph.
	Advance float64
	// DX and DY offset the glyph from the pen without moving it.
	DX, DY float64
}

// Font returns the font set by SetFont, or nil.
func (b *ContentBuilder) Font() CreatedFont { return b.ts.font }

// FontSize returns the size set by SetFont, or 0.
func (b *ContentBuilder) FontSize() float64 { return b.ts.size }

// SetFont selects the font and size for the text methods. The font must come
// from the document or writer the builder draws into, and the size must be a
// positive finite number; otherwise it is ErrArgument.
func (b *ContentBuilder) SetFont(f CreatedFont, size float64) {
	if !b.okNums(size) {
		return
	}
	if f == nil || f.fontOwner() != b.host.hostOwner() {
		b.fail(argErr("the font was made by another document"))
		return
	}
	if !(size > 0) {
		b.fail(argErr("a font size must be positive"))
		return
	}
	// A run of text nearly always sets the font it set last; the resource name is kept so
	// that the lookup, which boxes the font's reference, is not repeated.
	if b.ts.font == f && b.ts.size == size {
		return // the text state already holds this font and size
	}
	if b.fontSeen != f {
		b.fontName = b.resource("Font", f.fontRef(), "")
		b.fontSeen = f
	}
	b.w.name(b.fontName)
	b.w.num(size)
	b.w.op("Tf")
	b.ts.font, b.ts.size = f, size
}

// SetCharacterSpacing adds space after every character (Tc), in text units.
func (b *ContentBuilder) SetCharacterSpacing(v float64) {
	if b.okNums(v) {
		b.w.num(v)
		b.w.op("Tc")
		b.ts.charSp = v
	}
}

// SetWordSpacing adds space after every space character (Tw).
func (b *ContentBuilder) SetWordSpacing(v float64) {
	if b.okNums(v) {
		b.w.num(v)
		b.w.op("Tw")
		b.ts.wordSp = v
	}
}

// SetTextRenderMode sets how text is painted: with the fill colour, and with
// the stroke colour and line width in the stroking modes.
func (b *ContentBuilder) SetTextRenderMode(m TextRenderMode) {
	if !b.ok() {
		return
	}
	if m < TextFill || m > TextClip {
		b.fail(argErr("unknown text render mode %d", int(m)))
		return
	}
	b.w.num(float64(m))
	b.w.op("Tr")
	b.ts.renderMd = m
}

// needFont checks that a font is set.
func (b *ContentBuilder) needFont() bool {
	if b.ts.font == nil {
		return b.fail(builderErr("no font is set: call SetFont first"))
	}
	return true
}

// encodeText turns text into the string a Tj shows. Control characters are
// skipped. It returns the code bytes and, as a convenience, the width in text
// units with the current spacing.
func (b *ContentBuilder) encodeText(text string) (codes []byte, width float64) {
	f, size := b.ts.font, b.ts.size
	note := b.host.hostNote
	for _, r := range text {
		if r < 32 || r == 0x7f {
			continue
		}
		c, adv := f.encodeRune(r, note)
		codes = append(codes, c...)
		width += float64(adv*size) + b.ts.charSp
		if f.isSpace(c) {
			width += b.ts.wordSp
		}
	}
	return codes, width
}

// textWidth is the width MeasureText reports, without writing anything.
func (b *ContentBuilder) textWidth(text string) float64 {
	f, size := b.ts.font, b.ts.size
	var width float64
	for _, r := range text {
		if r < 32 || r == 0x7f {
			continue
		}
		c, adv := f.encodeRune(r, nil)
		width += float64(adv*size) + b.ts.charSp
		if f.isSpace(c) {
			width += b.ts.wordSp
		}
	}
	return width
}

// MeasureText returns the width of text in the current font, size and
// spacing: character spacing after every character and word spacing after
// every space. Without a font it is ErrNotEditable and returns 0.
func (b *ContentBuilder) MeasureText(text string) float64 {
	if b.err != nil || !b.needFont() {
		return 0
	}
	return b.textWidth(text)
}

// DrawText shows text with the start of its baseline at (x, y). Nothing is
// shaped: no kerning, ligatures, contextual forms or reordering; characters
// go one after another in the order of the string. Control characters are
// skipped. A character the font cannot show is replaced and noted in the
// document's diagnostics.
func (b *ContentBuilder) DrawText(text string, x, y float64) {
	b.DrawTextMatrix(text, device.Matrix{A: 1, D: 1, E: x, F: y})
}

// DrawTextMatrix is DrawText with a full text matrix m, which scales, rotates
// and skews the text as well as placing it.
func (b *ContentBuilder) DrawTextMatrix(text string, m device.Matrix) {
	if !b.okNums(m.A, m.B, m.C, m.D, m.E, m.F) || !b.needFont() {
		return
	}
	codes, _ := b.encodeText(text)
	b.showLine(codes, m.A, m.B, m.C, m.D, m.E, m.F)
}

// showLine writes one text object that shows codes at the matrix.
func (b *ContentBuilder) showLine(codes []byte, a, bb, c, d, e, f float64) {
	b.w.op("BT")
	b.w.nums(a, bb, c, d, e, f)
	b.w.op("Tm")
	b.w.str(codes)
	b.w.raw(" ")
	b.w.op("Tj")
	b.w.op("ET")
}

// DrawTextAligned shows one line of text in the span from x to x+width, on
// the baseline at y. Justify, for a single line, is the same as left.
func (b *ContentBuilder) DrawTextAligned(text string, x, y, width float64, align TextAlignment) {
	if !b.okNums(x, y, width) || !b.needFont() {
		return
	}
	if align < AlignLeft || align > AlignJustify {
		b.fail(argErr("unknown alignment %d", int(align)))
		return
	}
	codes, w := b.encodeText(text)
	x0 := x
	switch align {
	case AlignCenter:
		x0 = x + contentHalf(width-w)
	case AlignRight:
		x0 = x + width - w
	}
	b.showLine(codes, 1, 0, 0, 1, x0, y)
}

// wrapLine is one line of wrapped text and where it starts in the source.
type wrapLine struct {
	text  string
	start int  // byte offset in the source text
	para  bool // the line ends its paragraph
}

// wrap splits text into lines no wider than width. Paragraphs end at a line
// feed (or CR LF, or CR); a paragraph breaks at spaces, and a word wider than
// the line breaks between characters. The space where a line breaks is not
// part of either line.
func (b *ContentBuilder) wrap(text string, width float64) []wrapLine {
	var lines []wrapLine
	f := b.ts.font
	adv := func(r rune) float64 {
		c, a := f.encodeRune(r, nil)
		w := float64(a*b.ts.size) + b.ts.charSp
		if f.isSpace(c) {
			w += b.ts.wordSp
		}
		return w
	}
	const eps = 1e-9
	pos := 0
	for pos <= len(text) {
		end := pos
		for end < len(text) && text[end] != '\n' && text[end] != '\r' {
			end++
		}
		para := text[pos:end]
		lines = b.wrapParagraph(lines, para, pos, width+eps, adv)
		if end >= len(text) {
			break
		}
		if text[end] == '\r' && end+1 < len(text) && text[end+1] == '\n' {
			end++
		}
		pos = end + 1
		if pos == len(text) {
			// A final line break ends the last paragraph; nothing follows it.
			break
		}
	}
	return lines
}

func (b *ContentBuilder) wrapParagraph(lines []wrapLine, para string, base int, width float64, adv func(rune) float64) []wrapLine {
	charW := func(r rune) float64 {
		if r < 32 || r == 0x7f {
			return 0
		}
		return adv(r)
	}
	measure := func(s string) float64 {
		var w float64
		for _, r := range s {
			w += charW(r)
		}
		return w
	}
	space := adv(' ')
	// A line is a slice of the paragraph, from its first word to its last: the
	// words are separated by single spaces, so no text is copied.
	emit := func(s, e int) { lines = append(lines, wrapLine{text: para[s:e], start: base + s}) }
	lineStart, lineEnd, curW := -1, 0, 0.0
	for i := 0; i <= len(para); {
		j := i
		for j < len(para) && para[j] != ' ' {
			j++
		}
		ww := measure(para[i:j])
		switch {
		case lineStart < 0:
			lineStart, lineEnd, curW = i, j, ww
		case curW+space+ww <= width:
			lineEnd, curW = j, curW+space+ww
		default:
			emit(lineStart, lineEnd)
			lineStart, lineEnd, curW = i, j, ww
		}
		if curW > width {
			// A word wider than a whole line breaks between characters, in one pass.
			w, seg := 0.0, lineStart
			for k, r := range para[lineStart:lineEnd] {
				a := charW(r)
				if w+a > width && lineStart+k > seg {
					emit(seg, lineStart+k)
					seg, w = lineStart+k, 0
				}
				w += a
			}
			lineStart, curW = seg, w
		}
		i = j + 1
	}
	emit(lineStart, lineEnd)
	lines[len(lines)-1].para = true
	return lines
}

// WrapText splits text into lines that fit in width with the current font,
// size and spacing. It breaks at spaces and at line feeds, and a word wider
// than the line is broken between characters. Without a font it is
// ErrNotEditable and returns nil.
func (b *ContentBuilder) WrapText(text string, width float64) []string {
	if !b.okNums(width) || !b.needFont() {
		return nil
	}
	ls := b.wrap(text, width)
	out := make([]string, len(ls))
	for i, l := range ls {
		out[i] = l.text
	}
	return out
}

// DrawTextBox wraps text into the box with lower left corner (x, y) and the
// given size, and draws what fits. The first baseline is one ascent of the
// font below the top of the box and lines are the font size times
// lineSpacing apart; a line that would reach below the bottom is left out.
// It returns the text that did not fit, from the start of the first line
// left out, or "" when everything fit.
func (b *ContentBuilder) DrawTextBox(text string, x, y, width, height float64, align TextAlignment, lineSpacing float64) string {
	if !b.okNums(x, y, width, height, lineSpacing) || !b.needFont() {
		return text
	}
	if align < AlignLeft || align > AlignJustify {
		b.fail(argErr("unknown alignment %d", int(align)))
		return text
	}
	if !(lineSpacing > 0) {
		b.fail(argErr("the line spacing must be positive"))
		return text
	}
	f, size := b.ts.font, b.ts.size
	lines := b.wrap(text, width)
	top := y + height
	baseline := top - float64(f.Ascent()*size)
	step := float64(size * lineSpacing)
	userWord := b.ts.wordSp
	for i, ln := range lines {
		if baseline+float64(f.Descent()*size) < y-1e-9 {
			return text[ln.start:]
		}
		codes, w := b.encodeText(ln.text)
		x0, extra := x, 0.0
		switch align {
		case AlignCenter:
			x0 = x + contentHalf(width-w)
		case AlignRight:
			x0 = x + width - w
		case AlignJustify:
			if !ln.para {
				if n := strings.Count(ln.text, " "); n > 0 && w < width {
					extra = (width - w) / float64(n)
				}
			}
		}
		if extra != 0 {
			b.w.num(userWord + extra)
			b.w.op("Tw")
		}
		b.showLine(codes, 1, 0, 0, 1, x0, baseline)
		if extra != 0 {
			b.w.num(userWord)
			b.w.op("Tw")
		}
		_ = i
		baseline -= step
	}
	return ""
}

// DrawGlyphRun draws glyphs a shaping engine has already chosen and placed,
// starting at the pen position (x, y), with the current font, which must be
// an embedded font. text is the string the glyphs were shaped from. The
// result is the total advance of the run in text units.
//
// Glyphs go in drawing order, left to right on the page, so right-to-left
// text is given in visual order. Text extraction returns the characters in
// logical order: a glyph that alone stands for its cluster is mapped to that
// text, and a cluster of several glyphs is wrapped in an ActualText span.
// A cluster index outside the text, or a glyph the font does not have, is
// ErrArgument.
func (b *ContentBuilder) DrawGlyphRun(x, y float64, glyphs []ShapedGlyph, text string) float64 {
	if !b.okNums(x, y) || !b.needFont() {
		return 0
	}
	units := utf16.Encode([]rune(text))
	// Distinct cluster indexes, to find where each cluster's text ends.
	starts := map[int]bool{}
	for _, g := range glyphs {
		if g.Cluster < 0 || g.Cluster >= len(units) && len(units) > 0 || len(units) == 0 && g.Cluster != 0 {
			b.fail(argErr("a cluster index lies outside the text"))
			return 0
		}
		if !contentFinite(g.Advance, g.DX, g.DY) {
			b.fail(argErr("a glyph advance or offset is not finite"))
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
	pen := x
	var total float64
	for i := 0; i < len(glyphs); {
		j := i + 1
		for j < len(glyphs) && glyphs[j].Cluster == glyphs[i].Cluster {
			j++
		}
		ctext := clusterText(glyphs[i].Cluster)
		var codes [][]byte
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
			b.BeginSpan(SpanOptions{ActualText: ctext})
		}
		for k := i; k < j; k++ {
			g := glyphs[k]
			b.showLine(codes[k-i], 1, 0, 0, 1, pen+float64(g.DX*size/1000), y+float64(g.DY*size/1000))
			adv := float64(g.Advance * size / 1000)
			pen += adv
			total += adv
		}
		if wrap {
			b.EndMarkedContent()
		}
		i = j
	}
	if math.IsNaN(total) {
		total = 0
	}
	return total
}
