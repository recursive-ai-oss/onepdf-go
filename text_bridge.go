package onepdf

import (
	"context"

	"recursiveai.org/go/onepdf/device"
	"recursiveai.org/go/onepdf/internal/pagetext"
	"recursiveai.org/go/onepdf/internal/textlayout"
)

// The tagging and structure code reads page text through the shared
// extraction engine; the public face of it is package text, which this
// package cannot import.
type (
	pageTextData = pagetext.Page[Diagnostic]
	textBlock    = pagetext.Block
	textWord     = pagetext.Word
	textGlyph    = pagetext.Glyph
)

func textNote(m string) Diagnostic {
	return Diagnostic{Severity: DiagInfo, Object: -1, Offset: -1, Message: m}
}

// textSource runs a document's pages for the extraction engine.
type textSource struct{ doc *Document }

func (s textSource) Owner() any    { return s.doc }
func (s textSource) NumPages() int { return s.doc.PageCount() }
func (s textSource) Page(i int) (any, error) {
	return s.doc.Page(i)
}

// Run interprets a page as a viewer shows it: the CropBox with /Rotate applied
// at scale 1, no UserUnit, no annotations and no glyph outlines (extraction
// needs positions and Unicode only).
func (s textSource) Run(ctx context.Context, page any, dev device.Device) error {
	return page.(*Page).InterpretContext(ctx, dev,
		WithBox(device.CropBox), WithRotation(true), WithUserUnit(false), WithScale(1),
		WithAnnotations(AnnotationsNone), WithGlyphOutlines(false))
}

func (s textSource) GlyphLimit() int { return s.doc.limits.MaxGlyphs }

func (s textSource) GlyphLimitError(max int) error { return limitErr("glyphs per page", int64(max)) }

// extractPageText extracts one page for the structure code, with glyphs kept
// and no structure tree.
func extractPageText(ctx context.Context, p *Page) (*pageTextData, error) {
	cfg := pagetext.NewConfig()
	cfg.Opts.UseStructureTree = false
	cfg.Opts.DetectHeadersAndFooters = false
	var tree *textlayout.TreeInfo
	return pagetext.ExtractPage(ctx, textSource{p.doc}, p, p.index, cfg, true, tree, textNote)
}
