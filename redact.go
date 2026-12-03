package onepdf

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"

	"recursiveai.org/go/onepdf/device"
)

// ErrRedaction means a redaction could not be done safely: some page content
// could not be read completely, so nothing was changed. The error is a
// *RedactError that says which page.
var ErrRedaction = errors.New("onepdf: redaction failed")

// RedactError describes the page that stopped a redaction. It matches ErrRedaction.
type RedactError struct {
	// Page is the zero-based index of the page, or -1 when no single page is to blame.
	Page int
	// Reason says what could not be read or checked.
	Reason RedactReason
	// Message says more, in words that may change.
	Message string
}

// RedactReason says why a redaction could not be done safely.
type RedactReason uint8

// The reasons a redaction refuses.
const (
	// RedactPageUnreadable: the page, or its content, could not be read or decoded completely.
	RedactPageUnreadable RedactReason = iota + 1
	// RedactPageNotStored: the rewritten page could not be stored.
	RedactPageNotStored
	// RedactAnnotationsNotChanged: the page's annotations could not be changed.
	RedactAnnotationsNotChanged
	// RedactAppearanceUnreadable: an annotation appearance could not be read completely.
	RedactAppearanceUnreadable
	// RedactMetadataUnreadable: the XMP metadata could not be decoded.
	RedactMetadataUnreadable
)

var redactReasonNames = [...]string{"", "PageUnreadable", "PageNotStored", "AnnotationsNotChanged", "AppearanceUnreadable", "MetadataUnreadable"}

// String returns the reason's name.
func (r RedactReason) String() string {
	if r > 0 && int(r) < len(redactReasonNames) {
		return redactReasonNames[r]
	}
	return "Unknown"
}

func (e *RedactError) Error() string {
	if e.Page >= 0 {
		return fmt.Sprintf("onepdf: redaction failed on page %d: %s", e.Page, e.Message)
	}
	return "onepdf: redaction failed: " + e.Message
}

// Is reports a match with ErrRedaction.
func (e *RedactError) Is(target error) bool { return target == ErrRedaction }

// RedactRegion is an area of a page to clear.
type RedactRegion struct {
	// Page is the zero-based page index.
	Page int
	// Rect is the area in the page's default user space, before /Rotate is applied. It must be
	// finite and not empty.
	Rect Rect
	// FillColor paints the area after its content is gone: 1, 3 or 4 components in DeviceGray,
	// DeviceRGB or DeviceCMYK. Nil leaves the area to the document's overlay option (blank when there is none).
	FillColor []float64
	// OverlayText is drawn centred in the area over the fill, in Helvetica.
	OverlayText string
}

// RedactOverlay says how cleared areas are painted when a region has no colour of its own.
type RedactOverlay struct {
	// Color fills the area; nil is black.
	Color []float64
	// TextColor is the colour of overlay text; nil is white.
	TextColor []float64
	// TextSize is the overlay text size in points; 0 fits the text to the area, at most 12 points.
	TextSize float64
}

// RedactResult counts what a redaction did.
type RedactResult struct {
	GlyphsRemoved            int
	PathsRemoved             int
	ImagesBlanked            int
	ImagesRemoved            int
	PagesProcessed           int
	RedactAnnotationsApplied int
	AnnotationsRemoved       int
	FieldsCleared            int
	AlternateTextsRemoved    int
	MetadataCleared          int
	// SignaturesInvalidated is true when the document has signatures: saving the redacted
	// document breaks them.
	SignaturesInvalidated bool
	// Warnings are notes for the caller.
	Warnings []string
}

// RedactOption changes how Redact and ApplyRedactAnnotations work.
type RedactOption interface {
	applyRedact(*redCfg)
}

type redactOpt func(*redCfg)

func (f redactOpt) applyRedact(c *redCfg) { f(c) }

