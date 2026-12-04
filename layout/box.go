package layout

// Insets are the four sides of a margin or padding, in points. Left and Right
// are physical; Start and End follow the direction of the content (Start is
// the right side in a right-to-left document) and add to them.
type Insets struct{ Top, Bottom, Left, Right, Start, End float64 }

// All returns insets of v on every side.
func All(v float64) Insets { return Insets{Top: v, Bottom: v, Left: v, Right: v} }

// Sym returns insets of v on the left and right and h on the top and bottom.
func Sym(h, v float64) Insets { return Insets{Top: h, Bottom: h, Left: v, Right: v} }

func (in Insets) lr(rtl bool) (l, r float64) {
	if rtl {
		return in.Left + in.End, in.Right + in.Start
	}
	return in.Left + in.Start, in.Right + in.End
}

// Side is one border: a width in points, a colour and a stroke style. Width 0
// is no border.
type Side struct {
	Width float64
	Color Color
	Style LineStyle
}

// Borders are the four sides of a border. Start and End, when they have a
// width, replace Left and Right on that side in the direction of the content.
type Borders struct{ Top, Bottom, Left, Right, Start, End Side }

// AllBorders returns the same border on every side.
func AllBorders(width float64, c Color) Borders {
	s := Side{Width: width, Color: c}
	return Borders{Top: s, Bottom: s, Left: s, Right: s}
}

func (b Borders) lr(rtl bool) (l, r Side) {
	l, r = b.Left, b.Right
	if rtl {
		if b.End.Width > 0 {
			l = b.End
		}
		if b.Start.Width > 0 {
			r = b.Start
		}
	} else {
		if b.Start.Width > 0 {
			l = b.Start
		}
		if b.End.Width > 0 {
			r = b.End
		}
	}
	return
}

// HAlign positions a child horizontally inside the room a box leaves it.
// The zero value leaves the child at the start edge.
type HAlign uint8

// Horizontal alignments.
const (
	HNone HAlign = iota
	HStart
	HEnd
	HLeft
	HRight
	HCenter
)

// VAlign positions a child vertically. Anything but VTop makes the box as
// tall as the room offered (there is nothing to centre in otherwise).
type VAlign uint8

// Vertical alignments.
const (
	VTop VAlign = iota
	VMiddle
	VBottom
)

// Box wraps one child with margin, border, padding, background, rounded
// corners, opacity, size limits, an aspect ratio and alignment, read from the
// outside in: margin, then border and background (the "border box", which
// Width, Height and the limits size), then padding, then the child.
//
// A box splits over pages with its child: the top margin, border and padding
// stay on the first piece and the bottom ones go on the last, and corners are
// rounded only when the box is not split. A box with a fixed or maximum
// height, or an aspect ratio, never splits: taller content is clipped and a
// diagnostic recorded.
//
// Zero sizes mean "not set". Opacity 0 means opaque; the background and
// border are drawn at that opacity (the content stays opaque).
type Box struct {
	Margin, Padding Insets
	Border          Borders
	Background      *Color
	// Gradient, when set, is painted over Background (which may be nil).
	Gradient *Gradient
	Radius   float64
	Opacity  float64

	Width, MinWidth, MaxWidth    float64
	Height, MinHeight, MaxHeight float64
	AspectRatio                  float64 // width / height
	AlignH                       HAlign
	AlignV                       VAlign
	// ExpandHeight makes the box as tall as the room offered, less its margins,
	// when that room is bounded; alignment is then within the box.
	ExpandHeight bool
	Child        Element
	Name         string

	cont bool // a continuation: the top insets were already placed
}

func (b *Box) name() string {
	if b.Name != "" {
		return b.Name
	}
	return "Box"
}

type boxGeom struct {
	ml, mr, mt, mb float64
	bl, br         Side
	bt, bb         Side
	pl, pr, pt, pb float64
}

func (b *Box) geom(rtl bool) boxGeom {
	var g boxGeom
	g.ml, g.mr = b.Margin.lr(rtl)
	g.mt, g.mb = b.Margin.Top, b.Margin.Bottom
	g.bl, g.br = b.Border.lr(rtl)
	g.bt, g.bb = b.Border.Top, b.Border.Bottom
	g.pl, g.pr = b.Padding.lr(rtl)
	g.pt, g.pb = b.Padding.Top, b.Padding.Bottom
	return g
}

func (g *boxGeom) hExtra() float64 { return g.ml + g.mr + g.bl.Width + g.br.Width + g.pl + g.pr }

