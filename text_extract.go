package onepdf

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"sync"

	"recursiveai.org/go/onepdf/device"
	"recursiveai.org/go/onepdf/internal/textlayout"
)

// textRunPage runs a page's content into dev for text extraction: glyph
// outlines off, annotations none, the CropBox as the output box with /Rotate
// applied at scale 1 (UserUnit is not applied), so the device sees the page as
// a viewer shows it. It reports Limits errors and honours ctx.
var textRunPage func(ctx context.Context, p *Page, dev device.Device) error

var errTextUnavailable = errors.New("onepdf: text extraction needs the page interpreter")

// Text extracts the text of the page: glyphs, words, lines and blocks in
// reading order, and the plain text in every [TextMode]. Glyphs are kept in
// the result unless [WithRetainGlyphs] says otherwise.
//
// Extraction interprets the page without annotation appearances. The error
// matches [ErrLimit] when the page shows more than 2^19 glyphs.
func (p *Page) Text(opts ...TextOption) (*PageText, error) {
	return p.TextContext(context.Background(), opts...)
}

// TextContext is [Page.Text] with a context that stops the work.
func (p *Page) TextContext(ctx context.Context, opts ...TextOption) (*PageText, error) {
	cfg := newTextConfig(opts)
	retain := true
	if cfg.retain != nil {
		retain = *cfg.retain
	}
	var tree *textlayout.TreeInfo
	if cfg.opts.UseStructureTree {
		tree = textTreeFor(p.doc.Structure(), p.index)
	}
	return p.extractText(ctx, cfg, retain, tree)
}

func (p *Page) extractText(ctx context.Context, cfg textConfig, retain bool, tree *textlayout.TreeInfo) (*PageText, error) {
	if textRunPage == nil {
		return nil, errTextUnavailable
	}
	dev := newTextDevice()
	switch lim := p.doc.limits.MaxGlyphs; {
	case lim < 0:
		dev.maxGlyphs = 0
	case lim > 0:
		dev.maxGlyphs = lim
	}
	if err := textRunPage(ctx, p, dev); err != nil {
		return nil, err
	}
	if dev.overflow {
		return nil, limitErr("glyphs per page", int64(dev.maxGlyphs))
	}
	in := textlayout.Input{Index: p.index, Width: dev.width, Height: dev.height, Glyphs: dev.glyphs, Tree: tree}
	res := textlayout.Analyze(in, cfg.opts)
	pt := newPageText(res, cfg, retain)
	pt.doc, pt.slots = p.doc, dev.slot
	if !retain {
		retainCfg := cfg
		pt.reread = func() ([]TextGlyph, error) {
			// The extraction context may be over by the time glyphs are asked for.
			again, err := p.extractText(context.Background(), retainCfg, true, tree)
			if err != nil {
				return nil, err
			}
			return again.glyphs, nil
		}
	}
	return pt, nil
}

// Text extracts every page, in parallel at the smaller of 4 and the number of
// CPUs unless [WithTextParallelism] says otherwise. The result does not depend
// on the degree. Glyphs are dropped from the results unless [WithRetainGlyphs]
// asks for them (see [PageText.ReadGlyphs]), and running headers and footers
// are flagged across pages unless [WithDetectHeadersAndFooters] turns that off.
func (d *Document) Text(opts ...TextOption) ([]*PageText, error) {
	return d.TextContext(context.Background(), opts...)
}

// TextContext is [Document.Text] with a context that stops the work.
func (d *Document) TextContext(ctx context.Context, opts ...TextOption) ([]*PageText, error) {
	x, err := NewTextExtractor(d, opts...)
	if err != nil {
		return nil, err
	}
	return x.AllContext(ctx)
}

// TextExtractor extracts the text of one document's pages, one at a time or
// all together, with one set of options. It reads the structure tree once.
// Its methods are safe for concurrent use.
type TextExtractor struct {
	doc  *Document
	cfg  textConfig
	tree map[int]*textlayout.TreeInfo
}

// NewTextExtractor prepares extraction of d with the given options. It fails
// with the document's error when its pages cannot be listed.
func NewTextExtractor(d *Document, opts ...TextOption) (*TextExtractor, error) {
	if d == nil {
		return nil, errors.New("onepdf: nil document")
	}
	x := &TextExtractor{doc: d, cfg: newTextConfig(opts)}
	if x.cfg.opts.UseStructureTree {
		x.tree = textTreesByPage(d.Structure(), d.numPages())
	}
	return x, nil
}

