package onepdf

var uaBlockTypes = uaSet("Document", "DocumentFragment", "Part", "Sect", "Div", "Aside", "P", "H", "H1", "H2", "H3", "H4", "H5", "H6",
	"L", "LI", "Table", "TOC", "FENote", "Title", "BlockQuote", "Art")

// Parents that hold other elements and never marked content directly (ISO 14289-2 Table 5).
var uaNoDirectContent = uaSet("Document", "Part", "Sect", "Table", "THead", "TBody", "TFoot", "TR", "L", "TOC")

// checkElementPart2 applies the rules that only PDF/UA-2 has to one element.
func (c *uaChecker) checkElementPart2(e *structElem, t, pt string) {
	ns := c.elemNS(e)
	switch {
	case ns == "":
		c.addAt(e, "02", "8.2.4", "the structure element /"+e.Type+" names no namespace (/NS)")
	case ns == uaNSPDF2:
		if !uaPDF2Types[e.Type] && uaHeadingLevel(e.Type) == 0 {
			c.addAt(e, "02", "8.2.4", "the type /"+e.Type+" is not defined by the PDF 2.0 namespace")
		}
	case ns == uaNSPDF17:
		if !uaPDF17Types[e.Type] {
			c.addAt(e, "02", "8.2.4", "the type /"+e.Type+" is not defined by the PDF 1.7 namespace")
		}
	case ns == uaNSMathML:
		// MathML elements may stand only below a Formula or another MathML element (8.2.5.29).
		if pt != "Formula" && (e.Parent == nil || c.elemNS(e.Parent) != uaNSMathML) {
			c.addAt(e, "", "8.2.5.29", "a MathML element /"+e.Type+" is not below a Formula or another MathML element")
		}
	default:
		c.addAt(e, "02", "8.2.4", "the namespace "+ns+" of /"+e.Type+" is neither the PDF 2.0 nor the PDF 1.7 namespace")
	}
	kids := uaElemKids(e)
	kidTypes := make([]string, len(kids))
	for i, k := range kids {
		kidTypes[i] = c.stdType(k)
	}
	switch t {
	case "TOCI":
		if !e.Dict.Has("Ref") {
			c.addAt(e, "", "8.2.5.8", "a TOCI element has no /Ref naming the element it points at")
		}
	case "Ruby":
		if !uaSeq(kidTypes, "RB", "RT") && !uaSeq(kidTypes, "RB", "RP", "RT", "RP") {
			c.addAt(e, "", "8.2.5.23", "a Ruby element does not hold RB, RT or RB, RP, RT, RP")
		}
	case "Warichu":
		if !uaSeq(kidTypes, "WP", "WT", "WP") {
			c.addAt(e, "", "8.2.5.24", "a Warichu element does not hold WP, WT, WP")
		}
	case "Caption":
		if e.Parent != nil {
			n := len(e.Parent.Children)
			pos := -1
			for i, k := range e.Parent.Children {
				if k.Kind == structKindElement && k.Elem == e {
					pos = i
				}
			}
			if pos > 0 && pos < n-1 {
				c.addAt(e, "", "8.2.5.27", "a Caption element is neither the first nor the last child of its parent")
			}
		}
	case "L":
		hasLbl := false
		for _, li := range kids {
			for _, k := range uaElemKids(li) {
				if c.stdType(k) == "Lbl" {
					hasLbl = true
				}
			}
		}
		if hasLbl {
			if n := c.attrName(e, "List", "ListNumbering"); n == "" || n == "None" {
				c.addAt(e, "", "8.2.5.25", "a list with labels does not name its numbering (/ListNumbering)")
			}
		}
	case "Formula":
		c.checkAssociatedFiles(e)
	}
	// ISO 14289-2 Table 5: which elements may hold which.
	if t == "Em" || t == "Strong" {
		for i, k := range kids {
			if uaBlockTypes[kidTypes[i]] {
				c.addAt(k, "", "8.2.5.2", "a block element /"+k.Type+" is inside the inline element /"+e.Type)
			}
		}
	}
	if uaNoDirectContent[t] {
		for _, k := range e.Children {
			if k.Kind == structKindContent {
				c.addAt(e, "", "8.2.5.2", "a /"+e.Type+" element holds marked content directly")
				break
			}
		}
	}
	for _, once := range []string{"Caption", "THead", "TFoot"} {
		n := 0
		for _, kt := range kidTypes {
			if kt == once {
				n++
			}
		}
		if n > 1 {
			c.addAt(e, "", "8.2.5.2", "a /"+e.Type+" element holds more than one "+once)
		}
	}
}