// WithRedactClipOut keeps a vector path that meets an area but draws it inside a clip that
// leaves the area out. The default drops the path whole. With the clip the geometry stays
// readable in the file.
func WithRedactClipOut() RedactOption { return redactOpt(func(c *redCfg) { c.clipOut = true }) }

// WithRedactFullyContainedOnly removes only the glyphs that lie wholly inside an area. The
// default removes every glyph whose box reaches into one by more than 0.01 point.
func WithRedactFullyContainedOnly() RedactOption {
	return redactOpt(func(c *redCfg) { c.fullyContained = true })
}

// WithRedactKeepAnnotations keeps the annotations that meet an area, with their appearance
// redacted and their /Contents and /RC cleared. The default removes them with their pop-ups.
func WithRedactKeepAnnotations() RedactOption {
	return redactOpt(func(c *redCfg) { c.keepAnnots = true })
}

// WithRedactOverlay paints every cleared area that has no colour of its own.
func WithRedactOverlay(o RedactOverlay) RedactOption {
	return redactOpt(func(c *redCfg) { c.overlay = &o })
}

// WithRedactMetadataTerms clears the document information entries, XMP elements and
// attributes, and outline titles that contain any of the terms, ignoring case.
func WithRedactMetadataTerms(terms ...string) RedactOption {
	return redactOpt(func(c *redCfg) { c.terms = append(c.terms, terms...) })
}

// WithRedactRemoveEmbeddedFiles removes the embedded files, their name tree, the /AF
// entries and the file attachment annotations.
func WithRedactRemoveEmbeddedFiles() RedactOption {
	return redactOpt(func(c *redCfg) { c.embedded = true })
}

// WithRedactRemoveJavaScript removes JavaScript actions from the catalog, pages,
// annotations and form fields, and the JavaScript name tree.
func WithRedactRemoveJavaScript() RedactOption {
	return redactOpt(func(c *redCfg) { c.javascript = true })
}

// WithRedactRemoveThumbnails removes every page thumbnail. The thumbnails of redacted
// pages always go.
func WithRedactRemoveThumbnails() RedactOption {
	return redactOpt(func(c *redCfg) { c.thumbnails = true })
}

// WithRedactDecoders sets the decoders used to read DCT, JPEG 2000 and JBIG2 images
// that meet an area. Without a decoder for an image's codec the image is removed
// whole. The default is the document's own set.
func WithRedactDecoders(set *ImageDecoders) RedactOption {
	return redactOpt(func(c *redCfg) { c.decoders = set })
}

// IsRedacted reports whether a Redact or ApplyRedactAnnotations call changed this
// document. After that only a full Save is allowed: SaveIncremental would keep the
// removed bytes.
func (d *Document) IsRedacted() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.redacted
}

const redMaxAreas = 1 << 16

// redReg is a validated region.
type redReg struct {
	page int
	rect device.Rect
	fill []float64
	text string
}

// redColorOK reports whether c is a colour with 1, 3 or 4 components in 0..1.
func redColorOK(c []float64) bool {
	if len(c) != 1 && len(c) != 3 && len(c) != 4 {
		return false
	}
	for _, v := range c {
		if math.IsNaN(v) || v < 0 || v > 1 {
			return false
		}
	}
	return true
}

// Redact removes what the pages draw inside the regions: glyphs, vector paths and shadings, image samples,
// annotations and form values, text that stands in for removed content, and, on request, metadata.
// It rewrites the content; nothing is hidden under a box. Fonts, widths, matrices and clips decide what is
// under an area exactly as they decide what is drawn, because the interpreter reads the page first.
//
// The document must have been opened with WithEditing (else ErrNotEditable); a region with a page that does
// not exist, an empty or non-finite rectangle or a colour that is not 1, 3 or 4 components in 0..1 is
// ErrArgument. No regions is a no-op. Call Save afterwards: the removed bytes are only gone from a full
// save, and SaveIncremental then returns ErrNotEditable.
//
// Known gaps. Streams that a page uses through another object are not rewritten: when a soft-mask group, a
// tiling-pattern cell or a Type 3 glyph procedure draws under an area, the operator that paints with it (the
// object under the mask, the path or text filled with the pattern, the glyph) is removed whole. A form XObject is
// different: it is rewritten, in a copy when other pages share it. Removing too much is the safe side; nothing under
// an area is kept.
//
// Redaction fails closed. When a page's content cannot be read completely (an undecodable stream, a form that
// uses itself, a limit, a text operator whose glyphs do not match its string) the call returns a *RedactError
// that matches ErrRedaction and the document is unchanged: every page is planned before any is changed.
func (d *Document) Redact(regions []RedactRegion, opts ...RedactOption) (*RedactResult, error) {
	return d.RedactContext(context.Background(), regions, opts...)
}

