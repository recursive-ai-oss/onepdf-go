package onepdf

import (
	"context"
	"math"
	"strconv"
	"time"
)

// uaPrepare makes the repairs the PDF/UA preparation makes.
func (d *Document) uaPrepare(ctx context.Context, o uaConfig) error {
	// The repairs edit element dictionaries directly, so a structure tree read before is out of date.
	defer d.structInvalidate()
	cat := d.Catalog()
	if cat == nil {
		return nil
	}
	p2 := o.Part == uaPart2
	c := newUAChecker(d, o.Part, ctx)
	c.tree = d.structure()
	c.readTree()

	if o.EmbedSubstituteFonts {
		d.EmbedSubstituteFontsContext(ctx) // what it cannot do, the check reports
	} else if !o.LeaveStandardFontsUnembedded {
		cs := d.createState()
		cs.mu.Lock()
		only := map[int]bool{}
		for n := range cs.stdFonts {
			only[n] = true
		}
		cs.mu.Unlock()
		if len(only) > 0 {
			d.uaGiveWidths(only)
			d.embedSubstituteOnly(ctx, only)
		}
	}
	if o.RemoveInvisibleNotdef && !p2 {
		if _, err := d.RemoveNotdefTextContext(ctx); err != nil {
			return err
		}
	}

	// ISO 14289-1 7.1, ISO 14289-2 6.2: /MarkInfo << /Marked true >> for a tagged document.
	if c.tree != nil {
		if mi := cat.Dict("MarkInfo"); mi == nil {
			m := NewDict()
			m.set("Marked", Bool(true))
			if err := cat.Set("MarkInfo", m); err != nil {
				return err
			}
		} else if !mi.BoolOr("Marked", false) {
			if err := mi.Set("Marked", Bool(true)); err != nil {
				return err
			}
		}
	}
	// ISO 14289-1 7.2: /Lang is never guessed.
	if d.Language() == "" && o.Language != "" {
		if err := cat.Set("Lang", String(o.Language)); err != nil {
			return err
		}
	}
	title := d.Info().Title()
	if x := d.XMP(); title == "" && x != nil {
		title = x.Title
	}
	if title != "" {
		vp := cat.Dict("ViewerPreferences")
		if vp == nil {
			if err := cat.Set("ViewerPreferences", NewDict()); err != nil {
				return err
			}
			vp = cat.Dict("ViewerPreferences")
		}
		if !vp.BoolOr("DisplayDocTitle", false) {
			if err := vp.Set("DisplayDocTitle", Bool(true)); err != nil {
				return err
			}
		}
	}
	if err := d.uaPrepareXMP(o); err != nil {
		return err
	}
	if err := c.prepareOptionalContent(cat); err != nil {
		return err
	}
	if err := c.preparePages(); err != nil {
		return err
	}
	if err := c.prepareTables(); err != nil {
		return err
	}
	if p2 {
		return c.preparePart2()
	}
	return nil
}

func (d *Document) embedSubstituteOnly(ctx context.Context, only map[int]bool) {
	d.EmbedSubstituteFontsContext(ctx, substituteOpt(func(cfg *substituteConfig) { cfg.only = only }))
}

