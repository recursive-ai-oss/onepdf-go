package onepdf

import (
	"errors"
	"fmt"
)

// Tagging an existing document. There are two layers. The happy path (Tag, PlanTags)
// takes a role for each block of a text extraction and builds the structure the
// rules in its documentation describe. The plan API (NewTagPlan, TagElement,
// ApplyTags) gives full control over every element and every reference; the happy
// path is built on it.
//
// The caller decides the roles. This package never guesses a role, never invents
// alternate text and never judges whether the roles are right. Pages look the same
// and extract the same afterwards: only marked-content operators are inserted,
// text-showing operators are split at glyph boundaries without moving a glyph.

// TagRole is a structure type (ISO 32000-2 14.8.4): the /S of a structure element.
type TagRole string

// The standard structure types a plan accepts. The names are the PDF names.
const (
	TagP          TagRole = "P"
	TagH          TagRole = "H"
	TagH1         TagRole = "H1"
	TagH2         TagRole = "H2"
	TagH3         TagRole = "H3"
	TagH4         TagRole = "H4"
	TagH5         TagRole = "H5"
	TagH6         TagRole = "H6"
	TagL          TagRole = "L"
	TagLI         TagRole = "LI"
	TagLbl        TagRole = "Lbl"
	TagLBody      TagRole = "LBody"
	TagTable      TagRole = "Table"
	TagTHead      TagRole = "THead"
	TagTBody      TagRole = "TBody"
	TagTFoot      TagRole = "TFoot"
	TagTR         TagRole = "TR"
	TagTH         TagRole = "TH"
	TagTD         TagRole = "TD"
	TagCaption    TagRole = "Caption"
	TagFigure     TagRole = "Figure"
	TagFormula    TagRole = "Formula"
	TagLink       TagRole = "Link"
	TagSpan       TagRole = "Span"
	TagDiv        TagRole = "Div"
	TagPart       TagRole = "Part"
	TagArt        TagRole = "Art"
	TagSect       TagRole = "Sect"
	TagBlockQuote TagRole = "BlockQuote"
	TagQuote      TagRole = "Quote"
	TagNote       TagRole = "Note"
	TagReference  TagRole = "Reference"
	TagCode       TagRole = "Code"
	TagForm       TagRole = "Form"
	TagTOC        TagRole = "TOC"
	TagTOCI       TagRole = "TOCI"
	// TagAnnot is the role of an annotation that is neither a link nor a form widget.
	TagAnnot TagRole = "Annot"
)

var tagRoles = func() map[TagRole]bool {
	m := map[TagRole]bool{}
	for _, r := range []TagRole{TagP, TagH, TagH1, TagH2, TagH3, TagH4, TagH5, TagH6, TagL, TagLI, TagLbl, TagLBody, TagTable,
		TagTHead, TagTBody, TagTFoot, TagTR, TagTH, TagTD, TagCaption, TagFigure, TagFormula, TagLink, TagSpan, TagDiv, TagPart,
		TagArt, TagSect, TagBlockQuote, TagQuote, TagNote, TagReference, TagCode, TagForm, TagTOC, TagTOCI, TagAnnot} {
		m[r] = true
	}
	return m
}()

// TagScope is the /Scope of a table header cell (ISO 32000-2 14.8.5.7).
type TagScope string

// The scopes of a header cell.
const (
	TagScopeNone   TagScope = ""
	TagScopeRow    TagScope = "Row"
	TagScopeColumn TagScope = "Column"
	TagScopeBoth   TagScope = "Both"
)

// TagArtifactKind says what an artifact is (ISO 32000-2 14.8.2.2).
type TagArtifactKind int

// The artifact kinds. Header, Footer and Watermark are written as pagination
// artifacts, Layout and Page with their type, Plain as a bare /Artifact.
const (
	TagArtifactPlain TagArtifactKind = iota
	TagArtifactHeader
	TagArtifactFooter
	TagArtifactWatermark
	TagArtifactLayout
	TagArtifactPage
)

// TagReason says why a tagging call refused.
type TagReason int

// The reasons a tagging call refuses.
const (
	// TagAlreadyTagged: the catalog has a /StructTreeRoot or /MarkInfo /Marked true, or a page
	// has marked content with an /MCID. Call RemoveTags first to replace tags.
	TagAlreadyTagged TagReason = iota + 1
	// TagForeignContent: a reference is from another document, from an extraction without
	// glyphs, to a page the document does not have, or to an annotation that is not a page's.
	TagForeignContent
	// TagDuplicateContent: the same glyph, mark or annotation is referenced twice.
	TagDuplicateContent
	// TagInvalidNesting: an element is placed where its role cannot go.
	TagInvalidNesting
	// TagContentChanged: the page shows a different number of glyphs than the extraction saw.
	TagContentChanged
	// TagContentUnreadable: the page cannot be rewritten safely: a form draws itself or
	// nests deeper than the recursion limit, or glyphs do not match their string.
	TagContentUnreadable
)

var tagReasonNames = [...]string{"", "AlreadyTagged", "ForeignContent", "DuplicateContent", "InvalidNesting", "ContentChanged", "ContentUnreadable"}

// String returns the reason's name.
func (f TagReason) String() string {
	if f > 0 && int(f) < len(tagReasonNames) {
		return tagReasonNames[f]
	}
	return "Unknown"
}

// ErrTagging means a tagging call refused; the error is a *TagError that says why.
// The document is as it was.
var ErrTagging = errors.New("onepdf: tagging refused")

