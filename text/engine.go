package text

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"sync"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/device"
	"recursiveai.org/go/onepdf/internal/pagetext"
	"recursiveai.org/go/onepdf/internal/textlayout"
)

// pageSource is what extraction needs from a document; tests supply their own.
type pageSource interface {
	// Owner is the document; pages record it so that tagging can refuse a
	// page that came from another document.
	Owner() *onepdf.Document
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

// engine extracts the text of one document's pages with one set of options.
// Its methods are safe for concurrent use.
type engine struct {
	src  pageSource
	cfg  config
	tree map[int]*textlayout.TreeInfo
}

// newEngine prepares extraction. tree holds the reading order of each page
// from the structure tree, or nil when the tree is not used.
func newEngine(src pageSource, cfg config, tree map[int]*textlayout.TreeInfo) *engine {
	return &engine{src: src, cfg: cfg, tree: tree}
}

// workspace holds what extracting one page after another needs again and
// again: the glyph buffer and the layout's work arrays. One goroutine uses a
// workspace at a time; the zero value is ready.
type workspace struct {
	glyphs []textlayout.Glyph
	sc     textlayout.Scratch
}

// maxKeptGlyphs bounds the glyph buffer a workspace keeps, so one huge page
// does not pin memory for the rest of the run.
const maxKeptGlyphs = 1 << 16

func newPageDevice(src pageSource, ws *workspace) *pagetext.Device {
	dev := pagetext.NewDevice()
	switch lim := src.GlyphLimit(); {
	case lim < 0:
		dev.MaxGlyphs = 0
	case lim > 0:
		dev.MaxGlyphs = lim
	}
	dev.UseBuffer(ws.glyphs)
	return dev
}

// finish takes the device's glyph buffer back into the workspace once the
// page's results no longer point into it.
func (ws *workspace) finish(dev *pagetext.Device) {
	buf := dev.TakeBuffer()
	ws.glyphs = nil
	if cap(buf) > 0 && cap(buf) <= maxKeptGlyphs {
		clear(buf[:cap(buf)]) // drop the strings the stale glyphs point at
		ws.glyphs = buf[:0]
	}
	ws.sc.Trim()
}

// collect runs the page and returns its cleaned glyphs, which are the glyphs
// extraction analyses. The slice is the caller's.
func collect(ctx context.Context, src pageSource, page any, index int, cfg config) ([]textlayout.Glyph, error) {
	var ws workspace
	dev := newPageDevice(src, &ws)
	if err := src.Run(ctx, page, dev); err != nil {
		return nil, err
	}
	glyphs, width, height, overflow := dev.Result()
	if overflow {
		return nil, src.GlyphLimitError(dev.MaxGlyphs)
	}
	return textlayout.Clean(textlayout.Input{Index: index, Width: width, Height: height, Glyphs: glyphs, Consume: true, Scratch: &ws.sc}, cfg.Opts), nil
}

// extractPage extracts one page handle of src.
func extractPage(ctx context.Context, ws *workspace, src pageSource, page any, index int, cfg config, retain bool, tree *textlayout.TreeInfo) (*PageText, error) {
	dev := newPageDevice(src, ws)
	if err := src.Run(ctx, page, dev); err != nil {
		ws.finish(dev)
		return nil, err
	}
	glyphs, width, height, overflow := dev.Result()
	if overflow {
		ws.finish(dev)
		return nil, src.GlyphLimitError(dev.MaxGlyphs)
	}
	in := textlayout.Input{Index: index, Width: width, Height: height, Glyphs: glyphs, Tree: tree, Consume: true, Scratch: &ws.sc}
	res := textlayout.AnalyzeBlocks(in, cfg.Opts)
	pt := newPage(res, cfg, retain)
	ws.finish(dev)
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

// PageCount is the number of pages.
func (x *engine) PageCount() int { return x.src.NumPages() }

func (x *engine) retain(def bool) bool {
	if x.cfg.Retain != nil {
		return *x.cfg.Retain
	}
	return def
}

// Page extracts page i (zero-based) with its glyphs kept unless the options
// say otherwise.
func (x *engine) Page(ctx context.Context, i int) (*PageText, error) {
	p, err := x.src.Page(i)
	if err != nil {
		return nil, err
	}
	return extractPage(ctx, new(workspace), x.src, p, i, x.cfg, x.retain(true), x.tree[i])
}

// All extracts every page in parallel and flags running headers and footers.
func (x *engine) All(ctx context.Context) ([]*PageText, error) {
	n := x.PageCount()
	out := make([]*PageText, n)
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
			var ws workspace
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
					out[i], err = extractPage(cctx, &ws, x.src, p, i, x.cfg, retain, x.tree[i])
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
