package onepdf

import "strconv"

// Structure types of ISO 32000-1 Table 333 (the standard types PDF/UA-1 allows, directly or through a role map).
var uaPDF17Types = uaSet("Document", "Part", "Art", "Sect", "Div", "BlockQuote", "Caption", "TOC", "TOCI", "Index", "NonStruct",
	"Private", "H", "H1", "H2", "H3", "H4", "H5", "H6", "P", "L", "LI", "Lbl", "LBody", "Table", "TR", "TH", "TD", "THead",
	"TBody", "TFoot", "Span", "Quote", "Note", "Reference", "BibEntry", "Code", "Link", "Annot", "Ruby", "RB", "RT", "RP",
	"Warichu", "WT", "WP", "Figure", "Formula", "Form")

// Types the PDF 2.0 namespace defines (ISO 32000-2 14.8.6, Table 366); the 1.7 types it lacks stay in the 1.7 namespace.
var uaPDF2Types = uaSet("Document", "DocumentFragment", "Part", "Sect", "Div", "Aside", "Title", "FENote", "Sub", "P", "H",
	"L", "LI", "Lbl", "LBody", "Table", "TR", "TH", "TD", "THead", "TBody", "TFoot", "Caption", "Figure", "Formula", "Form",
	"Link", "Annot", "Ruby", "RB", "RT", "RP", "Warichu", "WT", "WP", "Em", "Strong", "Span", "NonStruct", "Artifact")

// The 1.7 types a PDF 2.0 file keeps in the 1.7 namespace.
var uaLegacyTypes = uaSet("TOC", "TOCI", "Reference", "Art", "BlockQuote", "Code", "Index", "Quote", "BibEntry", "Private")

const (
	uaNSPDF2   = "http://iso.org/pdf2/ssn"
	uaNSPDF17  = "http://iso.org/pdf/ssn"
	uaNSMathML = "http://www.w3.org/1998/Math/MathML"
)

func uaSet(names ...string) map[string]bool {
	m := make(map[string]bool, len(names))
	for _, n := range names {
		m[n] = true
	}
	return m
}

// uaHeadingLevel returns n for "Hn" with n >= 1 written as ASCII digits, and 0 otherwise.
func uaHeadingLevel(t string) int {
	if len(t) < 2 || t[0] != 'H' {
		return 0
	}
	n, err := strconv.Atoi(t[1:])
	if err != nil || n < 1 || n > 1<<20 || t[1] == '+' || t[1] == '-' {
		return 0
	}
	return n
}

// stdType is the standard type an element counts as for the rules of the part being checked: for part 1 the
// ISO 32000-1 type its /S reaches through the role map; for part 2 its own type when a standard namespace
// defines it. "" when there is none.
func (c *uaChecker) stdType(e *structElem) string {
	t := e.Type
	if c.part == uaPart2 {
		if uaPDF2Types[t] || uaPDF17Types[t] || uaHeadingLevel(t) > 0 {
			return t
		}
		return ""
	}
	if c.tree == nil {
		return ""
	}
	for hops := 0; hops < 32; hops++ {
		if uaPDF17Types[t] {
			return t
		}
		n, ok := c.tree.RoleMap[t]
		if !ok {
			return ""
		}
		t = n
	}
	return ""
}

func (c *uaChecker) elemNS(e *structElem) string {
	s, _ := e.Dict.Dict("NS").Text("NS")
	return s.Text()
}

