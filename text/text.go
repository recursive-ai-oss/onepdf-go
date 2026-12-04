package text

import (
	"context"
	"errors"
	"strings"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/device"
	"recursiveai.org/go/onepdf/internal/textlayout"
)

var errNilDocument = errors.New("text: nil document")

// Extract extracts every page, in parallel at the smaller of 4 and the number
// of CPUs unless [WithParallelism] says otherwise. The result does not depend
// on the degree. Glyphs are dropped from the results unless [WithRetainGlyphs]
// asks for them (see [PageText.ReadGlyphs]), and running headers and footers
// are flagged across pages unless [WithDetectHeadersAndFooters] turns that off.
func Extract(doc *onepdf.Document, opts ...Option) ([]*PageText, error) {
	return ExtractContext(context.Background(), doc, opts...)
}

// ExtractContext is [Extract] with a context that stops the work.
func ExtractContext(ctx context.Context, doc *onepdf.Document, opts ...Option) ([]*PageText, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	x, err := NewExtractor(doc, opts...)
	if err != nil {
		return nil, err
	}
	return x.AllContext(ctx)
}

// Page extracts the text of one page: glyphs, words, lines and blocks in
// reading order, and the plain text in every [Mode]. Glyphs are kept in the
// result unless [WithRetainGlyphs] says otherwise.
//
// The error matches [onepdf.ErrLimit] when the page shows more glyphs than the
// document's limit (2^19 by default).
func Page(page *onepdf.Page, opts ...Option) (*PageText, error) {
	return PageContext(context.Background(), page, opts...)
}

// PageContext is [Page] with a context that stops the work.
func PageContext(ctx context.Context, page *onepdf.Page, opts ...Option) (*PageText, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if page == nil {
		return nil, errors.New("text: nil page")
	}
	cfg := newConfig(opts)
	retain := true
	if cfg.Retain != nil {
		retain = *cfg.Retain
	}
	doc := page.Document()
	var tree *textlayout.TreeInfo
	if cfg.Opts.UseStructureTree {
		tree = treeFor(doc, page.Index())
	}
	return extractPage(ctx, new(workspace), source{doc}, page, page.Index(), cfg, retain, tree)
}

// Plain returns the plain text of the whole document: the text of each page
// in the mode set by [WithMode] (reading order by default), with pages that
// have no text left out and the rest separated by a blank line. It is
// [Extract] followed by the join.
func Plain(doc *onepdf.Document, opts ...Option) (string, error) {
	return PlainContext(context.Background(), doc, opts...)
}

// PlainContext is [Plain] with a context that stops the work.
func PlainContext(ctx context.Context, doc *onepdf.Document, opts ...Option) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	var texts []string
	cfg := newConfig(opts)
	if Mode(cfg.Opts.Mode) == ContentOrder {
		// Content order needs no words, lines or blocks: only the glyphs.
		if doc == nil {
			return "", errNilDocument
		}
		var err error
		if texts, err = newEngine(source{doc}, cfg, nil).AllContent(ctx); err != nil {
			return "", err
		}
	} else {
		pages, err := ExtractContext(ctx, doc, opts...)
		if err != nil {
			return "", err
		}
		texts = make([]string, len(pages))
		for i, p := range pages {
			texts[i] = p.Text()
		}
	}
	var sb strings.Builder
	for _, t := range texts {
		if t == "" {
			continue
		}
		if sb.Len() > 0 {
			sb.WriteString("\n\n")
		}
		sb.WriteString(t)
	}
	return sb.String(), nil
}

// AnalyzeGlyphs runs the layout analysis on glyphs the caller supplies: the
// same cleaning, words, lines, blocks and reading order as extraction from a
// page, without a document. The page's glyphs are kept in the result.
func AnalyzeGlyphs(page GlyphPage, opts ...Option) *PageText {
	return analyze(page, newConfig(opts))
}

// Extractor extracts the text of one document's pages, one at a time or all
// together, with one set of options. It reads the structure tree once. Its
// methods are safe for concurrent use.
type Extractor struct {
	doc *onepdf.Document
	x   *engine
}

// NewExtractor prepares extraction of doc with the given options.
func NewExtractor(doc *onepdf.Document, opts ...Option) (*Extractor, error) {
	if doc == nil {
		return nil, errNilDocument
	}
	cfg := newConfig(opts)
	var tree map[int]*textlayout.TreeInfo
	if cfg.Opts.UseStructureTree {
		tree = treesByPage(doc, doc.PageCount())
	}
	return &Extractor{doc: doc, x: newEngine(source{doc}, cfg, tree)}, nil
}

// PageCount is the number of pages.
func (x *Extractor) PageCount() int { return x.x.PageCount() }

// Page extracts page i (zero-based) with its glyphs kept unless the options
// say otherwise.
func (x *Extractor) Page(i int) (*PageText, error) { return x.PageContext(context.Background(), i) }

// PageContext is [Extractor.Page] with a context.
func (x *Extractor) PageContext(ctx context.Context, i int) (*PageText, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	return x.x.Page(ctx, i)
}

// All extracts every page; see [Extract].
func (x *Extractor) All() ([]*PageText, error) { return x.AllContext(context.Background()) }

// AllContext is [Extractor.All] with a context.
func (x *Extractor) AllContext(ctx context.Context) ([]*PageText, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	return x.x.All(ctx)
}

// source runs pages of a document for the extraction engine.
type source struct{ doc *onepdf.Document }

func (s source) Owner() *onepdf.Document { return s.doc }
func (s source) NumPages() int           { return s.doc.PageCount() }
func (s source) Page(i int) (any, error) {
	return s.doc.Page(i)
}

// Run interprets a page as a viewer shows it: the CropBox with /Rotate applied
// at scale 1, no UserUnit, no annotations and no glyph outlines (extraction
// needs positions and Unicode only).
func (s source) Run(ctx context.Context, page any, dev device.Device) error {
	return page.(*onepdf.Page).InterpretContext(ctx, dev,
		onepdf.WithBox(device.CropBox), onepdf.WithRotation(true), onepdf.WithUserUnit(false), onepdf.WithScale(1),
		onepdf.WithAnnotations(onepdf.AnnotationsNone), onepdf.WithGlyphOutlines(false))
}

func (s source) GlyphLimit() int { return s.doc.Limits().MaxGlyphs }

func (s source) GlyphLimitError(max int) error {
	return &onepdf.LimitError{Limit: "glyphs per page", Max: int64(max)}
}