// RedactContext is Redact with cancellation, checked between pages; a cancelled call changes nothing.
func (d *Document) RedactContext(ctx context.Context, regions []RedactRegion, opts ...RedactOption) (*RedactResult, error) {
	if err := d.editCheck(d.newest); err != nil {
		return nil, err
	}
	cfg := redNewCfg(d, opts)
	if len(regions) > redMaxAreas {
		return nil, limitErr("redaction regions", redMaxAreas)
	}
	var regs []redReg
	for i, r := range regions {
		if r.Page < 0 || r.Page >= d.numPages() {
			return nil, argErr("region %d: page %d does not exist", i, r.Page)
		}
		if !r.Rect.IsFinite() || rectNoArea(r.Rect) {
			return nil, argErr("region %d: the rectangle is empty or not finite", i)
		}
		if r.FillColor != nil && !redColorOK(r.FillColor) {
			return nil, argErr("region %d: the fill colour needs 1, 3 or 4 components in 0..1", i)
		}
		regs = append(regs, redReg{page: r.Page, rect: device.Rect{X0: r.Rect.X0, Y0: r.Rect.Y0, X1: r.Rect.X1, Y1: r.Rect.Y1}, fill: r.FillColor, text: r.OverlayText})
	}
	return d.redactRun(ctx, regs, false, cfg)
}

// ApplyRedactAnnotations does what Redact does for the /Redact annotations in the file: each one's
// quadrilaterals (or its /Rect) are the areas, its /IC the fill and its /OverlayText the label. Redact
// annotations without /IC take the colour of the overlay option. The Redact annotations are removed.
// Everything else works as in Redact; a file with no Redact annotation changes nothing.
func (d *Document) ApplyRedactAnnotations(opts ...RedactOption) (*RedactResult, error) {
	return d.ApplyRedactAnnotationsContext(context.Background(), opts...)
}

// ApplyRedactAnnotationsContext is ApplyRedactAnnotations with cancellation.
func (d *Document) ApplyRedactAnnotationsContext(ctx context.Context, opts ...RedactOption) (*RedactResult, error) {
	if err := d.editCheck(d.newest); err != nil {
		return nil, err
	}
	return d.redactRun(ctx, nil, true, redNewCfg(d, opts))
}

func redNewCfg(d *Document, opts []RedactOption) *redCfg {
	cfg := &redCfg{}
	for _, o := range opts {
		if o != nil {
			o.applyRedact(cfg)
		}
	}
	if cfg.decoders == nil {
		cfg.decoders = d.cfg.decoders
	}
	if cfg.decoders == nil {
		cfg.decoders = defaultImageDecoders
	}
	return cfg
}

// redPagePlan is everything decided for one page.
type redPagePlan struct {
	page    *Page
	unit    *redUnit
	counts  redCounts
	mcids   map[int]bool
	noPrune bool
	annots  redAnnotPlan
}

