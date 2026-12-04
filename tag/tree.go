package tag

import (
	"errors"
	"fmt"
	"iter"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/internal/hook"
)

// NodeKind says what a Node is.
type NodeKind int

// The kinds of content a structure element holds (ISO 32000-2 14.7.2, Table 355).
const (
	// NodeElement is a child structure element.
	NodeElement NodeKind = iota
	// NodeContent is marked content, found by its MCID on a page or in a form XObject's stream.
	NodeContent
	// NodeObject is a whole PDF object, such as a link annotation or an XObject.
	NodeObject
)

// ErrStaleStructure means a structure tree, element or entry was read before a
// call replaced the tree (RefreshStructure, RemoveTags, ApplyTags), so what it
// holds no longer describes the document. Read the tree again. It matches
// onepdf.ErrNotEditable.
var ErrStaleStructure = errors.New("tag: the structure tree was read before the document's tree changed")

// staleError matches both ErrStaleStructure and onepdf.ErrNotEditable.
type staleError struct{}

func (staleError) Error() string { return ErrStaleStructure.Error() }
func (staleError) Is(target error) bool {
	return target == ErrStaleStructure || target == onepdf.ErrNotEditable
}

// item is the identity of one entry of a /K array: an element, a marked-content
// reference or an object reference. The edit calls change it; the Node values
// that name it are copies made when its parent's list was last built.
type item struct {
	tree    *Tree
	parent  *Elem // nil for an entry of the root's /K
	kind    NodeKind
	elem    *Elem
	mcid    int
	page    int
	stream  *onepdf.Stream
	obj     *onepdf.Dict
	raw     *onepdf.Dict // the MCR or OBJR dictionary as read; nil for an integer MCID
	removed bool
}

func (it *item) child() Node {
	return Node{Kind: it.kind, Elem: it.elem, MCID: it.mcid, Page: it.page, Stream: it.stream, Object: it.obj, it: it}
}

// Node is one entry of a structure element's /K.
type Node struct {
	Kind NodeKind
	// Elem is the child element, for NodeElement.
	Elem *Elem
	// MCID is the marked-content identifier, for NodeContent.
	MCID int
	// Page is the zero-based index of the page the content or object is on,
	// from /Pg (the element's own /Pg when the entry has none); -1 when unknown.
	Page int
	// Stream is the content stream of a marked-content reference that
	// names one in /Stm (a form XObject), or nil.
	Stream *onepdf.Stream
	// Object is the referenced object's dictionary, for NodeObject.
	Object *onepdf.Dict

	it *item
}

// Elem is one structure element (ISO 32000-2 14.7.2).
type Elem struct {
	// Dict is the element's dictionary.
	Dict *onepdf.Dict
	// Type is /S as written: a standard or a custom type.
	Type string
	// StandardType is the standard type Type reaches through the role map, or ""
	// when the chain ends elsewhere, loops or is longer than 32 steps.
	StandardType string
	// Alt, ActualText, Lang, Title and ID are /Alt, /ActualText, /Lang, /T and /ID as text.
	Alt, ActualText, Lang, Title, ID string
	// Expansion is /E, the expansion of an abbreviation.
	Expansion string
	// Parent is the element that listed this one, or nil for a child of the root.
	Parent *Elem
	// Page is the element's /Pg page index, or -1.
	Page int
	// Children are the entries of /K in order.
	Children []Node

	it *item
}

// Tree is the document's structure tree as read.
type Tree struct {
	// Root is the /StructTreeRoot dictionary.
	Root *onepdf.Dict
	// RoleMap is /RoleMap: custom type to the type it stands for.
	RoleMap map[string]string
	// Children are the entries of the root's /K.
	Children []Node
	// Diagnostics says what was wrong with the tree and how it was read: a
	// cycle or shared element (read once), a /P that is not the listing parent,
	// an entry of /K that is neither an element nor a reference, integer
	// content with no page, the same marked content listed twice.
	Diagnostics []onepdf.Diagnostic

	doc    *onepdf.Document
	epoch  uint64 // the document's structure epoch when this tree was read
	nelems int
}

// ElementCount is the number of structure elements the tree held when it was read.
func (t *Tree) ElementCount() int { return t.nelems }

// IsStale reports whether the document's tree was replaced after this one was read.
func (t *Tree) IsStale() bool { return t.doc != nil && hook.StructEpoch(t.doc) != t.epoch }

