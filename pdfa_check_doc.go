package onepdf

import (
	"bytes"
)

func (c *pdfaCheck) refNum(o Object) int {
	if r, ok := o.(Ref); ok {
		return r.Number
	}
	return -1
}

// catalog checks what hangs off the catalog: permissions, actions, forms, intents, metadata, embedded files,
// optional content and, for level A, the structure and language.
func (c *pdfaCheck) catalog() {
	d := c.d
	cat := d.Catalog()
	if cat == nil {
		c.add("6.1.7.1", "catalog", -1, "the file has no catalog")
		return
	}
	cnum := c.refNum(d.trailer.Raw("Root"))
	if p := cat.Dict("Perms"); p != nil {
		for k := range p.All() {
			if k != "UR3" && k != "DocMDP" {
				c.add("6.1.12", "perms", cnum, "the permissions dictionary has /%s: only /UR3 and /DocMDP are allowed", k)
			}
		}
	}
	if p := cat.Dict("Perms"); p != nil {
		if sig := p.Dict("DocMDP"); sig != nil {
			if refs := sig.Array("Reference"); refs != nil {
				for i := 0; i < refs.Len(); i++ {
					if rd, _ := refs.Get(i).(*Dict); rd != nil {
						for _, k := range []string{"DigestLocation", "DigestMethod", "DigestValue"} {
							if rd.Has(k) {
								c.add("6.1.12", "sigreference", cnum, "a signature reference dictionary has /%s next to /DocMDP", k)
							}
						}
					}
				}
			}
		}
	}
	if cat.Has("AA") {
		c.add("6.6.1", "aa", cnum, "the catalog has /AA (additional actions)")
	}
	if v, ok := cat.Get("NeedsRendering").(Bool); ok && bool(v) {
		c.add("6.4.2", "needsrendering", cnum, "the catalog has /NeedsRendering true")
	}
	if af := cat.Dict("AcroForm"); af != nil {
		anum := c.refNum(cat.Raw("AcroForm"))
		if af.BoolOr("NeedAppearances", false) {
			c.add("6.4.1", "needappearances", anum, "the form has /NeedAppearances true")
		}
		if af.Has("XFA") {
			c.add("6.4.2", "xfa", anum, "the form has /XFA")
		}
	}
	if names := cat.Dict("Names"); names != nil && names.Has("JavaScript") {
		c.add("6.5.1", "javascript", c.refNum(cat.Raw("Names")), "the name dictionary has a JavaScript name tree")
	}
	c.outputIntents(cat)
	c.metadata(cat)
	c.optionalContent(cat)
	c.embeddedFiles()
	if c.o.Conformance == PDFAConformanceA {
		c.levelA(cat, cnum)
	}
}

func (c *pdfaCheck) levelA(cat *Dict, cnum int) {
	if !cat.Has("StructTreeRoot") {
		c.add("6.7.3", "tagged", cnum, "level A needs a tagged document: the catalog has no /StructTreeRoot")
	}
	if mi := cat.Dict("MarkInfo"); mi == nil || !mi.BoolOr("Marked", false) {
		c.add("6.7.2", "markinfo", cnum, "level A needs /MarkInfo with /Marked true")
	}
	if l, _ := cat.Text("Lang"); l == "" {
		c.add("6.7.3", "lang", cnum, "level A needs a natural language: the catalog has no /Lang")
	}
}

// outputIntents checks the output intent dictionaries (6.2.3) and records the colour space of the profile.
func (c *pdfaCheck) outputIntents(cat *Dict) {
	arr := cat.Array("OutputIntents")
	if arr == nil {
		return
	}
	var profileRef = -2
	for i := 0; i < arr.Len(); i++ {
		oi, _ := arr.Get(i).(*Dict)
		if oi == nil {
			continue
		}
		onum := c.refNum(arr.Raw(i))
		if s, _ := oi.Name("S"); s != "GTS_PDFA1" {
			continue
		}
		raw := oi.Raw("DestOutputProfile")
		ps, _ := oi.Get("DestOutputProfile").(*Stream)
		if ps == nil {
			continue
		}
		pn := c.refNum(raw)
		if profileRef != -2 && pn != profileRef {
			c.add("6.2.3", "intents", onum, "several output intents name different profiles")
		}
		profileRef = pn
		c.hasIntent = true
		data, _ := ps.Decode()
		h, ok := parseICCHeader(data)
		if !ok {
			c.add("6.2.3", "profile", pn, "the output intent profile is not a valid ICC profile")
			continue
		}
		c.iccHeaderCheck(pn, h, ps.dict, "6.2.3", true)
		switch h.Space {
		case "RGB ":
			c.intent = "RGB"
		case "CMYK":
			c.intent = "CMYK"
		case "GRAY":
			c.intent = "GRAY"
		}
	}
}