// MinMax implements [MinMaxer].
func (b *Box) MinMax(ctx *Context) (float64, float64) {
	g := b.geom(ctx.Direction() == RTL)
	extra := g.hExtra()
	if b.Width > 0 {
		w := b.Width + g.ml + g.mr
		return w, w
	}
	mn, mx := ctx.minMax("", -1, b.Child)
	mn += extra
	mx += extra
	if b.MinWidth > 0 {
		mn, mx = max(mn, b.MinWidth+g.ml+g.mr), max(mx, b.MinWidth+g.ml+g.mr)
	}
	if b.MaxWidth > 0 {
		mn, mx = min(mn, b.MaxWidth+g.ml+g.mr), min(mx, b.MaxWidth+g.ml+g.mr)
	}
	if b.AspectRatio > 0 && b.Height > 0 {
		w := float64(b.Height*b.AspectRatio) + g.ml + g.mr
		return w, w
	}
	return mn, mx
}

// Layout implements [Element].
func (b *Box) Layout(ctx *Context, c Constraint) Result {
	rtl := ctx.Direction() == RTL
	g := b.geom(rtl)
	if b.Gradient != nil {
		if err := b.Gradient.Validate(); err != nil {
			ctx.Fail(err)
			return Result{Status: NoFit}
		}
	}
	fixedH := b.Height > 0 || b.MaxHeight > 0 || b.AspectRatio > 0
	first := !b.cont
	if b.cont && fixedH {
		return Result{Status: Complete}
	}
	// Border-box width.
	bw := inf
	switch {
	case b.Width > 0:
		bw = b.Width
	case finite(c.W):
		bw = c.W - g.ml - g.mr
	}
	if b.MaxWidth > 0 && bw > b.MaxWidth {
		bw = b.MaxWidth
	}
	if b.MinWidth > 0 && finite(bw) && bw < b.MinWidth {
		bw = b.MinWidth
	}
	bw = max(bw, 0)
	hIns := g.bl.Width + g.br.Width + g.pl + g.pr
	inW := inf
	if finite(bw) {
		inW = max(bw-hIns, 0)
	}
	// Heights.
	topIns, botIns := g.mt+g.bt.Width+g.pt, g.pb+g.bb.Width+g.mb
	if !first {
		topIns = 0
	}
	vIns := topIns + botIns
	offH := c.H
	childH := inf
	cut := false
	switch {
	case b.AspectRatio > 0 && finite(bw):
		h := bw / b.AspectRatio
		offH = h + g.mt + g.mb
		childH = max(h-g.bt.Width-g.bb.Width-g.pt-g.pb, 0)
		cut = true
	case b.Height > 0:
		offH = b.Height + g.mt + g.mb
		childH = max(b.Height-g.bt.Width-g.bb.Width-g.pt-g.pb, 0)
		cut = true
	case b.MaxHeight > 0:
		childH = max(b.MaxHeight-g.bt.Width-g.bb.Width-g.pt-g.pb, 0)
		cut = true
	}
	if finite(c.H) && cut {
		// A box that cannot split must fit as a whole.
		if offH > c.H+fitEps && finite(offH) {
			if c.AtTop {
				ctx.Overflow(c, bw, offH)
			}
			return Result{Status: NoFit}
		}
	}
	if !cut {
		if finite(c.H) {
			childH = max(c.H-vIns, 0)
		}
	} else if finite(c.H) {
		childH = min(childH, max(c.H-vIns, 0))
	}
	child := b.Child
	if b.cont && b.Child == nil {
		return Result{Status: Complete}
	}
	var r Result
	if child != nil {
		r = ctx.Layout("", -1, child, Constraint{W: inW, H: childH, AtTop: c.AtTop})
		if r.Status == NoFit {
			return r
		}
	} else {
		r = Result{Status: Complete}
	}
	partial := r.Status == Partial || r.Status == Break
	if partial && cut {
		ctx.Note("content taller than the box was cut off")
		partial = false
		r.Next = nil
		r.Status = Complete
	}
	if !finite(bw) {
		bw = r.W + hIns
		if b.MinWidth > 0 {
			bw = max(bw, b.MinWidth)
		}
		if b.MaxWidth > 0 {
			bw = min(bw, b.MaxWidth)
		}
		inW = max(bw-hIns, 0)
	}
	// Border-box height.
	var bh float64
	last := !partial
	top := 0.0
	if first {
		top = g.bt.Width + g.pt
	}
	bot := 0.0
	if last {
		bot = g.pb + g.bb.Width
	}
	switch {
	case b.AspectRatio > 0:
		bh = bw / b.AspectRatio
	case b.Height > 0:
		bh = b.Height
	default:
		bh = top + r.H + bot
		if b.MinHeight > 0 && last && first {
			bh = max(bh, b.MinHeight)
		}
		if b.MaxHeight > 0 {
			bh = min(bh, b.MaxHeight)
		}
		if (b.AlignV != VTop || b.ExpandHeight) && finite(c.H) && !partial && first {
			avail := c.H - g.mt - g.mb
			bh = max(bh, avail)
		}
	}
	mt := 0.0
	if first {
		mt = g.mt
	}
	mb := 0.0
	if last {
		mb = g.mb
	}
	// The box takes the width it was given; an unbounded offer takes its
	// content.
	outW := bw + g.ml + g.mr
	node := &Node{X: 0, Y: 0, W: outW, H: mt + bh + mb, Name: b.name()}
	if finite(c.H) && node.H > c.H+fitEps && !cut {
		// Insets alone overflow: nothing sensible fits.
		if c.AtTop {
			ctx.Overflow(c, outW, node.H)
		}
		return Result{Status: NoFit}
	}
	// Decoration (artifact): background and borders at the border box.
	bx, by := g.ml, mt
	if g.bl.Width > 0 || g.br.Width > 0 || g.bt.Width > 0 || g.bb.Width > 0 || b.Background != nil || b.Gradient != nil {
		first, last := first, last
		decor := &Node{X: bx, Y: by, W: bw, H: bh, Artifact: true, ArtifactKind: ArtifactLayout, Name: "Decoration"}
		if b.Opacity > 0 && b.Opacity < 1 {
			decor.Alpha = b.Opacity
		}
		radius := b.Radius
		if !(first && last) {
			radius = 0
		}
		bg := b.Background
		grad := b.Gradient
		gg := g
		decor.Paint = func(cv Canvas, d *DrawState, x, y float64) {
			boxPaint(cv, x, y, bw, bh, &gg, bg, grad, radius, first, last)
		}
		node.Children = append(node.Children, decor)
	}
	// Content.
	if r.Node != nil {
		cy := by + top
		ch := r.Node
		cx := bx + g.bl.Width + g.pl + alignOffset(b.AlignH, rtl, inW, r.W)
		if b.AlignV != VTop && !partial {
			avail := bh - top - bot
			switch b.AlignV {
			case VMiddle:
				cy += float64((avail - r.H) / 2)
			case VBottom:
				cy += avail - r.H
			}
		}
		ch.X += cx
		ch.Y += cy
		if cut {
			wrap := &Node{X: bx + g.bl.Width + g.pl, Y: by + top, W: inW, H: max(bh-top-bot, 0), Clip: true, Name: "Clip"}
			ch.X -= wrap.X
			ch.Y -= wrap.Y
			wrap.Children = []*Node{ch}
			ch = wrap
		}
		node.Children = append(node.Children, ch)
	}
	res := Result{Status: Complete, W: outW, H: node.H, Node: node}
	if partial {
		res.Status = r.Status
		if r.Next != nil {
			nb := *b
			nb.cont = true
			nb.Child = r.Next
			res.Next = &nb
		}
	}
	return res
}