// attrs returns the attribute dictionaries of an element: its /A entries, then the classes its /C names
// resolved through the ClassMap (ISO 32000-2 14.7.6).
func (c *uaChecker) attrs(e *structElem) []*Dict {
	var out []*Dict
	add := func(o Object) {
		switch v := o.(type) {
		case *Dict:
			out = append(out, v)
		case *Array:
			for i := 0; i < v.Len() && i < 64; i++ {
				if dd, ok := v.Get(i).(*Dict); ok {
					out = append(out, dd)
				}
			}
		}
	}
	add(e.Dict.Get("A"))
	if c.tree != nil && c.tree.Root != nil {
		if cm := c.tree.Root.Dict("ClassMap"); cm != nil {
			var names []string
			switch v := e.Dict.Get("C").(type) {
			case Name:
				names = append(names, string(v))
			case *Array:
				for i := 0; i < v.Len() && i < 64; i++ {
					if n, ok := v.Name(i); ok {
						names = append(names, string(n))
					}
				}
			}
			for _, n := range names {
				add(cm.Get(string(n)))
			}
		}
	}
	return out
}

// attr finds the first value of key in the attribute dictionaries of the given owner.
func (c *uaChecker) attr(e *structElem, owner, key string) Object {
	for _, a := range c.attrs(e) {
		if o, _ := a.Name("O"); string(o) != owner {
			continue
		}
		if a.Has(key) {
			return a.Get(key)
		}
	}
	return nil
}

func (c *uaChecker) attrInt(e *structElem, owner, key string, def int) int {
	if v, ok := c.attr(e, owner, key).(Int); ok && v >= 1 && v <= 1<<10 {
		return int(v)
	}
	return def
}

func (c *uaChecker) attrName(e *structElem, owner, key string) string {
	n, _ := c.attr(e, owner, key).(Name)
	return string(n)
}

// elemKids are the element children of e.
func uaElemKids(e *structElem) []*structElem {
	var out []*structElem
	for _, k := range e.Children {
		if k.Kind == structKindElement && k.Elem != nil {
			out = append(out, k.Elem)
		}
	}
	return out
}

// checkStructure applies the structure rules to every element in document order.
func (c *uaChecker) checkStructure() {
	if c.tree == nil {
		return
	}
	c.checkRoleMap()
	p2 := c.part == uaPart2
	lastLevel, sawH, sawN := 0, false, false
	for _, e := range c.nodes {
		if c.cancelled() {
			return
		}
		t := c.stdType(e)
		if t == "" && !p2 {
			c.addAt(e, "02", "7.1", "the structure type /"+e.Type+" is neither a standard type nor mapped to one by the role map")
			continue
		}
		pt := ""
		if e.Parent != nil {
			pt = c.stdType(e.Parent)
		}
		switch {
		case t == "Figure":
			if !uaHasText(e.Alt) && !uaHasText(e.ActualText) {
				c.addAt(e, "13", c.cl("7.3", "8.2.5.28.2"), "a Figure element has neither /Alt nor /ActualText")
			}
		case t == "Formula":
			if !uaHasText(e.Alt) && !uaHasText(e.ActualText) {
				c.addAt(e, "13", c.cl("7.7", "8.2.5.29"), "a Formula element has neither /Alt nor /ActualText")
			}
		case t == "H" && p2:
			c.addAt(e, "14", "8.2.5.12", "the unnumbered heading H is not allowed in PDF/UA-2; use H1 to H6")
		case t == "H" || uaHeadingLevel(t) > 0:
			if t == "H" {
				sawH = true
			} else {
				sawN = true
			}
			if lv := uaHeadingLevel(t); lv > 0 && !p2 {
				if lv > lastLevel+1 {
					c.addAt(e, "14", "7.4.2", "heading "+t+" follows "+uaLevelName(lastLevel)+": a heading may be at most one level deeper than the one before")
				}
				lastLevel = lv
			}
		case t == "TR":
			if pt != "Table" && pt != "THead" && pt != "TBody" && pt != "TFoot" {
				c.addAt(e, "15", c.cl("7.5", "8.2.5.26"), "a TR element is not in a Table, THead, TBody or TFoot")
			}
		case t == "TH" || t == "TD":
			if pt != "TR" {
				c.addAt(e, "15", c.cl("7.5", "8.2.5.26"), "a "+t+" cell is not in a TR row")
			}
		case t == "Table":
			c.checkTable(e)
		case t == "LI":
			if pt != "L" {
				c.addAt(e, "16", c.cl("7.6", "8.2.5.25"), "an LI element is not in an L list")
			}
		case t == "Lbl" || t == "LBody":
			if pt != "LI" {
				c.addAt(e, "16", c.cl("7.6", "8.2.5.25"), "an "+t+" element is not in an LI item")
			}
		case t == "L":
			c.checkList(e)
		}
		if p2 {
			c.checkElementPart2(e, t, pt)
		}
	}
	if sawH && sawN && !p2 {
		c.add("14", "7.4.4", "the document uses both the unnumbered heading H and numbered headings", -1, -1)
	}
}