// iccHeaderCheck applies 6.2.3 and 6.2.4.2 to a profile header.
func (c *pdfaCheck) iccHeaderCheck(num int, h iccHeader, dict *Dict, clause string, intent bool) {
	if c.seenICC[num] && num > 0 {
		return
	}
	if num > 0 {
		c.seenICC[num] = true
	}
	if h.Major > 4 {
		c.add(clause, "iccversion", num, "the ICC profile is version %d: PDF/A allows up to 4.x", h.Major)
	}
	okClass := h.Class == "prtr" || h.Class == "mntr" || h.Class == "scnr" || h.Class == "spac"
	if intent {
		okClass = h.Class == "prtr" || h.Class == "mntr"
	}
	if !okClass {
		c.add(clause, "iccclass", num, "the ICC profile class %q is not allowed here", h.Class)
	}
	switch h.Space {
	case "RGB ", "CMYK", "GRAY":
	case "Lab ":
		if intent {
			c.add(clause, "iccspace", num, "the ICC profile colour space %q is not RGB, CMYK or GRAY", h.Space)
		}
	default:
		c.add(clause, "iccspace", num, "the ICC profile colour space %q is not allowed", h.Space)
	}
	if dict != nil {
		if n := int(dict.IntOr("N", 0)); h.Channel > 0 && n != h.Channel {
			c.add(clause, "iccn", num, "the profile has %d components but /N is %d", h.Channel, n)
		}
	}
}

// metadata checks the catalog's XMP stream (6.6.2.1, 6.6.4).
func (c *pdfaCheck) metadata(cat *Dict) {
	raw := cat.Raw("Metadata")
	mnum := c.refNum(raw)
	s, _ := cat.Get("Metadata").(*Stream)
	if s == nil {
		c.add("6.6.2.1", "metadata", mnum, "the catalog has no XMP metadata stream")
		return
	}
	if t, _ := s.dict.Name("Type"); t != "Metadata" {
		c.add("6.6.2.1", "metadata", mnum, "the metadata stream lacks /Type /Metadata")
	}
	if st, _ := s.dict.Name("Subtype"); st != "XML" {
		c.add("6.6.2.1", "metadata", mnum, "the metadata stream lacks /Subtype /XML")
	}
	if s.dict.Has("Filter") {
		c.add("6.6.2.1", "metadata", mnum, "the metadata stream has a /Filter")
	}
	x := c.d.XMP()
	if x == nil {
		c.add("6.6.2.1", "metadata", mnum, "the metadata stream cannot be read")
		return
	}
	if !x.WellFormed {
		c.add("6.6.2.1", "metadata", mnum, "the metadata stream is not well-formed XML")
		return
	}
	if x.PDFAPart != c.o.part() || !asciiEqualFold(x.PDFAConformance, c.conformanceLetter()) {
		if x.PDFAPart == 0 {
			c.add("6.6.4", "identification", mnum, "the XMP has no PDF/A identification (pdfaid:part)")
		} else {
			c.add("6.6.4", "identification", mnum, "the XMP claims PDF/A-%d%s, not %s", x.PDFAPart, lowerASCIIByte(x.PDFAConformance), c.o.name())
		}
	}
	c.xmpChecks(x.Raw, mnum)
}

// conformanceLetter is the level letter the XMP states: level U is declared "U", level A "A", level B "B".
func (c *pdfaCheck) conformanceLetter() string { return c.o.Conformance.String() }

var pdfaAFRelationships = map[string]bool{"Source": true, "Data": true, "Alternative": true, "Supplement": true,
	"EncryptedPayload": true, "FormData": true, "Schema": true, "Unspecified": true}

