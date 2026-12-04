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

// Workspace holds what extracting one page after another needs again and
// again: the glyph buffer and the layout's work arrays. One goroutine uses a
// Workspace at a time; the zero value is ready.
type Workspace struct {
	glyphs []textlayout.Glyph
	sc     textlayout.Scratch
}

// maxKeptGlyphs bounds the glyph buffer a Workspace keeps, so one huge page
// does not pin memory for the rest of the run.
const maxKeptGlyphs = 1 << 16

func newPageDevice(src Source, ws *Workspace) *Device {
	dev := NewDevice()
	switch lim := src.GlyphLimit(); {
	case lim < 0:
		dev.MaxGlyphs = 0
	case lim > 0:
		dev.MaxGlyphs = lim
	}
	dev.glyphs = ws.glyphs[:0]
	return dev
}

// finish takes the device's glyph buffer back into the workspace once the
// page's results no longer point into it; used is how many slots were written.
func (ws *Workspace) finish(dev *Device, used int) {
	buf := dev.glyphs
	dev.glyphs = nil
	ws.glyphs = nil
	if cap(buf) == 0 || cap(buf) > maxKeptGlyphs {
		ws.sc.Trim()
		return
	}
	buf = buf[:used]
	clear(buf) // drop the strings the stale glyphs point at
	ws.glyphs = buf[:0]
	ws.sc.Trim()
}

// collect runs the page and returns its cleaned glyphs, which are the glyphs
// extraction analyses. The slice is the caller's.
func collect(ctx context.Context, src Source, page any, index int, cfg Config) ([]textlayout.Glyph, error) {
	var ws Workspace
	dev := newPageDevice(src, &ws)
	if err := src.Run(ctx, page, dev); err != nil {
		return nil, err
	}
	if dev.overflow {
		return nil, src.GlyphLimitError(dev.MaxGlyphs)
	}
	return textlayout.Clean(textlayout.Input{Index: index, Width: dev.width, Height: dev.height, Glyphs: dev.glyphs, Consume: true, Scratch: &ws.sc}, cfg.Opts), nil
}

// ExtractPage extracts one page handle of src.
func ExtractPage[D any](ctx context.Context, src Source, page any, index int, cfg Config, retain bool, tree *textlayout.TreeInfo, note func(string) D) (*Page[D], error) {
	return extractPage(ctx, new(Workspace), src, page, index, cfg, retain, tree, note)
}

func extractPage[D any](ctx context.Context, ws *Workspace, src Source, page any, index int, cfg Config, retain bool, tree *textlayout.TreeInfo, note func(string) D) (*Page[D], error) {
	dev := newPageDevice(src, ws)
	if err := src.Run(ctx, page, dev); err != nil {
		ws.finish(dev, len(dev.glyphs))
		return nil, err
	}
	if dev.overflow {
		ws.finish(dev, len(dev.glyphs))
		return nil, src.GlyphLimitError(dev.MaxGlyphs)
	}
	used := len(dev.glyphs)
	in := textlayout.Input{Index: index, Width: dev.width, Height: dev.height, Glyphs: dev.glyphs, Tree: tree, Consume: true, Scratch: &ws.sc}
	res := textlayout.AnalyzeBlocks(in, cfg.Opts)
	pt := newPage(res, cfg, retain, note)
	ws.finish(dev, used)
	pt.owner, pt.slots = src.Owner(), dev.Slot
	if !retain {
		pt.reread = func() ([]Glyph, error) {
			// The extraction context may be over by the time glyphs are asked for.
			gs, err := collect(context.Background(), src, page, index, cfg)
			if err != nil {
				return nil, err
			}
			out := make([]Glyph, len(gs))
			for i := range gs {
				out[i] = glyphFrom(&gs[i])
			}
			return out, nil
		}
		pt.rereadLayout = func() []textlayout.Glyph {
			gs, err := collect(context.Background(), src, page, index, cfg)
			if err != nil {
				return nil
			}
			return gs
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
			var ws Workspace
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
					out[i], err = extractPage(cctx, &ws, x.src, p, i, x.cfg, retain, x.tree[i], x.note)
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
