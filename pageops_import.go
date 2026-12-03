package onepdf

import (
	"strconv"

	"recursiveai.org/go/onepdf/device"
)

// copyPage copies one source page into the target and returns its reference. Content, resources and
// annotations come along; the entries a page inherits from the page tree are written into the copy
// (ISO 32000-2 7.7.3.4). The page is not placed in the target's page tree.
func (c *pageopsCopier) copyPage(p *Page, sharedRes map[*Dict]Ref) (Ref, error) {
	nr, err := c.alloc()
	if err != nil {
		return Ref{}, err
	}
	skip := map[string]bool{"Parent": true, "Thumb": true, "B": true, "Annots": true, "StructParents": true}
	d, err := c.dict(p.dict, 0, skip)
	if err != nil {
		return Ref{}, err
	}
	for _, in := range [...]struct {
		key string
		v   Object
	}{{"Resources", p.inhRes}, {"MediaBox", p.inhMedia}, {"CropBox", p.inhCrop}, {"Rotate", p.inhRotate}} {
		if in.v == nil || p.dict.Has(in.key) {
			continue
		}
		if sd, ok := in.v.(*Dict); ok && in.key == "Resources" {
			// A resource dictionary written directly in a page tree node, shared by its pages, stays one object.
			if r, done := sharedRes[sd]; done {
				d.set("Resources", r)
				continue
			}
			cp, err := c.dict(sd, 1, nil)
			if err != nil {
				return Ref{}, err
			}
			r, err := c.dst.AddObject(cp)
			if err != nil {
				return Ref{}, err
			}
			sharedRes[sd] = r
			d.set("Resources", r)
			continue
		}
		y, err := c.value(in.v, 1)
		if err != nil {
			return Ref{}, err
		}
		if y != nil {
			d.set(in.key, y)
		}
	}
	if !d.Has("Type") {
		d.set("Type", Name("Page"))
	}
	if err := c.annotations(p, d, nr); err != nil {
		return Ref{}, err
	}
	if err := c.dst.SetObject(nr.Number, d); err != nil {
		return Ref{}, err
	}
	if n := p.dict.Ref().Number; n > 0 {
		if _, ok := c.pageMap[n]; !ok && !c.share {
			c.pageMap[n] = nr
		}
	}
	return nr, nil
}

// annotations copies the annotations of page p: each page copy gets its own objects, so a page copied
// twice has two sets. A popup that is not in /Annots is copied with its parent's set.
func (c *pageopsCopier) annotations(p *Page, d *Dict, pageRef Ref) error {
	arr, _ := p.dict.Get("Annots").(*Array)
	if arr == nil {
		return nil
	}
	local := map[int]Ref{}
	var items []pageopsItem
	out := &Array{}
	add := func(num int, direct *Dict) error {
		nr, err := c.alloc()
		if err != nil {
			return err
		}
		if num > 0 {
			local[num] = nr
		}
		items = append(items, pageopsItem{num: num, ref: nr, kind: pageopsAnnot, local: local, page: p, pageRef: pageRef, direct: direct})
		out.items = append(out.items, nr)
		return nil
	}
	for i := 0; i < arr.Len(); i++ {
		switch raw := arr.Raw(i).(type) {
		case Ref:
			if _, dup := local[raw.Number]; dup {
				continue
			}
			if c.src == c.dst && raw.Number >= c.mark {
				continue
			}
			ad, ok := c.src.Resolve(raw).(*Dict)
			if !ok {
				continue
			}
			if st, _ := ad.Name("Subtype"); st == "Widget" && !c.fields && !c.share {
				continue // without the form a widget would belong to no field
			}
			if err := add(raw.Number, nil); err != nil {
				return err
			}
		case *Dict:
			if err := add(0, raw); err != nil {
				return err
			}
		}
	}
	// A popup reached only through its parent's /Popup entry is copied with the page instance.
	for _, it := range items {
		var x *Dict
		if it.direct != nil {
			x = it.direct
		} else {
			x, _ = c.src.Resolve(Ref{Number: it.num}).(*Dict)
		}
		if x == nil {
			continue
		}
		if pr, ok := x.Raw("Popup").(Ref); ok {
			if _, in := local[pr.Number]; !in && !(c.src == c.dst && pr.Number >= c.mark) {
				if _, isDict := c.src.Resolve(pr).(*Dict); isDict {
					nr, err := c.alloc()
					if err != nil {
						return err
					}
					local[pr.Number] = nr
					items = append(items, pageopsItem{num: pr.Number, ref: nr, kind: pageopsAnnot, local: local, page: p, pageRef: pageRef})
				}
			}
		}
	}
	c.queue = append(c.queue, items...)
	if len(out.items) > 0 {
		d.set("Annots", out)
	}
	return nil
}

