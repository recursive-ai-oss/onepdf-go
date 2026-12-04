package text

import (
	"context"
	"errors"
	"strings"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/device"
	"recursiveai.org/go/onepdf/internal/pagetext"
	"recursiveai.org/go/onepdf/internal/textlayout"
)

// Mode selects one of the plain-text forms of a page: [ReadingOrder] (the
// default), [ContentOrder] or [Layout]. It has a String method.
type Mode = pagetext.Mode

// The plain-text forms.
const (
	// ReadingOrder is the default: blocks in reading order, separated by a
	// blank line, lines by a line feed and table cells by a tab.
	ReadingOrder = pagetext.ReadingOrder
	// ContentOrder is the text in the order the producer drew it.
	ContentOrder = pagetext.ContentOrder
	// Layout is a monospace spatial form like `pdftotext -layout`: words sit
	// on a grid whose cell is half the median glyph size.
	Layout = pagetext.Layout
)

// Role says what a [Block] is on its page: [Body], [Header] or [Footer]. Only
// whole-document extraction (or [FlagHeadersAndFooters]) flags headers and
// footers, because it takes the same text on several pages. It has a String
// method.
type Role = pagetext.Role

// Block roles.
const (
	Body   = pagetext.Body
	Header = pagetext.Header
	Footer = pagetext.Footer
)

// Glyph is one shown character with its geometry: Text (after ligature
// decomposition, compatibility folding and /ActualText substitution), Font
// and FontID, Matrix (the glyph's em space, y up, to upright page space in
// points with the page's /Rotate and box applied), Advance, Ascent and Descent
// in em, Vertical, RenderMode, Invisible, Clipped, Color (0xRRGGBB or -1),
// MCID (-1 for none), Span, ActualText, HasActualText and SourceIndex. Its
// methods are Size, Origin, Quad, Bounds and WithText.
type Glyph = pagetext.Glyph

// Word is a run of glyphs set without a space: Text in logical order, Bounds,
// Visible (false when every glyph is invisible) and Glyphs, indices into the
// page's glyphs in visual order.
type Word = pagetext.Word

// Line is one line of a block (a row in a table block): RTL, Vertical, Bounds,
// CellStarts (indices into Words where a cell starts), Words in logical order,
// and Text, which joins the words with a space and the cells with a tab.
type Line = pagetext.Line

// Block is a run of lines that belong together (a paragraph, a column, a
// heading, a table): Role, Table, Bounds and Lines.
type Block = pagetext.Block

// PageText is the text of one page: Index, Width and Height (points, as a
// viewer shows the page), UsedStructureTree, Diagnostics (each a
// [onepdf.DiagInfo] note about the page), Blocks in reading order, and the
// methods Text, TextIn, Glyphs, ReadGlyphs and Words. It is immutable except
// for the roles [FlagHeadersAndFooters] sets, and safe for concurrent use.
type PageText = pagetext.Page[onepdf.Diagnostic]

// GlyphPage is a page of glyphs supplied by the caller, for [AnalyzeGlyphs]:
// Index, Width, Height and Glyphs in content order in upright page space.
type GlyphPage = pagetext.GlyphPage

func note(m string) onepdf.Diagnostic {
	return onepdf.Diagnostic{Severity: onepdf.DiagInfo, Object: -1, Offset: -1, Message: m}
}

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
		tree = treeFor(doc.Structure(), page.Index())
	}
	return pagetext.ExtractPage(ctx, source{doc}, page, page.Index(), cfg, retain, tree, note)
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
	pages, err := ExtractContext(ctx, doc, opts...)
	if err != nil {
		return "", err
	}
	var sb strings.Builder
	for _, p := range pages {
		t := p.Text()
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
	return pagetext.Analyze(page, newConfig(opts), note)
}

// FlagHeadersAndFooters marks blocks as headers or footers across pages that
// were extracted one by one: a block that lies entirely in the top (bottom)
// 12% of its page and whose text (digits replaced, lower-cased, white space
// collapsed) appears in that band on at least half of the pages, and at least
// two, gets the role [Header] ([Footer]). It keeps its place in the reading
// order. [Extract] does this itself.
func FlagHeadersAndFooters(pages []*PageText) { pagetext.FlagHeadersAndFooters(pages) }

// Extractor extracts the text of one document's pages, one at a time or all
// together, with one set of options. It reads the structure tree once. Its
// methods are safe for concurrent use.
type Extractor struct {
	doc *onepdf.Document
	x   *pagetext.Extractor[onepdf.Diagnostic]
}

// NewExtractor prepares extraction of doc with the given options.
func NewExtractor(doc *onepdf.Document, opts ...Option) (*Extractor, error) {
	if doc == nil {
		return nil, errNilDocument
	}
	cfg := newConfig(opts)
	var tree map[int]*textlayout.TreeInfo
	if cfg.Opts.UseStructureTree {
		tree = treesByPage(doc.Structure(), doc.PageCount())
	}
	return &Extractor{doc: doc, x: pagetext.NewExtractor(source{doc}, cfg, tree, note)}, nil
}

// PageCount is the number of pages.
func (x *Extractor) PageCount() int { return x.x.PageCount() }

// Page extracts page i (zero-based) with its glyphs kept unless the options
// say otherwise.
func (x *Extractor) Page(i int) (*PageText, error) { return x.PageContext(context.Background(), i) }

// PageContext is [Extractor.Page] with a context.
func (x *Extractor) PageContext(ctx context.Context, i int) (*PageText, error) {
	return x.x.Page(ctx, i)
}

// All extracts every page; see [Extract].
func (x *Extractor) All() ([]*PageText, error) { return x.AllContext(context.Background()) }

// AllContext is [Extractor.All] with a context.
func (x *Extractor) AllContext(ctx context.Context) ([]*PageText, error) {
	return x.x.All(ctx)
}

// source runs pages of a document for the extraction engine.
type source struct{ doc *onepdf.Document }

func (s source) Owner() any    { return s.doc }
func (s source) NumPages() int { return s.doc.PageCount() }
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