func uaLevelName(l int) string {
	if l == 0 {
		return "no heading"
	}
	return "H" + strconv.Itoa(l)
}

func uaHasText(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] != ' ' && s[i] != '\t' && s[i] != '\r' && s[i] != '\n' {
			return true
		}
	}
	return false
}

// checkRoleMap: no circular mapping and no standard type remapped (ISO 14289-1 7.1).
func (c *uaChecker) checkRoleMap() {
	if c.part == uaPart2 {
		return
	}
	root := c.tree.Root
	for _, k := range uaSortedKeys(c.tree.RoleMap) {
		v := c.tree.RoleMap[k]
		if uaPDF17Types[k] && v != k {
			c.add("02", "7.1", "the role map remaps the standard type /"+k+" to /"+v, root.Ref().Number, -1)
			continue
		}
		seen := map[string]bool{k: true}
		cur := k
		for hops := 0; hops < 64; hops++ {
			n, ok := c.tree.RoleMap[cur]
			if !ok || uaPDF17Types[cur] {
				break
			}
			if seen[n] {
				c.add("02", "7.1", "the role map maps /"+k+" in a circle", root.Ref().Number, -1)
				break
			}
			seen[n] = true
			cur = n
		}
	}
}

func uaSortedKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	// insertion sort keeps the output ordered without importing sort for a short list
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// checkList: L holds LI (or a Caption), ISO 14289-1 7.6.
func (c *uaChecker) checkList(e *structElem) {
	for _, k := range uaElemKids(e) {
		switch t := c.stdType(k); t {
		case "LI", "Caption":
		default:
			c.addAt(k, "16", c.cl("7.6", "8.2.5.25"), "an L list holds a /"+k.Type+" element; it may hold only LI and Caption")
		}
	}
}

// uaMaxHeaderCells bounds the tables whose header cells are matched with their data cells.
const uaMaxHeaderCells = 1 << 12

// cell is one table cell placed on the grid.
type uaCell struct {
	e                *structElem
	header           bool
	row, col, rs, cs int
	scope            string
	id               string
	headers          []string
}

// checkTable: a header cell in part 1, a regular grid, and header cells the data cells can find (ISO 14289-1 7.5).
func (c *uaChecker) checkTable(e *structElem) {
	p2 := c.part == uaPart2
	clause := c.cl("7.5", "8.2.5.26")
	var rows [][]*structElem // cells per row, in order
	hasTH := false
	var rowElems []*structElem
	for _, k := range uaElemKids(e) {
		switch c.stdType(k) {
		case "TR":
			rowElems = append(rowElems, k)
		case "THead", "TBody", "TFoot":
			for _, r := range uaElemKids(k) {
				if c.stdType(r) == "TR" {
					rowElems = append(rowElems, r)
				}
			}
		case "Caption":
		default:
			c.addAt(k, "15", clause, "a Table holds a /"+k.Type+" element; it may hold only rows, THead, TBody, TFoot and Caption")
		}
	}
	for _, r := range rowElems {
		var cells []*structElem
		for _, k := range uaElemKids(r) {
			switch c.stdType(k) {
			case "TH":
				hasTH = true
				cells = append(cells, k)
			case "TD":
				cells = append(cells, k)
			}
		}
		rows = append(rows, cells)
	}
	if !hasTH && !p2 {
		c.addAt(e, "15", clause, "a Table has no TH header cell")
	}
	grid, regular := c.placeCells(rows)
	if !regular {
		c.addAt(e, "15", clause, "the rows of a Table do not all cover the same number of columns")
		return
	}
	if !p2 && hasTH {
		c.checkHeaders(e, grid)
	}
}

