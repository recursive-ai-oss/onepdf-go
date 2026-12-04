package layout

import (
	"fmt"
	"recursiveai.org/go/onepdf/tag"
)

// SVG places an [SVGImage] as a figure. Its natural size is the picture's
// size in points scaled to DPI (96 when 0, so a CSS pixel is 0.75 pt); Width
// and Height, when set, replace the natural size (one of them keeps the
// picture's proportions). Fit chooses how the picture fills the room, as for
// [Image]; with Stretch the proportions are ignored and with Cover the
// picture fills the room and is clipped to it. A picture taller than the room
// offered never splits: it is an overflow error, or moves to the next page. In
// tagged output it is a "Figure" with Alt; without Alt a diagnostic is
// recorded, and Decorative makes it an artifact.
type SVG struct {
	Image         *SVGImage
	Width, Height float64
	DPI           float64
	Fit           ImageFit
	Alt           string
	Decorative    bool
	// Align and VAlign place the picture as for [Image].
	Align  HAlign
	VAlign VAlign
}

// MinMax implements [MinMaxer].
func (s *SVG) MinMax(*Context) (float64, float64) {
	w, _ := s.size()
	return 0, w
}

func (s *SVG) size() (float64, float64) {
	if s.Image == nil {
		return 0, 0
	}
	k := 1.0
	if s.DPI > 0 {
		k = 96 / s.DPI
	}
	w, h := s.Width, s.Height
	ar := s.Image.Width / s.Image.Height
	switch {
	case w > 0 && h > 0:
	case w > 0:
		h = w / ar
	case h > 0:
		w = h * ar
	default:
		w, h = float64(s.Image.Width*k), float64(s.Image.Height*k)
	}
	return w, h
}

// Layout implements [Element].
func (s *SVG) Layout(ctx *Context, c Constraint) Result {
	if s.Image == nil || s.Image.root == nil {
		ctx.Fail(fmt.Errorf("%w: %w: no image", ErrInvalid, ErrSVG))
		return Result{Status: NoFit}
	}
	nw, nh := s.size()
	if !(nw > 0 && nh > 0 && nw < 1e7 && nh < 1e7) {
		ctx.Fail(fmt.Errorf("%w: SVG size %g x %g", ErrInvalid, nw, nh))
		return Result{Status: NoFit}
	}
	w, h := fitPicture(s.Fit, nw, nh, c)
	explicit := s.Fit == FitWidth && (s.Width > 0 || s.Height > 0)
	if explicit {
		// A size set by the caller is the size, not a width to fill.
		w, h = nw, nh
	}
	if s.Fit == FitWidth && (s.Width > 0 || s.Height > 0) {
		// A size set by the caller is the size, not a width to fill.
		w, h = nw, nh
	}
	if finite(c.W) && w > c.W+fitEps {
		h, w = float64(h*c.W/w), c.W
	}
	if finite(c.H) && h > c.H+fitEps {
		if c.AtTop {
			ctx.Overflow(c, w, h)
		}
		return Result{Status: NoFit}
	}
	node := &Node{W: w, H: h, Name: "SVG"}
	img := s.Image
	par := ""
	switch s.Fit {
	case Stretch:
		par = "none"
	case Cover:
		par = "xMidYMid slice"
	default:
		par = img.par
		if s.Fit == Contain || s.Fit == FitWidth || s.Fit == FitHeight {
			par = "xMidYMid meet"
		}
	}
	eng, path := ctx.Engine, ctx.pathString()
	node.Paint = func(cv Canvas, d *DrawState, x, y float64) {
		if err := img.draw(cv, Frame{X: x, Y: y, W: w, H: h}, par, d.engine(eng)); err != nil {
			d.note(path, "SVG drawing stopped: %v", err)
		}
	}
	for _, n := range img.notes {
		ctx.Note("%s", n)
	}
	alt := s.Alt
	if alt == "" {
		alt = img.Title
	}
	if alt == "" {
		alt = img.Description
	}
	switch {
	case s.Decorative:
		node = &Node{W: w, H: h, Artifact: true, Children: []*Node{node}, Name: "SVG"}
	default:
		if alt == "" {
			ctx.Note("SVG has no AltText (alternate text): give it one or mark it Decorative")
		}
		if tag := ctx.newTag(tag.Figure); tag != nil {
			tag.Alt = alt
			node.Tag = tag
		}
	}
	px, py, outW, outH := placePicture(s.Fit, s.Align, s.VAlign, ctx.Direction() == RTL, c, w, h)
	node.X, node.Y = px, py
	if explicit {
		outW = w
	}
	return Result{Status: Complete, W: outW, H: outH, Node: node}
}
