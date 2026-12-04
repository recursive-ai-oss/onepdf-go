package layout_test

import (
	"fmt"
	"log"
	"math"

	"recursiveai.org/go/onepdf/layout"
)

// bar is a custom element: a full-width coloured strip of a fixed height. It
// answers the engine's question (what do you take in this room?) and returns
// a node that paints itself.
type bar struct {
	Height float64
	Fill   layout.Color
}

func (b bar) Layout(ctx *layout.Context, c layout.Constraint) layout.Result {
	w := c.W
	if math.IsInf(w, 1) {
		w = 100 // offered no width limit: take a natural width
	}
	if c.H < b.Height {
		if c.AtTop {
			ctx.Overflow(c, w, b.Height) // a new page would not help
		}
		return layout.Result{Status: layout.NoFit}
	}
	return layout.Result{
		Status: layout.Complete, W: w, H: b.Height,
		Node: &layout.Node{W: w, H: b.Height, Name: "Bar", Paint: func(cv layout.Canvas, _ *layout.DrawState, x, y float64) {
			cv.FillRect(layout.Frame{X: x, Y: y, W: w, H: b.Height}, b.Fill)
		}},
	}
}

// rectCanvas prints the rectangles it is asked to fill.
type rectCanvas struct{ layout.CanvasBase }

func (rectCanvas) FillRect(r layout.Frame, c layout.Color) {
	fmt.Printf("fill x=%.0f y=%.0f w=%.0f h=%.0f rgb=%d,%d,%d\n", r.X, r.Y, r.W, r.H, c.R, c.G, c.B)
}

func ExampleElement() {
	doc := &layout.Document{
		Fonts: layout.NewFonts(),
		Sections: []*layout.Section{{
			Size:   layout.Size{W: 100, H: 100},
			Margin: layout.All(10),
			Content: &layout.Column{Items: []layout.Element{
				bar{Height: 6, Fill: layout.Color{R: 200}},
				bar{Height: 4, Fill: layout.Color{B: 200}},
			}},
		}},
	}
	run := doc.Begin()
	for page, err := range run.Pages() {
		if err != nil {
			log.Fatal(err)
		}
		page.Draw(rectCanvas{}, run.Total(), 0)
	}
	// Output:
	// fill x=10 y=10 w=80 h=6 rgb=200,0,0
	// fill x=10 y=16 w=80 h=4 rgb=0,0,200
}