// Items returns the entries of the root's /K, or an error matching ErrStaleStructure
// when the tree is stale. The Children field is always readable but may describe a
// tree that no longer exists.
func (t *Tree) Items() ([]Node, error) {
	if t.IsStale() {
		return nil, staleError{}
	}
	return t.Children, nil
}

// Structure reads the structure tree of a tagged document. It returns nil
// when the catalog has no /StructTreeRoot.
//
// The tree is read once and kept: later calls return the same value until the
// catalog's /StructTreeRoot is replaced, or Refresh, Remove, Apply, page
// operations or a PDF/UA preparation make it stale. Edits made through the
// tree's own methods keep it in step with the document; changes made to its
// dictionaries (Elem.Dict, Tree.Root) are not seen until Refresh.
//
// Reading never fails and never loops: it uses an explicit stack, stops at
// Limits.MaxNesting levels and Limits.MaxObjects elements, and reads each
// element once.
func Structure(doc *onepdf.Document) *Tree {
	if doc == nil {
		return nil
	}
	root := doc.StructTreeRoot()
	if t, _ := hook.StructCache(doc, false, nil).(*Tree); t != nil && t.Root == root && !t.IsStale() {
		return t
	}
	return readTree(doc, root)
}

// Refresh reads the tree again, after changes made to its dictionaries
// directly. The tree returned before, and every element and entry read from it,
// becomes stale: Items and the edit calls report ErrStaleStructure. It returns
// nil when the catalog has no /StructTreeRoot.
func Refresh(doc *onepdf.Document) *Tree {
	if doc == nil {
		return nil
	}
	hook.StructInvalidate(doc)
	return readTree(doc, doc.StructTreeRoot())
}

func readTree(d *onepdf.Document, root *onepdf.Dict) *Tree {
	if root == nil {
		hook.StructCache(d, true, nil)
		return nil
	}
	t := &Tree{Root: root, RoleMap: map[string]string{}, doc: d, epoch: hook.StructEpoch(d)}
	if rm := root.Dict("RoleMap"); rm != nil {
		for _, k := range rm.Keys() {
			if n, ok := rm.Name(k); ok {
				t.RoleMap[k] = string(n)
			}
		}
	}
	readItems(d, t)
	hook.StructCache(d, true, t)
	return t
}

var standardStructTypes = func() map[string]bool {
	m := map[string]bool{}
	for _, s := range []string{"Document", "DocumentFragment", "Part", "Art", "Sect", "Div", "BlockQuote", "Caption", "TOC", "TOCI",
		"Index", "NonStruct", "Private", "Aside", "Title", "FENote", "Sub", "Em", "Strong", "Artifact",
		"H", "H1", "H2", "H3", "H4", "H5", "H6", "P", "L", "LI", "Lbl", "LBody",
		"Table", "TR", "TH", "TD", "THead", "TBody", "TFoot", "Span", "Quote", "Note", "Reference", "BibEntry", "Code", "Link", "Annot",
		"Ruby", "RB", "RT", "RP", "Warichu", "WT", "WP", "Figure", "Formula", "Form"} {
		m[s] = true
	}
	return m
}()

func (t *Tree) standardType(s string) string {
	for hops := 0; hops < 32; hops++ {
		if standardStructTypes[s] {
			return s
		}
		n, ok := t.RoleMap[s]
		if !ok {
			return ""
		}
		s = n
	}
	return ""
}

// structKids lists the entries of an element's or the root's /K.
func structKids(dict *onepdf.Dict) []onepdf.Object {
	switch k := dict.Get("K").(type) {
	case *onepdf.Array:
		out := make([]onepdf.Object, 0, k.Len())
		for i := 0; i < k.Len(); i++ {
			out = append(out, k.Get(i))
		}
		return out
	case nil:
		return nil
	default:
		return []onepdf.Object{k}
	}
}

