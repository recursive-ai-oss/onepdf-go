package onepdf

import (
	"recursiveai.org/go/onepdf/internal/hook"
	"recursiveai.org/go/onepdf/internal/textlayout"
)

// The root reads the structure tree for its own checks (PDF/UA), for the reading order of text
// extraction and for page operations. The tag package reads and edits the tree for callers; the two
// readers follow the same rules (ISO 32000-2 14.7.2).

type structKind int

const (
	structKindElement structKind = iota
	structKindContent
	structKindObject
)

// structChild is one entry of a structure element's /K.
type structChild struct {
	Kind   structKind
	Elem   *structElem
	MCID   int
	Page   int // zero-based, from /Pg; -1 when unknown
	Stream *Stream
	Object *Dict
}

// structElem is one structure element.
type structElem struct {
	Dict                             *Dict
	Type                             string
	StandardType                     string
	Alt, ActualText, Lang, Title, ID string
	Expansion                        string
	Parent                           *structElem
	Page                             int
	Children                         []structChild
}

// structTree is the document's structure tree as read.
type structTree struct {
	Root        *Dict
	RoleMap     map[string]string
	Children    []structChild
	Diagnostics []Diagnostic

	doc    *Document
	nelems int
}

func init() {
	hook.StructInvalidate = func(doc any) {
		if d, ok := doc.(*Document); ok && d != nil {
			d.structInvalidate()
		}
	}
	hook.StructEpoch = func(doc any) uint64 {
		d, ok := doc.(*Document)
		if !ok || d == nil {
			return 0
		}
		d.mu.Lock()
		defer d.mu.Unlock()
		return d.structEpoch
	}
	hook.StructCache = func(doc any, set bool, v any) any {
		d, ok := doc.(*Document)
		if !ok || d == nil {
			return nil
		}
		d.mu.Lock()
		defer d.mu.Unlock()
		if set {
			d.structExt = v
		}
		return d.structExt
	}
	hook.StructReadingOrder = func(doc any, pages int) map[int]*textlayout.TreeInfo {
		d, ok := doc.(*Document)
		if !ok || d == nil {
			return nil
		}
		return structReadingOrder(d.structure(), pages)
	}
}

// structure reads the structure tree, or returns nil when the catalog has no /StructTreeRoot. The tree is
// kept until the catalog's root is replaced or structInvalidate runs. Reading never fails and never
// loops: it uses an explicit stack, stops at Limits.MaxNesting levels and Limits.MaxObjects elements, and
// reads each element once.
func (d *Document) structure() *structTree {
	root := d.StructTreeRoot()
	d.mu.Lock()
	t := d.structTree
	d.mu.Unlock()
	if t != nil && t.Root == root {
		return t
	}
	if root == nil {
		d.mu.Lock()
		d.structTree = nil
		d.mu.Unlock()
		return nil
	}
	t = &structTree{Root: root, RoleMap: map[string]string{}, doc: d}
	if rm := root.Dict("RoleMap"); rm != nil {
		for _, k := range rm.Keys() {
			if n, ok := rm.Name(k); ok {
				t.RoleMap[k] = string(n)
			}
		}
	}
	d.readStructTree(t)
	d.mu.Lock()
	d.structTree = t
	d.mu.Unlock()
	return t
}

// structInvalidate drops the cached tree and tells the tag package's readers that theirs is old.
func (d *Document) structInvalidate() {
	d.mu.Lock()
	d.structTree = nil
	d.structExt = nil
	d.structEpoch++
	d.mu.Unlock()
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

func (t *structTree) standardType(s string) string {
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
func structKids(dict *Dict) []Object {
	switch k := dict.Get("K").(type) {
	case *Array:
		out := make([]Object, 0, k.Len())
		for i := 0; i < k.Len(); i++ {
			out = append(out, k.Get(i))
		}
		return out
	case nil:
		return nil
	default:
		return []Object{k}
	}
}

func (d *Document) readStructTree(t *structTree) {
	warn := func(obj int, format string, a ...any) {
		if len(t.Diagnostics) < maxDiagnostics {
			t.Diagnostics = append(t.Diagnostics, Diagnostic{Severity: DiagWarning, Object: obj, Offset: -1, Message: sprintf(format, a...)})
		}
	}
	maxDepth, maxElems := d.limits.MaxNesting, d.limits.MaxObjects
	if maxDepth <= 0 {
		maxDepth = 1 << 20
	}
	if maxElems <= 0 {
		maxElems = 1 << 30
	}
	visited := map[any]bool{nodeID(t.Root): true}
	type frame struct {
		parent *structElem // nil for the root
		page   int         // inherited /Pg
		kids   []Object
		i      int
	}
	pageOf := func(dict *Dict, def int) int {
		if r, ok := dict.Raw("Pg").(Ref); ok {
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
		add := func(c structChild) {
			if f.parent == nil {
				t.Children = append(t.Children, c)
			} else {
				f.parent.Children = append(f.parent.Children, c)
			}
		}
		switch v := k.(type) {
		case Int:
			if f.page < 0 {
				warn(-1, "integer content in an element with no /Pg")
			}
			key := [2]int{f.page, int(v)}
			if seenContent[key] {
				warn(-1, "marked content %d on page %d listed twice", int(v), f.page)
			}
			seenContent[key] = true
			add(structChild{Kind: structKindContent, MCID: int(v), Page: f.page})
		case *Dict:
			ty, _ := v.Name("Type")
			switch ty {
			case "MCR":
				it := structChild{Kind: structKindContent, MCID: int(v.IntOr("MCID", -1)), Page: pageOf(v, f.page), Stream: v.Stream("Stm")}
				key := [2]int{it.Page, it.MCID}
				if it.Stream == nil {
					if seenContent[key] {
						warn(-1, "marked content %d on page %d listed twice", it.MCID, it.Page)
					}
					seenContent[key] = true
				}
				add(it)
			case "OBJR":
				if o := v.Dict("Obj"); o != nil {
					add(structChild{Kind: structKindObject, Object: o, Page: pageOf(v, f.page)})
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
				e := &structElem{Dict: v, Parent: f.parent, Page: pageOf(v, f.page)}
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
				add(structChild{Kind: structKindElement, Elem: e, Page: e.Page})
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
