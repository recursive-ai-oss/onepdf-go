package pagetext

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"sync"

	"recursiveai.org/go/onepdf/device"
	"recursiveai.org/go/onepdf/internal/textlayout"
)

// Source is what extraction needs from a document. The root package and the
// public text package each implement it over the public document API, so this
// package imports neither.
type Source interface {
	// Owner identifies the document; pages record it so that tagging can
	// refuse a page that came from another document.
	Owner() any
	// NumPages is the page count.
	NumPages() int
	// Page returns a handle for page i (zero-based) that Run accepts.
	Page(i int) (any, error)
	// Run runs the page into dev as a viewer shows it: glyph outlines off,
	// annotations none, the CropBox as the output box with /Rotate applied at
	// scale 1 (UserUnit is not applied). It reports limit errors and honours ctx.
	Run(ctx context.Context, page any, dev device.Device) error
	// GlyphLimit is the document's glyph bound per page: negative for none,
	// zero for the default.
	GlyphLimit() int
	// GlyphLimitError is the error for a page that shows more than max glyphs.
	GlyphLimitError(max int) error
}

// Extractor extracts the text of one document's pages with one set of
// options. D is the caller's diagnostic type and note makes one from a page
// note. Its methods are safe for concurrent use.
type Extractor[D any] struct {
	src  Source
	cfg  Config
	tree map[int]*textlayout.TreeInfo
	note func(string) D
}

// NewExtractor prepares extraction. tree holds the reading order of each page
// from the structure tree, or nil when the tree is not used.
func NewExtractor[D any](src Source, cfg Config, tree map[int]*textlayout.TreeInfo, note func(string) D) *Extractor[D] {
	return &Extractor[D]{src: src, cfg: cfg, tree: tree, note: note}
}

// ExtractPage extracts one page handle of src.
func ExtractPage[D any](ctx context.Context, src Source, page any, index int, cfg Config, retain bool, tree *textlayout.TreeInfo, note func(string) D) (*Page[D], error) {
	dev := NewDevice()
	switch lim := src.GlyphLimit(); {
	case lim < 0:
		dev.MaxGlyphs = 0
	case lim > 0:
		dev.MaxGlyphs = lim
	}
	if err := src.Run(ctx, page, dev); err != nil {
		return nil, err
	}
	if dev.overflow {
		return nil, src.GlyphLimitError(dev.MaxGlyphs)
	}
	in := textlayout.Input{Index: index, Width: dev.width, Height: dev.height, Glyphs: dev.glyphs, Tree: tree}
	res := textlayout.Analyze(in, cfg.Opts)
	pt := newPage(res, cfg, retain, note)
	pt.owner, pt.slots = src.Owner(), dev.Slot
	if !retain {
		retainCfg := cfg
		pt.reread = func() ([]Glyph, error) {
			// The extraction context may be over by the time glyphs are asked for.
			again, err := ExtractPage(context.Background(), src, page, index, retainCfg, true, tree, note)
			if err != nil {
				return nil, err
			}
			return again.glyphs, nil
		}
	}
	return pt, nil
}

// State reports where a page came from: the owning document, whether its
// glyphs were kept, and the glyph slots it showed. Tagging uses it to find
// glyphs again in the content stream.
func State[D any](p *Page[D]) (owner any, retained bool, slots int) {
	return p.owner, p.retained, p.slots
}

// PageCount is the number of pages.
func (x *Extractor[D]) PageCount() int { return x.src.NumPages() }

func (x *Extractor[D]) retain(def bool) bool {
	if x.cfg.Retain != nil {
		return *x.cfg.Retain
	}
	return def
}

// Page extracts page i (zero-based) with its glyphs kept unless the options
// say otherwise.
func (x *Extractor[D]) Page(ctx context.Context, i int) (*Page[D], error) {
	p, err := x.src.Page(i)
	if err != nil {
		return nil, err
	}
	return ExtractPage(ctx, x.src, p, i, x.cfg, x.retain(true), x.tree[i], x.note)
}

// All extracts every page in parallel and flags running headers and footers.
func (x *Extractor[D]) All(ctx context.Context) ([]*Page[D], error) {
	n := x.PageCount()
	out := make([]*Page[D], n)
	workers := x.cfg.Parallelism
	if workers <= 0 {
		workers = min(4, runtime.NumCPU())
	}
	workers = max(1, min(workers, n))
	retain := x.retain(false)
	errs := make([]error, n)
	var next int
	var mu sync.Mutex
	var wg sync.WaitGroup
	cctx, cancel := context.WithCancel(ctx)
	defer cancel()
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				mu.Lock()
				i := next
				next++
				mu.Unlock()
				if i >= n || cctx.Err() != nil {
					return
				}
				p, err := x.src.Page(i)
				if err == nil {
					out[i], err = ExtractPage(cctx, x.src, p, i, x.cfg, retain, x.tree[i], x.note)
				}
				if err != nil {
					errs[i] = err
					cancel()
					return
				}
			}
		}()
	}
	wg.Wait()
	// The lowest page that failed for its own reason decides, whatever order
	// the workers met them in.
	for i, err := range errs {
		if err != nil && !errors.Is(err, context.Canceled) {
			return nil, fmt.Errorf("page %d: %w", i, err)
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if x.cfg.Opts.DetectHeadersAndFooters {
		FlagHeadersAndFooters(out)
	}
	return out, nil
}