// annotation fills a copied annotation (ISO 32000-2 12.5).
func (c *pageopsCopier) annotation(x *Dict, it pageopsItem) (Object, error) {
	sub, _ := x.Name("Subtype")
	skip := map[string]bool{"P": true, "StructParent": true}
	if sub != "Popup" {
		skip["Parent"] = true
	}
	if sub == "Link" {
		skip["A"] = true
	}
	d, err := c.dict(x, 0, skip)
	if err != nil {
		return nil, err
	}
	if a := x.Dict("A"); a != nil && sub == "Link" {
		ad, err := c.dict(a, 1, nil)
		if err != nil {
			return nil, err
		}
		d.set("A", ad)
	}
	if x.Has("P") {
		d.set("P", it.pageRef)
	}
	if it.num > 0 {
		if _, ok := c.annotInst[it.num]; !ok {
			c.annotInst[it.num] = it.ref
		}
	}
	c.annotPage[it.ref.Number] = it.pageRef
	switch sub {
	case "Link":
		c.fixLink(x, d)
	case "Widget":
		if err := c.widget(x, d, it); err != nil {
			return nil, err
		}
	}
	if it.num > 0 && c.structure && x.Has("StructParent") {
		c.noteAnnotStruct(it.ref, int(x.IntOr("StructParent", -1)))
	}
	return d, nil
}

// widget finishes the copy of a widget annotation: its place in the field tree, a stored appearance
// when the source asks for generated ones, and the fields' own defaults.
func (c *pageopsCopier) widget(x, d *Dict, it pageopsItem) error {
	if it.num > 0 {
		c.widgetInst[it.num] = append(c.widgetInst[it.num], it.ref)
	}
	if c.share {
		// A copy within the document joins its field as one more widget.
		if pr, ok := x.Raw("Parent").(Ref); ok {
			d.set("Parent", pr)
			if pd, _ := c.dst.Resolve(pr).(*Dict); pd != nil {
				if kids := pd.Array("Kids"); kids != nil {
					return kids.Append(it.ref)
				}
			}
			return nil
		}
		c.rootField(x, d, it.ref)
		return nil
	}
	if !c.fields {
		return nil
	}
	if ft := pageopsFieldAttr(x, "FT"); ft == Name("Sig") {
		d.del("V")
	}
	if pr, ok := x.Raw("Parent").(Ref); ok && c.fieldKept[pr.Number] {
		v, err := c.mapRef(pr)
		if err != nil {
			return err
		}
		if v != nil {
			d.set("Parent", v)
		}
	} else if !x.Has("Parent") {
		c.rootField(x, d, it.ref)
	}
	if c.bakeApp {
		ft, _ := pageopsFieldAttr(x, "FT").(Name)
		if ft == "Tx" || ft == "Ch" {
			if err := c.bake(x, d, it); err != nil {
				return err
			}
		}
	}
	return nil
}

// bake stores a generated appearance in the copied widget, because /NeedAppearances belongs to a whole
// document and the target's other fields must not be redrawn (ISO 32000-2 12.7.3.1).
func (c *pageopsCopier) bake(x, d *Dict, it pageopsItem) error {
	r := rectOf(x.Array("Rect"))
	in := newInterp(c.src, c.ctx, nil, &interpConfig{generate: true})
	st, _ := in.widgetAppearance(it.page, x, r)
	if st == nil {
		c.needApp = true
		return nil
	}
	cp, err := c.stream(st)
	if err != nil {
		return err
	}
	ref, err := c.dst.AddObject(cp)
	if err != nil {
		return err
	}
	ap := NewDict()
	ap.set("N", ref)
	d.set("AP", ap)
	return nil
}

