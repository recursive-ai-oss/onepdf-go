package onepdf

import (
	"context"
	"math"
)

// StampOption places and paints a stamp. Without options a stamp is opaque
// black, upright, centred on the page's crop box, over the page's content, on
// every page.
type StampOption interface {
	applyStamp(*stampConfig)
}

type stampOpt func(*stampConfig)

func (f stampOpt) applyStamp(c *stampConfig) { f(c) }

// WithStampOpacity sets the opacity, 0 to 1. The default is 1; 0 also means 1.
func WithStampOpacity(a float64) StampOption { return stampOpt(func(c *stampConfig) { c.Opacity = a }) }

// WithStampRotation turns the stamp counter-clockwise, in degrees, as it reads on
// the displayed page: the page's /Rotate is compensated.
func WithStampRotation(degrees float64) StampOption {
	return stampOpt(func(c *stampConfig) { c.Rotation = degrees })
}

// WithStampCenter places the stamp's centre at x, y in the page's default user
// space instead of at the centre of the crop box.
func WithStampCenter(x, y float64) StampOption {
	return stampOpt(func(c *stampConfig) { c.CenterX, c.CenterY = &x, &y })
}

// WithStampCenterX places the stamp's centre at x in the page's default user space; the
// vertical centre stays that of the crop box unless WithStampCenterY or WithStampCenter says otherwise.
func WithStampCenterX(x float64) StampOption {
	return stampOpt(func(c *stampConfig) { c.CenterX = &x })
}

// WithStampCenterY places the stamp's centre at y; see WithStampCenterX.
func WithStampCenterY(y float64) StampOption {
	return stampOpt(func(c *stampConfig) { c.CenterY = &y })
}

// WithStampColor sets the fill colour of a text stamp, as red, green and blue from 0
// to 1. The default is black.
func WithStampColor(r, g, b float64) StampOption {
	return stampOpt(func(c *stampConfig) { c.Color = [3]float64{r, g, b} })
}

// WithStampBlend sets the blend mode; the default is BlendNormal.
func WithStampBlend(m BlendMode) StampOption { return stampOpt(func(c *stampConfig) { c.Blend = m }) }

// WithStampPlacement puts the stamp over (the default) or under the page's content.
func WithStampPlacement(p ContentPlacement) StampOption {
	return stampOpt(func(c *stampConfig) { c.Placement = p })
}

// WithStampPages limits the stamp to the pages with these zero-based indexes, in the
// order given. Without it every page is stamped. An index out of range is ErrArgument.
func WithStampPages(pages ...int) StampOption {
	return stampOpt(func(c *stampConfig) { c.pages = append(c.pages, pages...) })
}

func newStampConfig(opts []StampOption) stampConfig {
	var c stampConfig
	for _, o := range opts {
		if o != nil {
			o.applyStamp(&c)
		}
	}
	return c
}

// stampConfig is what the stamp options set.
type stampConfig struct {
	pages []int
	// Opacity is 0 to 1; 0 means the default, 1.
	Opacity float64
	// Rotation turns the stamp counter-clockwise, in degrees, as it reads on
	// the displayed page: the page's /Rotate is compensated.
	Rotation float64
	// CenterX and CenterY, when not nil, place the stamp's centre in the
	// page's default user space instead of at the centre of the crop box.
	CenterX, CenterY *float64
	// Color is the fill colour of a text stamp, as red, green and blue from 0
	// to 1. The zero value is black.
	Color [3]float64
	// Blend is the blend mode, Normal by default.
	Blend BlendMode
	// Placement puts the stamp over (the default) or under the page's content.
	Placement ContentPlacement
}

func (o *stampConfig) check() error {
	if !contentFinite(o.Opacity, o.Rotation, o.Color[0], o.Color[1], o.Color[2]) {
		return argErr("a stamp option is not a finite number")
	}
	if o.Opacity < 0 || o.Opacity > 1 {
		return argErr("a stamp's opacity is between 0 and 1")
	}
	for _, c := range []*float64{o.CenterX, o.CenterY} {
		if c != nil && !contentFinite(*c) {
			return argErr("a stamp's centre is not finite")
		}
	}
	return nil
}

// AddTextStamp draws text in the font and size on pages, one shared form
// placed on each of them (every page when none are given), centred on the
// crop box (or at the options' centre), rotated, at an opacity and blend
// mode, over or under the content. The text is not shaped. Page indexes out of
// range are ErrArgument.
func (d *Document) AddTextStamp(text string, font CreatedFont, size float64, opts ...StampOption) error {
	return d.AddTextStampContext(context.Background(), text, font, size, opts...)
}

