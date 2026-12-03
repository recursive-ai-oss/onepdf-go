package onepdf

// Marked content: a sequence that covered removed content loses the text
// that stands in for it (/ActualText, /Alt, /E of ISO 32000-2 14.9), and its
// /MCID is remembered so the structure elements that point at it can lose
// theirs.

var redAltKeys = []string{"ActualText", "Alt", "E"}

func (ro *redObserver) beginMC(fr *redFrame, s *stream, idx int) {
	c := &fr.cur
	ops := c.operands
	m := redMC{idx: idx, mcid: -1}
	if c.name == "BDC" && len(ops) >= 2 {
		if t := ops[len(ops)-2]; t.kind == opName {
			m.tag = t.s
		}
		p := ops[len(ops)-1]
		switch {
		case p.kind == opObj:
			if d, ok := p.obj.(*Dict); ok {
				m.props = d
			}
		case p.kind == opName:
			if pd := s.res.Dict("Properties"); pd != nil {
				if d, ok := pd.Get(p.s).(*Dict); ok {
					m.props, m.named = d, p.s
				}
			}
		}
	} else if c.name == "BMC" && len(ops) >= 1 && ops[len(ops)-1].kind == opName {
		m.tag = ops[len(ops)-1].s
	}
	if m.props != nil {
		m.mcid = int(m.props.Int("MCID", -1))
		for _, k := range redAltKeys {
			if m.props.Has(k) {
				m.hasText = true
			}
		}
	}
	fr.mc = append(fr.mc, m)
}

// endMC closes the innermost sequence of fr, rewriting its opening operator when it covered removed content.
func (ro *redObserver) endMC(fr *redFrame) {
	n := len(fr.mc)
	if n == 0 {
		return
	}
	m := fr.mc[n-1]
	fr.mc = fr.mc[:n-1]
	if !m.removed {
		return
	}
	if m.mcid >= 0 {
		if ro.mcids == nil {
			ro.mcids = map[int]bool{}
		}
		ro.mcids[m.mcid] = true
	}
	if !m.hasText {
		return
	}
	nd := NewDict()
	for _, k := range m.props.Keys() {
		if redIsAltKey(k) {
			continue
		}
		nd.Set(k, redCopyRaw(m.props.Raw(k)))
	}
	w := &contentWriter{}
	w.name(m.tag)
	if m.named != "" {
		nn := m.named + "Rd" + itoa(len(fr.props)+1)
		if fr.props == nil {
			fr.props = map[string]*Dict{}
		}
		fr.props[nn] = nd
		w.name(nn)
	} else {
		enc := &objEncoder{maxDepth: 64}
		if enc.encode(nd) == nil {
			w.raw(string(enc.buf))
		}
	}
	w.op("BDC")
	fr.rw.replace(m.idx, w.b)
	ro.counts.alt++
}

func redIsAltKey(k string) bool {
	for _, a := range redAltKeys {
		if a == k {
			return true
		}
	}
	return false
}

// redCopyRaw copies a value that is going into a new dictionary: a direct
// container is cloned so that no two parents share it; a reference, a
// stream or a scalar is used as it is.
func redCopyRaw(v Object) Object {
	switch x := v.(type) {
	case *Dict:
		if x != nil && x.ref.IsZero() {
			c, err := editClone(x)
			if err == nil {
				return c
			}
		}
	case *Array:
		if x != nil && x.ref.IsZero() {
			c, err := editClone(x)
			if err == nil {
				return c
			}
		}
	}
	return v
}