// uaPrepareXMP writes the identification and title. A packet that already claims what is asked is kept;
// otherwise the existing packet is updated, or a new one is built from the information dictionary.
func (d *Document) uaPrepareXMP(o uaConfig) error {
	want := int(o.Part)
	x := d.XMP()
	info := d.Info()
	infoTitle := info.Title()
	if x != nil && x.WellFormed && x.PDFUAPart == want && (want != 2 || x.PDFUARevision == 2024) && uaHasText(x.Title) {
		if x.PDFAPart == 0 {
			return nil
		}
		// A PDF/A file must also declare the pdfuaid schema (ISO 19005-2 6.6.2.3.1).
		if p, err := ParseXMPPacket(x.Raw); err == nil && xmpDeclaresPDFUA(p) {
			return nil
		}
	}
	var pkt *XMPPacket
	if x != nil && x.WellFormed {
		if p, err := ParseXMPPacket(x.Raw); err == nil {
			pkt = p
		}
	}
	if pkt == nil {
		pkt = NewXMPPacket()
		xmpFromInfo(pkt, info)
	}
	if infoTitle != "" && !(pkt.Has(XMPNSDublinCore, "title") && x != nil && uaHasText(x.Title)) {
		pkt.Set(XMPNSDublinCore, "title", XMPLangAlt("x-default", infoTitle))
	}
	pkt.Set(XMPNSPDFUA, "part", XMPText(strconv.Itoa(want)))
	if want == 2 {
		pkt.Set(XMPNSPDFUA, "rev", XMPText("2024"))
	} else {
		pkt.Remove(XMPNSPDFUA, "rev")
	}
	pdfaDeclareUA(pkt)
	return d.SetXMP(pkt.Bytes())
}

// xmpFromInfo copies the information dictionary into the packet's standard properties.
func xmpFromInfo(p *XMPPacket, i *Info) {
	if i == nil {
		return
	}
	if v := i.Title(); v != "" {
		p.Set(XMPNSDublinCore, "title", XMPLangAlt("x-default", v))
	}
	if v := i.Author(); v != "" {
		p.Set(XMPNSDublinCore, "creator", XMPSeq(v))
	}
	if v := i.Subject(); v != "" {
		p.Set(XMPNSDublinCore, "description", XMPLangAlt("x-default", v))
	}
	if v := i.Keywords(); v != "" {
		p.Set(XMPNSPDF, "Keywords", XMPText(v))
	}
	if v := i.Producer(); v != "" {
		p.Set(XMPNSPDF, "Producer", XMPText(v))
	}
	if v := i.Creator(); v != "" {
		p.Set(XMPNSBasic, "CreatorTool", XMPText(v))
	}
	if t, ok := i.CreationDate(); ok {
		p.Set(XMPNSBasic, "CreateDate", XMPText(t.UTC().Format(time.RFC3339)))
	}
	if t, ok := i.ModDate(); ok {
		p.Set(XMPNSBasic, "ModifyDate", XMPText(t.UTC().Format(time.RFC3339)))
	}
}

func (c *uaChecker) prepareOptionalContent(cat *Dict) error {
	oc := cat.Dict("OCProperties")
	if oc == nil {
		return nil
	}
	fix := func(cfg *Dict, name string) error {
		if cfg == nil {
			return nil
		}
		if s, _ := textOf(cfg.Get("Name")); !uaHasText(s) {
			if err := cfg.Set("Name", String(name)); err != nil {
				return err
			}
		}
		if c.part == uaPart1 && cfg.Has("AS") {
			return cfg.Delete("AS")
		}
		return nil
	}
	if err := fix(oc.Dict("D"), "Default"); err != nil {
		return err
	}
	if arr := oc.Array("Configs"); arr != nil {
		for i := 0; i < arr.Len() && i < 1<<12; i++ {
			cfg, _ := arr.Get(i).(*Dict)
			if err := fix(cfg, "Configuration "+strconv.Itoa(i+1)); err != nil {
				return err
			}
		}
	}
	return nil
}