func readItems(d *onepdf.Document, t *Tree) {
	warn := func(obj int, format string, a ...any) {
		if len(t.Diagnostics) < 1000 {
			t.Diagnostics = append(t.Diagnostics, onepdf.Diagnostic{Severity: onepdf.DiagWarning, Object: obj, Offset: -1, Message: fmt.Sprintf(format, a...)})
		}
	}
	maxDepth, maxElems := d.Limits().MaxNesting, d.Limits().MaxObjects
	if maxDepth <= 0 {
		maxDepth = 1 << 20
	}
	if maxElems <= 0 {
		maxElems = 1 << 30
	}
	visited := map[any]bool{nodeID(t.Root): true}
	type frame struct {
		parent *Elem // nil for the root
		page   int   // inherited /Pg
		kids   []onepdf.Object
		i      int
	}
	pageOf := func(dict *onepdf.Dict, def int) int {
		if r, ok := dict.Raw("Pg").(onepdf.Ref); ok {
			return d.PageIndex(r.Number)
		}
		return def
	}
	seenContent := map[[2]int]bool{}
	stack := []frame{{nil, -1, structKids(t.Root), 0}}
	elems := 0
	for len(stack) > 0 {
		f := &stack[len(stack)-1]
		if f.i >= len(f.kids) {
			stack = stack[:len(stack)-1]
			continue
		}
		k := f.kids[f.i]
		f.i++
		add := func(it *item) {
			it.tree, it.parent = t, f.parent
			c := it.child()
			if f.parent == nil {
				t.Children = append(t.Children, c)
			} else {
				f.parent.Children = append(f.parent.Children, c)
			}
		}
		switch v := k.(type) {
		case onepdf.Int:
			if f.page < 0 {
				warn(-1, "integer content in an element with no /Pg")
			}
			key := [2]int{f.page, int(v)}
			if seenContent[key] {
				warn(-1, "marked content %d on page %d listed twice", int(v), f.page)
			}
			seenContent[key] = true
			add(&item{kind: NodeContent, mcid: int(v), page: f.page})
		case *onepdf.Dict:
			ty, _ := v.Name("Type")
			switch ty {
			case "MCR":
				it := &item{kind: NodeContent, mcid: int(v.IntOr("MCID", -1)), page: pageOf(v, f.page), stream: v.Stream("Stm"), raw: v}
				key := [2]int{it.page, it.mcid}
				if it.stream == nil {
					if seenContent[key] {
						warn(-1, "marked content %d on page %d listed twice", it.mcid, it.page)
					}
					seenContent[key] = true
				}
				add(it)
			case "OBJR":
				if o := v.Dict("Obj"); o != nil {
					add(&item{kind: NodeObject, obj: o, page: pageOf(v, f.page), raw: v})
				} else {
					warn(v.Ref().Number, "object reference with no object")
				}
			default:
				id := nodeID(v)
				if visited[id] {
					warn(v.Ref().Number, "structure element reached twice; read once")
					continue
				}
				visited[id] = true
				if elems++; elems > maxElems {
					warn(-1, "structure tree has more elements than MaxObjects; the rest is ignored")
					t.nelems = elems - 1
					return
				}
				e := &Elem{Dict: v, Parent: f.parent, Page: pageOf(v, f.page)}
				if s, ok := v.Name("S"); ok {
					e.Type = string(s)
				}
				e.StandardType = t.standardType(e.Type)
				e.Alt, _ = textOf(v.Get("Alt"))
				e.ActualText, _ = textOf(v.Get("ActualText"))
				e.Lang, _ = textOf(v.Get("Lang"))
				e.Title, _ = textOf(v.Get("T"))
				e.ID, _ = textOf(v.Get("ID"))
				e.Expansion, _ = textOf(v.Get("E"))
				if p := v.Dict("P"); p != nil {
					want := t.Root
					if f.parent != nil {
						want = f.parent.Dict
					}
					if nodeID(p) != nodeID(want) {
						warn(v.Ref().Number, "/P is not the element that lists this one")
					}
				}
				e.it = &item{kind: NodeElement, elem: e, page: e.Page}
				add(e.it)
				if len(stack) >= maxDepth {
					warn(v.Ref().Number, "structure tree is nested deeper than MaxNesting; its children are ignored")
					continue
				}
				if kids := structKids(v); len(kids) > 0 {
					stack = append(stack, frame{e, e.Page, kids, 0})
				}
			}
		default:
			if k != nil {
				warn(-1, "an entry of /K is neither an element nor a reference")
			}
		}
	}
	t.nelems = elems
}

// Elements iterates over every structure element depth first in document order.
// A stale tree yields nothing.
func (t *Tree) Elements() iter.Seq[*Elem] {
	return func(yield func(*Elem) bool) {
		if t.IsStale() {
			return
		}
		type frame struct {
			kids []Node
			i    int
		}
		stack := []frame{{t.Children, 0}}
		for len(stack) > 0 {
			f := &stack[len(stack)-1]
			if f.i >= len(f.kids) {
				stack = stack[:len(stack)-1]
				continue
			}
			c := f.kids[f.i]
			f.i++
			if c.Kind != NodeElement {
				continue
			}
			if !yield(c.Elem) {
				return
			}
			stack = append(stack, frame{c.Elem.Children, 0})
		}
	}
}
