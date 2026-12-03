package onepdf

import "iter"

// StructChildKind says what a StructChild is.
type StructChildKind int

// The kinds of content a structure element holds (ISO 32000-2 14.7.2, Table 355).
const (
	// StructElement is a child structure element.
	StructElement StructChildKind = iota
	// StructContent is marked content, found by its MCID on a page or in a form XObject's stream.
	StructContent
	// StructObject is a whole PDF object, such as a link annotation or an XObject.
	StructObject
)

// StructChild is one entry of a structure element's /K.
type StructChild struct {
	Kind StructChildKind
	// Elem is the child element, for StructElement.
	Elem *StructElem
	// MCID is the marked-content identifier, for StructContent.
	MCID int
	// Page is the zero-based index of the page the content or object is on,
	// from /Pg (the element's own /Pg when the entry has none); -1 when unknown.
	Page int
	// Stream is the content stream of a marked-content reference that
	// names one in /Stm (a form XObject), or nil.
	Stream *Stream
	// Object is the referenced object's dictionary, for StructObject.
	Object *Dict
}

// StructElem is one structure element (ISO 32000-2 14.7.2).
type StructElem struct {
	// Dict is the element's dictionary.
	Dict *Dict
	// Type is /S as written: a standard or a custom type.
	Type string
	// StandardType is the standard type Type reaches through the role map, or ""
	// when the chain ends elsewhere, loops or is longer than 32 steps.
	StandardType string
	// Alt, ActualText, Lang, Title and ID are /Alt, /ActualText, /Lang, /T and /ID as text.
	Alt, ActualText, Lang, Title, ID string
	// Parent is the element that listed this one, or nil for a child of the root.
	Parent *StructElem
	// Page is the element's /Pg page index, or -1.
	Page int
	// Children are the entries of /K in order.
	Children []StructChild
}

// StructTree is the document's structure tree as read.
type StructTree struct {
	// Root is the /StructTreeRoot dictionary.
	Root *Dict
	// RoleMap is /RoleMap: custom type to the type it stands for.
	RoleMap map[string]string
	// Children are the entries of the root's /K.
	Children []StructChild
	// Diagnostics says what was wrong with the tree and how it was read: a
	// cycle or shared element (read once), a /P that is not the listing parent,
	// an entry of /K that is neither an element nor a reference, integer
	// content with no page, the same marked content listed twice.
	Diagnostics []Diagnostic
}

// Structure reads the structure tree of a tagged document. It returns nil
// when the catalog has no /StructTreeRoot.
//
// Reading never fails and never loops: it uses an explicit stack, stops at
// Limits.MaxNesting levels and Limits.MaxObjects elements, and reads each
// element once.
func (d *Document) Structure() *StructTree {
	root := d.StructTreeRoot()
	if root == nil {
		return nil
	}
	t := &StructTree{Root: root, RoleMap: map[string]string{}}
	if rm := root.Dict("RoleMap"); rm != nil {
		for _, k := range rm.Keys() {
			if n, ok := rm.Name(k); ok {
				t.RoleMap[k] = string(n)
			}
		}
	}
	d.readStructTree(t)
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

func (t *StructTree) standardType(s string) string {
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

func (d *Document) readStructTree(t *StructTree) {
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
		parent *StructElem // nil for the root
		page   int         // inherited /Pg
		kids   []Object
		i      int
	}
	kidsOf := func(dict *Dict) []Object {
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
	pageOf := func(dict *Dict, def int) int {
		if r, ok := dict.Raw("Pg").(Ref); ok {
			return d.PageIndex(r.Number)
		}
		return def
	}
	seenContent := map[[2]int]bool{}
	stack := []frame{{nil, -1, kidsOf(t.Root), 0}}
	elems := 0
	for len(stack) > 0 {
		f := &stack[len(stack)-1]
		if f.i >= len(f.kids) {
			stack = stack[:len(stack)-1]
			continue
		}
		k := f.kids[f.i]
		f.i++
		add := func(c StructChild) {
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
			add(StructChild{Kind: StructContent, MCID: int(v), Page: f.page})
		case *Dict:
			ty, _ := v.Name("Type")
			switch ty {
			case "MCR":
				c := StructChild{Kind: StructContent, MCID: int(v.Int("MCID", -1)), Page: pageOf(v, f.page), Stream: v.Stream("Stm")}
				key := [2]int{c.Page, c.MCID}
				if c.Stream == nil {
					if seenContent[key] {
						warn(-1, "marked content %d on page %d listed twice", c.MCID, c.Page)
					}
					seenContent[key] = true
				}
				add(c)
			case "OBJR":
				if o := v.Dict("Obj"); o != nil {
					add(StructChild{Kind: StructObject, Object: o, Page: pageOf(v, f.page)})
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
					return
				}
				e := &StructElem{Dict: v, Parent: f.parent, Page: pageOf(v, f.page)}
				if s, ok := v.Name("S"); ok {
					e.Type = string(s)
				}
				e.StandardType = t.standardType(e.Type)
				e.Alt, _ = textOf(v.Get("Alt"))
				e.ActualText, _ = textOf(v.Get("ActualText"))
				e.Lang, _ = textOf(v.Get("Lang"))
				e.Title, _ = textOf(v.Get("T"))
				e.ID, _ = textOf(v.Get("ID"))
				if p := v.Dict("P"); p != nil {
					want := t.Root
					if f.parent != nil {
						want = f.parent.Dict
					}
					if nodeID(p) != nodeID(want) {
						warn(v.Ref().Number, "/P is not the element that lists this one")
					}
				}
				add(StructChild{Kind: StructElement, Elem: e, Page: e.Page})
				if len(stack) >= maxDepth {
					warn(v.Ref().Number, "structure tree is nested deeper than MaxNesting; its children are ignored")
					continue
				}
				if kids := kidsOf(v); len(kids) > 0 {
					stack = append(stack, frame{e, e.Page, kids, 0})
				}
			}
		default:
			if k != nil {
				warn(-1, "an entry of /K is neither an element nor a reference")
			}
		}
	}
}

// Elements iterates over every structure element depth first in document order.
func (t *StructTree) Elements() iter.Seq[*StructElem] {
	return func(yield func(*StructElem) bool) {
		type frame struct {
			kids []StructChild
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
			if c.Kind != StructElement {
				continue
			}
			if !yield(c.Elem) {
				return
			}
			stack = append(stack, frame{c.Elem.Children, 0})
		}
	}
}