// redactRun is Redact and ApplyRedactAnnotations.
func (d *Document) redactRun(ctx context.Context, regs []redReg, apply bool, cfg *redCfg) (*RedactResult, error) {
	res := &RedactResult{}
	byPage := map[int][]redReg{}
	redactAnnots := map[int][]*Dict{}
	if apply {
		for pi := 0; pi < d.numPages(); pi++ {
			p, err := d.Page(pi)
			if err != nil {
				continue
			}
			for _, a := range d.pageAnnotDicts(p) {
				if st, _ := a.Name("Subtype"); st != "Redact" {
					continue
				}
				regs2 := redRegionsOfAnnot(pi, a, cfg)
				redactAnnots[pi] = append(redactAnnots[pi], a)
				byPage[pi] = append(byPage[pi], regs2...)
				res.RedactAnnotationsApplied++
			}
		}
	}
	for _, r := range regs {
		byPage[r.page] = append(byPage[r.page], r)
	}
	pages := make([]int, 0, len(byPage))
	for p := range byPage {
		pages = append(pages, p)
	}
	sort.Ints(pages)

	// Phase one: read every page. Nothing changes until all of them have been read.
	plans := make([]*redPagePlan, 0, len(pages))
	for _, pi := range pages {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		p, err := d.Page(pi)
		if err != nil {
			return nil, &RedactError{Page: pi, Reason: RedactPageUnreadable, Message: "the page could not be read"}
		}
		plan, err := d.redactPlanPage(p, byPage[pi], redactAnnots[pi], cfg)
		if err != nil {
			return nil, err
		}
		plans = append(plans, plan)
	}
	if len(cfg.terms) > 0 || cfg.embedded || cfg.javascript || cfg.thumbnails {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}

	// Phase two: change the document.
	ap := &redApplier{doc: d}
	changed := false
	for _, pl := range plans {
		if err := ap.page(pl.page, pl.unit, pl.noPrune); err != nil {
			return nil, &RedactError{Page: pl.page.index, Reason: RedactPageNotStored, Message: "the rewritten page could not be stored: " + err.Error()}
		}
		res.GlyphsRemoved += pl.counts.glyphs
		res.PathsRemoved += pl.counts.paths
		res.ImagesBlanked += pl.counts.blanked
		res.ImagesRemoved += pl.counts.removed
		res.AlternateTextsRemoved += pl.counts.alt
		res.PagesProcessed++
		changed = true
		if err := d.redactApplyAnnots(pl, cfg, res, ap); err != nil {
			return nil, &RedactError{Page: pl.page.index, Reason: RedactAnnotationsNotChanged, Message: "the annotations could not be changed: " + err.Error()}
		}
		pl.page.dict.Delete("Thumb")
	}
	d.redactStructure(plans, res)
	docChanged, err := d.redactDocument(cfg, res)
	if err != nil {
		return nil, err
	}
	if changed || docChanged || res.RedactAnnotationsApplied > 0 {
		d.mu.Lock()
		d.redacted = true
		d.mu.Unlock()
		if d.redactHasSignatures() {
			res.SignaturesInvalidated = true
			res.Warnings = append(res.Warnings, "the document has signatures; saving the redacted document invalidates them")
		}
	}
	return res, nil
}

