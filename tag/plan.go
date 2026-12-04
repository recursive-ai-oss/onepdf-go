package tag

import (
	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/internal/pagetext"
	"recursiveai.org/go/onepdf/text"
)

// The plan: a tree of elements with content references, built by the caller (or
// by the happy path) and written by Apply.

// Element is one element of a plan: a role, optional properties, and children
// that are other elements or content. Create one with Plan.Add or Element.Add.
type Element struct {
	// Role is the structure type.
	Role Role
	// Alt is the alternate text (/Alt); for a Link the writer copies it to the annotation's /Contents when that has none.
	Alt string
	// ActualText is /ActualText, the text the content stands for.
	ActualText string
	// Lang is /Lang, a language tag.
	Lang string
	// Scope is the scope of a TH or TD.
	Scope Scope
	// RowSpan and ColSpan are written when above zero.
	RowSpan, ColSpan int

	plan     *Plan
	parent   *Element
	children []tagChild
	id       int // 1-based position in plan order
	depth    int
}

// tagChild is an entry of an element's list: an element or a content reference.
type tagChild struct {
	elem *Element
	cont Content
}

// tagArtifact is content the plan calls an artifact.
type tagArtifact struct {
	cont Content
	kind ArtifactKind
	weak bool // from the header and footer sweep: an element's claim on the same content wins
}

// Plan is a set of elements and artifacts to write into one document. Build it
// with NewPlan and apply it once with Apply.
type Plan struct {
	// Title becomes the document information /Title when set.
	Title string
	// Language becomes the catalog's /Lang when set.
	Language string
	// Warnings are notes made while building the plan (the happy path adds its own).
	Warnings []string

	doc       *onepdf.Document
	top       []*Element
	artifacts []tagArtifact
	count     int
	applied   bool
}

// NewPlan starts an empty plan for doc.
func NewPlan(doc *onepdf.Document) *Plan { return &Plan{doc: doc} }

func (p *Plan) check(role Role, depth int, content []Content) error {
	if role == 0 || int(role) >= len(roleNames) {
		return argErr("%v is not a structure type this plan can write", role.String())
	}
	for _, c := range content {
		if c.err != nil {
			return c.err
		}
	}
	lim0 := p.doc.Limits()
	if lim := lim0.MaxNesting; lim > 0 && depth+1 > lim {
		return limitErr("MaxNesting", int64(lim))
	}
	if lim := lim0.MaxObjects; lim > 0 && p.count+2 > lim {
		return limitErr("MaxObjects", int64(lim))
	}
	return nil
}

// Add adds a top-level element holding the content. The writer puts every top-level
// element under one Document element. It fails when the tree would be deeper than
// Limits.MaxNesting or hold more elements than Limits.MaxObjects.
func (p *Plan) Add(role Role, content ...Content) (*Element, error) {
	if err := p.check(role, 1, content); err != nil {
		return nil, err
	}
	e := &Element{Role: role, plan: p, id: p.count + 1, depth: 1}
	p.count++
	p.top = append(p.top, e)
	for _, c := range content {
		e.children = append(e.children, tagChild{cont: c})
	}
	return e, nil
}

// Add adds a child element holding the content, after the children it has.
func (e *Element) Add(role Role, content ...Content) (*Element, error) {
	if err := e.plan.check(role, e.depth+1, content); err != nil {
		return nil, err
	}
	c := &Element{Role: role, plan: e.plan, parent: e, id: e.plan.count + 1, depth: e.depth + 1}
	e.plan.count++
	for _, x := range content {
		c.children = append(c.children, tagChild{cont: x})
	}
	e.children = append(e.children, tagChild{elem: c})
	return c, nil
}

// AddContent adds content to the element, after the children it has.
func (e *Element) AddContent(content ...Content) error {
	for _, c := range content {
		if c.err != nil {
			return c.err
		}
	}
	for _, c := range content {
		e.children = append(e.children, tagChild{cont: c})
	}
	return nil
}

// Artifact marks content as an artifact of the given kind. Everything painted that no
// element holds is an artifact anyway; this says what kind, or keeps content that an
// extraction found out of the tree.
func (p *Plan) Artifact(c Content, kind ArtifactKind) error {
	if c.err != nil {
		return c.err
	}
	p.artifacts = append(p.artifacts, tagArtifact{cont: c, kind: kind})
	return nil
}

// ArtifactHeadersAndFooters marks every block the extraction flagged as a running header
// or footer as a pagination artifact. An element's claim on the same content wins.
func (p *Plan) ArtifactHeadersAndFooters(pages []*text.PageText) {
	for _, pt := range pages {
		for bi := range pt.Blocks {
			var kind ArtifactKind
			switch pt.Blocks[bi].Role {
			case pagetext.Header:
				kind = ArtifactHeader
			case pagetext.Footer:
				kind = ArtifactFooter
			default:
				continue
			}
			p.artifacts = append(p.artifacts, tagArtifact{cont: Block(pt, bi), kind: kind, weak: true})
		}
	}
}

// tagNestingRules say which parent a role needs and which parents may hold content
// directly (ISO 32000-2 14.8.4: table and list structure).
func tagParentOK(role Role, parent *Element) bool {
	var pr Role
	if parent != nil {
		pr = parent.Role
	}
	switch role {
	case TR:
		return pr == Table || pr == THead || pr == TBody || pr == TFoot
	case TH, TD:
		return pr == TR
	case LI:
		return pr == L
	case Lbl, LBody:
		return pr == LI
	case THead, TBody, TFoot:
		return pr == Table
	}
	return true
}

func tagHoldsContent(role Role) bool {
	switch role {
	case L, LI, Table, TR, THead, TBody, TFoot:
		return false
	}
	return true
}

// validate checks every element's place before anything is changed.
func (p *Plan) validate() error {
	type frame struct {
		e *Element
		i int
	}
	for _, t := range p.top {
		if !tagParentOK(t.Role, nil) {
			return tagErr(InvalidNesting, -1, "%s cannot be a top-level element", t.Role)
		}
	}
	var stack []frame
	for _, t := range p.top {
		stack = append(stack[:0], frame{t, 0})
		for len(stack) > 0 {
			f := &stack[len(stack)-1]
			if f.i >= len(f.e.children) {
				stack = stack[:len(stack)-1]
				continue
			}
			c := f.e.children[f.i]
			f.i++
			if c.elem != nil {
				if !tagParentOK(c.elem.Role, f.e) {
					return tagErr(InvalidNesting, -1, "%s cannot be inside %s", c.elem.Role, f.e.Role)
				}
				stack = append(stack, frame{c.elem, 0})
			} else if !tagHoldsContent(f.e.Role) && c.cont.kind != tagKAnnot {
				return tagErr(InvalidNesting, -1, "content cannot be directly inside %s", f.e.Role)
			}
		}
	}
	return nil
}
