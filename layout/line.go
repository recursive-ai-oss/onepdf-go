package layout

import (
	"fmt"
	"recursiveai.org/go/onepdf/device"
	"recursiveai.org/go/onepdf/tag"
)

// oneLine is a single line of text drawn into a box whose width is set by the
// slot, not by the text: page number text and dynamic text. The text may be
// known only when the page is drawn.
type oneLine struct {
	name     string
	style    TextStyle
	align    Alignment
	noteWhat string
	// measure is the text that sizes the line: its height, and its width when
	// the slot offers none.
	measure string
	// text is the text drawn.
	text func(d *DrawState) string
	// deferKey, when set, says the text shows a page count: it is drawn
	// through the canvas's deferred drawing under this key (plus the size of
	// the box) when the canvas has one.
	deferKey string
}

// oneLine lays the line out. In a slot that offers a width the box is that
// wide, and a line wider than it is condensed to it with a note instead of
// wrapping; in a slot that offers none the box is as wide as the measured
// text.
func (ctx *Context) oneLine(o oneLine, c Constraint) Result {
	dir := ctx.dirForText()
	mk := func(s string) *Paragraph {
		return &Paragraph{Spans: []Span{{Text: s}}, Style: o.style, Align: AlignStart, Direction: dir}
	}
	sp, err := ctx.Engine.Shape(mk(o.measure))
	if err != nil {
		ctx.Fail(err)
		return Result{Status: NoFit}
	}
	h := sp.Layout(inf).Height
	w := c.W
	if !finite(w) {
		w = sp.MaxContent()
	}
	if finite(c.H) && h > c.H+fitEps {
		if c.AtTop {
			ctx.Overflow(c, w, h)
		}
		return Result{Status: NoFit}
	}
	node := &Node{W: w, H: h, Name: o.name}
	if tag := ctx.newTag(tag.P); tag != nil && ctx.noPara == 0 {
		node.Tag = tag
	}
	eng := ctx.Engine
	rtl := ctx.Direction() == RTL
	path := ctx.pathString()
	align := o.align
	paint := func(cv Canvas, d *DrawState, x, y float64) {
		s := o.text(d)
		sh, err := d.engine(eng).Shape(mk(s))
		if err != nil {
			return
		}
		l := sh.Layout(inf)
		if len(l.Lines) == 0 {
			return
		}
		tw := l.Lines[0].Width
		off := 0.0
		switch {
		case tw > w+fitEps && w > 0:
			// Wider than its box: condensed to the box, with a note.
			d.note(path, "%s %q is wider than its box and is condensed", o.noteWhat, s)
			k := w / tw
			cv.Save()
			cv.Concat(device.Matrix{A: k, D: 1, E: x * (1 - k)})
			l.Draw(cv, x, y, 0, 1)
			cv.Restore()
			return
		case tw > w:
			if rtl {
				off = w - tw
			}
		default:
			switch align {
			case AlignCenter:
				off = (w - tw) / 2
			case AlignRight:
				off = w - tw
			case AlignEnd:
				if !rtl {
					off = w - tw
				}
			case AlignStart:
				if rtl {
					off = w - tw
				}
			}
		}
		l.Draw(cv, x+off, y, 0, 1)
	}
	node.Paint = paint
	if o.deferKey != "" {
		key := fmt.Sprintf("%s|%g|%g", o.deferKey, w, h)
		node.Paint = func(cv Canvas, d *DrawState, x, y float64) { d.draw(cv, key, Frame{X: x, Y: y, W: w, H: h}, paint) }
	}
	return Result{Status: Complete, W: w, H: h, Node: node}
}
