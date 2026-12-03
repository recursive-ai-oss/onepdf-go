package onepdf

import "recursiveai.org/go/onepdf/device"

// ocState is the default optional content configuration (ISO 32000-2 8.11.4.3).
type ocState struct {
	baseOn  bool
	on, off map[int]bool // object numbers of the groups the /ON and /OFF arrays list
	usage   map[int]bool // groups whose state the /AS usage application decides
}

const maxOCDepth = 16

func (in *interp) initOC() {
	st := &ocState{baseOn: true, on: map[int]bool{}, off: map[int]bool{}, usage: map[int]bool{}}
	in.oc = st
	cat := in.doc.Catalog()
	if cat == nil {
		return
	}
	props := cat.Dict("OCProperties")
	if props == nil {
		return
	}
	d := props.Dict("D")
	if d == nil {
		return
	}
	if n, ok := d.Name("BaseState"); ok && n == "OFF" {
		st.baseOn = false
	}
	list := func(key string, into map[int]bool) {
		if a := d.Array(key); a != nil {
			for i := 0; i < a.Len() && i < 1<<16; i++ {
				if r, ok := a.Raw(i).(Ref); ok {
					into[r.Number] = true
				}
			}
		}
	}
	list("ON", st.on)
	list("OFF", st.off)
	event := "View"
	if in.cfg.annots == AnnotationsPrint {
		event = "Print"
	}
	if as := d.Array("AS"); as != nil {
		for i := 0; i < as.Len() && i < 256; i++ {
			e, ok := as.Get(i).(*Dict)
			if !ok {
				continue
			}
			if ev, _ := e.Name("Event"); string(ev) != event {
				continue
			}
			cats := e.Array("Category")
			groups := e.Array("OCGs")
			if cats == nil || groups == nil {
				continue
			}
			for gi := 0; gi < groups.Len() && gi < 1<<16; gi++ {
				ref, ok := groups.Raw(gi).(Ref)
				if !ok {
					continue
				}
				g, _ := in.doc.Resolve(ref).(*Dict)
				if g == nil {
					continue
				}
				usage := g.Dict("Usage")
				if usage == nil {
					continue
				}
				for ci := 0; ci < cats.Len(); ci++ {
					cn, ok := cats.Name(ci)
					if !ok {
						continue
					}
					u := usage.Dict(string(cn))
					if u == nil {
						continue
					}
					if v, ok := u.Name(string(cn) + "State"); ok {
						st.usage[ref.Number] = v == "ON"
					}
				}
			}
		}
	}
}

// groupVisible says whether one optional content group is shown.
func (in *interp) groupVisible(g *Dict) bool {
	if in.cfg.ocOverride != nil {
		if v, decided := in.cfg.ocOverride(g); decided {
			return v
		}
	}
	num := g.Ref().Number
	st := in.oc
	if v, ok := st.usage[num]; ok && num != 0 {
		return v
	}
	if st.baseOn {
		return !(num != 0 && st.off[num])
	}
	return num != 0 && st.on[num]
}

// ocVisible evaluates an /OC entry: a group or a membership dictionary.
func (in *interp) ocVisible(o Object) bool {
	return in.ocEval(o, 0)
}

func (in *interp) ocEval(o Object, depth int) bool {
	d, ok := in.doc.Resolve(o).(*Dict)
	if !ok || depth > maxOCDepth {
		return true
	}
	if t, _ := d.Name("Type"); t != "OCMD" {
		return in.groupVisible(d)
	}
	if ve := d.Array("VE"); ve != nil {
		return in.veEval(ve, 0)
	}
	var groups []*Dict
	switch g := d.Get("OCGs").(type) {
	case *Dict:
		groups = append(groups, g)
	case *Array:
		for i := 0; i < g.Len() && i < 1<<12; i++ {
			if gd, ok := g.Get(i).(*Dict); ok {
				groups = append(groups, gd)
			}
		}
	}
	if len(groups) == 0 {
		return true
	}
	p, _ := d.Name("P")
	anyOn, anyOff := false, false
	for _, g := range groups {
		if in.groupVisible(g) {
			anyOn = true
		} else {
			anyOff = true
		}
	}
	switch p {
	case "AllOn":
		return !anyOff
	case "AnyOff":
		return anyOff
	case "AllOff":
		return !anyOn
	}
	return anyOn
}

// veEval evaluates a visibility expression (ISO 32000-2 8.11.2.2): an array
// whose first element is /And, /Or or /Not, followed by groups or nested
// expressions. Nesting is bounded.
func (in *interp) veEval(a *Array, depth int) bool {
	if depth > maxOCDepth || a.Len() == 0 {
		return true
	}
	op, _ := a.Name(0)
	val := func(i int) bool {
		switch v := a.Get(i).(type) {
		case *Array:
			return in.veEval(v, depth+1)
		case *Dict:
			return in.groupVisible(v)
		}
		return true
	}
	switch op {
	case "Not":
		if a.Len() < 2 {
			return true
		}
		return !val(1)
	case "And":
		for i := 1; i < a.Len() && i < 1<<12; i++ {
			if !val(i) {
				return false
			}
		}
		return true
	case "Or":
		for i := 1; i < a.Len() && i < 1<<12; i++ {
			if val(i) {
				return true
			}
		}
		return a.Len() <= 1
	}
	return true
}

func (in *interp) beginMC(s *stream, tag string, props *operand) {
	hide := false
	var propText, ocName string
	mc := &device.MarkedContent{Tag: tag}
	if props != nil {
		var pd Object
		switch props.kind {
		case opName:
			if pr := s.res.Dict("Properties"); pr != nil {
				pd = pr.Get(props.s)
			}
		case opObj:
			pd = props.obj
		}
		if pd != nil {
			propText = canonObject(pd)
			if pdict, ok := pd.(*Dict); ok {
				fillMarkedProps(mc, pdict)
			}
			if tag == "OC" {
				ocName = ocGroupNames(pd)
				mc.Group = ocName
				if d, ok := pd.(*Dict); ok && !in.ocVisible(d) {
					hide = true
				}
			}
		}
	}
	if in.hidden > 0 {
		hide = true
	}
	s.mc = append(s.mc, hide)
	if in.obs != nil {
		in.ocNames = append(in.ocNames, ocName)
	}
	if hide {
		in.hidden++
		return
	}
	mc.Props = propText
	in.dev.BeginMarkedContent(mc)
}

// fillMarkedProps copies the entries of a marked-content property list a
// device is likely to want into mc (ISO 32000-2 14.6.1, 14.9.4).
func fillMarkedProps(mc *device.MarkedContent, pd *Dict) {
	if v, ok := pd.Get("MCID").(Int); ok && v >= 0 {
		mc.MCID, mc.HasMCID = int(clampInt32(int64(v))), true
	}
	text := func(key string) string {
		if s, ok := pd.String(key); ok {
			return s.Text()
		}
		return ""
	}
	mc.Lang, mc.ActualText, mc.Alt, mc.Expansion = text("Lang"), text("ActualText"), text("Alt"), text("E")
}

func (in *interp) endMC(s *stream) {
	hide := s.mc[len(s.mc)-1]
	s.mc = s.mc[:len(s.mc)-1]
	if in.obs != nil && len(in.ocNames) > 0 {
		in.ocNames = in.ocNames[:len(in.ocNames)-1]
	}
	if hide {
		in.hidden--
		return
	}
	in.dev.EndMarkedContent()
}
