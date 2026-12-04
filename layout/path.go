package layout

import "recursiveai.org/go/onepdf/device"

// PathStyle says how [Canvas.DrawPath] paints a [device.Path]: filled with Fill when
// set (by the non-zero rule, or even-odd with EvenOdd), then stroked with
// Stroke when set. Width is the stroke width, Dash the dash lengths (on, off,
// ...) starting DashPhase into the pattern, and MiterLimit the miter limit
// (0 means 4).
type PathStyle struct {
	Fill       *Color
	Stroke     *Color
	EvenOdd    bool
	Width      float64
	Cap        device.LineCap
	Join       device.LineJoin
	MiterLimit float64
	Dash       []float64
	DashPhase  float64
}
