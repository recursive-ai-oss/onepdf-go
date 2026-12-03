package onepdf

// Applying a redaction plan: new objects are made for the rewritten forms and
// images, and the page (or annotation appearance) is pointed at them. Nothing
// here can fail for a reason the plan could have found.

type redApplier struct{ doc *Document }

func redIsCategory(k string) bool {
	for _, c := range redCategories {
		if c == k {
			return true
		}
	}
	return false
}

// redMergeInherited adds the resource use of the forms that run on u's resources to u's own, so
// that pruning keeps what they select.
func redMergeInherited(u *redUnit) {
	for _, c := range u.inherit {
		redMergeInherited(c)
		for i := range u.used {
			for n, k := range c.used[i] {
				u.used[i][n] += k
			}
		}
		for n := range c.shown {
			u.shown[n] = true
		}
		for n := range c.painted {
			if u.painted == nil {
				u.painted = map[string]bool{}
			}
			u.painted[n] = true
		}
	}
}

// resources builds the resource dictionary of a rewritten stream from base: unused entries dropped when
// prune is set, the new forms, images, fonts and property lists added.
func (ap *redApplier) resources(u *redUnit, base *Dict, prune bool) (*Dict, error) {
	nd := NewDict()
	if base != nil {
		for _, k := range base.Keys() {
			if redIsCategory(k) || k == "Properties" {
				continue
			}
			nd.set(k, redCopyRaw(base.Raw(k)))
		}
	}
	for ci, cname := range redCategories {
		var sub *Dict
		if base != nil {
			sub = base.Dict(cname)
		}
		out := NewDict()
		if sub != nil {
			for _, k := range sub.Keys() {
				if prune && u.used[ci][k] <= 0 {
					continue
				}
				v := redCopyRaw(sub.Raw(k))
				if ci == redP && prune && !u.painted[k] {
					// A tiling pattern that nothing kept is painted with: its cell may still hold removed
					// content, so the entry becomes an empty cell of the same name.
					if st := sub.Stream(k); st != nil && st.Dict().IntOr("PatternType", 0) == 1 {
						ref, err := ap.emptyPattern(st)
						if err != nil {
							return nil, err
						}
						v = ref
					}
				}
				if ci == redF && prune && !u.shown[k] {
					if f := sub.Dict(k); f != nil {
						if st, _ := f.Name("Subtype"); st != "Type3" {
							// Still selected, never shown: the program is unreachable but the operator stays valid.
							sf := NewDict()
							sf.set("Type", Name("Font"))
							sf.set("Subtype", Name("Type1"))
							sf.set("BaseFont", Name("Helvetica"))
							v = sf
						}
					}
				}
				out.set(k, v)
			}
		}
		if ci == redF {
			for n, f := range u.fonts {
				out.set(n, f)
			}
		}
		if out.Len() > 0 || sub != nil {
			nd.set(cname, out)
		}
	}
	if base != nil || len(u.props) > 0 {
		pd := NewDict()
		if base != nil {
			if old := base.Dict("Properties"); old != nil {
				for _, k := range old.Keys() {
					pd.set(k, redCopyRaw(old.Raw(k)))
				}
			}
		}
		for n, d := range u.props {
			pd.set(n, d)
		}
		if pd.Len() > 0 || (base != nil && base.Has("Properties")) {
			nd.set("Properties", pd)
		}
	}
	// The new objects come last: a form that runs on these resources gets a copy of them as they are.
	if len(u.newX) > 0 {
		xd := nd.Dict("XObject")
		if xd == nil {
			xd = NewDict()
			nd.set("XObject", xd)
		}
		for _, x := range u.newX {
			var ref Ref
			var err error
			switch {
			case x.img != nil:
				ref, err = x.img.store(ap.doc)
			case x.unit != nil:
				ref, err = ap.formCopy(x.unit, nd)
			}
			if err != nil {
				return nil, err
			}
			xd.set(x.name, ref)
		}
	}
	return nd, nil
}

// formCopy writes the rewritten form u as a new object. host is the resource dictionary a form without
// resources of its own runs on.
func (ap *redApplier) formCopy(u *redUnit, host *Dict) (Ref, error) {
	src := u.form.Dict()
	nd := NewDict()
	for _, k := range src.Keys() {
		switch k {
		case "Length", "Filter", "DecodeParms", "Resources":
			continue
		}
		nd.set(k, redCopyRaw(src.Raw(k)))
	}
	redMergeInherited(u)
	var res *Dict
	var err error
	if u.ownRes {
		res, err = ap.resources(u, src.Dict("Resources"), !u.noPrune)
	} else {
		if host == nil {
			host = NewDict()
		}
		res, err = ap.resources(u, host, false)
	}
	if err != nil {
		return Ref{}, err
	}
	nd.set("Resources", res)
	st := NewStream(nd, nil)
	if err := st.SetData(u.data, true); err != nil {
		return Ref{}, err
	}
	return ap.doc.AddObject(st)
}

// page points p at its rewritten content.
func (ap *redApplier) page(p *Page, u *redUnit, noPrune bool) error {
	if !u.changed {
		return nil
	}
	redMergeInherited(u)
	res, err := ap.resources(u, p.Resources(), !(u.noPrune || noPrune))
	if err != nil {
		return err
	}
	st := NewStream(NewDict(), nil)
	if err := st.SetData(u.data, true); err != nil {
		return err
	}
	ref, err := ap.doc.AddObject(st)
	if err != nil {
		return err
	}
	if err := p.dict.Set("Contents", ref); err != nil {
		return err
	}
	return p.dict.Set("Resources", res)
}

// emptyPattern writes a copy of the tiling pattern src with an empty cell.
func (ap *redApplier) emptyPattern(src *Stream) (Ref, error) {
	nd := NewDict()
	for _, k := range src.Dict().Keys() {
		switch k {
		case "Length", "Filter", "DecodeParms", "Resources":
			continue
		}
		nd.set(k, redCopyRaw(src.Dict().Raw(k)))
	}
	nd.set("Resources", NewDict())
	st := NewStream(nd, nil)
	if err := st.SetData(nil, false); err != nil {
		return Ref{}, err
	}
	return ap.doc.AddObject(st)
}
