package onepdf

import (
	"context"
	"math"
	"sync"
	"time"

	"recursiveai.org/go/onepdf/device"
)

// MarkupKind is the subtype of a text markup annotation that AddMarkup writes.
type MarkupKind int

// The markup kinds (ISO 32000-2 12.5.6.10 and 12.5.6.11).
const (
	// MarkupHighlight is a Highlight annotation, drawn with the Multiply blend mode.
	MarkupHighlight MarkupKind = iota
	// MarkupStrikeOut is a StrikeOut annotation.
	MarkupStrikeOut
	// MarkupUnderline is an Underline annotation.
	MarkupUnderline
	// MarkupSquiggly is a Squiggly annotation.
	MarkupSquiggly
	// MarkupCaret is a Caret annotation. It has no quadrilaterals: MarkupRect says where it goes.
	MarkupCaret
)

func (k MarkupKind) subtype() (string, bool) {
	switch k {
	case MarkupHighlight:
		return "Highlight", true
	case MarkupStrikeOut:
		return "StrikeOut", true
	case MarkupUnderline:
		return "Underline", true
	case MarkupSquiggly:
		return "Squiggly", true
	case MarkupCaret:
		return "Caret", true
	}
	return "", false
}

// String returns the annotation subtype: "Highlight", "StrikeOut", "Underline", "Squiggly" or "Caret".
func (k MarkupKind) String() string {
	if s, ok := k.subtype(); ok {
		return s
	}
	return "MarkupKind(" + itoa(int(k)) + ")"
}

// Quad is one quadrilateral of /QuadPoints: four points, the corners in the order viewers write
// them, upper left, upper right, lower left and lower right (ISO 32000-2 Table 181 describes a
// counterclockwise order, but files do not follow it).
type Quad [4]device.Point

// QuadFromRect returns the quadrilateral of r in the order viewers write.
func QuadFromRect(r Rect) Quad {
	return Quad{{X: r.X0, Y: r.Y1}, {X: r.X1, Y: r.Y1}, {X: r.X0, Y: r.Y0}, {X: r.X1, Y: r.Y0}}
}

// markupConfig is what the options of AddMarkup set.
type markupConfig struct {
	color      []float64
	opacity    float64
	hasOpacity bool
	contents   *string
	title      *string
	name       *string
	modified   time.Time
	flags      int
	rect       *Rect
	rd         *[4]float64
	popup      *Rect
	popupOpen  bool
	paragraph  bool
}

// MarkupOption sets a property of the annotation AddMarkup writes.
type MarkupOption interface {
	applyMarkup(*markupConfig)
}

type markupOpt func(*markupConfig)

func (f markupOpt) applyMarkup(c *markupConfig) { f(c) }

// WithMarkupColor sets /C and the colour of the appearance: 1, 3 or 4 components in 0..1 (gray, RGB, CMYK).
// The default leaves /C out and the appearance draws yellow for a highlight and black for the others.
func WithMarkupColor(c ...float64) MarkupOption {
	return markupOpt(func(m *markupConfig) { m.color = append([]float64{}, c...) })
}

// WithMarkupOpacity sets /CA, in (0, 1]. The default leaves it out (opaque).
func WithMarkupOpacity(o float64) MarkupOption {
	return markupOpt(func(m *markupConfig) { m.opacity, m.hasOpacity = o, true })
}

// WithMarkupContents sets /Contents, the note shown with the annotation. The default leaves it out.
func WithMarkupContents(s string) MarkupOption {
	return markupOpt(func(m *markupConfig) { m.contents = &s })
}

// WithMarkupTitle sets /T, the author. The default leaves it out.
func WithMarkupTitle(s string) MarkupOption { return markupOpt(func(m *markupConfig) { m.title = &s }) }

// WithMarkupName sets /NM, the name that identifies the annotation on its page. The default leaves it out.
func WithMarkupName(s string) MarkupOption { return markupOpt(func(m *markupConfig) { m.name = &s }) }

// WithMarkupModified sets /M, written in UTC. The default leaves it out: nothing comes from the clock.
func WithMarkupModified(t time.Time) MarkupOption {
	return markupOpt(func(m *markupConfig) { m.modified = t })
}

// WithMarkupFlags sets /F from the Annot flag constants. The default is AnnotPrint.
func WithMarkupFlags(f int) MarkupOption { return markupOpt(func(m *markupConfig) { m.flags = f }) }

// WithMarkupRect sets /Rect. For a caret it is required; for the other kinds the default is the
// bounds of the quadrilaterals. Either way the rectangle grows to hold what the appearance draws.
func WithMarkupRect(r Rect) MarkupOption { return markupOpt(func(m *markupConfig) { m.rect = &r }) }

// WithMarkupRectDiff sets a caret's /RD, the distances between /Rect and the caret itself (left, bottom, right,
// top). It has no effect on the other kinds.
func WithMarkupRectDiff(left, bottom, right, top float64) MarkupOption {
	return markupOpt(func(m *markupConfig) { m.rd = &[4]float64{left, bottom, right, top} })
}

