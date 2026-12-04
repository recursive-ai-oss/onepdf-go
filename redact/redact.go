package redact

import (
	"context"
	"errors"
	"strconv"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/device"
	"recursiveai.org/go/onepdf/internal/hook"
)

// ErrRedaction means a redaction could not be done safely: some page content
// could not be read completely, so nothing was changed. The error is an *Error
// that says which page.
var ErrRedaction = errors.New("redact: redaction failed")

// Reason says why a redaction could not be done safely.
type Reason uint8

// The reasons a redaction refuses.
const (
	// PageUnreadable: the page, or its content, could not be read or decoded completely.
	PageUnreadable Reason = iota + 1
	// PageNotStored: the rewritten page could not be stored.
	PageNotStored
	// AnnotationsNotChanged: the page's annotations could not be changed.
	AnnotationsNotChanged
	// AppearanceUnreadable: an annotation appearance could not be read completely.
	AppearanceUnreadable
	// MetadataUnreadable: the XMP metadata could not be decoded.
	MetadataUnreadable
)

var reasonNames = [...]string{"", "PageUnreadable", "PageNotStored", "AnnotationsNotChanged", "AppearanceUnreadable", "MetadataUnreadable"}

// String returns the reason's name.
func (r Reason) String() string {
	if r > 0 && int(r) < len(reasonNames) {
		return reasonNames[r]
	}
	return "Unknown"
}

// MarshalText returns the reason's name.
func (r Reason) MarshalText() ([]byte, error) { return []byte(r.String()), nil }

// Error describes the page that stopped a redaction. It matches ErrRedaction.
type Error struct {
	// Page is the zero-based index of the page, or -1 when no single page is to blame.
	Page int
	// Reason says what could not be read or checked.
	Reason Reason
	// Message says more, in words that may change.
	Message string
}

// Error returns the failure message.
func (e *Error) Error() string {
	if e.Page >= 0 {
		return "redact: redaction failed on page " + strconv.Itoa(e.Page) + ": " + e.Message
	}
	return "redact: redaction failed: " + e.Message
}

// Is reports a match with ErrRedaction.
func (e *Error) Is(target error) bool { return target == ErrRedaction }

// Region is an area of a page to clear.
type Region struct {
	// Page is the zero-based page index.
	Page int
	// Rect is the area in the page's default user space, before /Rotate is applied. It must be
	// finite and not empty.
	Rect device.Rect
	// FillColor paints the area after its content is gone: 1, 3 or 4 components in DeviceGray,
	// DeviceRGB or DeviceCMYK. Nil leaves the area to the document's overlay option (blank when there is none).
	FillColor []float64
	// OverlayText is drawn centred in the area over the fill, in Helvetica.
	OverlayText string
}

// Overlay says how cleared areas are painted when a region has no colour of its own.
type Overlay struct {
	// Color fills the area; nil is black.
	Color []float64
	// TextColor is the colour of overlay text; nil is white.
	TextColor []float64
	// TextSize is the overlay text size in points; 0 fits the text to the area, at most 12 points.
	TextSize float64
}

// Result counts what a redaction did.
type Result struct {
	GlyphsRemoved  int
	PathsRemoved   int
	ImagesBlanked  int
	ImagesRemoved  int
	PagesProcessed int
	// AnnotationsApplied counts the /Redact annotations ApplyAnnotations carried out.
	AnnotationsApplied    int
	AnnotationsRemoved    int
	FieldsCleared         int
	AlternateTextsRemoved int
	MetadataCleared       int
	// SignaturesInvalidated is true when the document has signatures: saving the redacted
	// document breaks them.
	SignaturesInvalidated bool
	// Warnings are notes for the caller.
	Warnings []string
}

// Option changes how Apply and ApplyAnnotations work.
type Option interface {
	applyRedact(*hook.RedactConfig)
}

type option func(*hook.RedactConfig)

func (f option) applyRedact(c *hook.RedactConfig) { f(c) }

// WithClipOut keeps a vector path that meets an area but draws it inside a clip that
// leaves the area out. The default drops the path whole. With the clip the geometry stays
// readable in the file.
func WithClipOut() Option { return option(func(c *hook.RedactConfig) { c.ClipOut = true }) }

// WithFullyContainedOnly removes only the glyphs that lie wholly inside an area. The
// default removes every glyph whose box reaches into one by more than 0.01 point.
func WithFullyContainedOnly() Option {
	return option(func(c *hook.RedactConfig) { c.FullyContained = true })
}

// WithKeepAnnotations keeps the annotations that meet an area, with their appearance
// redacted and their /Contents and /RC cleared. The default removes them with their pop-ups.
func WithKeepAnnotations() Option {
	return option(func(c *hook.RedactConfig) { c.KeepAnnots = true })
}

// WithOverlay paints every cleared area that has no colour of its own.
func WithOverlay(o Overlay) Option {
	return option(func(c *hook.RedactConfig) {
		c.Overlay = &hook.RedactOverlay{Color: o.Color, TextColor: o.TextColor, TextSize: o.TextSize}
	})
}

