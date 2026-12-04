package layout

import (
	"fmt"
	"recursiveai.org/go/onepdf/device"
	"recursiveai.org/go/onepdf/tag"
	"strconv"
)

// PageNumberKind says which number a page number shows.
type PageNumberKind uint8

// Page number kinds.
const (
	// CurrentPage is the number of the page the number is drawn on, in its
	// section's numbering style.
	CurrentPage PageNumberKind = iota
	// DocumentPages is the number of pages of the document.
	DocumentPages
	// SectionPages is the number of pages of the section, in the section's
	// numbering style.
	SectionPages
)

// needsTotals is true for the kinds that are known only when the last page is
// laid out.
func (k PageNumberKind) needsTotals() bool { return k != CurrentPage }

// text writes the number for the page being drawn.
func (k PageNumberKind) text(d *DrawState) string {
	switch k {
	case DocumentPages:
		return strconv.Itoa(d.Total)
	case SectionPages:
		return formatPageNumber(d.SectionTotal, d.Page.NumberStyle)
	}
	return formatPageNumber(d.Page.Number, d.Page.NumberStyle)
}

// DefaultReservedDigits is how many digits a page number that is not known
// while pages are laid out gets room for, when ReservedDigits is not set.
const DefaultReservedDigits = 4

// PageNumberSlot is the Number of an [InlineObject]: the object shows a page
// number instead of drawing itself. The page's count is not known while pages
// are laid out, so the line is broken as if the number were ReservedDigits
// digits wide, and the number is drawn at the start of that room. When the
// whole paragraph is one line it is drawn as wide as its digits, so nothing
// after it leaves a gap. More digits than reserved are squeezed into the room,
// with a note.
type PageNumberSlot struct {
	Kind PageNumberKind
	// ReservedDigits is the room in digits; 0 means [DefaultReservedDigits].
	ReservedDigits int
}

func (s *PageNumberSlot) reserved() int {
	if s.ReservedDigits <= 0 {
		return DefaultReservedDigits
	}
	return s.ReservedDigits
}

// digitAdvance is the advance of the digit zero in face at size.
func digitAdvance(f *FontFace, size float64) float64 {
	id := f.Font.GlyphIndex('0')
	return float64(f.Font.Advance(id)) * size / float64(f.Font.UnitsPerEm())
}

// numberGlyphs positions the characters of s in f, from x, without shaping:
// digits and the letters of numbering styles need none.
func numberGlyphs(f *FontFace, size float64, s string, x float64) ([]Glyph, float64) {
	var gl []Glyph
	pen := x
	for _, r := range s {
		id := f.Font.GlyphIndex(r)
		adv := float64(f.Font.Advance(id)) * size / float64(f.Font.UnitsPerEm())
		gl = append(gl, Glyph{ID: uint16(id), X: pen, Advance: adv})
		pen += adv
	}
	return gl, pen - x
}

// exactWidth reports whether a page number of the paragraph is drawn as wide
// as its digits: in a paragraph of one line, for a number that is known when
// the line is drawn.
func (sp *Shaped) exactWidth(slot *PageNumberSlot) bool {
	return sp.single && sp.ds != nil && (slot.Kind == CurrentPage || !sp.ds.deferred)
}

// drawNumber draws a page number of an inline slot in the room that starts
// at x and is room wide, on the baseline y.
func (sp *Shaped) drawNumber(c Canvas, it *item, st *TextStyle, slot *PageNumberSlot, x, y, room float64) {
	d := sp.ds
	if d == nil {
		return
	}
	asc, desc := faceBox(it.face, it.size)
	paint := func(c Canvas, d *DrawState, bx, by float64) {
		s := slot.Kind.text(d)
		gl, w := numberGlyphs(it.face, it.size, s, bx)
		if len(gl) == 0 {
			return
		}
		run := &GlyphRun{Font: it.face, Size: it.size, Color: *st.Color, Y: by + asc, Raise: it.raise, Glyphs: gl, Text: s,
			Clusters: []Cluster{{TextStart: 0, TextEnd: len(s), GlyphStart: 0, GlyphEnd: len(gl)}}}
		if w > room+fitEps && room > 0 {
			d.note("PageNumber", "page number %q is wider than its room of %d digits and is condensed", s, slot.reserved())
			k := room / w
			c.Save()
			c.Concat(device.Matrix{A: k, D: 1, E: bx * (1 - k)})
			c.GlyphRun(run)
			c.Restore()
			return
		}
		c.GlyphRun(run)
	}
	box := Frame{X: x, Y: y - it.raise - asc, W: room, H: asc + desc}
	if slot.Kind.needsTotals() {
		key := fmt.Sprintf("slot|%d|%g|%v|%g|%d|%d|%g", it.face.ID(), it.size, *st.Color, it.raise, slot.Kind, d.Page.Section, room)
		d.draw(c, key, box, paint)
		return
	}
	paint(c, d, box.X, box.Y)
}

