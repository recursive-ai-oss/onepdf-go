package hook

import (
	"context"
	"errors"
	"fmt"

	"recursiveai.org/go/onepdf/device"
	"recursiveai.org/go/onepdf/internal/textlayout"
)

// The reasons a tagging call refuses, in the order tag.Reason numbers them.
const (
	TagAlreadyTagged uint8 = iota + 1
	TagForeignContent
	TagDuplicateContent
	TagInvalidNesting
	TagContentChanged
	TagContentUnreadable
)

// ErrTagging is matched by every *TagError.
var ErrTagging = errors.New("tagging refused")

// TagError is the engine's refusal; tag turns it into its own error type.
type TagError struct {
	Reason  uint8
	Page    int
	Message string
}

func (e *TagError) Error() string {
	s := "tagging refused"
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

// The kinds of content a plan element can hold.
const (
	TagKText     = iota // glyphs of an extraction, named by Slots
	TagKGraphics        // the marks inside Rect
	TagKAnnot           // an annotation
)

// TagContent is what an element holds, resolved to what the writer needs.
type TagContent struct {
	Kind int
	Page int
	// For text: Owner is the document the extraction came from (compared with the
	// document being tagged), Retained says it kept its glyphs, Slots lists the
	// content-order source indices of the named glyphs and SlotsN is how many
	// glyphs the extraction saw on the page.
	Owner    any
	HasText  bool
	Retained bool
	Slots    []int
	SlotsN   int
	// Text is the named words joined by spaces.
	Text string
	// Rect is the area of a graphics reference.
	Rect device.Rect
	// Annot is the root's *Annotation for an annotation reference.
	Annot any
}

// TagElement is one element of a plan.
type TagElement struct {
	Role       string
	Alt        string
	ActualText string
	Lang       string
	Scope      string
	RowSpan    int
	ColSpan    int

	Parent   *TagElement
	Children []TagChild
	// ID is the 1-based position in plan order.
	ID int
}

// TagChild is an element or a content reference.
type TagChild struct {
	Elem *TagElement
	Cont TagContent
}

// TagArtifact is content the plan calls an artifact. Kind numbers follow tag.ArtifactKind.
type TagArtifact struct {
	Cont TagContent
	Kind int
	Weak bool
}

// TagPlan is a set of elements and artifacts to write into one document.
type TagPlan struct {
	Title     string
	Language  string
	Warnings  []string
	Top       []*TagElement
	Artifacts []TagArtifact
}

// TagResult says what applying a plan did.
type TagResult struct {
	AnnotationsMadeIndirect int
	AnnotationsTagged       int
	ArtifactSequences       int
	ContentSequences        int
	ElementsWritten         int
	FormsCopied             int
	PagesChanged            int
	Warnings                []string
}

// RemoveConfig is what the options of tag.Remove set. MarkedContent is 0 to drop
// sequences and 1 to turn them into BMC.
type RemoveConfig struct {
	MarkedContent       int
	DryRun              bool
	RemoveArtifactMarks bool
}

// RemoveResult counts what a removal did.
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

// UntaggedGraphicsPage is the result for one page.
type UntaggedGraphicsPage struct {
	PageIndex             int
	Wrapped               int
	UntaggedTextOperators int
	FormsLeft             int
}

// UntaggedGraphicsResult says what wrapping the untagged graphics did.
type UntaggedGraphicsResult struct {
	Wrapped               int
	StreamsChanged        int
	UntaggedTextOperators int
	FormsLeft             int
	Pages                 []UntaggedGraphicsPage
	Warnings              []string
}

// The engine calls the root provides for the tag package.
var (
	// TagApply writes a plan into the document. The plan was validated by tag.
	TagApply func(ctx context.Context, doc any, plan *TagPlan) (*TagResult, error)
	// TagRemove makes the document untagged.
	TagRemove func(ctx context.Context, doc any, cfg RemoveConfig) (*RemoveResult, error)
	// TagArtifactGraphics wraps untagged graphics in /Artifact sequences.
	TagArtifactGraphics func(ctx context.Context, doc any) (*UntaggedGraphicsResult, error)
	// MarkedContentIDs returns the MCIDs a page's content, or a form stream (the
	// root's *Stream), carries. page is ignored when stream is not nil.
	MarkedContentIDs func(doc any, page int, stream any) (map[int]bool, error)
	// ArtifactizeContent turns the marked content with the given MCIDs of a page,
	// or of a form stream, into /Artifact sequences.
	ArtifactizeContent func(doc any, page int, stream any, mcids map[int]bool) error
	// StructInvalidate drops the root's cached structure tree and bumps the epoch.
	StructInvalidate func(doc any)
	// StructEpoch counts the changes to the document's structure tree that were
	// made through StructInvalidate or by the root itself.
	StructEpoch func(doc any) uint64
	// StructCache gets (set false) or stores (set true) the tag package's current
	// tree for the document.
	StructCache func(doc any, set bool, v any) any
	// StructReadingOrder ranks the marked-content ids of each of the first pages
	// pages in structure-tree order, for text extraction.
	StructReadingOrder func(doc any, pages int) map[int]*textlayout.TreeInfo
)
