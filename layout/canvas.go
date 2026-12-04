package layout

import (
	"recursiveai.org/go/onepdf/device"
	"recursiveai.org/go/onepdf/tag"
)

// Canvas is what the engine draws on. A PDF writer, a display list or a test
// recorder implements it; the engine never writes bytes itself.
//
// Coordinates are page coordinates in points: the origin is the top-left
// corner of the page and y grows downwards. A consumer that draws into a PDF
// content stream maps a point to user space with y' = pageHeight - y. Sizes
// of glyphs and strokes are in points as well.
//
// Calls arrive in painting order. Save and Restore bracket graphics state
// (Concat, clipping, opacity) and are always balanced within a page, as are
// BeginTag/EndTag and BeginArtifact/EndArtifact. Tags nest; an artifact
// contains no tags (the engine suppresses them inside one).
//
// Everything passed by pointer or slice is valid for that call only: copy
// what you keep. Fonts are shared: the same *FontFace means the same font, so
// it is a good cache key for embedding and subsetting.
type Canvas interface {
	// GlyphRun draws shaped glyphs at their positions. See [GlyphRun].
	GlyphRun(r *GlyphRun)
	// FillRect fills the rectangle with a colour, at the current opacity.
	FillRect(r Frame, c Color)
	// FillRoundedRect fills a rectangle with the same corner radius on every
	// corner (radius is at most half the shorter side).
	FillRoundedRect(r Frame, radius float64, c Color)
	// StrokeRoundedRect strokes the outline of a rounded rectangle; the
	// stroke lies inside r.
	StrokeRoundedRect(r Frame, radius, width float64, c Color)
	// FillGradient fills a rectangle with a gradient. Radius is the corner
	// radius (0 for square corners). The gradient is valid and may be kept
	// for the duration of the call only.
	FillGradient(r Frame, radius float64, g *Gradient)
	// DrawPath fills and strokes a path, at the current opacity and clip.
	DrawPath(p *device.Path, s *PathStyle)
	// ClipPath intersects the clip with a path, by the non-zero rule or, with
	// evenOdd, the even-odd rule.
	ClipPath(p *device.Path, evenOdd bool)
	// Line strokes a straight line with a width and dash style. Butt caps.
	Line(x0, y0, x1, y1, width float64, c Color, style LineStyle)
	// Image draws a caller-supplied image source scaled into the rectangle.
	// Source is whatever the caller put in the [Image] element.
	Image(source any, r Frame)

	// Save and Restore push and pop the graphics state.
	Save()
	Restore()
	// Concat multiplies the current transformation by m: a point (x, y) of
	// later calls is mapped to (A*x + C*y + E, B*x + D*y + F) in the
	// coordinates before the call.
	Concat(m device.Matrix)
	// ClipRect and ClipRoundedRect intersect the clip with a rectangle.
	ClipRect(r Frame)
	ClipRoundedRect(r Frame, radius float64)
	// SetOpacity sets the constant alpha, 0 to 1, for later painting. It is
	// reset by Restore.
	SetOpacity(a float64)

	// BeginTag opens a structure element; every call with the same *Tag, on
	// this page or a later one, belongs to the same element (an element that
	// splits over pages calls BeginTag once per piece). Children are tags
	// opened before the matching EndTag.
	BeginTag(t *Tag)
	EndTag()
	// BeginArtifact opens decoration that has no structure: backgrounds,
	// borders, rules, headers and footers.
	BeginArtifact(kind ArtifactKind)
	EndArtifact()

	// Link adds a link annotation over r (page coordinates, before any
	// Concat is applied: the engine records none inside a transform).
	Link(r Frame, l Link)
	// Anchor records a named destination at the point (x, y) of the page.
	Anchor(name string, x, y float64)
	// Bookmark adds an outline entry that points at (x, y) of the page.
	// Levels start at 1.
	Bookmark(title string, level int, x, y float64)
}

// Target receives pages one after another. [Document.Render] calls BeginPage,
// draws the page on the returned canvas, then calls EndPage. Pages come in
// order and a page is complete when EndPage is called, so a streaming writer
// can finish it.
type Target interface {
	BeginPage(p PageInfo) Canvas
	EndPage() error
}

// DeferredCanvas is a Canvas that can draw something that depends on the page
// counts before they are known. The engine uses it for page numbers that show
// the total, when the target is a [DeferredTarget]; the page can then be
// finished at once instead of waiting for the last page.
type DeferredCanvas interface {
	Canvas
	// Deferred reserves the box r on the page and has paint draw into it
	// when the counts are known. paint draws on a canvas whose origin is the
	// top-left corner of the box, y down, and is given the number of pages of
	// the document and of each section. Calls with the same key stand for the
	// same drawing: the canvas may call paint once and show the result in
	// every box with that key.
	Deferred(key string, r Frame, paint func(cv Canvas, total int, sections []int))
}

