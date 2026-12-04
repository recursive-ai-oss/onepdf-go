package onepdf

import (
	"context"
	"fmt"
	"math"

	"recursiveai.org/go/onepdf/device"
	"recursiveai.org/go/onepdf/device/displaylist"
)

// AnnotationMode says which annotations Interpret draws.
type AnnotationMode uint8

// Annotation modes.
const (
	// AnnotationsView draws every annotation a viewer shows on screen: not
	// hidden and not marked NoView. It is the default.
	AnnotationsView AnnotationMode = iota
	// AnnotationsPrint draws the annotations a printer prints: those with
	// the Print flag that are not hidden.
	AnnotationsPrint
	// AnnotationsNone draws page content only.
	AnnotationsNone
)

// String returns "view", "print" or "none".
func (m AnnotationMode) String() string {
	switch m {
	case AnnotationsView:
		return "view"
	case AnnotationsPrint:
		return "print"
	case AnnotationsNone:
		return "none"
	}
	return fmt.Sprintf("AnnotationMode(%d)", uint8(m))
}

type interpConfig struct {
	box        device.PageBox
	rotation   bool
	userUnit   bool
	scale, dpi float64
	annots     AnnotationMode
	generate   bool
	outlines   bool
	ocOverride func(group *Dict) (visible, decided bool)
	// fontShown, when set, hears every code shown (internal: font embedding
	// finds the codes a document uses).
	fontShown func(font *Dict, code uint32, run *device.GlyphRun)
	rawBase   bool // the output space is default user space itself: no flip, rotation or scale (redaction)
}

// InterpretOption configures Interpret.
type InterpretOption interface {
	applyInterpret(*interpConfig)
}

type interpretOpt func(*interpConfig)

func (f interpretOpt) applyInterpret(c *interpConfig) { f(c) }

// WithBox selects the page box that defines the output area: MediaBox,
// CropBox (the default), BleedBox, TrimBox or ArtBox. A box the page does
// not carry reads as its default (ISO 32000-2 14.11.2): the crop box for the
// three print boxes, the media box for the crop box.
func WithBox(b device.PageBox) InterpretOption {
	return interpretOpt(func(c *interpConfig) { c.box = b })
}

// WithRotation sets whether the page's /Rotate is applied (default true).
func WithRotation(apply bool) InterpretOption {
	return interpretOpt(func(c *interpConfig) { c.rotation = apply })
}

// WithUserUnit sets whether the page's /UserUnit scales the output (default true).
func WithUserUnit(apply bool) InterpretOption {
	return interpretOpt(func(c *interpConfig) { c.userUnit = apply })
}

// WithScale sets the scale from default user space units to output units
// (default 1). A value that is not positive and finite is ignored.
func WithScale(s float64) InterpretOption {
	return interpretOpt(func(c *interpConfig) {
		if s > 0 && !math.IsInf(s, 0) {
			c.scale = s
		}
	})
}

// WithDPI sets the output resolution; a positive value replaces any scale
// with dpi/72.
func WithDPI(dpi float64) InterpretOption {
	return interpretOpt(func(c *interpConfig) {
		if dpi > 0 && !math.IsInf(dpi, 0) {
			c.dpi = dpi
		}
	})
}

// WithAnnotations chooses which annotation appearances are drawn after the
// page content (default AnnotationsView).
func WithAnnotations(m AnnotationMode) InterpretOption {
	return interpretOpt(func(c *interpConfig) { c.annots = m })
}

// WithGeneratedAppearances sets whether an annotation with no stored normal
// appearance gets one generated from its dictionary (default true). Off, such
// an annotation draws nothing.
func WithGeneratedAppearances(on bool) InterpretOption {
	return interpretOpt(func(c *interpConfig) { c.generate = on })
}

// WithGlyphOutlines sets whether glyph runs carry em-space outlines
// (default true).
func WithGlyphOutlines(on bool) InterpretOption {
	return interpretOpt(func(c *interpConfig) { c.outlines = on })
}