// optionalContent checks the optional content configurations (6.9).
func (c *pdfaCheck) optionalContent(cat *Dict) {
	oc := cat.Dict("OCProperties")
	if oc == nil {
		return
	}
	onum := c.refNum(cat.Raw("OCProperties"))
	var cfgs []*Dict
	if dd := oc.Dict("D"); dd != nil {
		cfgs = append(cfgs, dd)
	}
	if a := oc.Array("Configs"); a != nil {
		for i := 0; i < a.Len(); i++ {
			if cd, _ := a.Get(i).(*Dict); cd != nil {
				cfgs = append(cfgs, cd)
			}
		}
	}
	names := map[string]bool{}
	groups := map[int]bool{}
	if a := oc.Array("OCGs"); a != nil {
		for i := 0; i < a.Len(); i++ {
			if n := c.refNum(a.Raw(i)); n > 0 {
				groups[n] = true
			}
		}
	}
	for _, cf := range cfgs {
		n, ok := cf.Text("Name")
		if !ok || len(n) == 0 {
			c.add("6.9", "ocname", onum, "an optional content configuration has no /Name")
		} else if names[string(n)] {
			c.add("6.9", "ocname", onum, "two optional content configurations are named %q", n.Text())
		}
		names[string(n)] = true
		if cf.Has("AS") {
			c.add("6.9", "ocas", onum, "an optional content configuration has /AS")
		}
		if ord := cf.Array("Order"); ord != nil || len(groups) > 0 {
			in := map[int]bool{}
			c.orderRefs(ord, in)
			for g := range groups {
				if !in[g] {
					c.add("6.9", "ocorder", onum, "the /Order of a configuration does not list the group of object %d", g)
					break
				}
			}
		}
	}
}

// orderRefs collects the groups an /Order array lists, nested arrays included, without recursion.
func (c *pdfaCheck) orderRefs(a *Array, in map[int]bool) {
	stack := []*Array{a}
	for n := 0; len(stack) > 0 && n < 1<<16; n++ {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for i := 0; i < cur.Len(); i++ {
			switch x := cur.Raw(i).(type) {
			case Ref:
				in[x.Number] = true
			case *Array:
				stack = append(stack, x)
			}
		}
	}
}

// pages walks every page.
func (c *pdfaCheck) pages() {
	d := c.d
	for p := range d.Pages() {
		if c.ctx.Err() != nil {
			return
		}
		c.page = p.Index()
		c.pageChecks(p)
	}
	c.page = -1
	// Form XObjects drawn outside pages (appearance streams) are reached through annotations above.
}

func (c *pdfaCheck) pageChecks(p *Page) {
	pn := p.Ref().Number
	pd := p.Dict()
	if pd.Has("AA") {
		c.add("6.6.1", "aa", pn, "the page has /AA (additional actions)")
	}
	for _, b := range []PageBox{MediaBox, CropBox} {
		if !p.HasBox(b) {
			continue
		}
		r := p.Box(b)
		w, h := r.Width(), r.Height()
		if w < 3 || h < 3 || w > 14400 || h > 14400 {
			c.add("6.1.13", "pagebox", pn, "the %s is %g x %g units: PDF/A allows 3 to 14400", b, w, h)
		}
	}
	if g := pd.Dict("Group"); g != nil {
		c.group(g, pn)
	}
	res := p.Resources()
	var data []byte
	for _, s := range p.Contents() {
		b, err := s.Decode()
		if err != nil && len(b) == 0 {
			c.add("6.2.2", "content", pn, "a content stream cannot be decoded: %v", err)
			continue
		}
		data = append(data, b...)
		data = append(data, '\n')
	}
	if res != nil {
		c.resources(res, pn, false)
	}
	c.scanContent(data, res, pn, false)
	c.annotations(p)
}

// group checks a transparency group dictionary: its colour space (6.2.4.3) is recorded as a default for transparency.
func (c *pdfaCheck) group(g *Dict, owner int) {
	if s, _ := g.Name("S"); s == "Transparency" {
		if cs := g.Get("CS"); cs != nil {
			c.pageGroupCS = true
			c.colourSpace(cs, owner, 0)
		}
	}
}

