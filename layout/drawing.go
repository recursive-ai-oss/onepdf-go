package layout

import (
	"fmt"
	"recursiveai.org/go/onepdf/tag"
)

// Drawing is a box the caller paints: a chart, a rule, a drawn check box.
// Width is the width of the box (0 means the width offered) and Height its
// height. Paint is called when the page is drawn with the Canvas and the
// rectangle of the box in page coordinates (y down); everything it draws is
// clipped to the box, and the graphics state it changes does not leak. The
// box never splits: one taller than the room left moves to the next page, and
// on an empty page it is an overflow error.
//
// In tagged output a drawing with Alt is a "Figure"; without Alt, or with
// Decorative set, it is an artifact.
type Drawing struct {
	Width, Height float64
	Paint         func(c Canvas, r Frame)
	Alt           string
	Decorative    bool
}

// MinMax implements [MinMaxer].
func (d *Drawing) MinMax(*Context) (float64, float64) { return 0, d.Width }

// Layout implements [Element].
func (d *Drawing) Layout(ctx *Context, c Constraint) Result {
	if !(d.Height >= 0 && d.Height < 1e7 && d.Width >= 0 && d.Width < 1e7) {
		ctx.Fail(fmt.Errorf("%w: drawing size %g x %g", ErrInvalid, d.Width, d.Height))
		return Result{Status: NoFit}
	}
	w := d.Width
	if w == 0 {
		w = c.W
		if !finite(w) {
			w = 0
		}
	}
	if finite(c.H) && d.Height > c.H+fitEps {
		if c.AtTop {
			ctx.Overflow(c, w, d.Height)
		}
		return Result{Status: NoFit}
	}
	h := d.Height
	paint := d.Paint
	node := &Node{W: w, H: h, Name: "Drawing", Clip: true}
	node.Paint = func(cv Canvas, _ *DrawState, x, y float64) {
		if paint != nil {
			cv.Save()
			paint(cv, Frame{X: x, Y: y, W: w, H: h})
			cv.Restore()
		}
	}
	if d.Decorative || d.Alt == "" {
		node = &Node{W: w, H: h, Artifact: true, Children: []*Node{node}, Name: "Drawing"}
	} else if tag := ctx.newTag(tag.Figure); tag != nil {
		tag.Alt = d.Alt
		node.Tag = tag
	}
	return Result{Status: Complete, W: w, H: h, Node: node}
}
