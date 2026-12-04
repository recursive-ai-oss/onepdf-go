package onepdf

import (
	"strconv"

	"recursiveai.org/go/onepdf/internal/lex"
)

// checkPages walks every page: marked content, annotations, fonts and the streams a save would need.
func (c *uaChecker) checkPages() {
	d := c.d
	fonts := map[any]bool{}
	forms := map[any]bool{}
	for p := range d.Pages() {
		if c.cancelled() {
			return
		}
		c.checkPageContent(p)
		c.checkAnnotations(p)
		c.checkResources(p, p.Resources(), fonts, forms)
	}
	if c.part == uaPart1 {
		c.checkNotdef()
	}
}

// lossClause is the clause of a finding about content a save would lose: fonts under the font clause, the rest
// under tagging (ISO 14289-1 7.21.4.1, 7.1).
func (c *uaChecker) lossClause(font bool) (string, string) {
	if font {
		return "31", c.cl("7.21.4.1", "8.4.5.5.1")
	}
	return "01", c.cl("7.1", "8.2.2")
}

// streamLoss reports a stream that cannot be read, decrypted or decoded.
func (c *uaChecker) streamLoss(s *Stream, what string, font bool, page int) bool {
	if _, err := s.Decode(); err != nil {
		cp, cl := c.lossClause(font)
		c.add(cp, cl, what+" cannot be read: "+err.Error(), s.Ref().Number, page)
		return true
	}
	return false
}

// uaMCEntry is one open marked-content sequence.
type uaMCEntry struct {
	artifact bool
	tagged   bool
}

const uaMaxMCDepth = 1 << 12

var uaPaintOps = map[string]bool{
	"S": true, "s": true, "f": true, "F": true, "f*": true, "B": true, "B*": true, "b": true, "b*": true,
	"sh": true, "Do": true, "Tj": true, "TJ": true, "'": true, "\"": true,
}

// checkPageContent reads the page's content once: every painted mark is inside tagged content or an artifact,
// tagged content is not nested in an artifact, and every /MCID is referenced by the tree.
func (c *uaChecker) checkPageContent(p *Page) {
	d := c.d
	var data []byte
	lost := false
	for i, s := range p.Contents() {
		b, err := s.Decode()
		if err != nil {
			cp, cl := c.lossClause(false)
			c.add(cp, cl, "a content stream of the page cannot be read: "+err.Error(), s.Ref().Number, p.index)
			lost = true
		}
		if i > 0 {
			data = append(data, '\n')
		}
		data = append(data, b...)
	}
	if lost && len(data) == 0 {
		return
	}
	res := p.Resources()
	ps := newParser(data, d, d.newest)
	defer ps.release()
	var stack []uaMCEntry
	artifacts, tagged, over := 0, 0, 0
	mcids := map[int]bool{}
	untagged, nested := false, false
	var ops []Object
	maxOps := d.limits.MaxOperators
	if maxOps <= 0 {
		maxOps = 1 << 30
	}
	clause := c.cl("7.1", "8.2.2")
	for n := 0; n < maxOps; {
		obj, kw, err := ps.next()
		if err != nil {
			break
		}
		if kw == "" {
			if len(ops) >= 4 {
				ops = append(ops[:0], ops[len(ops)-2:]...)
			}
			ops = append(ops, obj)
			continue
		}
		n++
		switch kw {
		case "BMC", "BDC":
			e := uaMCEntry{}
			if len(ops) > 0 {
				tag := ""
				var props *Dict
				if kw == "BMC" {
					if nm, ok := ops[len(ops)-1].(Name); ok {
						tag = string(nm)
					}
				} else if len(ops) >= 2 {
					if nm, ok := ops[len(ops)-2].(Name); ok {
						tag = string(nm)
					}
					switch v := ops[len(ops)-1].(type) {
					case *Dict:
						props = v
					case Name:
						props = res.Dict("Properties").Dict(string(v))
					}
				}
				e.artifact = tag == "Artifact"
				if props != nil && props.Has("MCID") && !e.artifact {
					e.tagged = true
					mcids[int(props.IntOr("MCID", -1))] = true
					if artifacts > 0 && !nested {
						nested = true
						c.add("01", clause, "tagged content is nested inside an artifact on this page", p.dict.Ref().Number, p.index)
					}
				}
			}
			if len(stack) >= uaMaxMCDepth {
				over++
			} else {
				stack = append(stack, e)
				if e.artifact {
					artifacts++
				}
				if e.tagged {
					tagged++
				}
			}
		case "EMC":
			if over > 0 {
				over--
			} else if len(stack) > 0 {
				e := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				if e.artifact {
					artifacts--
				}
				if e.tagged {
					tagged--
				}
			}
		case "BI":
			if artifacts == 0 && tagged == 0 && !untagged {
				untagged = true
				c.add("01", clause, "content on this page is neither tagged nor marked as an artifact", p.dict.Ref().Number, p.index)
			}
			lx := &ps.lx
			for {
				t := lx.Next()
				if t.Kind == lex.EOF || (t.Kind == lex.Keyword && string(t.Bytes) == "ID") {
					break
				}
			}
			if k := findEI(lx.Buf(), lx.Pos()); k >= 0 {
				lx.SetPos(k + 2)
			} else {
				lx.SetPos(len(lx.Buf()))
			}
		default:
			if uaPaintOps[kw] && artifacts == 0 && tagged == 0 && !untagged {
				untagged = true
				c.add("01", clause, "content on this page is neither tagged nor marked as an artifact", p.dict.Ref().Number, p.index)
			}
		}
		ops = ops[:0]
	}
	for _, m := range uaSortedInts(mcids) {
		if !c.refs[[2]int{p.index, m}] && !c.refs[[2]int{-1, m}] {
			c.add("01", clause, "marked content /MCID "+strconv.Itoa(m)+" is not referenced by the structure tree", p.dict.Ref().Number, p.index)
		}
	}
	if len(mcids) > 0 && !p.dict.Has("StructParents") {
		c.add("01", clause, "a page with tagged content has no /StructParents", p.dict.Ref().Number, p.index)
	}
}

