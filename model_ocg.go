package onepdf

// OptionalContentGroup is a layer (ISO 32000-2 8.11.2): content a viewer can show or hide.
type OptionalContentGroup struct {
	// Dict is the group dictionary.
	Dict *Dict
	// Name is /Name as text.
	Name string
	// VisibleByDefault is the group's state in the default configuration
	// (/OCProperties /D): the /BaseState (ON when missing), then the /ON list
	// turns groups on and the /OFF list turns them off.
	VisibleByDefault bool
}

// OptionalContentGroups returns the layers listed in /OCProperties /OCGs, in
// that order, with their default visibility. An entry that is not a dictionary is skipped.
func (d *Document) OptionalContentGroups() []OptionalContentGroup {
	props := d.Catalog().Dict("OCProperties")
	groups := props.Array("OCGs")
	if groups == nil {
		return nil
	}
	cfg := props.Dict("D")
	refs := func(key string) map[int]bool {
		m := map[int]bool{}
		arr := cfg.Array(key)
		for i := 0; arr != nil && i < arr.Len(); i++ {
			if r, ok := arr.Raw(i).(Ref); ok {
				m[r.Number] = true
			}
		}
		return m
	}
	on, off := refs("ON"), refs("OFF")
	baseOff := false
	if n, ok := cfg.Name("BaseState"); ok && n == "OFF" {
		baseOff = true
	}
	var out []OptionalContentGroup
	for i := 0; i < groups.Len(); i++ {
		g, ok := groups.Get(i).(*Dict)
		if !ok {
			continue
		}
		vis := !baseOff
		if r, ok := groups.Raw(i).(Ref); ok {
			if on[r.Number] {
				vis = true
			}
			if off[r.Number] {
				vis = false
			}
		}
		name, _ := textOf(g.Get("Name"))
		out = append(out, OptionalContentGroup{Dict: g, Name: name, VisibleByDefault: vis})
	}
	return out
}