// preparePages sets /Tabs /S on pages with annotations (ISO 14289-1 7.18.3) and /Contents on links (7.18.5).
func (c *uaChecker) preparePages() error {
	for p := range c.d.Pages() {
		if err := c.ctx.Err(); err != nil {
			return err
		}
		any := false
		for _, a := range p.Annotations() {
			switch a.Subtype {
			case "Popup", "TrapNet", "PrinterMark":
				continue
			}
			any = true
			if a.Subtype != "Link" || uaHasText(a.Contents) {
				continue
			}
			text := ""
			if owner := c.objOwner[nodeID(a.Dict)]; owner != nil {
				if uaHasText(owner.Alt) {
					text = owner.Alt
				} else if uaHasText(owner.ActualText) {
					text = owner.ActualText
				}
			}
			if text == "" {
				text = a.URI
			}
			if text != "" {
				if err := a.Dict.Set("Contents", TextString(text)); err != nil {
					return err
				}
			}
		}
		if any {
			tabs, _ := p.dict.Name("Tabs")
			ok := tabs == "S" || (c.part == uaPart2 && (tabs == "A" || tabs == "W"))
			if !ok {
				if err := p.dict.Set("Tabs", Name("S")); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// prepareTables gives a /Scope to header cells of a table that is in breach, where the row makes the answer
// plain: a row made only of TH cells heads columns, and the first cell of a row that also has TD cells heads its row.
func (c *uaChecker) prepareTables() error {
	if c.part == uaPart2 || c.tree == nil {
		return nil
	}
	for _, e := range c.nodes {
		if c.stdType(e) != "Table" {
			continue
		}
		var rows [][]*structElem
		for _, k := range uaElemKids(e) {
			switch c.stdType(k) {
			case "TR":
				rows = append(rows, uaElemKids(k))
			case "THead", "TBody", "TFoot":
				for _, r := range uaElemKids(k) {
					if c.stdType(r) == "TR" {
						rows = append(rows, uaElemKids(r))
					}
				}
			}
		}
		cells, regular := c.placeCells(rows)
		if !regular {
			continue
		}
		probe := newUAChecker(c.d, c.part, c.ctx)
		probe.tree = c.tree
		probe.checkHeaders(e, cells)
		if len(probe.out) == 0 {
			continue
		}
		onlyTH := map[int]bool{}
		for r := range rows {
			onlyTH[r] = true
		}
		for _, ce := range cells {
			if !ce.header {
				onlyTH[ce.row] = false
			}
		}
		for _, ce := range cells {
			if !ce.header || ce.scope != "" {
				continue
			}
			scope := ""
			switch {
			case onlyTH[ce.row]:
				scope = "Column"
			case ce.col == 0:
				scope = "Row"
			}
			if scope != "" {
				if err := setTableAttribute(ce.e.Dict, "Scope", Name(scope)); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// setTableAttribute puts key into the element's attribute dictionary owned by Table, creating it.
func setTableAttribute(e *Dict, key string, v Object) error {
	switch a := e.Get("A").(type) {
	case *Dict:
		if o, _ := a.Name("O"); o == "Table" {
			return a.Set(key, v)
		}
		arr := NewArray(a)
		nd := NewDict()
		nd.set("O", Name("Table"))
		nd.set(key, v)
		arr.push(nd)
		return e.Set("A", arr)
	case *Array:
		for i := 0; i < a.Len(); i++ {
			if dd, ok := a.Get(i).(*Dict); ok {
				if o, _ := dd.Name("O"); o == "Table" {
					return dd.Set(key, v)
				}
			}
		}
		nd := NewDict()
		nd.set("O", Name("Table"))
		nd.set(key, v)
		return a.Append(nd)
	}
	nd := NewDict()
	nd.set("O", Name("Table"))
	nd.set(key, v)
	return e.Set("A", nd)
}

// preparePart2 adds the structure namespaces, turns Note into FENote and fills /Ref of TOCI elements
// (ISO 14289-2 8.2.4, ISO 32000-2 14.8.4.4.2, ISO 14289-2 8.2.5.8).
func (c *uaChecker) preparePart2() error {
	if c.tree == nil {
		return nil
	}
	d := c.d
	root := c.tree.Root
	nsRef := map[string]Ref{}
	var list *Array
	if a := root.Array("Namespaces"); a != nil {
		list = a
		for i := 0; i < a.Len(); i++ {
			if nd, ok := a.Get(i).(*Dict); ok {
				if s, ok := nd.Text("NS"); ok {
					if r := a.Raw(i); r != nil {
						if rr, ok := r.(Ref); ok {
							nsRef[s.Text()] = rr
						}
					}
				}
			}
		}
	}
	made := false
	ns := func(uri string) (Ref, error) {
		if r, ok := nsRef[uri]; ok {
			return r, nil
		}
		nd := NewDict()
		nd.set("Type", Name("Namespace"))
		nd.set("NS", String(uri))
		r, err := d.AddObject(nd)
		if err != nil {
			return Ref{}, err
		}
		nsRef[uri] = r
		made = true
		if list == nil {
			list = NewArray()
		}
		list.push(r)
		return r, nil
	}
	for _, e := range c.nodes {
		if e.Type == "Note" {
			if err := e.Dict.Set("S", Name("FENote")); err != nil {
				return err
			}
			e.Type = "FENote"
		}
		if cur := c.elemNS(e); cur == uaNSPDF2 || cur == uaNSPDF17 || cur == uaNSMathML {
			continue
		}
		var uri string
		switch {
		case uaLegacyTypes[e.Type]:
			uri = uaNSPDF17
		case uaPDF2Types[e.Type] || uaHeadingLevel(e.Type) > 0:
			uri = uaNSPDF2
		default:
			continue
		}
		r, err := ns(uri)
		if err != nil {
			return err
		}
		if err := e.Dict.Set("NS", r); err != nil {
			return err
		}
	}
	if made {
		if root.Array("Namespaces") == nil {
			if err := root.Set("Namespaces", list); err != nil {
				return err
			}
		} else {
			// list is the array already in the tree; Append bypassed the editor, so write it back.
			if err := root.Set("Namespaces", cloneArrayForPut(list)); err != nil {
				return err
			}
		}
	}
	// TOCI /Ref from the structure destination of the link inside the entry.
	for _, e := range c.nodes {
		if e.Type != "TOCI" || e.Dict.Has("Ref") {
			continue
		}
		if target := c.tociTarget(e); target != nil {
			if err := e.Dict.Set("Ref", NewArray(target.Ref())); err != nil {
				return err
			}
		}
	}
	return c.outlineStructDests()
}

// outlineStructDests turns the destination of each outline item that names a structure element (/SE) into a
// structure destination, whose first item is that element (ISO 32000-2 12.3.2.3; ISO 14289-2 8.8). The page
// position stays the old destination's.
func (c *uaChecker) outlineStructDests() error {
	first := c.d.Catalog().Dict("Outlines")
	if first == nil {
		return nil
	}
	seen := map[any]bool{}
	stack := []*Dict{first.Dict("First")}
	for len(stack) > 0 && len(seen) < 1<<16 {
		it := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for it != nil && !seen[nodeID(it)] && len(seen) < 1<<16 {
			seen[nodeID(it)] = true
			if se := it.Dict("SE"); se != nil && isStructElem(se) {
				if old := it.Array("Dest"); old != nil {
					if _, page := old.Get(0).(*Dict); page {
						if err := it.Set("Dest", NewArray(se.Ref(), Name("XYZ"), old.Get(1+1), old.Get(1+2), old.Get(1+3))); err != nil {
							return err
						}
					}
				}
			}
			if ch := it.Dict("First"); ch != nil {
				stack = append(stack, ch)
			}
			it = it.Dict("Next")
		}
	}
	return nil
}

func cloneArrayForPut(a *Array) *Array {
	out := NewArray()
	for i := 0; i < a.Len(); i++ {
		out.push(a.Raw(i))
	}
	return out
}

// tociTarget finds the first link annotation below a TOCI element and returns the structure element its
// destination names, or nil.
func (c *uaChecker) tociTarget(e *structElem) *Dict {
	stack := []*structElem{e}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for _, k := range cur.Children {
			switch k.Kind {
			case structKindObject:
				if k.Object != nil {
					if t := c.linkStructTarget(k.Object); t != nil {
						return t
					}
				}
			case structKindElement:
				if k.Elem != nil {
					stack = append(stack, k.Elem)
				}
			}
		}
	}
	return nil
}

func (c *uaChecker) linkStructTarget(link *Dict) *Dict {
	var dest Object
	if link.Has("Dest") {
		dest = link.Get("Dest")
	} else {
		act := link.Dict("A")
		for hops := 0; act != nil && hops < 32; hops++ {
			if s, _ := act.Name("S"); s == "GoTo" {
				if act.Has("SD") {
					dest = act.Get("SD")
				} else {
					dest = act.Get("D")
				}
				break
			}
			act = act.Dict("Next")
		}
	}
	for hops := 0; hops < 4 && dest != nil; hops++ {
		switch v := dest.(type) {
		case *Array:
			if first, ok := v.Get(0).(*Dict); ok && isStructElem(first) {
				return first
			}
			return nil
		case *Dict:
			if v.Has("SD") {
				dest = v.Get("SD")
			} else {
				dest = v.Get("D")
			}
		case Name:
			dest = c.namedDest(string(v))
		case String:
			dest = c.namedDest(string(v))
		default:
			return nil
		}
	}
	return nil
}

// uaAdobeExtension adds the Adobe extension entry that defines AES-256 for PDF 1.7 readers (ADBE level 8).
func (d *Document) uaAdobeExtension() error {
	cat := d.Catalog()
	if cat == nil {
		return nil
	}
	ext := cat.Dict("Extensions")
	if ext == nil {
		ext = NewDict()
		if err := cat.Set("Extensions", ext); err != nil {
			return err
		}
		ext = cat.Dict("Extensions")
	}
	if adbe := ext.Dict("ADBE"); adbe != nil && adbe.IntOr("ExtensionLevel", 0) >= 8 {
		return nil
	}
	a := NewDict()
	a.set("BaseVersion", Name("1.7"))
	a.set("ExtensionLevel", Int(8))
	return ext.Set("ADBE", a)
}

// uaKeepsAES256 reports whether the document is encrypted with AES-256, which a save keeps.
func (d *Document) uaKeepsAES256() bool {
	info, ok := d.Encryption()
	return ok && info.Cipher == CipherAES256
}

// uaGiveWidths writes /FirstChar, /LastChar and /Widths into standard fonts that have none, from the standard
// metrics, so the program embedded next agrees with the font dictionary (ISO 14289-1 7.21.5).
func (d *Document) uaGiveWidths(only map[int]bool) {
	nums := make([]int, 0, len(only))
	for n := range only {
		nums = append(nums, n)
	}
	for i := 1; i < len(nums); i++ {
		for j := i; j > 0 && nums[j] < nums[j-1]; j-- {
			nums[j], nums[j-1] = nums[j-1], nums[j]
		}
	}
	for _, n := range nums {
		o, err := d.Object(n)
		fd, _ := o.(*Dict)
		if err != nil || fd == nil || fd.Has("Widths") || fd.Has("FontFile") || fd.Has("FontDescriptor") && fd.Dict("FontDescriptor").Has("FontFile2") {
			continue
		}
		if st, _ := fd.Name("Subtype"); st == "Type0" || loadTextFont == nil {
			continue
		}
		tf, err := loadTextFont(d, fd)
		if err != nil || tf == nil {
			continue
		}
		w := NewArray()
		for code := 32; code <= 255; code++ {
			w0, _ := tf.advance(uint32(code))
			if v := math.Round(w0*1000*100) / 100; v == math.Trunc(v) {
				w.push(Int(int64(v)))
			} else {
				w.push(Real(v))
			}
		}
		fd.Set("FirstChar", Int(32))
		fd.Set("LastChar", Int(255))
		fd.Set("Widths", w)
	}
}