// rootField registers a top-level field (a node with no parent, or a widget that is its own field):
// its name is made unique in the target and the source form's defaults are added.
func (c *pageopsCopier) rootField(x, d *Dict, ref Ref) {
	if s, ok := d.Raw("T").(String); ok {
		name := s.Text()
		if c.usedNames[name] {
			for k := 2; ; k++ {
				cand := name + "_" + strconv.Itoa(k)
				if !c.usedNames[cand] {
					c.renamed = append(c.renamed, name+" -> "+cand)
					name = cand
					break
				}
			}
			d.set("T", TextString(name))
		}
		c.usedNames[name] = true
	}
	if c.srcForm != nil {
		for _, key := range [...]string{"DA", "Q"} {
			if !x.Has(key) && c.srcForm.Has(key) {
				if v := c.srcForm.Get(key); v != nil {
					if s, ok := v.(String); ok && key == "DA" && c.drRename != nil {
						v = String(pageopsRenameFonts(string(s), c.drRename))
					}
					d.set(key, v)
				}
			}
		}
	}
	c.rootFields = append(c.rootFields, ref)
}

// field fills a field node that has widgets among the imported pages: only the kids that came along
// stay in /Kids.
func (c *pageopsCopier) field(x *Dict, it pageopsItem) (Object, error) {
	skip := map[string]bool{"Kids": true}
	if pageopsFieldAttr(x, "FT") == Name("Sig") {
		skip["V"] = true
	}
	d, err := c.dict(x, 0, skip)
	if err != nil {
		return nil, err
	}
	if kids := x.Array("Kids"); kids != nil {
		out := &Array{}
		for i := 0; i < kids.Len(); i++ {
			r, ok := kids.Raw(i).(Ref)
			if !ok {
				continue
			}
			if c.fieldKept[r.Number] {
				v, err := c.mapRef(r)
				if err != nil {
					return nil, err
				}
				if v != nil {
					out.items = append(out.items, v)
				}
				continue
			}
			for _, w := range c.widgetInst[r.Number] {
				out.items = append(out.items, w)
			}
		}
		if len(out.items) > 0 {
			d.set("Kids", out)
		}
	}
	if !x.Has("Parent") {
		c.rootField(x, d, it.ref)
	}
	return d, nil
}

// pageopsFieldAttr reads an inheritable field attribute (ISO 32000-2 12.7.4.1) up the parent chain.
func pageopsFieldAttr(d *Dict, key string) Object {
	for hops := 0; d != nil && hops < 64; hops++ {
		if v := d.Get(key); v != nil {
			return v
		}
		d = d.Dict("Parent")
	}
	return nil
}

func rectOf(a *Array) (r device.Rect) {
	if a == nil || a.Len() < 4 {
		return
	}
	x0, y0, x1, y1 := a.Real(0, 0), a.Real(1, 0), a.Real(2, 0), a.Real(3, 0)
	if x0 > x1 {
		x0, x1 = x1, x0
	}
	if y0 > y1 {
		y0, y1 = y1, y0
	}
	return device.Rect{X0: x0, Y0: y0, X1: x1, Y1: y1}
}

// markFields finds the field nodes above the widgets of the pages being imported: only those and the
// widgets are copied, so a field's other widgets never drag their pages along.
func (c *pageopsCopier) markFields(pages []*Page) {
	seen := map[int]bool{}
	for _, p := range pages {
		arr, _ := p.dict.Get("Annots").(*Array)
		if arr == nil {
			continue
		}
		for i := 0; i < arr.Len(); i++ {
			w, _ := arr.Get(i).(*Dict)
			if w == nil {
				continue
			}
			if st, _ := w.Name("Subtype"); st != "Widget" {
				continue
			}
			cur := w
			for hops := 0; hops < 64; hops++ {
				pr, ok := cur.Raw("Parent").(Ref)
				if !ok {
					break
				}
				if seen[pr.Number] {
					break
				}
				seen[pr.Number] = true
				c.fieldKept[pr.Number] = true
				next, _ := c.src.Resolve(pr).(*Dict)
				if next == nil {
					break
				}
				cur = next
			}
		}
	}
}