// redactPlanPage reads one page with the observer and plans what changes.
func (d *Document) redactPlanPage(p *Page, regs []redReg, redactAnnots []*Dict, cfg *redCfg) (plan *redPagePlan, err error) {
	fail := func(why string) (*redPagePlan, error) {
		return nil, &RedactError{Page: p.index, Reason: RedactPageUnreadable, Message: why}
	}
	for _, s := range p.Contents() {
		if _, derr := s.Decode(); derr != nil {
			return fail("the page content could not be decoded")
		}
	}
	areas := make([]redArea, 0, len(regs))
	ov := &redOverlayPlan{}
	for _, r := range regs {
		areas = append(areas, redArea{r: r.rect})
		item := redOverlayItem{rect: r.rect, text: r.text}
		switch {
		case r.fill != nil:
			item.fill = r.fill
		case cfg.overlay != nil || r.text != "":
			item.fill = []float64{0}
			if cfg.overlay != nil && cfg.overlay.Color != nil {
				item.fill = cfg.overlay.Color
			}
		}
		if cfg.overlay != nil {
			item.textColor, item.size = cfg.overlay.TextColor, cfg.overlay.TextSize
		}
		if item.fill != nil || item.text != "" {
			ov.items = append(ov.items, item)
		}
	}
	ro := &redObserver{cfg: cfg, areas: newRedAreaSet(areas)}
	if len(ov.items) > 0 {
		ro.overlay = ov
	}
	icfg := &interpConfig{box: device.MediaBox, scale: 1, annots: AnnotationsNone, outlines: true, rawBase: true,
		ocOverride: func(*Dict) (bool, bool) { return true, true }}
	in := newInterp(d, context.Background(), ro, icfg)
	in.obs, ro.in = ro, in
	func() {
		defer func() {
			if r := recover(); r != nil {
				ro.problem(fmt.Sprintf("the page could not be interpreted: %v", r))
			}
		}()
		if rerr := in.runPage(p); rerr != nil && ro.problems == "" {
			ro.problem("the page could not be read completely: " + rerr.Error())
		}
	}()
	if ro.problems != "" {
		return fail(ro.problems)
	}
	if ro.root == nil {
		return fail("the page content could not be read")
	}
	plan = &redPagePlan{page: p, unit: ro.root, counts: ro.counts, mcids: ro.mcids}
	plan.noPrune = d.redactAnnotsNeedPage(p)
	plan.annots, err = d.redactPlanAnnots(p, ro.areas, redactAnnots, cfg)
	if err != nil {
		return fail(err.Error())
	}
	return plan, nil
}

// redRegionsOfAnnot gives the areas of a Redact annotation: each quadrilateral's bounds, else the rectangle.
func redRegionsOfAnnot(page int, a *Dict, cfg *redCfg) []redReg {
	var fill []float64
	if ic := a.Array("IC"); ic != nil && ic.Len() > 0 {
		for i := 0; i < ic.Len() && i < 4; i++ {
			fill = append(fill, ic.Real(i, 0))
		}
		if !redColorOK(fill) {
			fill = nil
		}
	}
	text, _ := textOf(a.Get("OverlayText"))
	var out []redReg
	mk := func(r device.Rect) redReg {
		return redReg{page: page, rect: r, fill: fill, text: text}
	}
	if q := a.Array("QuadPoints"); q != nil && q.Len() >= 8 {
		n := q.Len() / 8
		if n > 1<<12 {
			n = 1 << 12
		}
		for i := 0; i < n; i++ {
			x0, y0 := math.Inf(1), math.Inf(1)
			x1, y1 := math.Inf(-1), math.Inf(-1)
			for k := 0; k < 4; k++ {
				x, y := q.Real(i*8+k*2, math.NaN()), q.Real(i*8+k*2+1, math.NaN())
				x0, x1 = math.Min(x0, x), math.Max(x1, x)
				y0, y1 = math.Min(y0, y), math.Max(y1, y)
			}
			r := device.Rect{X0: x0, Y0: y0, X1: x1, Y1: y1}
			if r.IsFinite() && x1 > x0 && y1 > y0 {
				out = append(out, mk(r))
			}
		}
	}
	if len(out) == 0 {
		if r, ok := rectFrom(a.Array("Rect")); ok && !rectNoArea(r) {
			out = append(out, mk(device.Rect(r)))
		}
	}
	// Only the first area of an annotation carries the label, so it is drawn once.
	for i := 1; i < len(out); i++ {
		out[i].text = ""
	}
	return out
}

// pageAnnotDicts returns the annotation dictionaries of p in order.
func (d *Document) pageAnnotDicts(p *Page) []*Dict {
	arr := p.dict.Array("Annots")
	if arr == nil {
		return nil
	}
	var out []*Dict
	for i := 0; i < arr.Len() && i < 1<<16; i++ {
		if a, ok := arr.Get(i).(*Dict); ok {
			out = append(out, a)
		}
	}
	return out
}