// annotations checks the annotations of a page (6.3, 6.4, 6.5).
func (c *pdfaCheck) annotations(p *Page) {
	arr := p.Dict().Array("Annots")
	if arr == nil {
		return
	}
	for i := 0; i < arr.Len(); i++ {
		ad, _ := arr.Get(i).(*Dict)
		if ad == nil {
			continue
		}
		num := c.refNum(arr.Raw(i))
		c.annotation(ad, num)
	}
}

var pdfaAnnotTypes = map[string]bool{"Text": true, "Link": true, "FreeText": true, "Line": true, "Square": true, "Circle": true,
	"Polygon": true, "PolyLine": true, "Highlight": true, "Underline": true, "Squiggly": true, "StrikeOut": true, "Stamp": true,
	"Caret": true, "Ink": true, "Popup": true, "FileAttachment": true, "Widget": true, "PrinterMark": true, "TrapNet": true, "Watermark": true}

func (c *pdfaCheck) annotation(ad *Dict, num int) {
	st, _ := ad.Name("Subtype")
	if !pdfaAnnotTypes[string(st)] {
		c.add("6.3.1", "type", num, "annotation type /%s is not allowed", st)
	}
	f := int(ad.IntOr("F", 0))
	if st != "Popup" && f&4 == 0 {
		c.add("6.3.2", "print", num, "the annotation lacks the Print flag")
	}
	if f&1 != 0 || f&2 != 0 || f&32 != 0 || f&256 != 0 {
		c.add("6.3.2", "hidden", num, "the annotation has a Hidden, Invisible, NoView or ToggleNoView flag")
	}
	if st == "Widget" && (ad.Has("A") || ad.Has("AA")) {
		c.add("6.4.1", "widgetaction", num, "a widget annotation has /A or /AA")
	}
	if ad.Has("A") && st != "Widget" {
		c.action(ad.Get("A"), num)
	} else if ad.Has("A") {
		c.action(ad.Get("A"), num)
	}
	if aa := ad.Dict("AA"); aa != nil {
		for _, v := range aa.All() {
			c.action(c.d.Resolve(v), num)
		}
	}
	if st == "Link" || st == "Popup" {
		// An appearance is not required, but if present it is checked below.
	}
	ap := ad.Dict("AP")
	zero := false
	if r := ad.Array("Rect"); r != nil && r.Len() == 4 {
		zero = r.Real(0, 0) == r.Real(2, 0) || r.Real(1, 0) == r.Real(3, 0)
	}
	if ap == nil {
		if st != "Popup" && st != "Link" && !zero {
			c.add("6.3.3", "ap", num, "the annotation has no appearance dictionary")
		}
		return
	}
	for k := range ap.All() {
		if k != "N" {
			c.add("6.3.3", "apkeys", num, "the appearance dictionary has /%s: only /N is allowed", k)
		}
	}
	switch n := ap.Get("N").(type) {
	case *Stream:
		c.appearanceStream(n, ap.Raw("N"))
	case *Dict:
		if st != "Widget" {
			c.add("6.3.3", "apn", num, "the normal appearance of a %s annotation is not a stream", st)
		}
		for _, v := range n.All() {
			if s, ok := c.d.Resolve(v).(*Stream); ok {
				c.appearanceStream(s, v)
			}
		}
	case nil:
		if st != "Popup" && st != "Link" && !zero {
			c.add("6.3.3", "ap", num, "the annotation's appearance dictionary has no /N")
		}
	}
	if st == "FileAttachment" {
		c.fileSpec(ad.Get("FS"), c.refNum(ad.Raw("FS")))
	}
}

// appearanceStream checks one appearance form like any form XObject.
func (c *pdfaCheck) appearanceStream(s *Stream, raw Object) {
	c.formXObject(s, c.refNum(raw))
}