func uaSortedInts(m map[int]bool) []int {
	out := make([]int, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// checkAnnotations covers ISO 14289-1 7.18: links, widgets and the other annotations in the tree, with the
// text a reader needs, and the tab order.
func (c *uaChecker) checkAnnotations(p *Page) {
	any := false
	for _, a := range p.Annotations() {
		switch a.Subtype {
		case "Popup", "TrapNet", "PrinterMark":
			continue
		}
		any = true
		owner := c.objOwner[nodeID(a.Dict)]
		ot := ""
		if owner != nil {
			ot = c.stdType(owner)
		}
		num := a.Dict.Ref().Number
		if !a.Dict.Has("StructParent") {
			c.add("28", c.cl("7.18.1", "8.9.2.1"), "an annotation has no /StructParent", num, p.index)
		}
		switch a.Subtype {
		case "Link":
			clause := c.cl("7.18.5", "8.9.2.2")
			if owner == nil || (ot != "Link" && !(c.part == uaPart2 && ot == "Reference")) {
				c.add("28", clause, "a link annotation is not inside a Link structure element", num, p.index)
			}
			if c.part == uaPart1 && !uaHasText(a.Contents) && !(owner != nil && (uaHasText(owner.Alt) || uaHasText(owner.ActualText))) {
				c.add("28", clause, "a link annotation has no /Contents", num, p.index)
			}
		case "Widget":
			if owner == nil || ot != "Form" {
				c.add("28", c.cl("7.18.4", "8.9.2.1"), "a widget annotation is not inside a Form structure element", num, p.index)
			}
			if !c.hasTU(a.Dict) {
				c.add("28", c.cl("7.18.1", "8.9.2.1"), "a form field has no /TU description", num, p.index)
			}
		default:
			if owner == nil {
				c.add("28", c.cl("7.18.1", "8.9.2.1"), "a "+a.Subtype+" annotation is not in the structure tree", num, p.index)
			}
			if !uaHasText(a.Contents) {
				c.add("28", c.cl("7.18.1", "8.9.2.1"), "a "+a.Subtype+" annotation has no /Contents", num, p.index)
			}
		}
	}
	if any {
		tabs, _ := p.dict.Name("Tabs")
		ok := tabs == "S"
		if c.part == uaPart2 {
			ok = tabs == "S" || tabs == "A" || tabs == "W"
		}
		if !ok {
			c.add("28", c.cl("7.18.3", "8.9.3.3"), "a page with annotations does not have /Tabs /S", p.dict.Ref().Number, p.index)
		}
	}
}

// hasTU looks for a /TU on the field or an ancestor field (ISO 32000-2 12.7.4.3).
func (c *uaChecker) hasTU(w *Dict) bool {
	for hops := 0; w != nil && hops < 32; hops++ {
		if s, ok := textOf(w.Get("TU")); ok && uaHasText(s) {
			return true
		}
		w = w.Dict("Parent")
	}
	return false
}

// checkResources checks the fonts of a resource dictionary and of the form XObjects it reaches.
func (c *uaChecker) checkResources(p *Page, res *Dict, fonts, forms map[any]bool) {
	type item struct {
		res   *Dict
		depth int
	}
	stack := []item{{res, 0}}
	for len(stack) > 0 {
		it := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if it.res == nil {
			continue
		}
		if fd := it.res.Dict("Font"); fd != nil {
			for _, k := range fd.Keys() {
				f, ok := fd.Get(k).(*Dict)
				if !ok || fonts[nodeID(f)] {
					continue
				}
				fonts[nodeID(f)] = true
				c.checkFont(f, p.index)
			}
		}
		if xo := it.res.Dict("XObject"); xo != nil && it.depth < 32 {
			for _, k := range xo.Keys() {
				s, ok := xo.Get(k).(*Stream)
				if !ok || forms[nodeID(s.dict)] {
					continue
				}
				if st, _ := s.dict.Name("Subtype"); st != "Form" {
					continue
				}
				forms[nodeID(s.dict)] = true
				c.streamLoss(s, "a form XObject", false, p.index)
				stack = append(stack, item{s.dict.Dict("Resources"), it.depth + 1})
			}
		}
	}
}

var uaCJKOrderings = uaSet("Japan1", "GB1", "CNS1", "Korea1", "KR")

// checkFont: an embedded program (7.21.4.1) and a Unicode mapping (7.21.7).
func (c *uaChecker) checkFont(f *Dict, page int) {
	st, _ := f.Name("Subtype")
	if st == "Type3" {
		return
	}
	num := f.Ref().Number
	base, _ := f.Name("BaseFont")
	name := string(base)
	desc := f.Dict("FontDescriptor")
	cid := (*Dict)(nil)
	if st == "Type0" {
		if arr := f.Array("DescendantFonts"); arr != nil {
			cid, _ = arr.Get(0).(*Dict)
		}
		desc = cid.Dict("FontDescriptor")
	}
	embedded, lost := false, false
	for _, key := range []string{"FontFile", "FontFile2", "FontFile3"} {
		if desc == nil || !desc.Has(key) {
			continue
		}
		s := desc.Stream(key)
		if s == nil {
			cp, cl := c.lossClause(true)
			c.add(cp, cl, "the font program /"+key+" of "+name+" leads to no stream", desc.Ref().Number, page)
			lost = true
			continue
		}
		embedded = true
		if c.streamLoss(s, "the font program of "+name, true, page) {
			lost = true
		}
	}
	if !embedded && !lost {
		c.add("31", c.cl("7.21.4.1", "8.4.5.5.1"), "the font "+name+" is not embedded", num, page)
	}
	// Unicode: a ToUnicode map, or an encoding that determines it.
	if f.Has("ToUnicode") {
		return
	}
	ok := true
	switch enc := f.Get("Encoding").(type) {
	case Name:
		if st == "Type0" {
			if string(enc) != "Identity-H" && string(enc) != "Identity-V" {
				o, _ := cid.Dict("CIDSystemInfo").Text("Ordering")
				ok = uaCJKOrderings[o.Text()]
			} else {
				ok = false
			}
		}
	case *Dict:
		ok = !enc.Has("Differences") && st != "Type0"
	case nil:
		if st == "Type0" {
			ok = false
		}
	}
	if !ok {
		c.add("31", c.cl("7.21.7", "8.4.5.6"), "the font "+name+" has no /ToUnicode map and its encoding does not determine Unicode", num, page)
	}
}

// checkNotdef: a text operator that selects a code the embedded font draws as .notdef, drawn or not
// (ISO 14289-1 7.21.8). One finding per font and page lists the codes.
func (c *uaChecker) checkNotdef() {
	runs, err := c.d.FindNotdefTextContext(c.ctx)
	if err != nil && c.err == nil && c.ctx.Err() != nil {
		c.err = err
		return
	}
	type key struct {
		font any
		page int
	}
	type agg struct {
		first *NotdefRun
		codes []int
		seen  map[int]bool
	}
	order := []key{}
	m := map[key]*agg{}
	for i := range runs {
		r := &runs[i]
		k := key{nodeID(r.Font), r.Page}
		a := m[k]
		if a == nil {
			a = &agg{first: r, seen: map[int]bool{}}
			m[k] = a
			order = append(order, k)
		}
		for _, code := range r.Codes {
			if !a.seen[code] && len(a.codes) < 16 {
				a.seen[code] = true
				a.codes = append(a.codes, code)
			}
		}
	}
	for _, k := range order {
		a := m[k]
		codes := ""
		for i, code := range a.codes {
			if i > 0 {
				codes += ", "
			}
			codes += strconv.Itoa(code)
		}
		c.add("31", "7.21.8", "text of the font "+a.first.FontName+" selects codes with no glyph (.notdef): "+codes, a.first.Font.Ref().Number, k.page)
	}
}