func alignOffset(a HAlign, rtl bool, room, w float64) float64 {
	if !finite(room) {
		return 0
	}
	switch a {
	case HStart:
		if rtl {
			return room - w
		}
	case HEnd:
		if !rtl {
			return room - w
		}
	case HRight:
		return room - w
	case HCenter:
		return (room - w) / 2
	}
	return 0
}

func (b *Box) keepWithNext() bool { return isKeepWithNext(b.Child) }

// boxPaint draws a box's background and borders.
func boxPaint(cv Canvas, x, y, w, h float64, g *boxGeom, bg *Color, grad *Gradient, radius float64, first, last bool) {
	if bg != nil && w > 0 && h > 0 {
		if radius > 0 {
			cv.FillRoundedRect(Frame{X: x, Y: y, W: w, H: h}, min(radius, min(w, h)/2), *bg)
		} else {
			cv.FillRect(Frame{X: x, Y: y, W: w, H: h}, *bg)
		}
	}
	if grad != nil && w > 0 && h > 0 {
		cv.FillGradient(Frame{X: x, Y: y, W: w, H: h}, min(radius, min(w, h)/2), grad)
	}
	if radius > 0 && g.bt.Width > 0 && g.bt == g.bb && g.bt == g.bl && g.bt == g.br {
		cv.StrokeRoundedRect(Frame{X: x, Y: y, W: w, H: h}, min(radius, min(w, h)/2), g.bt.Width, g.bt.Color)
		return
	}
	if s := g.bt; s.Width > 0 && first {
		cv.Line(x, y+float64(s.Width/2), x+w, y+float64(s.Width/2), s.Width, s.Color, s.Style)
	}
	if s := g.bb; s.Width > 0 && last {
		cv.Line(x, y+h-float64(s.Width/2), x+w, y+h-float64(s.Width/2), s.Width, s.Color, s.Style)
	}
	if s := g.bl; s.Width > 0 {
		cv.Line(x+float64(s.Width/2), y, x+float64(s.Width/2), y+h, s.Width, s.Color, s.Style)
	}
	if s := g.br; s.Width > 0 {
		cv.Line(x+w-float64(s.Width/2), y, x+w-float64(s.Width/2), y+h, s.Width, s.Color, s.Style)
	}
}
