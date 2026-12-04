package onepdf

import "recursiveai.org/go/onepdf/internal/pagetext"

// The plan: a tree of elements with content references, built by the caller (or
// by the happy path) and written by ApplyTags.

// TagElement is one element of a plan: a role, optional properties, and children
// that are other elements or content. Create one with TagPlan.Add or TagElement.Add.
type TagElement struct {
	// Role is the structure type.
	Role TagRole
	// Alt is the alternate text (/Alt); for a Link the writer copies it to the annotation's /Contents when that has none.
	Alt string
	// ActualText is /ActualText, the text the content stands for.
	ActualText string
	// Lang is /Lang, a language tag.
	Lang string
	// Scope is the scope of a TH or TD.
	Scope TagScope
	// RowSpan and ColSpan are written when above zero.
	RowSpan, ColSpan int

	plan     *TagPlan
	parent   *TagElement
	children []tagChild
	id       int // 1-based position in plan order
	depth    int
}

// tagChild is an entry of an element's list: an element or a content reference.
type tagChild struct {
	elem *TagElement
	cont TagContent
}

// tagArtifact is content the plan calls an artifact.
type tagArtifact struct {
	cont TagContent
	kind TagArtifactKind
	weak bool // from the header and footer sweep: an element's claim on the same content wins
}

// TagPlan is a set of elements and artifacts to write into one document. Build it
// with Document.NewTagPlan and apply it once with Document.ApplyTags.
type TagPlan struct {
	// Title becomes the document information /Title when set.
	Title string
	// Language becomes the catalog's /Lang when set.
	Language string
	// Warnings are notes made while building the plan (the happy path adds its own).
	Warnings []string

	doc       *Document
	top       []*TagElement
	artifacts []tagArtifact
	count     int
	applied   bool
}

// NewTagPlan starts an empty plan for d.
func (d *Document) NewTagPlan() *TagPlan { return &TagPlan{doc: d} }

func (p *TagPlan) check(role TagRole, depth int, content []TagContent) error {
	if !tagRoles[role] {
		return argErr("%q is not a structure type this plan can write", string(role))
	}
	for _, c := range content {
		if c.err != nil {
			return c.err
		}
	}
	d := p.doc
	if lim := d.limits.MaxNesting; lim > 0 && depth+1 > lim {
		return limitErr("MaxNesting", int64(lim))
	}
	if lim := d.limits.MaxObjects; lim > 0 && p.count+2 > lim {
		return limitErr("MaxObjects", int64(lim))
	}
	return nil
}

// Add adds a top-level element holding the content. The writer puts every top-level
// element under one Document element. It fails when the tree would be deeper than
// Limits.MaxNesting or hold more elements than Limits.MaxObjects.
func (p *TagPlan) Add(role TagRole, content ...TagContent) (*TagElement, error) {
	if err := p.check(role, 1, content); err != nil {
		return nil, err
	}
	e := &TagElement{Role: role, plan: p, id: p.count + 1, depth: 1}
	p.count++
	p.top = append(p.top, e)
	for _, c := range content {
		e.children = append(e.children, tagChild{cont: c})
	}
	return e, nil
}

// Add adds a child element holding the content, after the children it has.
func (e *TagElement) Add(role TagRole, content ...TagContent) (*TagElement, error) {
	if err := e.plan.check(role, e.depth+1, content); err != nil {
		return nil, err
	}
	c := &TagElement{Role: role, plan: e.plan, parent: e, id: e.plan.count + 1, depth: e.depth + 1}
	e.plan.count++
	for _, x := range content {
		c.children = append(c.children, tagChild{cont: x})
	}
	e.children = append(e.children, tagChild{elem: c})
	return c, nil
}

// AddContent adds content to the element, after the children it has.
func (e *TagElement) AddContent(content ...TagContent) error {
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
func (p *TagPlan) Artifact(c TagContent, kind TagArtifactKind) error {
	if c.err != nil {
		return c.err
	}
	p.artifacts = append(p.artifacts, tagArtifact{cont: c, kind: kind})
	return nil
}

// ArtifactHeadersAndFooters marks every block the extraction flagged as a running header
// or footer as a pagination artifact. An element's claim on the same content wins.
func (p *TagPlan) ArtifactHeadersAndFooters(pages []*pageTextData) {
	for _, pt := range pages {
		for bi := range pt.Blocks {
			var kind TagArtifactKind
			switch pt.Blocks[bi].Role {
			case pagetext.Header:
				kind = TagArtifactHeader
			case pagetext.Footer:
				kind = TagArtifactFooter
			default:
				continue
			}
			p.artifacts = append(p.artifacts, tagArtifact{cont: TagBlock(pt, bi), kind: kind, weak: true})
		}
	}
}

// tagNestingRules say which parent a role needs and which parents may hold content
// directly (ISO 32000-2 14.8.4: table and list structure).
func tagParentOK(role TagRole, parent *TagElement) bool {
	var pr TagRole
	if parent != nil {
		pr = parent.Role
	}
	switch role {
	case TagTR:
		return pr == TagTable || pr == TagTHead || pr == TagTBody || pr == TagTFoot
	case TagTH, TagTD:
		return pr == TagTR
	case TagLI:
		return pr == TagL
	case TagLbl, TagLBody:
		return pr == TagLI
	case TagTHead, TagTBody, TagTFoot:
		return pr == TagTable
	}
	return true
}

func tagHoldsContent(role TagRole) bool {
	switch role {
	case TagL, TagLI, TagTable, TagTR, TagTHead, TagTBody, TagTFoot:
		return false
	}
	return true
}

// validate checks every element's place before anything is changed.
func (p *TagPlan) validate() error {
	type frame struct {
		e *TagElement
		i int
	}
	for _, t := range p.top {
		if !tagParentOK(t.Role, nil) {
			return tagErr(TagInvalidNesting, -1, "%s cannot be a top-level element", t.Role)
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
					return tagErr(TagInvalidNesting, -1, "%s cannot be inside %s", c.elem.Role, f.e.Role)
				}
				stack = append(stack, frame{c.elem, 0})
			} else if !tagHoldsContent(f.e.Role) && c.cont.kind != tagKAnnot {
				return tagErr(TagInvalidNesting, -1, "content cannot be directly inside %s", f.e.Role)
			}
		}
	}
	return nil
}
