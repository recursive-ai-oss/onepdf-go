package onepdf

import (
	"context"
	"fmt"
	"math"
	"sort"

	"recursiveai.org/go/onepdf/device"
	"recursiveai.org/go/onepdf/internal/hook"
)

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

func init() {
	hook.Redact = func(ctx context.Context, doc any, regions []hook.RedactRegion, apply bool, hc *hook.RedactConfig) (*hook.RedactResult, error) {
		d, ok := doc.(*Document)
		if !ok || d == nil {
			return nil, argErr("redaction needs an open document")
		}
		return d.redactEntry(ctx, regions, apply, hc)
	}
}

// redactEntry checks the arguments and runs a redaction. The document must be
// editable; a bad region is an argument error and nothing is changed.
func (d *Document) redactEntry(ctx context.Context, regions []hook.RedactRegion, apply bool, hc *hook.RedactConfig) (*hook.RedactResult, error) {
	if err := d.editCheck(d.newest); err != nil {
		return nil, err
	}
	cfg := redNewCfg(d, hc)
	if apply {
		return d.redactRun(ctx, nil, true, cfg)
	}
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
		regs = append(regs, redReg{page: r.Page, rect: r.Rect, fill: r.FillColor, text: r.OverlayText})
	}
	return d.redactRun(ctx, regs, false, cfg)
}

func redNewCfg(d *Document, hc *hook.RedactConfig) *redCfg {
	cfg := &redCfg{clipOut: hc.ClipOut, fullyContained: hc.FullyContained, keepAnnots: hc.KeepAnnots, overlay: hc.Overlay,
		terms: hc.Terms, embedded: hc.Embedded, javascript: hc.JavaScript, thumbnails: hc.Thumbnails}
	if set, ok := hc.Decoders.(*ImageDecoders); ok {
		cfg.decoders = set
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
func (d *Document) redactRun(ctx context.Context, regs []redReg, apply bool, cfg *redCfg) (*hook.RedactResult, error) {
	res := &hook.RedactResult{}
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
				res.AnnotationsApplied++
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
			return nil, &hook.RedactError{Page: pi, Reason: hook.RedactPageUnreadable, Message: "the page could not be read"}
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
			return nil, &hook.RedactError{Page: pl.page.index, Reason: hook.RedactPageNotStored, Message: "the rewritten page could not be stored: " + err.Error()}
		}
		res.GlyphsRemoved += pl.counts.glyphs
		res.PathsRemoved += pl.counts.paths
		res.ImagesBlanked += pl.counts.blanked
		res.ImagesRemoved += pl.counts.removed
		res.AlternateTextsRemoved += pl.counts.alt
		res.PagesProcessed++
		changed = true
		if err := d.redactApplyAnnots(pl, cfg, res, ap); err != nil {
			return nil, &hook.RedactError{Page: pl.page.index, Reason: hook.RedactAnnotationsNotChanged, Message: "the annotations could not be changed: " + err.Error()}
		}
		pl.page.dict.Delete("Thumb")
	}
	d.redactStructure(plans, res)
	docChanged, err := d.redactDocument(cfg, res)
	if err != nil {
		return nil, err
	}
	if changed || docChanged || res.AnnotationsApplied > 0 {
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
		return nil, &hook.RedactError{Page: p.index, Reason: hook.RedactPageUnreadable, Message: why}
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
