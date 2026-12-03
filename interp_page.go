package onepdf

import (
	"context"
	"errors"
	"fmt"
	"math"

	"recursiveai.org/go/onepdf/device"
	"recursiveai.org/go/onepdf/device/displaylist"
)

// Page is one page of a document: its dictionary and what it inherits from
// the page tree.
type Page struct {
	doc   *Document
	dict  *Dict
	index int
}

// Page returns the page at the zero-based index in the newest revision's
// page tree, or an error matching ErrFormat when there is no such page.
func (d *Document) Page(index int) (*Page, error) {
	if index < 0 {
		return nil, formatErr(0, 0, "page index %d out of range", index)
	}
	leaf := d.pageLeaf(index)
	if leaf == nil {
		return nil, formatErr(0, 0, "page index %d out of range (%d pages)", index, d.PageCount())
	}
	return &Page{doc: d, dict: leaf, index: index}, nil
}

// Index is the page's zero-based position in the page tree.
func (p *Page) Index() int { return p.index }

// Dict returns the page dictionary.
func (p *Page) Dict() *Dict { return p.dict }

// pageLeaf finds the index'th leaf with the same walk PageCount uses: an
// explicit stack, each node visited once.
func (d *Document) pageLeaf(index int) *Dict {
	cat := d.Catalog()
	if cat == nil {
		return nil
	}
	top, ok := cat.Get("Pages").(*Dict)
	if !ok {
		return nil
	}
	visited := map[int]bool{}
	if r, ok := cat.Raw("Pages").(Ref); ok {
		visited[r.Number] = true
	}
	stack := []*Dict{top}
	count := 0
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		kids, _ := n.Get("Kids").(*Array)
		if !n.Has("Kids") || kids == nil {
			if t, ok := n.Name("Type"); ok && t == "Pages" {
				continue
			}
			if count == index {
				return n
			}
			count++
			continue
		}
		for i := kids.Len() - 1; i >= 0; i-- {
			raw := kids.Raw(i)
			if r, ok := raw.(Ref); ok {
				if visited[r.Number] {
					continue
				}
				visited[r.Number] = true
			}
			if k, ok := d.Resolve(raw).(*Dict); ok {
				stack = append(stack, k)
			}
		}
	}
	return nil
}

// inherited returns the value of key on the page or its nearest ancestor
// (ISO 32000-2 7.7.3.4), following /Parent with a cycle bound.
func (p *Page) inherited(key string) Object {
	n := p.dict
	for i := 0; i < 64 && n != nil; i++ {
		if n.Has(key) {
			return n.Get(key)
		}
		n, _ = n.Get("Parent").(*Dict)
	}
	return nil
}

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

type interpConfig struct {
	box        device.PageBox
	rotation   bool
	userUnit   bool
	scale, dpi float64
	annots     AnnotationMode
	generate   bool
	outlines   bool
	ocOverride func(group *Dict) (visible, decided bool)
}

// InterpretOption configures Interpret.
type InterpretOption func(*interpConfig)

// WithBox selects the page box that defines the output area: MediaBox,
// CropBox (the default), BleedBox, TrimBox or ArtBox. A box the page does
// not carry reads as its default (ISO 32000-2 14.11.2): the crop box for the
// three print boxes, the media box for the crop box.
func WithBox(b device.PageBox) InterpretOption { return func(c *interpConfig) { c.box = b } }

// WithRotation sets whether the page's /Rotate is applied (default true).
func WithRotation(apply bool) InterpretOption { return func(c *interpConfig) { c.rotation = apply } }

// WithUserUnit sets whether the page's /UserUnit scales the output (default true).
func WithUserUnit(apply bool) InterpretOption { return func(c *interpConfig) { c.userUnit = apply } }

// WithScale sets the scale from default user space units to output units
// (default 1). A value that is not positive and finite is ignored.
func WithScale(s float64) InterpretOption {
	return func(c *interpConfig) {
		if s > 0 && !math.IsInf(s, 0) {
			c.scale = s
		}
	}
}

// WithDPI sets the output resolution; a positive value replaces any scale
// with dpi/72.
func WithDPI(dpi float64) InterpretOption {
	return func(c *interpConfig) {
		if dpi > 0 && !math.IsInf(dpi, 0) {
			c.dpi = dpi
		}
	}
}