// WithMarkupPopup adds a Popup annotation with the given rectangle, linked both ways to the markup
// and appended to the page after it (ISO 32000-2 12.5.6.14).
func WithMarkupPopup(r Rect, open bool) MarkupOption {
	return markupOpt(func(m *markupConfig) { m.popup, m.popupOpen = &r, open })
}

// WithMarkupCaretParagraph sets a caret's /Sy to P (a new paragraph); the default is
// none. It has no effect on the other kinds.
func WithMarkupCaretParagraph() MarkupOption {
	return markupOpt(func(m *markupConfig) { m.paragraph = true })
}

const markupMaxCoord = 1e7

func markupFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && math.Abs(v) <= markupMaxCoord
}

// AddMarkup writes a text markup annotation onto the page, with a generated normal appearance, and returns
// it. The document must have been opened with WithEditing. The annotation is appended to the page's
// /Annots (and so is its pop-up, when asked for), the new objects take the next free numbers in the order
// annotation, appearance, pop-up, and nothing comes from the clock or a random source, so the same calls
// give the same bytes.
//
// quads are the marked areas; a highlight, strike-out, underline or squiggly needs at least one, a caret
// none (use WithMarkupRect). Invalid input is ErrArgument and nothing is added: no quadrilaterals, quadrilaterals
// on a caret, a caret without a rectangle, a coordinate that is not finite or beyond 10^7, a colour that is not 1, 3
// or 4 components in 0..1, an opacity outside (0, 1], an empty pop-up rectangle. More quadrilaterals than
// Limits.MaxAppearanceItems is ErrLimit.
//
// The written annotation's /Rect is grown to hold the appearance and the appearance's /BBox equals it. A
// full Save writes the file again; SaveIncremental appends an update and leaves earlier bytes, and so earlier
// signatures, in place.
func (p *Page) AddMarkup(kind MarkupKind, quads []Quad, opts ...MarkupOption) (*Annotation, error) {
	d := p.doc
	if err := d.editCheck(d.newest); err != nil {
		return nil, err
	}
	sub, ok := kind.subtype()
	if !ok {
		return nil, argErr("unknown markup kind %d", int(kind))
	}
	cfg := markupConfig{flags: AnnotPrint}
	for _, o := range opts {
		if o != nil {
			o.applyMarkup(&cfg)
		}
	}
	// Validate everything before the document changes.
	caret := kind == MarkupCaret
	switch {
	case caret && len(quads) > 0:
		return nil, argErr("a caret has no quadrilaterals")
	case !caret && len(quads) == 0:
		return nil, argErr("a %s needs at least one quadrilateral", sub)
	case caret && cfg.rect == nil:
		return nil, argErr("a caret needs a rectangle")
	}
	if lim := d.limits.MaxAppearanceItems; lim > 0 && len(quads) > lim {
		return nil, limitErr("MaxAppearanceItems", int64(lim))
	}
	bounds := device.EmptyRect
	first := true
	for _, q := range quads {
		for _, pt := range q {
			if !markupFinite(pt.X) || !markupFinite(pt.Y) {
				return nil, argErr("a quadrilateral has a coordinate that is not finite or too large")
			}
		}
		for _, pt := range q {
			x, y := pt.X, pt.Y
			if first {
				bounds = device.Rect{X0: x, Y0: y, X1: x, Y1: y}
				first = false
				continue
			}
			bounds.X0, bounds.X1 = math.Min(bounds.X0, x), math.Max(bounds.X1, x)
			bounds.Y0, bounds.Y1 = math.Min(bounds.Y0, y), math.Max(bounds.Y1, y)
		}
	}
	if cfg.color != nil && !redColorOK(cfg.color) {
		return nil, argErr("the colour needs 1, 3 or 4 components in 0..1")
	}
	if cfg.hasOpacity && !(cfg.opacity > 0 && cfg.opacity <= 1) {
		return nil, argErr("the opacity must be above 0 and at most 1")
	}
	rect := bounds
	if cfg.rect != nil {
		if !cfg.rect.IsFinite() || rectNoArea(*cfg.rect) || !markupFinite(cfg.rect.X0) || !markupFinite(cfg.rect.X1) || !markupFinite(cfg.rect.Y1) || !markupFinite(cfg.rect.Y0) {
			return nil, argErr("the rectangle is empty or not finite")
		}
		rect = device.Rect{X0: cfg.rect.X0, Y0: cfg.rect.Y0, X1: cfg.rect.X1, Y1: cfg.rect.Y1}
	}
	if cfg.rd != nil {
		for _, v := range cfg.rd {
			if !markupFinite(v) {
				return nil, argErr("the rectangle differences are not finite")
			}
		}
	}
	if cfg.popup != nil && (!cfg.popup.IsFinite() || rectNoArea(*cfg.popup) || !markupFinite(cfg.popup.X0) || !markupFinite(cfg.popup.X1) || !markupFinite(cfg.popup.Y1) || !markupFinite(cfg.popup.Y0)) {
		return nil, argErr("the pop-up rectangle is empty or not finite")
	}
	if !caret && (rect.X1 <= rect.X0 && rect.Y1 <= rect.Y0) {
		// Degenerate quadrilaterals still have a usable (zero-size) box; the appearance grows it.
		rect.X1, rect.Y1 = rect.X0, rect.Y0
	}

	// The annotation dictionary. Its entries are written in a fixed order.
	nums := func(v ...float64) *Array {
		a := NewArray()
		for _, x := range v {
			a.push(numObject(x))
		}
		return a
	}
	pageRef := p.dict.Ref()
	ann := NewDict()
	ann.set("Type", Name("Annot"))
	ann.set("Subtype", Name(sub))
	var qp []float64
	for _, q := range quads {
		for _, pt := range q {
			qp = append(qp, pt.X, pt.Y)
		}
	}
	if !caret {
		ann.set("QuadPoints", nums(qp...))
	} else {
		if cfg.rd != nil {
			ann.set("RD", nums(cfg.rd[0], cfg.rd[1], cfg.rd[2], cfg.rd[3]))
		}
		if cfg.paragraph {
			ann.set("Sy", Name("P"))
		}
	}
	if cfg.color != nil {
		ann.set("C", nums(cfg.color...))
	}
	if cfg.hasOpacity {
		ann.set("CA", numObject(cfg.opacity))
	}
	if cfg.contents != nil {
		ann.set("Contents", TextString(*cfg.contents))
	}
	if cfg.title != nil {
		ann.set("T", TextString(*cfg.title))
	}
	if cfg.name != nil {
		ann.set("NM", TextString(*cfg.name))
	}
	if !cfg.modified.IsZero() {
		ann.set("M", String(pdfDate(cfg.modified.UTC())))
	}
	ann.set("F", Int(cfg.flags))
	if !pageRef.IsZero() {
		ann.set("P", pageRef)
	}

	// The appearance comes from the generator the interpreter uses for annotations without one.
	in := newInterp(d, context.Background(), device.Base{}, newInterpConfig(nil))
	probe := NewDict()
	for _, k := range ann.Keys() {
		probe.set(k, ann.Raw(k))
	}
	app, grown := in.markupAppearance(probe, sub, rect)
	if app == nil {
		return nil, argErr("the geometry cannot be drawn")
	}
	ann.set("Rect", nums(grown.X0, grown.Y0, grown.X1, grown.Y1))
	// A rectangle written first reads best in a dump; keep it near the front.
	ordered := NewDict()
	for _, k := range []string{"Type", "Subtype", "Rect"} {
		ordered.set(k, ann.Raw(k))
	}
	for _, k := range ann.Keys() {
		if k != "Type" && k != "Subtype" && k != "Rect" {
			ordered.set(k, ann.Raw(k))
		}
	}

	annRef, err := d.AddObject(ordered)
	if err != nil {
		return nil, err
	}
	appRef, err := d.AddObject(app)
	if err != nil {
		return nil, err
	}
	apd := NewDict()
	apd.set("N", appRef)
	if err := ordered.Set("AP", apd); err != nil {
		return nil, err
	}
	var popRef Ref
	if cfg.popup != nil {
		pop := NewDict()
		pop.set("Type", Name("Annot"))
		pop.set("Subtype", Name("Popup"))
		pop.set("Rect", nums(cfg.popup.X0, cfg.popup.Y0, cfg.popup.X1, cfg.popup.Y1))
		pop.set("Parent", annRef)
		pop.set("Open", Bool(cfg.popupOpen))
		if !pageRef.IsZero() {
			pop.set("P", pageRef)
		}
		if popRef, err = d.AddObject(pop); err != nil {
			return nil, err
		}
		if err := ordered.Set("Popup", popRef); err != nil {
			return nil, err
		}
	}
	arr := p.dict.Array("Annots")
	if arr == nil {
		arr = NewArray()
		if err := p.dict.Set("Annots", arr); err != nil {
			return nil, err
		}
		arr = p.dict.Array("Annots")
	}
	if err := arr.Append(annRef); err != nil {
		return nil, err
	}
	if !popRef.IsZero() {
		if err := arr.Append(popRef); err != nil {
			return nil, err
		}
	}
	p.annotOnce = sync.Once{} // the cached list is stale
	a := &Annotation{Dict: ordered, Page: p, Subtype: sub, Flags: cfg.flags, Rect: NewRect(grown.X0, grown.Y0, grown.X1, grown.Y1), QuadPoints: qp}
	if cfg.contents != nil {
		a.Contents = *cfg.contents
	}
	if cfg.title != nil {
		a.Title = *cfg.title
	}
	if cfg.name != nil {
		a.Name = *cfg.name
	}
	a.Color = cfg.color
	a.Modified = cfg.modified.UTC()
	a.Popup = ordered.Dict("Popup")
	return a, nil
}