// action checks an action dictionary and the chain it leads to (6.5.1).
func (c *pdfaCheck) action(o Object, owner int) {
	seen := map[*Dict]bool{}
	stack := []Object{o}
	for len(stack) > 0 && len(seen) < 1024 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		ad, _ := cur.(*Dict)
		if ad == nil || seen[ad] || c.seenAct[ad] {
			continue
		}
		seen[ad] = true
		c.seenAct[ad] = true
		s, ok := ad.Name("S")
		if !ok {
			continue
		}
		switch s {
		case "GoTo", "GoToR", "GoToE", "Thread", "URI", "SubmitForm":
		case "Named":
			n, _ := ad.Name("N")
			if n != "NextPage" && n != "PrevPage" && n != "FirstPage" && n != "LastPage" {
				c.add("6.5.1", "named", owner, "the named action /%s is not allowed", n)
			}
		default:
			c.add("6.5.1", "action", owner, "the action type /%s is not allowed", s)
		}
		switch nx := ad.Get("Next").(type) {
		case *Dict:
			stack = append(stack, nx)
		case *Array:
			for i := 0; i < nx.Len(); i++ {
				stack = append(stack, nx.Get(i))
			}
		}
	}
}

// fileSpec checks an embedded file specification (6.8).
func (c *pdfaCheck) fileSpec(o Object, num int) {
	fs, _ := o.(*Dict)
	if fs == nil || !fs.Has("EF") {
		return
	}
	if c.o.part() == 2 {
		c.add("6.8", "embedded", num, "an embedded file: PDF/A-2 allows none (PDF/A-3 does)")
		return
	}
	if rel, _ := fs.Name("AFRelationship"); !pdfaAFRelationships[string(rel)] {
		c.add("6.8", "afrelationship", num, "the file specification has no valid /AFRelationship")
	}
	if _, ok := fs.Text("F"); !ok {
		c.add("6.8", "f", num, "the file specification has no /F")
	}
	if _, ok := fs.Text("UF"); !ok {
		c.add("6.8", "uf", num, "the file specification has no /UF")
	}
	if ef := fs.Dict("EF"); ef != nil {
		if s, _ := ef.Get("F").(*Stream); s != nil {
			if st, _ := s.dict.Name("Subtype"); st == "" {
				c.add("6.8", "mime", num, "the embedded file stream has no MIME /Subtype")
			}
		}
	}
}

// associatedFiles collects the objects that some /AF array of a reachable dictionary names. ISO 19005-3 6.8:
// an embedded file is associated with the part of the document it belongs to.
func (c *pdfaCheck) associatedFiles() map[int]bool {
	out := map[int]bool{}
	for n := range c.seenObj {
		o, err := c.d.Object(n)
		if err != nil {
			continue
		}
		var dict *Dict
		switch v := o.(type) {
		case *Dict:
			dict = v
		case *Stream:
			dict = v.dict
		}
		if dict == nil {
			continue
		}
		if af := dict.Array("AF"); af != nil {
			for i := 0; i < af.Len(); i++ {
				if r, ok := af.Raw(i).(Ref); ok {
					out[r.Number] = true
				}
			}
		}
	}
	return out
}

// embeddedFiles looks at the name tree and the /AF array for embedded files.
func (c *pdfaCheck) embeddedFiles() {
	cat := c.d.Catalog()
	if cat == nil {
		return
	}
	names := cat.Dict("Names")
	if names == nil {
		return
	}
	ef := names.Dict("EmbeddedFiles")
	if ef == nil {
		return
	}
	var assoc map[int]bool
	if c.o.part() == 3 {
		assoc = c.associatedFiles()
	}
	stack := []*Dict{ef}
	for n := 0; len(stack) > 0 && n < 1<<16; n++ {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if kids := cur.Array("Kids"); kids != nil {
			for i := 0; i < kids.Len(); i++ {
				if k, _ := kids.Get(i).(*Dict); k != nil {
					stack = append(stack, k)
				}
			}
		}
		if arr := cur.Array("Names"); arr != nil {
			for i := 1; i < arr.Len(); i += 2 {
				num := c.refNum(arr.Raw(i))
				c.fileSpec(arr.Get(i), num)
				if fs, _ := arr.Get(i).(*Dict); assoc != nil && fs != nil && fs.Has("EF") && !assoc[num] {
					c.add("6.8", "af", num, "the embedded file's specification is not listed in any /AF array (ISO 19005-3 6.8)")
				}
			}
		}
	}
}

var _ = bytes.Equal