// WithMetadataTerms clears the document information entries, XMP elements and
// attributes, and outline titles that contain any of the terms, ignoring case.
func WithMetadataTerms(terms ...string) Option {
	return option(func(c *hook.RedactConfig) { c.Terms = append(c.Terms, terms...) })
}

// WithRemoveEmbeddedFiles removes the embedded files, their name tree, the /AF
// entries and the file attachment annotations.
func WithRemoveEmbeddedFiles() Option {
	return option(func(c *hook.RedactConfig) { c.Embedded = true })
}

// WithRemoveJavaScript removes JavaScript actions from the catalog, pages,
// annotations and form fields, and the JavaScript name tree.
func WithRemoveJavaScript() Option {
	return option(func(c *hook.RedactConfig) { c.JavaScript = true })
}

// WithRemoveThumbnails removes every page thumbnail. The thumbnails of redacted
// pages always go.
func WithRemoveThumbnails() Option {
	return option(func(c *hook.RedactConfig) { c.Thumbnails = true })
}

// WithDecoders sets the decoders used to read DCT, JPEG 2000 and JBIG2 images
// that meet an area. Without a decoder for an image's codec the image is removed
// whole. The default is the document's own set.
func WithDecoders(set *onepdf.ImageDecoders) Option {
	return option(func(c *hook.RedactConfig) { c.Decoders = set })
}

func config(opts []Option) *hook.RedactConfig {
	c := &hook.RedactConfig{}
	for _, o := range opts {
		if o != nil {
			o.applyRedact(c)
		}
	}
	return c
}

// Apply removes what the pages draw inside the regions: glyphs, vector paths and shadings, image samples,
// annotations and form values, text that stands in for removed content, and, on request, metadata.
// It rewrites the content; nothing is hidden under a box.
//
// The document must have been opened with onepdf.WithEditing (else onepdf.ErrNotEditable); a region with a
// page that does not exist, an empty or non-finite rectangle or a colour that is not 1, 3 or 4 components
// in 0..1 is onepdf.ErrArgument. No regions is a no-op. Call Save afterwards: the removed bytes are only gone
// from a full save, and SaveIncremental then returns onepdf.ErrNotEditable.
//
// Known gaps. Streams that a page uses through another object are not rewritten: when a soft-mask group, a
// tiling-pattern cell or a Type 3 glyph procedure draws under an area, the operator that paints with it (the
// object under the mask, the path or text filled with the pattern, the glyph) is removed whole. A form XObject is
// different: it is rewritten, in a copy when other pages share it. Removing too much is the safe side; nothing
// under an area is kept.
//
// Redaction fails closed. When a page's content cannot be read completely (an undecodable stream, a form that
// uses itself, a limit, a text operator whose glyphs do not match its string) the call returns an *Error
// that matches ErrRedaction and the document is unchanged: every page is planned before any is changed.
func Apply(doc *onepdf.Document, regions []Region, opts ...Option) (*Result, error) {
	return ApplyContext(context.Background(), doc, regions, opts...)
}

// ApplyContext is Apply with cancellation, checked between pages; a cancelled call changes nothing.
func ApplyContext(ctx context.Context, doc *onepdf.Document, regions []Region, opts ...Option) (*Result, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	hr := make([]hook.RedactRegion, len(regions))
	for i, r := range regions {
		hr[i] = hook.RedactRegion{Page: r.Page, Rect: r.Rect, FillColor: r.FillColor, OverlayText: r.OverlayText}
	}
	res, err := hook.Redact(ctx, doc, hr, false, config(opts))
	return convert(res, err)
}

// ApplyAnnotations does what Apply does for the /Redact annotations in the file: each one's
// quadrilaterals (or its /Rect) are the areas, its /IC the fill and its /OverlayText the label. Redact
// annotations without /IC take the colour of the overlay option. The Redact annotations are removed.
// Everything else works as in Apply; a file with no Redact annotation changes nothing.
func ApplyAnnotations(doc *onepdf.Document, opts ...Option) (*Result, error) {
	return ApplyAnnotationsContext(context.Background(), doc, opts...)
}

// ApplyAnnotationsContext is ApplyAnnotations with cancellation.
func ApplyAnnotationsContext(ctx context.Context, doc *onepdf.Document, opts ...Option) (*Result, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	res, err := hook.Redact(ctx, doc, nil, true, config(opts))
	return convert(res, err)
}

func convert(res *hook.RedactResult, err error) (*Result, error) {
	if err != nil {
		var he *hook.RedactError
		if errors.As(err, &he) {
			return nil, &Error{Page: he.Page, Reason: Reason(he.Reason), Message: he.Message}
		}
		return nil, err
	}
	return &Result{GlyphsRemoved: res.GlyphsRemoved, PathsRemoved: res.PathsRemoved, ImagesBlanked: res.ImagesBlanked,
		ImagesRemoved: res.ImagesRemoved, PagesProcessed: res.PagesProcessed, AnnotationsApplied: res.AnnotationsApplied,
		AnnotationsRemoved: res.AnnotationsRemoved, FieldsCleared: res.FieldsCleared, AlternateTextsRemoved: res.AlternateTextsRemoved,
		MetadataCleared: res.MetadataCleared, SignaturesInvalidated: res.SignaturesInvalidated, Warnings: res.Warnings}, nil
}
