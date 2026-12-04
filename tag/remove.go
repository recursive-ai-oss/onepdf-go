package tag

import (
	"context"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/internal/hook"
)

// RemoveOption changes what Remove does. Without options every sequence
// with an /MCID is dropped and artifact marks are kept.
type RemoveOption interface {
	applyRemove(*hook.RemoveConfig)
}

type removeOpt func(*hook.RemoveConfig)

func (f removeOpt) applyRemove(c *hook.RemoveConfig) { f(c) }

// WithMarkedContent says what happens to a sequence with an /MCID:
// DropSequences (the default) or ConvertToBMC.
func WithMarkedContent(m MarkedContent) RemoveOption {
	return removeOpt(func(c *hook.RemoveConfig) { c.MarkedContent = int(m) })
}

// WithDryRun reads everything and returns the counts without changing the document;
// it works on a document opened without onepdf.WithEditing.
func WithDryRun() RemoveOption {
	return removeOpt(func(c *hook.RemoveConfig) { c.DryRun = true })
}

// WithArtifactMarks drops /Artifact sequences as well. By default they stay.
func WithArtifactMarks() RemoveOption {
	return removeOpt(func(c *hook.RemoveConfig) { c.RemoveArtifactMarks = true })
}

// RemoveResult counts what Remove did, or with a dry run would do. A file
// holds tags or remnants of them when any count is non-zero.
type RemoveResult struct {
	MarkInfoRemoved          bool
	StructureTreeRemoved     bool
	ActualTextKept           int
	ArtifactSequencesRemoved int
	SequencesRemoved         int
	StreamsChanged           int
	StructParentsRemoved     int
	Warnings                 []string
}

// Remove makes the file untagged. It removes the structure tree with its
// parent tree, id tree, role map and class map, /MarkInfo, every /StructParents
// and /StructParent (pages, forms, images, annotations) and every marked-content
// sequence that has an /MCID, in pages, form XObjects (also shared ones, edited
// once), tiling patterns, Type 3 glyph procedures, soft-mask groups and
// annotation appearances. What the pages paint does not change: only BDC and EMC
// operators are touched.
//
// By default a sequence with an /MCID loses its BDC and EMC; /Artifact sequences,
// optional content and other marked content stay; a sequence whose property list
// has /ActualText keeps a BDC with that text alone, because extraction reads it from
// the content. Half-tagged files are cleaned too, so Tag accepts them afterwards.
//
// The document needs onepdf.WithEditing unless WithDryRun is set. A structure tree read
// before is stale afterwards. A full save invalidates signatures; an incremental save
// keeps the signed revision.
func Remove(doc *onepdf.Document, opts ...RemoveOption) (*RemoveResult, error) {
	return RemoveContext(context.Background(), doc, opts...)
}

// RemoveContext is Remove with cancellation, checked between pages; a cancelled call changes nothing it had not already written.
func RemoveContext(ctx context.Context, doc *onepdf.Document, opts ...RemoveOption) (*RemoveResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	var cfg hook.RemoveConfig
	for _, o := range opts {
		if o != nil {
			o.applyRemove(&cfg)
		}
	}
	if doc == nil {
		return nil, argErr("no document")
	}
	r, err := hook.TagRemove(ctx, doc, cfg)
	if err != nil {
		return nil, err
	}
	return &RemoveResult{MarkInfoRemoved: r.MarkInfoRemoved, StructureTreeRemoved: r.StructureTreeRemoved, ActualTextKept: r.ActualTextKept,
		ArtifactSequencesRemoved: r.ArtifactSequencesRemoved, SequencesRemoved: r.SequencesRemoved, StreamsChanged: r.StreamsChanged,
		StructParentsRemoved: r.StructParentsRemoved, Warnings: r.Warnings}, nil
}

// GraphicsResult says what ArtifactGraphics did.
type GraphicsResult struct {
	// Wrapped counts the painting operations wrapped as artifacts.
	Wrapped int
	// StreamsChanged counts the page contents rewritten.
	StreamsChanged int
	// UntaggedTextOperators counts text-showing operators outside any marked content: whether
	// text is decoration is the caller's decision, so they are left.
	UntaggedTextOperators int
	// FormsLeft counts forms drawn outside marked content that were left alone because they
	// show text of their own, tag content of their own or cannot be read.
	FormsLeft int
	// Pages says it page by page, for the pages where anything was found.
	Pages []GraphicsPage
	// Warnings name the pages whose content could not be decoded.
	Warnings []string
}

// GraphicsPage is the result for one page.
type GraphicsPage struct {
	PageIndex             int
	Wrapped               int
	UntaggedTextOperators int
	FormsLeft             int
}

// ArtifactGraphics wraps the graphics a tagged file paints outside any marked
// content in /Artifact sequences, because ISO 14289-1 7.1 wants every piece of content to
// be real content or an artifact. A path is wrapped with its construction operators (re, m,
// l and the rest, up to f, S, B and the other painting operators); Do, sh and an inline image
// are wrapped alone; a clipping path that is never painted is left alone. Nothing else
// changes, so the page paints, extracts and interprets as before.
//
// The scan follows the rules of the PDF/UA check: a sequence with an /MCID is tagged, an
// /Artifact sequence is an artifact, and any other sequence (a /Span) is neither, so a
// graphic inside it is wrapped inside it. A form drawn outside marked content is wrapped
// where it is drawn, never inside. Text is never wrapped; untagged text is counted. A form
// that shows text outside marked content, tags content of its own or cannot be read is
// left alone and counted in FormsLeft. Annotation appearances and content reached only
// from patterns or from inside other forms are not edited. Running it again wraps nothing.
//
// The document needs onepdf.WithEditing. A full save invalidates signatures; an incremental save
// keeps the signed revision.
func ArtifactGraphics(doc *onepdf.Document) (*GraphicsResult, error) {
	return ArtifactGraphicsContext(context.Background(), doc)
}

// ArtifactGraphicsContext is ArtifactGraphics that stops when
// ctx is done, between pages, and returns ctx's error with the result so far.
// Pages already done keep their change; running it again does the rest.
func ArtifactGraphicsContext(ctx context.Context, doc *onepdf.Document) (*GraphicsResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if doc == nil {
		return nil, argErr("no document")
	}
	r, err := hook.TagArtifactGraphics(ctx, doc)
	var out *GraphicsResult
	if r != nil {
		out = &GraphicsResult{Wrapped: r.Wrapped, StreamsChanged: r.StreamsChanged, UntaggedTextOperators: r.UntaggedTextOperators,
			FormsLeft: r.FormsLeft, Warnings: r.Warnings}
		for _, p := range r.Pages {
			out.Pages = append(out.Pages, GraphicsPage{PageIndex: p.PageIndex, Wrapped: p.Wrapped, UntaggedTextOperators: p.UntaggedTextOperators, FormsLeft: p.FormsLeft})
		}
	}
	return out, err
}
