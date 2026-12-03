package onepdf

import "time"

// annotations removes the annotations PDF/A forbids: unknown and 3D, Sound, Screen and Movie types, and the
// ones flagged Hidden, Invisible, NoView or ToggleNoView (6.3.1, 6.3.2). A removed widget leaves its form
// field with it. It returns how many were removed.
func (cv *converter) annotations() (int, error) {
	d := cv.d
	removed := 0
	gone := map[int]bool{} // object numbers of removed annotations
	goneD := map[*Dict]bool{}
	for p := range d.Pages() {
		if err := cv.ctx.Err(); err != nil {
			return removed, err
		}
		arr := p.Dict().Array("Annots")
		if arr == nil {
			continue
		}
		for i := arr.Len() - 1; i >= 0; i-- {
			ad, _ := arr.Get(i).(*Dict)
			if ad == nil {
				continue
			}
			st, _ := ad.Name("Subtype")
			f := int(ad.Int("F", 0))
			bad := !pdfaAnnotTypes[string(st)] || f&(1|2|32|256) != 0
			// An attachment annotation carries an embedded file: part 2 has no place for it.
			if st == "FileAttachment" && cv.cfg.opts.part() == 2 {
				bad = true
			}
			if !bad {
				continue
			}
			if r, ok := arr.Raw(i).(Ref); ok {
				gone[r.Number] = true
			}
			goneD[ad] = true
			if err := arr.RemoveAt(i); err != nil {
				return removed, err
			}
			removed++
		}
	}
	if removed > 0 {
		cv.dropFields(gone, goneD)
	}
	return removed, nil
}

// dropFields removes from the AcroForm field tree the widgets (and the fields left empty) that were removed.
func (cv *converter) dropFields(gone map[int]bool, goneD map[*Dict]bool) {
	af := cv.d.Catalog().Dict("AcroForm")
	if af == nil {
		return
	}
	isGone := func(a *Array, i int) bool {
		if r, ok := a.Raw(i).(Ref); ok && gone[r.Number] {
			return true
		}
		if dd, ok := a.Get(i).(*Dict); ok && goneD[dd] {
			return true
		}
		return false
	}
	// Post-order over the tree with an explicit stack: children are cleaned before their parent is judged.
	type fr struct {
		kids *Array
		i    int
		self *Dict
	}
	top := af.Array("Fields")
	if top == nil {
		return
	}
	seen := map[*Dict]bool{}
	var walk func(a *Array)
	walk = func(a *Array) {
		stack := []fr{{kids: a, i: a.Len() - 1}}
		for len(stack) > 0 {
			f := &stack[len(stack)-1]
			if f.i < 0 {
				stack = stack[:len(stack)-1]
				if len(stack) > 0 {
					parent := &stack[len(stack)-1]
					if f.self != nil && f.self.Array("Kids") != nil && f.self.Array("Kids").Len() == 0 {
						parent.kids.RemoveAt(parent.i + 1)
					}
				}
				continue
			}
			i := f.i
			f.i--
			if isGone(f.kids, i) {
				f.kids.RemoveAt(i)
				continue
			}
			kd, _ := f.kids.Get(i).(*Dict)
			if kd == nil || seen[kd] || len(stack) > 64 {
				continue
			}
			seen[kd] = true
			if ka := kd.Array("Kids"); ka != nil {
				stack = append(stack, fr{kids: ka, i: ka.Len() - 1, self: kd})
			}
		}
	}
	walk(top)
}

// dropUndrawable removes annotations that still have no normal appearance after the generators ran (6.3.3).
func (cv *converter) dropUndrawable() error {
	d := cv.d
	n := 0
	gone := map[int]bool{}
	goneD := map[*Dict]bool{}
	for p := range d.Pages() {
		arr := p.Dict().Array("Annots")
		if arr == nil {
			continue
		}
		for i := arr.Len() - 1; i >= 0; i-- {
			ad, _ := arr.Get(i).(*Dict)
			if ad == nil {
				continue
			}
			st, _ := ad.Name("Subtype")
			if st == "Popup" || st == "Link" {
				continue
			}
			if r, ok := rectFrom(ad.Array("Rect")); ok && (r.Width() == 0 || r.Height() == 0) {
				continue
			}
			if ap := ad.Dict("AP"); ap != nil && ap.Has("N") {
				continue
			}
			if r, ok := arr.Raw(i).(Ref); ok {
				gone[r.Number] = true
			}
			goneD[ad] = true
			if err := arr.RemoveAt(i); err != nil {
				return err
			}
			n++
		}
	}
	if n > 0 {
		cv.dropFields(gone, goneD)
		cv.change(ChangeAnnotationsRemoved, n, "annotations with no usable appearance were removed")
	}
	return nil
}