// PageCount is the number of pages.
func (x *TextExtractor) PageCount() int { return x.doc.numPages() }

// Page extracts page i (zero-based) with its glyphs kept unless the options
// say otherwise.
func (x *TextExtractor) Page(i int) (*PageText, error) { return x.PageContext(context.Background(), i) }

// PageContext is [TextExtractor.Page] with a context.
func (x *TextExtractor) PageContext(ctx context.Context, i int) (*PageText, error) {
	p, err := x.doc.Page(i)
	if err != nil {
		return nil, err
	}
	retain := true
	if x.cfg.retain != nil {
		retain = *x.cfg.retain
	}
	return p.extractText(ctx, x.cfg, retain, x.tree[i])
}

// All extracts every page; see [Document.Text].
func (x *TextExtractor) All() ([]*PageText, error) { return x.AllContext(context.Background()) }

// AllContext is [TextExtractor.All] with a context.
func (x *TextExtractor) AllContext(ctx context.Context) ([]*PageText, error) {
	n := x.PageCount()
	out := make([]*PageText, n)
	workers := x.cfg.parallelism
	if workers <= 0 {
		workers = min(4, runtime.NumCPU())
	}
	workers = max(1, min(workers, n))
	retain := false
	if x.cfg.retain != nil {
		retain = *x.cfg.retain
	}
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
				p, err := x.doc.Page(i)
				if err == nil {
					out[i], err = p.extractText(cctx, x.cfg, retain, x.tree[i])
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
	if x.cfg.opts.DetectHeadersAndFooters {
		FlagHeadersAndFooters(out)
	}
	return out, nil
}

// inlineStructTypes are the structure types that share the group of the
// element around them, so that a style change or a link does not cut a line
// out of its paragraph; NonStruct and Private only group.
var inlineStructTypes = map[string]bool{
	"Span": true, "Link": true, "Quote": true, "Code": true, "Em": true, "Strong": true, "Sub": true,
	"Note": true, "Reference": true, "Lbl": true, "Ruby": true, "RB": true, "RT": true, "RP": true,
	"Warichu": true, "WT": true, "WP": true, "NonStruct": true, "Private": true, "Annot": true,
}

// textTreeFor returns the reading order of one page from the structure tree.
func textTreeFor(t *StructTree, page int) *textlayout.TreeInfo {
	if t == nil {
		return nil
	}
	return textTreesByPage(t, page+1)[page]
}

// textTreesByPage walks the tree once, depth first with an explicit stack, and
// ranks the marked-content ids of each page in tree order. The ids under one
// element form a group; inline-level elements share the group of the element
// around them. The walk visits each element once (the reader already broke
// cycles) and is bounded by the tree's size.
func textTreesByPage(t *StructTree, pages int) map[int]*textlayout.TreeInfo {
	if t == nil || pages <= 0 {
		return nil
	}
	type frame struct {
		kids  []StructChild
		i     int
		owner *StructElem // the group the content here belongs to
	}
	out := map[int]*textlayout.TreeInfo{}
	rank := map[*StructElem]int{}
	nextRank := 0
	groupOf := func(owner *StructElem) int {
		r, ok := rank[owner]
		if !ok {
			r = nextRank
			nextRank++
			rank[owner] = r
		}
		return r
	}
	stack := []frame{{kids: t.Children}}
	for len(stack) > 0 {
		f := &stack[len(stack)-1]
		if f.i >= len(f.kids) {
			stack = stack[:len(stack)-1]
			continue
		}
		c := f.kids[f.i]
		f.i++
		switch c.Kind {
		case StructElement:
			if c.Elem == nil {
				continue
			}
			owner := f.owner
			typ := c.Elem.StandardType
			if typ == "" {
				typ = c.Elem.Type
			}
			if owner == nil || !inlineStructTypes[typ] {
				owner = c.Elem
			}
			stack = append(stack, frame{kids: c.Elem.Children, owner: owner})
		case StructContent:
			// Content of a form XObject carries ids of its own stream.
			if c.Stream != nil || c.Page < 0 || c.Page >= pages {
				continue
			}
			ti := out[c.Page]
			if ti == nil {
				ti = &textlayout.TreeInfo{Group: map[int]int{}}
				out[c.Page] = ti
			}
			if _, dup := ti.Group[c.MCID]; dup {
				continue
			}
			owner := f.owner
			if owner == nil {
				// Content directly under the root: a group of its own per entry.
				owner = &StructElem{}
			}
			ti.Group[c.MCID] = groupOf(owner)
		}
	}
	return out
}