// TagError describes a refused tagging call. It matches ErrTagging.
type TagError struct {
	// Reason says why the call refused.
	Reason TagReason
	// Page is the zero-based page the problem was found on, or -1.
	Page int
	// Message says more.
	Message string
}

func (e *TagError) Error() string {
	s := "onepdf: tagging refused (" + e.Reason.String() + ")"
	if e.Page >= 0 {
		s += fmt.Sprintf(" on page %d", e.Page)
	}
	if e.Message != "" {
		s += ": " + e.Message
	}
	return s
}

// Is reports a match with ErrTagging.
func (e *TagError) Is(target error) bool { return target == ErrTagging }

func tagErr(r TagReason, page int, format string, a ...any) error {
	return &TagError{Reason: r, Page: page, Message: sprintf(format, a...)}
}

// TagResult says what ApplyTags did.
type TagResult struct {
	// AnnotationsMadeIndirect counts annotations written directly in /Annots that became
	// indirect objects, which an object reference needs.
	AnnotationsMadeIndirect int
	// AnnotationsTagged counts annotations tied to the tree by an object reference.
	AnnotationsTagged int
	// ArtifactSequences and ContentSequences count the marked-content sequences written.
	ArtifactSequences int
	ContentSequences  int
	// ElementsWritten counts the structure elements written, the Document element included.
	ElementsWritten int
	// FormsCopied counts the form XObjects copied because their content belongs to several owners.
	FormsCopied int
	// PagesChanged counts the pages whose content was rewritten.
	PagesChanged int
	// Warnings are notes for the caller: an element with no content, a link over an
	// artifact, signatures the save will invalidate.
	Warnings []string
}

// ---- content references -------------------------------------------------------------------------------

type tagKind int

const (
	tagKBlock tagKind = iota
	tagKLines
	tagKWords
	tagKCell
	tagKGraphics
	tagKAnnot
)

// TagContent names what an element holds: text an extraction found, marks inside
// an area, or an annotation. Build one with the Tag... constructors; the zero
// value names nothing.
type TagContent struct {
	kind                      tagKind
	pt                        *pageTextData
	page                      int
	block, line, first, count int
	cell                      int
	rect                      Rect
	annot                     *Annotation
	err                       error
}

func tagBad(format string, a ...any) TagContent {
	return TagContent{err: argErr(format, a...)}
}

// TagBlock names every glyph of block b of an extraction. The extraction must have kept
// its glyphs (WithRetainGlyphs, the default) and come from the document being tagged.
func TagBlock(pt *pageTextData, b int) TagContent {
	if pt == nil || b < 0 || b >= len(pt.Blocks) {
		return tagBad("the block does not exist")
	}
	return TagContent{kind: tagKBlock, pt: pt, block: b}
}

// TagBlockOf is TagBlock for a block taken from pt.Blocks.
func TagBlockOf(pt *pageTextData, b *textBlock) TagContent {
	if pt != nil {
		for i := range pt.Blocks {
			if &pt.Blocks[i] == b {
				return TagBlock(pt, i)
			}
		}
	}
	return tagBad("the block is not one of the page's blocks")
}

// TagLines names a run of lines of a block, for example one list item of a block that
// holds a whole list.
func TagLines(pt *pageTextData, block, first, count int) TagContent {
	if pt == nil || block < 0 || block >= len(pt.Blocks) || first < 0 || count < 0 || first+count > len(pt.Blocks[block].Lines) {
		return tagBad("the lines do not exist")
	}
	return TagContent{kind: tagKLines, pt: pt, block: block, first: first, count: count}
}

// TagWords names a run of words in one line, for example a bullet or a link's text.
func TagWords(pt *pageTextData, block, line, first, count int) TagContent {
	if pt == nil || block < 0 || block >= len(pt.Blocks) || line < 0 || line >= len(pt.Blocks[block].Lines) {
		return tagBad("the line does not exist")
	}
	n := len(pt.Blocks[block].Lines[line].Words)
	if first < 0 || count < 0 || first+count > n {
		return tagBad("the words do not exist")
	}
	return TagContent{kind: tagKWords, pt: pt, block: block, line: line, first: first, count: count}
}

// TagCell names the words of one table cell of a line (Line.CellStarts).
func TagCell(pt *pageTextData, block, line, cell int) TagContent {
	if pt == nil || block < 0 || block >= len(pt.Blocks) || line < 0 || line >= len(pt.Blocks[block].Lines) {
		return tagBad("the line does not exist")
	}
	l := &pt.Blocks[block].Lines[line]
	if cell < 0 || cell >= len(l.CellStarts) {
		return tagBad("the cell does not exist")
	}
	return TagContent{kind: tagKCell, pt: pt, block: block, line: line, cell: cell}
}

// TagGraphics names the marks that are not text (images, paths, shadings) whose bounds
// lie inside area, in upright page space, give or take one point.
func TagGraphics(page int, area Rect) TagContent {
	if page < 0 {
		return tagBad("the page does not exist")
	}
	return TagContent{kind: tagKGraphics, page: page, rect: area}
}

// TagGraphicsOn is TagGraphics for the page of an extraction.
func TagGraphicsOn(pt *pageTextData, area Rect) TagContent {
	if pt == nil {
		return tagBad("no page text")
	}
	return TagContent{kind: tagKGraphics, pt: pt, page: pt.Index, rect: area}
}

// TagAnnotation ties an annotation (a link, or any other that is not a widget) to the
// element by an object reference.
func TagAnnotation(a *Annotation) TagContent {
	if a == nil || a.Page == nil {
		return tagBad("the annotation belongs to no page")
	}
	return TagContent{kind: tagKAnnot, annot: a, page: a.Page.index}
}