// embeddedFiles removes embedded files in part 2 and completes them in part 3 (6.8).
func (cv *converter) embeddedFiles(o PDFAOptions, specs []*Dict) (int, error) {
	d := cv.d
	cat := d.Catalog()
	if o.part() == 2 {
		n := 0
		for _, fs := range specs {
			fs.Remove("EF")
			fs.Remove("RF")
			n++
		}
		if names := cat.Dict("Names"); names != nil && names.Has("EmbeddedFiles") {
			names.Remove("EmbeddedFiles")
			if names.Len() == 0 {
				cat.Remove("Names")
			}
		}
		if cat.Has("AF") {
			cat.Remove("AF")
		}
		cv.change(ChangeEmbeddedFilesRemoved, n, "embedded files were removed (PDF/A-2 allows none)")
		return n, nil
	}
	// Part 3: every embedded file gets its association, names, MIME type and date, and is listed in /AF.
	var date string
	if info := d.Info(); info != nil {
		if t, ok := info.ModDate(); ok {
			date = pdfDate(t)
		} else if t, ok := info.CreationDate(); ok {
			date = pdfDate(t)
		}
	}
	if date == "" {
		date = pdfDate(time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC))
	}
	af := cat.Array("AF")
	listed := map[*Dict]bool{}
	if af != nil {
		for i := 0; i < af.Len(); i++ {
			if dd, ok := af.Get(i).(*Dict); ok {
				listed[dd] = true
			}
		}
	}
	done := 0
	for _, fs := range specs {
		changed := false
		put := func(k string, v Object) {
			fs.Put(k, v)
			changed = true
		}
		if rel, _ := fs.Name("AFRelationship"); !pdfaAFRelationships[string(rel)] {
			put("AFRelationship", Name("Unspecified"))
		}
		if _, ok := fs.String("F"); !ok {
			if u, ok := fs.String("UF"); ok {
				put("F", u)
			} else {
				put("F", String("attachment"))
			}
		}
		if _, ok := fs.String("UF"); !ok {
			f, _ := fs.String("F")
			put("UF", TextString(f.Text()))
		}
		if ef := fs.Dict("EF"); ef != nil {
			if s, _ := ef.Get("F").(*Stream); s != nil {
				if st, _ := s.dict.Name("Subtype"); st == "" {
					s.dict.Put("Subtype", Name("application/octet-stream"))
					changed = true
				}
				pr := s.dict.Dict("Params")
				if pr == nil {
					pr = NewDict()
					s.dict.Put("Params", pr)
					changed = true
				}
				if !pr.Has("ModDate") {
					pr.Put("ModDate", String(date))
					changed = true
				}
			}
		}
		if !listed[fs] {
			if af == nil {
				af = NewArray()
				if err := cat.Put("AF", af); err != nil {
					return done, err
				}
				af = cat.Array("AF")
			}
			if err := af.Add(fs); err != nil {
				return done, err
			}
			listed[fs] = true
			changed = true
		}
		if changed {
			done++
		}
	}
	cv.change(ChangeEmbeddedFilesCompleted, done, "embedded files were completed with their association, names, MIME type and date")
	return done, nil
}

// syntax makes the repairs that apply with or without ConvertRemoveForbidden: optional content (6.9).
func (cv *converter) syntax() error {
	cat := cv.d.Catalog()
	oc := cat.Dict("OCProperties")
	if oc == nil {
		return nil
	}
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
	n := 0
	names := map[string]bool{}
	for i, cf := range cfgs {
		nm, ok := cf.String("Name")
		base := nm.Text()
		if !ok || base == "" {
			base = "Configuration"
			if i == 0 {
				base = "Default"
			}
		}
		name := base
		for k := 2; names[name]; k++ {
			name = base + " " + itoa(k)
		}
		names[name] = true
		if !ok || name != nm.Text() {
			cf.Put("Name", TextString(name))
			n++
		}
		if cf.Has("AS") {
			cf.Remove("AS")
			n++
		}
	}
	// /Order lists every group.
	groups := oc.Array("OCGs")
	if groups != nil {
		for _, cf := range cfgs {
			in := map[int]bool{}
			ord := cf.Array("Order")
			if ord != nil {
				cv.d.checkOrderRefs(ord, in)
			}
			var missing []Ref
			for i := 0; i < groups.Len(); i++ {
				if r, ok := groups.Raw(i).(Ref); ok && !in[r.Number] {
					missing = append(missing, r)
				}
			}
			if len(missing) == 0 {
				continue
			}
			if ord == nil {
				cf.Put("Order", NewArray())
				ord = cf.Array("Order")
			}
			for _, r := range missing {
				ord.Add(r)
			}
			n++
		}
	}
	cv.change(ChangeForbiddenEntriesRemoved, n, "optional content configurations were completed")
	return nil
}

func (d *Document) checkOrderRefs(a *Array, in map[int]bool) {
	(&pdfaCheck{d: d}).orderRefs(a, in)
}