func uaSeq(got []string, want ...string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

// checkAssociatedFiles: a file in a Formula's /AF has an /AFRelationship and embeds its data (ISO 32000-2
// 7.11.3 and 14.13; ISO 14289-2 8.2.5.29).
func (c *uaChecker) checkAssociatedFiles(e *structElem) {
	var files []*Dict
	switch v := e.Dict.Get("AF").(type) {
	case *Dict:
		files = append(files, v)
	case *Array:
		for i := 0; i < v.Len() && i < 64; i++ {
			if f, ok := v.Get(i).(*Dict); ok {
				files = append(files, f)
			}
		}
	}
	for _, f := range files {
		if _, ok := f.Name("AFRelationship"); !ok {
			c.addAt(e, "", "8.2.5.29", "an associated file of a Formula has no /AFRelationship")
		}
		ef := f.Dict("EF")
		if ef == nil || (ef.Stream("F") == nil && ef.Stream("UF") == nil) {
			c.addAt(e, "", "8.2.5.29", "an associated file of a Formula does not embed its data (/EF)")
		}
	}
}

// checkPart2 covers destinations: every link, GoTo action and outline item that goes inside the document is a
// structure destination, not a page (ISO 14289-2 8.8).
func (c *uaChecker) checkPart2(cat *Dict) {
	d := c.d
	for p := range d.Pages() {
		if c.cancelled() {
			return
		}
		for _, a := range p.Annotations() {
			if a.Subtype != "Link" {
				continue
			}
			c.checkDestOwner(a.Dict, p.Index(), "link annotation")
		}
	}
	// Outline items, with an explicit stack and a cycle guard.
	first := cat.Dict("Outlines")
	if first == nil {
		return
	}
	seen := map[any]bool{}
	stack := []*Dict{first.Dict("First")}
	for len(stack) > 0 && len(seen) < 1<<16 {
		it := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for it != nil && !seen[nodeID(it)] && len(seen) < 1<<16 {
			seen[nodeID(it)] = true
			c.checkDestOwner(it, -1, "outline item")
			if ch := it.Dict("First"); ch != nil {
				stack = append(stack, ch)
			}
			it = it.Dict("Next")
		}
	}
}

// checkDestOwner judges the /Dest or GoTo /A of a link annotation or outline item.
func (c *uaChecker) checkDestOwner(owner *Dict, page int, what string) {
	bad := func() {
		c.add("", "8.8", "a "+what+" goes to a page, not to a structure element (a structure destination)", owner.Ref().Number, page)
	}
	if owner.Has("Dest") {
		if !c.isStructDest(owner.Get("Dest")) {
			bad()
		}
		return
	}
	act := owner.Dict("A")
	for hops := 0; act != nil && hops < 32; hops++ {
		if s, _ := act.Name("S"); s == "GoTo" {
			if act.Has("SD") {
				if !c.isStructDest(act.Get("SD")) {
					bad()
				}
			} else if !c.isStructDest(act.Get("D")) {
				bad()
			}
			return
		}
		act = act.Dict("Next")
	}
}

// isStructDest reports whether a destination names a structure element (an array whose first item is a
// structure element dictionary), directly or through a named destination.
func (c *uaChecker) isStructDest(o Object) bool {
	for hops := 0; hops < 4; hops++ {
		switch v := o.(type) {
		case *Array:
			first, ok := v.Get(0).(*Dict)
			return ok && isStructElem(first)
		case *Dict:
			if v.Has("SD") {
				o = v.Get("SD")
				continue
			}
			o = v.Get("D")
		case Name:
			o = c.namedDest(string(v))
		case String:
			o = c.namedDest(string(v))
		default:
			return false
		}
		if o == nil {
			return false
		}
	}
	return false
}

// namedDest looks a destination name up in the catalog's /Dests and the /Names name tree, read once.
func (c *uaChecker) namedDest(name string) Object {
	if c.destNames == nil {
		c.destNames = map[string]Object{}
		cat := c.d.Catalog()
		if dd := cat.Dict("Dests"); dd != nil {
			for _, k := range dd.Keys() {
				c.destNames[k] = dd.Get(k)
			}
		}
		if names := cat.Dict("Names").Dict("Dests"); names != nil {
			n := 0
			for k, v := range nameTree(names) {
				if n++; n > 1<<20 {
					break
				}
				if _, ok := c.destNames[string(k)]; !ok {
					c.destNames[string(k)] = c.d.resolveAt(v, c.d.newest)
				}
			}
		}
	}
	return c.destNames[name]
}
