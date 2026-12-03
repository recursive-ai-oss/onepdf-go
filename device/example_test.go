package device_test

import (
	"fmt"

	"recursiveai.org/go/onepdf/device"
)

// pathCounter counts the paths a page fills and strokes. Embedding Base gives
// every other callback a no-op.
type pathCounter struct {
	device.Base
	fills, strokes int
}

func (c *pathCounter) FillPath(*device.Path, device.FillRule, *device.State) { c.fills++ }
func (c *pathCounter) StrokePath(*device.Path, *device.State)                { c.strokes++ }

// A device that overrides only the fill and stroke calls still sees B
// operators, as a fill followed by a stroke.
func ExampleBase() {
	var c pathCounter
	st := device.NewState()
	var p device.Path
	p.Rect(0, 0, 10, 10)

	c.FillPath(&p, device.NonZero, &st)
	device.FillStroke(&c, &p, device.NonZero, &st) // a "B" operator
	c.PopClip()                                    // promoted no-op from Base

	fmt.Println("fills:", c.fills, "strokes:", c.strokes)
	// Output: fills: 2 strokes: 1
}

func ExampleMatrix_Mul() {
	// Translate by (10, 20), then scale by 2: the point (1, 1) goes to (22, 42).
	m := device.Translate(10, 20).Mul(device.Scale(2, 2))
	x, y := m.Apply(1, 1)
	fmt.Println(x, y)
	// Output: 22 42
}

// redToBlue is the colour function of an axial shading. The device asks the
// shading for the colour at a point and gets the final-space components back,
// with no allocation.
type redToBlue struct{}

func (redToBlue) Eval(in [2]float64, out []float64) {
	out[0], out[1], out[2] = in[0], 0, 1-in[0]
}

func ExampleShading_EvalAt() {
	sh := &device.Shading{
		Type:     device.AxialShading,
		Space:    device.ColorSpace{Kind: device.RGB},
		Function: redToBlue{},
		Coords:   [6]float64{0, 0, 100, 0},
		Domain:   [4]float64{0, 1},
	}
	rgb := make([]float64, 3)
	for _, x := range []float64{0, 25, 100, 150} {
		if sh.EvalAt(x, 10, rgb) {
			fmt.Printf("x=%v rgb=%v\n", x, rgb)
		} else {
			fmt.Printf("x=%v not painted\n", x)
		}
	}
	// Output:
	// x=0 rgb=[0 0 1]
	// x=25 rgb=[0.25 0 0.75]
	// x=100 rgb=[1 0 0]
	// x=150 not painted
}