// DeferredTarget is a [Target] whose canvases are [DeferredCanvas]es. After
// the last page [Document.Render] calls SetCounts, and the deferred drawings
// are filled in; a target that is not a DeferredTarget gets pages that show a
// count only once the count is known, which holds those pages back.
type DeferredTarget interface {
	Target
	// SetCounts gives the number of pages of the document and of each of its
	// sections.
	SetCounts(total int, sections []int) error
}

// PageInfo describes a page when it begins.
type PageInfo struct {
	Index   int    // zero-based position in the document
	Section int    // zero-based section
	Number  int    // displayed number in the section's numbering style
	Label   string // displayed number as text, with the section's prefix
	Width   float64
	Height  float64
	// Direction is the section's base direction.
	Direction Direction
	// LabelStart is true when the page starts a run of page labels, that is
	// when numbering does not simply continue from the previous page (ISO
	// 32000-2 12.4.2). The label style and prefix of the section are given
	// by NumberStyle and LabelPrefix.
	LabelStart  bool
	NumberStyle NumberStyle
	LabelPrefix string
	// StartNumber is the number of this page when LabelStart is true.
	StartNumber int
	// Print is the section's print geometry, nil for an ordinary page. The
	// page's own coordinates stay relative to the trim box.
	Print *Print
}

// GlyphRun is a run of glyphs in one font, size and colour, positioned
// absolutely. It is not [device.GlyphRun]: that one describes text a content
// stream showed, by character code; this one is what layout produced, by
// shaped glyph ID with clusters back to the logical text. It maps onto a PDF text object: draw glyph IDs of Font at Size,
// each at its own X, on the baseline Y. For a Type 0 font with Identity-H,
// Glyphs[i].ID is the CID.
//
// Glyphs are in display order, left to right. Text is the run's characters in
// logical order, so extraction returns logical text even for right-to-left
// runs. Clusters ties the two together: each cluster is a stretch of Text and
// the glyphs drawn for it, which is the data a /ToUnicode map and /ActualText
// need.
type GlyphRun struct {
	Font  *FontFace
	Size  float64
	Color Color
	// Y is the baseline in page coordinates.
	Y      float64
	Glyphs []Glyph
	Text   string
	// Clusters lists the clusters in logical order.
	Clusters []Cluster
	// RTL is true for a run set right to left (odd bidi level).
	RTL bool
	// Hyphen is true for the hyphen drawn at the end of a line that broke at
	// a hyphenation point. Text is then U+00AD, as tagged PDF asks for an
	// incidental hyphen (ISO 32000-2 14.8.2.2.3).
	Hyphen bool
	// Raise is how far the baseline was lifted for superscript, in points
	// (already part of Y).
	Raise float64
	// Layer is true for a run that paints a further colour layer of the glyphs
	// of an earlier run (COLR version 0 colour glyphs): it has no text or
	// clusters of its own, and a tagged writer should not give it structure.
	Layer bool
}

// Glyph is one positioned glyph of a [GlyphRun]. It is a shaper's glyph, in
// page coordinates with its advance, and not a [device.Glyph], which carries
// the character code and Unicode of a glyph a content stream showed.
type Glyph struct {
	ID uint16
	// X is the left edge of the glyph's origin in page coordinates, offsets
	// of the shaper included.
	X float64
	// Y is the vertical offset from the run's baseline, y down (0 for most
	// glyphs; a mark placed above its base has a negative value).
	Y float64
	// Advance is the pen movement after the glyph in points, letter spacing
	// and justification included. The next glyph's pen position is the
	// previous pen position plus Advance.
	Advance float64
}

// Cluster ties a stretch of a run's Text to the glyphs drawn for it.
type Cluster struct {
	// TextStart and TextEnd are byte offsets in the run's Text.
	TextStart, TextEnd int
	// GlyphStart and GlyphEnd index the run's Glyphs, in display order.
	GlyphStart, GlyphEnd int
	// Simple is true when the cluster is one character drawn as one glyph,
	// which /ToUnicode expresses exactly. Otherwise (a ligature, a mark
	// drawn separately, a reordered or split Indic cluster) the run needs
	// /ActualText for the cluster.
	Simple bool
}

// Frame is a rectangle in page coordinates, y down, given by its top-left
// corner and its size. It is not [device.Rect] (two corners, y up in a PDF
// page): layout places boxes by origin and size.
type Frame struct{ X, Y, W, H float64 }

// Color is an sRGB colour with 8 bits per channel.
type Color struct{ R, G, B uint8 }

// Common colours.
var (
	Black = Color{0, 0, 0}
	White = Color{255, 255, 255}
)