// PageNumber is a page number as an element of its own. A current number is
// as wide as its digits; a count is drawn right-aligned in a box of
// ReservedDigits digits, because it is not known while pages are laid out
// (more digits than that are condensed into the box, with a note). Align
// puts the box in the room the slot offers; in a slot that offers no width
// the element is as wide as the box.
type PageNumber struct {
	Kind  PageNumberKind
	Style TextStyle
	// Align places the number in the slot. The zero value is the start edge.
	Align Alignment
	// ReservedDigits is the room of a count in digits; 0 means
	// [DefaultReservedDigits].
	ReservedDigits int
}

// Layout implements [Element].
func (p *PageNumber) Layout(ctx *Context, c Constraint) Result {
	reserved := p.ReservedDigits
	if reserved <= 0 {
		reserved = DefaultReservedDigits
	}
	measure := ""
	if p.Kind == CurrentPage {
		measure = formatPageNumber(ctx.page.Number, ctx.page.NumberStyle)
	} else {
		for range reserved {
			measure += "0"
		}
		ctx.totals = true
	}
	dir := ctx.dirForText()
	mk := func(s string) *Paragraph {
		return &Paragraph{Spans: []Span{{Text: s}}, Style: p.Style, Align: AlignStart, Direction: dir}
	}
	sp, err := ctx.Engine.Shape(mk(measure))
	if err != nil {
		ctx.Fail(err)
		return Result{Status: NoFit}
	}
	h := sp.Layout(inf).Height
	room := sp.MaxContent()
	w := c.W
	if !finite(w) {
		w = room
	}
	if finite(c.H) && h > c.H+fitEps {
		if c.AtTop {
			ctx.Overflow(c, w, h)
		}
		return Result{Status: NoFit}
	}
	node := &Node{W: w, H: h, Name: "PageNumber"}
	if tag := ctx.newTag(tag.P); tag != nil && ctx.noPara == 0 {
		node.Tag = tag
	}
	eng := ctx.Engine
	rtl := ctx.Direction() == RTL
	path := ctx.pathString()
	align := p.Align
	paint := func(cv Canvas, d *DrawState, x, y float64) {
		s := p.Kind.text(d)
		sh, err := d.engine(eng).Shape(mk(s))
		if err != nil {
			return
		}
		l := sh.Layout(inf)
		if len(l.Lines) == 0 {
			return
		}
		tw := l.Lines[0].Width
		// The box of the room, placed in the slot.
		bx := 0.0
		switch align {
		case AlignCenter:
			bx = (w - room) / 2
		case AlignRight:
			bx = w - room
		case AlignEnd:
			if !rtl {
				bx = w - room
			}
		case AlignStart:
			if rtl {
				bx = w - room
			}
		}
		if rtl && align == AlignRight || rtl && align == AlignEnd {
			bx = 0
		}
		if tw > room+fitEps && room > 0 {
			d.note(path, "page number %q is wider than its box of %d digits and is condensed", s, reserved)
			k := room / tw
			cv.Save()
			cv.Concat(device.Matrix{A: k, D: 1, E: (x + bx) * (1 - k)})
			l.Draw(cv, x+bx, y, 0, 1)
			cv.Restore()
			return
		}
		// Right-aligned inside the box (left to right), mirrored in a right-to-left layout.
		off := room - tw
		if rtl {
			off = 0
		}
		l.Draw(cv, x+bx+off, y, 0, 1)
	}
	node.Paint = paint
	if p.Kind.needsTotals() {
		key := fmt.Sprintf("pn|%p|%d|%g|%g", p, ctx.page.Section, w, h)
		node.Paint = func(cv Canvas, d *DrawState, x, y float64) { d.draw(cv, key, Frame{X: x, Y: y, W: w, H: h}, paint) }
	}
	return Result{Status: Complete, W: w, H: h, Node: node}
}

// MinMax implements [MinMaxer].
func (p *PageNumber) MinMax(ctx *Context) (float64, float64) {
	r := ctx.Layout("PageNumber", -1, p, Constraint{W: inf, H: inf})
	return r.W, r.W
}

// formatPageNumber writes a page number as a page label is written (ISO
// 32000-2 12.4.2): letters run a to z, then aa to zz, then aaa, so 28 is "bb"
// where a list marker would go on to "ab".
func formatPageNumber(n int, s NumberStyle) string {
	if n < 1 || (s != LowerAlpha && s != UpperAlpha) {
		return FormatNumber(n, s)
	}
	base := byte('a')
	if s == UpperAlpha {
		base = 'A'
	}
	b := make([]byte, (n-1)/26+1)
	for i := range b {
		b[i] = base + byte((n-1)%26)
	}
	return string(b)
}