// WithOptionalContent overrides the visibility of optional content groups.
// fn is called with an optional content group dictionary; when it returns
// decided true, visible replaces what the document's default configuration
// says for that group.
func WithOptionalContent(fn func(group *Dict) (visible, decided bool)) InterpretOption {
	return interpretOpt(func(c *interpConfig) { c.ocOverride = fn })
}

func newInterpConfig(opts []InterpretOption) *interpConfig {
	c := &interpConfig{box: device.CropBox, rotation: true, userUnit: true, scale: 1, annots: AnnotationsView, generate: true, outlines: true}
	for _, o := range opts {
		if o != nil {
			o.applyInterpret(c)
		}
	}
	return c
}

// Interpret runs the page's content stream and its annotation appearances
// against dev, in content order. Everything PDF-specific is resolved first:
// fonts, colour spaces, functions, shadings, patterns, images, optional
// content. See the device package for what dev receives.
//
// Interpretation is lenient. A bad operator, a missing resource or a damaged
// stream is skipped and recorded in the document's Diagnostics; only a limit
// (Limits.MaxOperators) stops the page, with an error matching ErrLimit after
// dev has received what came before it, with every bracket closed. Nothing
// here runs document code.
func (p *Page) Interpret(dev device.Device, opts ...InterpretOption) error {
	return p.InterpretContext(context.Background(), dev, opts...)
}

// InterpretContext is Interpret with cancellation: a context that is already
// done returns its error before anything is drawn, and one that ends during
// the page stops it within 1024 operators; ctx's error is returned and the
// device has received a balanced prefix.
func (p *Page) InterpretContext(ctx context.Context, dev device.Device, opts ...InterpretOption) (err error) {
	if ctx == nil {
		ctx = context.Background()
	}
	cfg := newInterpConfig(opts)
	in := newInterp(p.doc, ctx, dev, cfg)
	defer in.releaseGlyphBuffer()
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("%w: interpreter fault: %v", ErrFormat, r)
		}
	}()
	return in.runPage(p)
}

// InterpretToList interprets the page into a display list.
func (p *Page) InterpretToList(opts ...InterpretOption) (*displaylist.List, error) {
	rec := displaylist.NewRecorder()
	err := p.Interpret(rec, opts...)
	return rec.List(), err
}

// pageGeometry builds the device.Page description for the options.
func (p *Page) pageGeometry(cfg *interpConfig) device.Page {
	box := p.Box(cfg.box)
	rot := 0
	if cfg.rotation {
		rot = p.Rotate()
	}
	unit := 1.0
	if cfg.userUnit {
		unit = p.UserUnit()
	}
	if cfg.rawBase {
		return device.Page{Box: box, BoxName: cfg.box, UserUnit: unit, Scale: 1, Width: box.Width(), Height: box.Height(), Base: device.Identity}
	}
	scale := cfg.scale
	if cfg.dpi > 0 {
		scale = cfg.dpi / 72
	}
	s := float64(scale * unit)
	w, h := float64(box.Width()*s), float64(box.Height()*s)
	var m device.Matrix
	switch rot {
	case 90:
		m = device.Matrix{A: 0, B: s, C: s, D: 0, E: -float64(box.Y0 * s), F: -float64(box.X0 * s)}
		w, h = h, w
	case 180:
		m = device.Matrix{A: -s, B: 0, C: 0, D: s, E: float64(box.X1 * s), F: -float64(box.Y0 * s)}
	case 270:
		m = device.Matrix{A: 0, B: -s, C: -s, D: 0, E: float64(box.Y1 * s), F: float64(box.X1 * s)}
		w, h = h, w
	default:
		m = device.Matrix{A: s, B: 0, C: 0, D: -s, E: -float64(box.X0 * s), F: float64(box.Y1 * s)}
	}
	return device.Page{Box: box, BoxName: cfg.box, Rotate: rot, UserUnit: unit, Scale: s, Width: w, Height: h, Base: m}
}