// LineStyle is how a border or rule is stroked.
type LineStyle uint8

// Line styles. Solid is the zero value.
const (
	Solid LineStyle = iota
	Dashed
	Dotted
)

// ArtifactKind says what an artifact is (ISO 32000-2 14.8.2.2.2).
type ArtifactKind uint8

// Artifact kinds.
const (
	// ArtifactLayout is decoration: backgrounds, borders, rules, markers
	// that carry no text.
	ArtifactLayout ArtifactKind = iota
	// ArtifactPagination is a header, footer or other repeated page content.
	ArtifactPagination
	// ArtifactBackground is a page background or watermark.
	ArtifactBackground
)

// Tag is a structure element the engine opens around content. Role is one of
// the standard structure types: tag.P, tag.H1 to tag.H6, tag.Table, tag.THead,
// tag.TBody, tag.TFoot, tag.TR, tag.TH, tag.TD, tag.L, tag.LI, tag.Lbl,
// tag.LBody, tag.Figure, tag.Link, tag.Div and the other grouping types of
// [Group].
//
// A Tag is a pointer so that the pieces of an element that splits over pages
// can be recognised as one element.
type Tag struct {
	Role tag.Role
	// Alt is the alternate text of a figure.
	Alt string
	// Lang is a BCP 47 tag when it differs from the surrounding content.
	Lang string
	// Scope is "Column", "Row" or "" for a table header cell.
	Scope string
	// ListNumbering is the /ListNumbering of an "L" element: "Decimal",
	// "UpperRoman", "LowerRoman", "UpperAlpha", "LowerAlpha", "Ordered",
	// "Disc" or "Unordered".
	ListNumbering string
	// ColSpan and RowSpan are set when above 1 for table cells.
	ColSpan, RowSpan int
	// Parent is the tag this one nests in, when the engine knows it; the
	// order of BeginTag/EndTag calls carries the same information.
	Parent *Tag

	// final is set while the element's latest layout was its last piece:
	// no page after the one being drawn has content of this tag.
	final bool

	// owner and slot find the element this tag drew on the target that is
	// drawing it: slot is its place in the target's open list plus one, zero
	// when it has none or has been written.
	owner *PDFTarget
	slot  int
}

// Link is the target of a link annotation: a URI, or a named destination
// recorded with [Canvas.Anchor].
type Link struct {
	URI    string
	Anchor string
	// Contents is the text the annotation stands for (/Contents), which
	// assistive technology reads for a link. The engine fills it with the
	// text a styled span's link covers; it is empty for a linked element.
	Contents string
}

// CanvasBase implements [Canvas] with calls that do nothing. Embed it in a
// canvas and override what matters; calls added to the interface later get a
// no-op.
type CanvasBase struct{}

// GlyphRun does nothing.
func (CanvasBase) GlyphRun(*GlyphRun) {}

// FillRect does nothing.
func (CanvasBase) FillRect(Frame, Color) {}

// FillRoundedRect does nothing.
func (CanvasBase) FillRoundedRect(Frame, float64, Color) {}

// StrokeRoundedRect does nothing.
func (CanvasBase) StrokeRoundedRect(Frame, float64, float64, Color) {}

// FillGradient does nothing.
func (CanvasBase) FillGradient(Frame, float64, *Gradient) {}

// DrawPath does nothing.
func (CanvasBase) DrawPath(*device.Path, *PathStyle) {}

// ClipPath does nothing.
func (CanvasBase) ClipPath(*device.Path, bool) {}

// Line does nothing.
func (CanvasBase) Line(x0, y0, x1, y1, width float64, c Color, style LineStyle) {}

// Image does nothing.
func (CanvasBase) Image(any, Frame) {}

// Save does nothing.
func (CanvasBase) Save() {}

// Restore does nothing.
func (CanvasBase) Restore() {}

// Concat does nothing.
func (CanvasBase) Concat(device.Matrix) {}

// ClipRect does nothing.
func (CanvasBase) ClipRect(Frame) {}

// ClipRoundedRect does nothing.
func (CanvasBase) ClipRoundedRect(Frame, float64) {}

// SetOpacity does nothing.
func (CanvasBase) SetOpacity(float64) {}

// BeginTag does nothing.
func (CanvasBase) BeginTag(*Tag) {}

// EndTag does nothing.
func (CanvasBase) EndTag() {}

// BeginArtifact does nothing.
func (CanvasBase) BeginArtifact(ArtifactKind) {}

// EndArtifact does nothing.
func (CanvasBase) EndArtifact() {}

// Link does nothing.
func (CanvasBase) Link(Frame, Link) {}

// Anchor does nothing.
func (CanvasBase) Anchor(string, float64, float64) {}

// Bookmark does nothing.
func (CanvasBase) Bookmark(string, int, float64, float64) {}