// AddTextStampContext is AddTextStamp that stops with ctx.Err() when ctx is
// done, between pages. Pages stamped before then keep the stamp.
func (d *Document) AddTextStampContext(ctx context.Context, text string, font CreatedFont, size float64, opts ...StampOption) error {
	if ctx == nil {
		ctx = context.Background()
	}
	o := newStampConfig(opts)
	pages := o.pages
	if err := d.editCheck(d.newest); err != nil {
		return err
	}
	if err := o.check(); err != nil {
		return err
	}
	if font == nil || font.fontOwner() != d {
		return argErr("the font was made by another document")
	}
	if !(size > 0) || math.IsInf(size, 0) {
		return argErr("a font size must be positive")
	}
	idx, err := d.stampPages(pages)
	if err != nil {
		return err
	}
	w := font.MeasureText(text, size)
	asc, desc := float64(font.Ascent()*size), float64(font.Descent()*size)
	if !(w > 0) {
		return argErr("the stamp text has no width")
	}
	fc, err := d.BeginForm(Rect{X0: 0, Y0: desc, X1: w, Y1: asc})
	if err != nil {
		return err
	}
	defer fc.Close()
	fc.SetFillRGB(o.Color[0], o.Color[1], o.Color[2])
	fc.SetFont(font, size)
	fc.DrawText(text, 0, 0)
	form, err := fc.Commit()
	if err != nil {
		return err
	}
	return d.placeStamp(ctx, form, w, asc-desc, 0, desc, idx, o)
}

// AddImageStamp is AddTextStamp for an image drawn width by height points.
func (d *Document) AddImageStamp(img *CreatedImage, width, height float64, opts ...StampOption) error {
	return d.AddImageStampContext(context.Background(), img, width, height, opts...)
}

// AddImageStampContext is AddImageStamp that stops with ctx.Err() when ctx is
// done, between pages. Pages stamped before then keep the stamp.
func (d *Document) AddImageStampContext(ctx context.Context, img *CreatedImage, width, height float64, opts ...StampOption) error {
	if ctx == nil {
		ctx = context.Background()
	}
	o := newStampConfig(opts)
	pages := o.pages
	if err := d.editCheck(d.newest); err != nil {
		return err
	}
	if err := o.check(); err != nil {
		return err
	}
	if img == nil || img.owner != d {
		return argErr("the image was made by another document")
	}
	if !(width > 0) || !(height > 0) || !contentFinite(width, height) {
		return argErr("a stamp needs a positive size")
	}
	idx, err := d.stampPages(pages)
	if err != nil {
		return err
	}
	fc, err := d.BeginForm(Rect{X0: 0, Y0: 0, X1: width, Y1: height})
	if err != nil {
		return err
	}
	defer fc.Close()
	fc.DrawImage(img, 0, 0, width, height)
	form, err := fc.Commit()
	if err != nil {
		return err
	}
	return d.placeStamp(ctx, form, width, height, 0, 0, idx, o)
}

func (d *Document) stampPages(pages []int) ([]int, error) {
	n := d.numPages()
	if len(pages) == 0 {
		out := make([]int, n)
		for i := range out {
			out[i] = i
		}
		return out, nil
	}
	for _, p := range pages {
		if p < 0 || p >= n {
			return nil, argErr("page index %d out of range 0..%d", p, n-1)
		}
	}
	return pages, nil
}

// placeStamp draws the shared form on each page. The form's box is w by h
// with its lower left corner at (0, y0); its centre goes to the page's centre.
func (d *Document) placeStamp(ctx context.Context, form *FormXObject, w, h, x0, y0 float64, pages []int, o stampConfig) error {
	opacity := o.Opacity
	if opacity == 0 {
		opacity = 1
	}
	for _, pi := range pages {
		if err := ctx.Err(); err != nil {
			return err
		}
		pg, err := d.Page(pi)
		if err != nil {
			return err
		}
		cx, cy := pageCentre(pg)
		if o.CenterX != nil {
			cx = *o.CenterX
		}
		if o.CenterY != nil {
			cy = *o.CenterY
		}
		pc, err := d.BeginContent(pi, o.Placement)
		if err != nil {
			return err
		}
		pc.Save()
		if opacity != 1 {
			pc.SetOpacity(opacity)
		}
		if o.Blend != BlendNormal {
			pc.SetBlendMode(o.Blend)
		}
		pc.Translate(cx, cy)
		// The page shows its content turned clockwise by /Rotate; turning the stamp
		// the other way by the same angle makes it read upright.
		pc.Rotate(o.Rotation + float64(pg.Rotate()))
		pc.Translate(-(x0 + contentHalf(w)), -(y0 + contentHalf(h)))
		pc.DrawForm(form)
		pc.Restore()
		if err := pc.Commit(); err != nil {
			return err
		}
	}
	return nil
}

// pageCentre is the centre of the page's crop box in default user space.
func pageCentre(p *Page) (x, y float64) {
	r := p.CropBox()
	return contentHalf(r.X0 + r.X1), contentHalf(r.Y0 + r.Y1)
}
