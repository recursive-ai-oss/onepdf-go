package layout

import (
	"errors"
	"fmt"
	"math"
)

// errNoSplit is recorded when an element that cannot split over pages is
// asked to.
var errNoSplit = errors.New("layout: element cannot be split over pages")

// noSplit records the refusal of an element whose content asks for a page
// break; w is the width the element was offered.
func noSplit(ctx *Context, what string, w float64) {
	ctx.Fail(&OverflowError{Path: ctx.pathString(), AvailW: w, AvailH: Inf, NeedW: math.NaN(), NeedH: math.NaN(),
		Reason: fmt.Errorf("%s: content inside it needs a page break: %w", what, errNoSplit)})
}

// Rotate turns its child by Degrees clockwise. The element's box is the
// bounding box of the turned child. The child is laid out in an unbounded
// height and never splits; for a quarter turn the width it is offered is the
// height available, so put a fixed-width [Box] inside. Links and anchors
// inside are not recorded (the engine reports their boxes only for
// unrotated content).
type Rotate struct {
	Degrees float64
	Child   Element
}

// Layout implements [Element].
func (r Rotate) Layout(ctx *Context, c Constraint) Result {
	rad := r.Degrees * math.Pi / 180
	cos, sin := math.Cos(rad), math.Sin(rad)
	quarter := math.Abs(float64(math.Round(r.Degrees/90)*90)-r.Degrees) < 1e-9 && int(math.Round(math.Abs(r.Degrees)/90))%2 == 1
	offW := c.W
	if quarter {
		offW = c.H
	}
	res := ctx.Layout("Rotate", -1, r.Child, Constraint{W: offW, H: Inf, AtTop: true})
	if res.Status == NoFit {
		return res
	}
	if res.Status != Complete {
		noSplit(ctx, "Rotate", c.W)
		return Result{Status: NoFit}
	}
	cw, ch := res.W, res.H
	if !finite(cw) {
		cw = 0
	}
	// Corners of the turned child.
	m := Matrix{A: cos, B: sin, C: -sin, D: cos}
	minx, miny, maxx, maxy := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, p := range [4][2]float64{{0, 0}, {cw, 0}, {0, ch}, {cw, ch}} {
		x, y := m.Apply(p[0], p[1])
		minx, miny, maxx, maxy = min(minx, x), min(miny, y), max(maxx, x), max(maxy, y)
	}
	w, h := maxx-minx, maxy-miny
	if finite(c.H) && h > c.H+fitEps {
		if c.AtTop {
			ctx.Overflow(c, w, h)
		}
		return Result{Status: NoFit}
	}
	m.E, m.F = -minx, -miny
	node := &Node{W: w, H: h, Transform: &m, Name: "Rotate"}
	if res.Node != nil {
		node.Children = []*Node{res.Node}
	}
	node.W, node.H = cw, ch // local frame: the transform maps it into the box
	return Result{Status: Complete, W: w, H: h, Node: node}
}

// MinMax implements [MinMaxer].
func (r Rotate) MinMax(ctx *Context) (float64, float64) {
	res := ctx.Layout("Rotate", -1, r, Constraint{W: Inf, H: Inf, AtTop: true})
	return res.W, res.W
}

// Scale scales its child by SX horizontally and SY vertically (SY 0 means
// SX). The element's box is the scaled box; the child is laid out in the
// offered room divided by the scale and never splits.
type Scale struct {
	SX, SY float64
	Child  Element
}

// Layout implements [Element].
func (s Scale) Layout(ctx *Context, c Constraint) Result {
	sx, sy := s.SX, s.SY
	if sy == 0 {
		sy = sx
	}
	if sx == 0 || math.IsNaN(sx) || math.IsNaN(sy) || math.IsInf(sx, 0) || math.IsInf(sy, 0) {
		ctx.Fail(fmt.Errorf("%w: scale %g x %g", ErrInvalid, sx, sy))
		return Result{Status: NoFit}
	}
	res := ctx.Layout("Scale", -1, s.Child, Constraint{W: c.W / math.Abs(sx), H: c.H / math.Abs(sy), AtTop: c.AtTop})
	if res.Status == NoFit {
		return res
	}
	if res.Status != Complete {
		noSplit(ctx, "Scale", c.W)
		return Result{Status: NoFit}
	}
	w, h := res.W*math.Abs(sx), res.H*math.Abs(sy)
	m := Matrix{A: sx, D: sy}
	if sx < 0 {
		m.E = res.W * -sx
	}
	if sy < 0 {
		m.F = res.H * -sy
	}
	node := &Node{W: res.W, H: res.H, Transform: &m, Name: "Scale"}
	if res.Node != nil {
		node.Children = []*Node{res.Node}
	}
	return Result{Status: Complete, W: w, H: h, Node: node}
}

// MinMax implements [MinMaxer].
func (s Scale) MinMax(ctx *Context) (float64, float64) {
	sx := math.Abs(s.SX)
	mn, mx := ctx.minMax("Scale", -1, s.Child)
	return mn * sx, mx * sx
}

// Translate moves the drawing of its child by (DX, DY) points without
// changing the room it takes. The child splits as usual.
type Translate struct {
	DX, DY float64
	Child  Element
}

