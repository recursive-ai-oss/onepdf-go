package tag

import (
	"context"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/internal/hook"
	"recursiveai.org/go/onepdf/text"
)

// Apply writes the plan into the document: marked content in the page streams,
// a structure tree, a parent tree and the catalog entries a tagged file needs. See
// ApplyContext.
func Apply(doc *onepdf.Document, plan *Plan) (*Result, error) {
	return ApplyContext(context.Background(), doc, plan)
}

// ApplyContext is Apply with cancellation, checked between pages. Every page is
// read before anything is changed, so a refusal or a cancelled call leaves the document
// as it was.
//
// The document needs onepdf.WithEditing and must be untagged: no /StructTreeRoot, no /MarkInfo
// /Marked true, no marked content with an /MCID (Remove clears those). A plan can be
// applied once, and only to the document it was made for. It changes the editable view;
// nothing is written until Save or SaveIncremental.
//
// Content is rewritten as follows. A text-showing operator whose glyphs belong to
// different owners is split at glyph boundaries, with the same positions. A form XObject
// whose content belongs to one owner is wrapped whole at its Do; a form with several
// owners is copied for that use, the copy carrying its own marked content, and the
// original is left alone. Everything painted that no element holds becomes an artifact,
// and /Artifact sequences the file had are rebuilt from the plan. Other marked content
// (optional content, spans) is kept.
//
// Refusals are *Error values (matching ErrTagging) with a reason, onepdf.ErrLimit when the
// tree or a tagged page would pass a limit, onepdf.ErrNotEditable for a read-only document
// or a plan applied before, and onepdf.ErrArgument for a plan made for another document.
func ApplyContext(ctx context.Context, doc *onepdf.Document, plan *Plan) (*Result, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if doc == nil || !doc.Editable() {
		return nil, editErr("the document was not opened with WithEditing")
	}
	if plan == nil {
		return nil, argErr("no plan")
	}
	if plan.doc != doc {
		return nil, argErr("the plan was made for another document")
	}
	if plan.applied {
		return nil, editErr("the plan was applied already")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := plan.validate(); err != nil {
		return nil, err
	}
	hp, err := plan.resolve()
	if err != nil {
		return nil, err
	}
	hres, err := hook.TagApply(ctx, doc, hp)
	if err != nil {
		return nil, convertError(err)
	}
	plan.applied = true
	return &Result{AnnotationsMadeIndirect: hres.AnnotationsMadeIndirect, AnnotationsTagged: hres.AnnotationsTagged,
		ArtifactSequences: hres.ArtifactSequences, ContentSequences: hres.ContentSequences, ElementsWritten: hres.ElementsWritten,
		FormsCopied: hres.FormsCopied, PagesChanged: hres.PagesChanged, Warnings: hres.Warnings}, nil
}

func convertError(err error) error {
	if he, ok := err.(*hook.TagError); ok {
		return &Error{Reason: Reason(he.Reason), Page: he.Page, Message: he.Message}
	}
	return err
}

// resolve turns the plan into what the writer reads: content references become glyph
// slots, areas and annotations, and elements become a tree of plain values.
func (p *Plan) resolve() (*hook.TagPlan, error) {
	hp := &hook.TagPlan{Title: p.Title, Language: p.Language, Warnings: p.Warnings}
	type pair struct {
		src *Element
		dst *hook.TagElement
	}
	var stack []pair
	make1 := func(e *Element, parent *hook.TagElement) (*hook.TagElement, error) {
		he := &hook.TagElement{Role: e.Role.String(), Alt: e.Alt, ActualText: e.ActualText, Lang: e.Lang, Scope: e.Scope.String(),
			RowSpan: e.RowSpan, ColSpan: e.ColSpan, Parent: parent, ID: e.id}
		for _, c := range e.children {
			if c.elem != nil {
				he.Children = append(he.Children, hook.TagChild{})
				continue
			}
			hc, err := c.cont.resolve()
			if err != nil {
				return nil, err
			}
			he.Children = append(he.Children, hook.TagChild{Cont: hc})
		}
		return he, nil
	}
	for _, t := range p.top {
		he, err := make1(t, nil)
		if err != nil {
			return nil, err
		}
		hp.Top = append(hp.Top, he)
		stack = append(stack, pair{t, he})
	}
	for len(stack) > 0 {
		f := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for i, c := range f.src.children {
			if c.elem == nil {
				continue
			}
			he, err := make1(c.elem, f.dst)
			if err != nil {
				return nil, err
			}
			f.dst.Children[i].Elem = he
			stack = append(stack, pair{c.elem, he})
		}
	}
	for _, a := range p.artifacts {
		hc, err := a.cont.resolve()
		if err != nil {
			return nil, err
		}
		hp.Artifacts = append(hp.Artifacts, hook.TagArtifact{Cont: hc, Kind: int(a.kind), Weak: a.weak})
	}
	return hp, nil
}

// resolve names what a content reference holds in the terms the writer uses.
func (c Content) resolve() (hook.TagContent, error) {
	switch c.kind {
	case tagKGraphics:
		page := c.page
		if c.pt != nil {
			page = c.pt.Index
		}
		h := hook.TagContent{Kind: hook.TagKGraphics, Page: page, Rect: c.rect}
		if c.pt != nil {
			h.HasText = true
			h.Owner, h.Retained = ownerOf(c.pt), c.pt.GlyphsKept()
		}
		return h, nil
	case tagKAnnot:
		return hook.TagContent{Kind: hook.TagKAnnot, Page: c.page, Annot: c.annot}, nil
	}
	pt := c.pt
	h := hook.TagContent{Kind: hook.TagKText, Page: pt.Index, HasText: true, Text: c.text()}
	var retained bool
	h.Owner, retained, h.SlotsN = ownerOf(pt), pt.GlyphsKept(), pt.GlyphSlots()
	h.Retained = retained
	glyphs := pt.Glyphs()
	for _, gi := range c.glyphIndices() {
		if gi < 0 || gi >= len(glyphs) {
			if !retained {
				// The writer reports an extraction without glyphs as foreign content.
				break
			}
			return h, tagErr(ForeignContent, pt.Index, "the extraction does not match its own glyphs")
		}
		h.Slots = append(h.Slots, glyphs[gi].SourceIndex)
	}
	return h, nil
}

// glyphIndices returns the page glyph indices a text reference names.
func (c Content) glyphIndices() []int {
	pt := c.pt
	var out []int
	words := func(ws []wordT) {
		for _, w := range ws {
			out = append(out, w.Glyphs...)
		}
	}
	switch c.kind {
	case tagKBlock:
		for _, l := range pt.Blocks[c.block].Lines {
			words(l.Words)
		}
	case tagKLines:
		for _, l := range pt.Blocks[c.block].Lines[c.first : c.first+c.count] {
			words(l.Words)
		}
	case tagKWords:
		words(pt.Blocks[c.block].Lines[c.line].Words[c.first : c.first+c.count])
	case tagKCell:
		l := &pt.Blocks[c.block].Lines[c.line]
		from, to := l.CellStarts[c.cell], len(l.Words)
		if c.cell+1 < len(l.CellStarts) {
			to = l.CellStarts[c.cell+1]
		}
		if from < 0 {
			from = 0
		}
		if to > len(l.Words) {
			to = len(l.Words)
		}
		if from < to {
			words(l.Words[from:to])
		}
	}
	return out
}

// text is the words' text of a text reference, joined by spaces.
func (c Content) text() string {
	pt := c.pt
	if pt == nil {
		return ""
	}
	var ws []wordT
	switch c.kind {
	case tagKBlock:
		for _, l := range pt.Blocks[c.block].Lines {
			ws = append(ws, l.Words...)
		}
	case tagKLines:
		for _, l := range pt.Blocks[c.block].Lines[c.first : c.first+c.count] {
			ws = append(ws, l.Words...)
		}
	case tagKWords:
		ws = pt.Blocks[c.block].Lines[c.line].Words[c.first : c.first+c.count]
	case tagKCell:
		l := &pt.Blocks[c.block].Lines[c.line]
		from, to := l.CellStarts[c.cell], len(l.Words)
		if c.cell+1 < len(l.CellStarts) {
			to = l.CellStarts[c.cell+1]
		}
		if from >= 0 && from < to && to <= len(l.Words) {
			ws = l.Words[from:to]
		}
	}
	s := ""
	for i, w := range ws {
		if i > 0 {
			s += " "
		}
		s += w.Text
	}
	return s
}

type wordT = text.Word

var _ = onepdf.ErrArgument

// ownerOf is the document a page text came from, as the writer compares it; a page made
// without a document has none.
func ownerOf(pt *text.PageText) any {
	if d := pt.Document(); d != nil {
		return d
	}
	return nil
}
