package layout

import "fmt"

// InlineAlign says where an inline object sits on its line.
type InlineAlign uint8

// Inline alignments.
const (
	// InlineBaseline puts the bottom of the object on the baseline.
	InlineBaseline InlineAlign = iota
	// InlineMiddle centres the object on the middle of the lower-case
	// letters of the span's font.
	InlineMiddle
	// InlineTop and InlineBottom put the object against the top or bottom
	// of the line box; a line box grows to hold a taller object.
	InlineTop
	InlineBottom
)

// inlineMiddle is the height of the centre of the lower-case letters above
// the baseline, in ems.
const inlineMiddle = 0.35

// InlineObject is a box of fixed size that sits in a line of text like a
// character: an icon, a badge, a drawn check box. It is the Inline of a
// [Span]. It never splits and takes part in line breaking as one unit.
type InlineObject struct {
	Width, Height float64
	Align         InlineAlign
	// Paint draws the object in r, in the coordinates of the page (it may
	// call any Canvas method). A nil Paint leaves the box empty.
	Paint func(c Canvas, r Rect)
	// Alt is the alternate text of the object; a non-empty Alt draws the
	// object inside a "Figure" structure element.
	Alt string

	tag *Tag
}

func (o *InlineObject) draw(c Canvas, r Rect) {
	if o.Paint == nil {
		return
	}
	if o.Alt != "" {
		if o.tag == nil {
			o.tag = &Tag{Role: "Figure", Alt: o.Alt}
		}
		c.BeginTag(o.tag)
		o.Paint(c, r)
		c.EndTag()
		return
	}
	o.Paint(c, r)
}

// Validate reports a size the engine cannot place.
func (o *InlineObject) validate() error {
	if !(o.Width >= 0 && o.Width < 1e6 && o.Height >= 0 && o.Height < 1e6) {
		return fmt.Errorf("%w: inline object size %g x %g", ErrInvalid, o.Width, o.Height)
	}
	return nil
}

// InlineElement lays an element out as an inline object of its natural width
// (at most maxWidth when above 0) and the height that gives, so a padded,
// bordered box with its own text can sit in a line. The element is laid out
// once and never splits: content that needs a page break is an error. Page
// numbers and other page-dependent content inside it are not resolved.
func InlineElement(ctx *Context, e Element, maxWidth float64, align InlineAlign, alt string) (*InlineObject, error) {
	_, mx := ctx.minMax("Inline", -1, e)
	w := mx
	if maxWidth > 0 {
		w = min(w, maxWidth)
	}
	r := ctx.Layout("Inline", -1, e, Constraint{W: w, H: Inf, AtTop: true})
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if r.Status != Complete {
		return nil, fmt.Errorf("%w: inline element needs a page break", ErrOverflow)
	}
	w = min(max(r.W, 0), 1e6)
	node := r.Node
	return &InlineObject{Width: w, Height: r.H, Align: align, Alt: alt, Paint: func(c Canvas, rc Rect) {
		if node != nil {
			node.Draw(c, &DrawState{}, rc.X, rc.Y)
		}
	}}, nil
}