// placeCells puts cells on a grid with their row and column spans. It reports false when the rows cover
// different numbers of columns (a row span carries into the rows below it).
func (c *uaChecker) placeCells(rows [][]*structElem) ([]uaCell, bool) {
	var cells []uaCell
	carry := map[int]int{} // column -> rows below the current one still covered by a span from above
	budget := 1 << 22
	widths := make([]int, 0, len(rows))
	for r, row := range rows {
		fresh := map[int]int{}
		col := 0
		skip := func() {
			for carry[col] > 0 {
				col++
			}
		}
		for _, ce := range row {
			skip()
			cs := c.attrInt(ce, "Table", "ColSpan", 1)
			rs := c.attrInt(ce, "Table", "RowSpan", 1)
			cell := uaCell{e: ce, header: c.stdType(ce) == "TH", row: r, col: col, rs: rs, cs: cs,
				scope: c.attrName(ce, "Table", "Scope"), id: ce.ID}
			if arr, ok := c.attr(ce, "Table", "Headers").(*Array); ok {
				for i := 0; i < arr.Len() && i < 256; i++ {
					if s, ok := arr.Get(i).(String); ok {
						cell.headers = append(cell.headers, s.Text())
					}
				}
			}
			cells = append(cells, cell)
			if rs > 1 {
				for k := 0; k < cs && budget > 0; k++ {
					fresh[col+k] = rs - 1
					budget--
				}
			}
			col += cs
		}
		skip()
		widths = append(widths, col)
		for k, v := range carry {
			if v > 0 {
				carry[k] = v - 1
			}
		}
		for k, v := range fresh {
			carry[k] = v
		}
	}
	for i := 1; i < len(widths); i++ {
		if widths[i] != widths[0] {
			return cells, false
		}
	}
	return cells, true
}

// checkHeaders implements "Header cells": a data cell is connected when its /Headers names the /ID of a cell,
// when a Column or Both header lies entirely above it in its column, or when a Row or Both header lies entirely
// to its left in its row. Only tables with an unscoped TH are judged; the finding is per unscoped TH.
func (c *uaChecker) checkHeaders(table *structElem, cells []uaCell) {
	if len(cells) > uaMaxHeaderCells {
		return // the connection search is quadratic; a table this large is not judged
	}
	var unscoped []int
	for i, ce := range cells {
		if ce.header && ce.scope == "" {
			unscoped = append(unscoped, i)
		}
	}
	if len(unscoped) == 0 {
		return
	}
	ids := map[string]bool{}
	for _, ce := range cells {
		if ce.id != "" {
			ids[ce.id] = true
		}
	}
	without := 0
	for _, d := range cells {
		if d.header {
			continue
		}
		ok := false
		for _, h := range d.headers {
			if ids[h] {
				ok = true
				break
			}
		}
		for i := 0; i < len(cells) && !ok; i++ {
			h := cells[i]
			if !h.header {
				continue
			}
			switch h.scope {
			case "Column", "Both":
				if h.row+h.rs <= d.row && h.col < d.col+d.cs && d.col < h.col+h.cs {
					ok = true
				}
			}
			if ok {
				break
			}
			switch h.scope {
			case "Row", "Both":
				if h.col+h.cs <= d.col && h.row < d.row+d.rs && d.row < h.row+h.rs {
					ok = true
				}
			}
		}
		if !ok {
			without++
		}
	}
	if without == 0 {
		return
	}
	for _, i := range unscoped {
		c.addAt(cells[i].e, "15", "7.5", "a TH cell has no /Scope and "+strconv.Itoa(without)+" data cells of its table are left without a header")
	}
}