// Layout implements [Element].
func (t Translate) Layout(ctx *Context, c Constraint) Result {
	res := ctx.Layout("Translate", -1, t.Child, c)
	if res.Node != nil {
		dx := t.DX
		if ctx.Direction() == RTL && finite(c.W) {
			// DX is a distance towards the end of the line: in right-to-left
			// content the child is mirrored inside the room offered.
			dx = c.W - res.W - t.DX
		} else if ctx.Direction() == RTL {
			dx = -dx
		}
		res.Node = &Node{W: res.W, H: res.H, Children: []*Node{res.Node}, Name: "Translate", X: dx, Y: t.DY}
	}
	if res.Next != nil {
		res.Next = Translate{t.DX, t.DY, res.Next}
	}
	return res
}

// MinMax implements [MinMaxer].
func (t Translate) MinMax(ctx *Context) (float64, float64) {
	return ctx.minMax("Translate", -1, t.Child)
}
func (t Translate) keepWithNext() bool { return isKeepWithNext(t.Child) }

// ImageFit says how an [Image] fills its box.
type ImageFit uint8

// Image fits. The zero value is FitWidth.
const (
	// FitWidth scales the image to the width offered and takes the height
	// that gives.
	FitWidth ImageFit = iota
	// FitHeight scales to the height offered (or the box height).
	FitHeight
	// Contain scales to the largest size that fits both ways.
	Contain
	// Cover fills the box and clips what overflows.
	Cover
	// Stretch fills the box ignoring the aspect ratio.
	Stretch
)

// Image places a picture of a known pixel size. The engine never decodes: Source
// is handed to [Canvas.Image] as is. Width and Height are the picture's
// natural size in points (pixels at the DPI the caller chose). In tagged
// output an image with Alt is a "Figure"; without Alt (and not Decorative) a
// diagnostic is recorded; Decorative makes it an artifact.
type Image struct {
	Source        any
	Width, Height float64
	Fit           ImageFit
	Alt           string
	Decorative    bool
	// Align places an image narrower than the room offered.
	Align HAlign
}

// MinMax implements [MinMaxer].
func (im *Image) MinMax(*Context) (float64, float64) { return 0, im.Width }

// Layout implements [Element].
func (im *Image) Layout(ctx *Context, c Constraint) Result {
	if im.Width <= 0 || im.Height <= 0 || math.IsNaN(im.Width) || math.IsNaN(im.Height) {
		ctx.Fail(fmt.Errorf("%w: image size %g x %g", ErrInvalid, im.Width, im.Height))
		return Result{Status: NoFit}
	}
	aspect := im.Width / im.Height
	var w, h float64
	switch im.Fit {
	case FitHeight:
		if finite(c.H) {
			h = c.H
		} else {
			h = im.Height
		}
		w = h * aspect
	case Contain, Cover, Stretch:
		bw, bh := c.W, c.H
		if !finite(bw) {
			bw = im.Width
		}
		if !finite(bh) {
			bh = bw / aspect
			if im.Fit == Stretch {
				bh = im.Height
			}
		}
		switch im.Fit {
		case Contain:
			if bw/bh > aspect {
				h, w = bh, bh*aspect
			} else {
				w, h = bw, bw/aspect
			}
		default:
			w, h = bw, bh
		}
	default:
		w = c.W
		if !finite(w) {
			w = im.Width
		}
		h = w / aspect
	}
	if finite(c.H) && h > c.H+fitEps {
		if c.AtTop {
			ctx.Overflow(c, w, h)
		}
		return Result{Status: NoFit}
	}
	if !im.Decorative && im.Alt == "" {
		ctx.Note("image has no alternate text")
	}
	node := &Node{W: w, H: h, Name: "Image"}
	src := im.Source
	fit := im.Fit
	iw, ih := im.Width, im.Height
	node.Paint = func(cv Canvas, d *DrawState, x, y float64) {
		if fit == Cover {
			// Draw at the cover size, clipped to the box.
			sc := math.Max(w/iw, h/ih)
			dw, dh := float64(iw*sc), float64(ih*sc)
			cv.Save()
			cv.ClipRect(Rect{X: x, Y: y, W: w, H: h})
			cv.Image(src, Rect{X: x + float64((w-dw)/2), Y: y + float64((h-dh)/2), W: dw, H: dh})
			cv.Restore()
			return
		}
		cv.Image(src, Rect{X: x, Y: y, W: w, H: h})
	}
	switch {
	case im.Decorative:
		node = &Node{W: w, H: h, Artifact: true, Children: []*Node{node}, Name: "Image"}
	default:
		if tag := ctx.newTag("Figure"); tag != nil {
			tag.Alt = im.Alt
			node.Tag = tag
		}
	}
	node.X = alignOffset(im.Align, ctx.Direction() == RTL, c.W, w)
	outW := w
	if finite(c.W) {
		outW = c.W
		if im.Align == HNone {
			outW = w
			if im.Fit == FitWidth || im.Fit == Cover || im.Fit == Stretch {
				outW = c.W
			}
		}
	}
	return Result{Status: Complete, W: outW, H: h, Node: node}
}