// WithAnnotations chooses which annotation appearances are drawn after the
// page content (default AnnotationsView).
func WithAnnotations(m AnnotationMode) InterpretOption { return func(c *interpConfig) { c.annots = m } }

// WithGeneratedAppearances sets whether an annotation with no stored normal
// appearance gets one generated from its dictionary (default true). Off, such
// an annotation draws nothing.
func WithGeneratedAppearances(on bool) InterpretOption {
	return func(c *interpConfig) { c.generate = on }
}

// WithGlyphOutlines sets whether glyph runs carry em-space outlines
// (default true).
func WithGlyphOutlines(on bool) InterpretOption { return func(c *interpConfig) { c.outlines = on } }

// WithOptionalContent overrides the visibility of optional content groups.
// fn is called with an optional content group dictionary; when it returns
// decided true, visible replaces what the document's default configuration
// says for that group.
func WithOptionalContent(fn func(group *Dict) (visible, decided bool)) InterpretOption {
	return func(c *interpConfig) { c.ocOverride = fn }
}

func newInterpConfig(opts []InterpretOption) *interpConfig {
	c := &interpConfig{box: device.CropBox, rotation: true, userUnit: true, scale: 1, annots: AnnotationsView, generate: true, outlines: true}
	for _, o := range opts {
		if o != nil {
			o(c)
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

// InterpretContext is Interpret with cancellation: when ctx is done the page
// stops at the next operator and ctx's error is returned.
func (p *Page) InterpretContext(ctx context.Context, dev device.Device, opts ...InterpretOption) (err error) {
	cfg := newInterpConfig(opts)
	in := newInterp(p.doc, ctx, dev, cfg)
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

var errInterpStop = errors.New("onepdf: interpretation stopped")

// pageBoxRect returns the effective box (ISO 32000-2 14.11.2, Table 31):
// media box default Letter, crop box defaults to the media box, the print
// boxes to the crop box, each clipped to the media box.
func (p *Page) pageBoxRect(name device.PageBox) device.Rect {
	media := p.rectOf("MediaBox")
	if media.Empty() || !media.IsFinite() {
		media = device.Rect{X0: 0, Y0: 0, X1: 612, Y1: 792}
	}
	clip := func(r device.Rect) (device.Rect, bool) {
		if r.Empty() || !r.IsFinite() {
			return r, false
		}
		c := r.Intersect(media)
		if c.Empty() || c.Width() <= 0 || c.Height() <= 0 {
			return c, false
		}
		return c, true
	}
	crop, ok := clip(p.rectOf("CropBox"))
	if !ok {
		crop = media
	}
	switch name {
	case device.MediaBox:
		return media
	case device.CropBox:
		return crop
	}
	if r, ok := clip(p.rectOf(string(name))); ok {
		return r
	}
	return crop
}

// rectOf reads a rectangle entry (inherited for the media and crop boxes),
// normalised so the first corner is the lower left; an empty rectangle when
// the entry is absent or malformed.
func (p *Page) rectOf(key string) device.Rect {
	var o Object
	if key == "MediaBox" || key == "CropBox" {
		o = p.inherited(key)
	} else {
		o = p.dict.Get(key)
	}
	a, ok := o.(*Array)
	if !ok || a.Len() < 4 {
		return device.EmptyRect
	}
	x0, y0, x1, y1 := a.Real(0, math.NaN()), a.Real(1, math.NaN()), a.Real(2, math.NaN()), a.Real(3, math.NaN())
	r := device.Rect{X0: math.Min(x0, x1), Y0: math.Min(y0, y1), X1: math.Max(x0, x1), Y1: math.Max(y0, y1)}
	if !r.IsFinite() {
		return device.EmptyRect
	}
	return r
}

func (p *Page) rotation() int {
	r := p.inherited("Rotate")
	var v int64
	switch n := r.(type) {
	case Int:
		v = int64(n)
	case Real:
		v = int64(n)
	}
	v = ((v % 360) + 360) % 360
	return int(v/90) * 90
}

// pageGeometry builds the device.Page description for the options.
func (p *Page) pageGeometry(cfg *interpConfig) device.Page {
	box := p.pageBoxRect(cfg.box)
	rot := 0
	if cfg.rotation {
		rot = p.rotation()
	}
	unit := 1.0
	if cfg.userUnit {
		if u := p.dict.Real("UserUnit", 1); u > 0 && !math.IsInf(u, 0) && !math.IsNaN(u) {
			unit = u
		}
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
