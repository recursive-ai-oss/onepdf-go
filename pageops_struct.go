package onepdf

import (
	"sort"
)

// Tagged-PDF structure of imported pages (ISO 32000-2 14.7): the source's structure tree is pruned to the
// elements that hold marked content of the imported pages or annotations that came along, and appended
// to the target's tree. /Pg, /Obj, /StructParents and /StructParent are mapped.

func (c *pageopsCopier) prepareStructure(chosen []*Page) {
	c.annotStruct = map[Ref]int{}
}

func (c *pageopsCopier) noteAnnotStruct(ref Ref, key int) {
	if c.annotStruct != nil && key >= 0 {
		c.annotStruct[ref] = key
	}
}

type pageopsStructNode struct {
	d      *Dict
	num    int
	parent int
	kids   []int // element children
	keep   bool
	pg     *Dict // the page its marked content is on, inherited from the nearest ancestor with /Pg
}

func (c *pageopsCopier) importStructure() error {
	sroot := c.src.Catalog().Dict("StructTreeRoot")
	if sroot == nil {
		return nil
	}
	var nodes []pageopsStructNode
	var tops []int
	visited := map[*Dict]bool{sroot: true}
	limit := int(bound(int64(c.src.limits.MaxObjects)))
	if limit <= 0 {
		limit = 1 << 22
	}
	imported := func(pg *Dict) bool {
		if pg == nil {
			return false
		}
		_, ok := c.pageMap[pg.Ref().Number]
		return ok && pg.Ref().Number > 0
	}
	// kids of a node or of the root: the /K entries that are structure elements
	type work struct {
		parent int
		owner  *Dict
	}
	stack := []work{{-1, sroot}}
	for len(stack) > 0 {
		w := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		var entries []Object
		switch k := w.owner.Raw("K").(type) {
		case *Array:
			entries = k.items
		case nil:
		default:
			entries = []Object{k}
		}
		if r, ok := w.owner.Raw("K").(Ref); ok {
			// a single child, or an array stored as its own object
			switch v := c.src.Resolve(r).(type) {
			case *Array:
				entries = v.items
			default:
				entries = []Object{r}
			}
		}
		var pending []work
		for _, e := range entries {
			x, _ := c.src.Resolve(e).(*Dict)
			if x == nil || visited[x] {
				continue
			}
			if t, _ := x.Name("Type"); t == "MCR" || t == "OBJR" {
				continue
			}
			if _, isInt := e.(Int); isInt {
				continue
			}
			visited[x] = true
			if len(nodes) >= limit {
				return limitErr("MaxObjects", int64(limit))
			}
			num := 0
			if r, ok := e.(Ref); ok {
				num = r.Number
			}
			idx := len(nodes)
			pg := x.Dict("Pg")
			if pg == nil && w.parent >= 0 {
				pg = nodes[w.parent].pg
			}
			nodes = append(nodes, pageopsStructNode{d: x, num: num, parent: w.parent, pg: pg})
			if w.parent < 0 {
				tops = append(tops, idx)
			} else {
				nodes[w.parent].kids = append(nodes[w.parent].kids, idx)
			}
			pending = append(pending, work{idx, x})
		}
		for i := len(pending) - 1; i >= 0; i-- {
			stack = append(stack, pending[i])
		}
	}
	// A leaf of an element is kept when its page, or its annotation, came along.
	leafKept := func(n *pageopsStructNode) bool {
		var entries []Object
		switch k := c.src.Resolve(n.d.Raw("K")).(type) {
		case *Array:
			entries = k.items
		case nil:
		default:
			entries = []Object{k}
		}
		for _, e := range entries {
			switch v := c.src.Resolve(e).(type) {
			case Int:
				if imported(n.pg) {
					return true
				}
			case *Dict:
				t, _ := v.Name("Type")
				switch t {
				case "MCR":
					pg := v.Dict("Pg")
					if pg == nil {
						pg = n.pg
					}
					if imported(pg) {
						return true
					}
				case "OBJR":
					if r, ok := v.Raw("Obj").(Ref); ok {
						if _, in := c.annotInst[r.Number]; in {
							return true
						}
					}
				}
			}
		}
		return false
	}
	any := false
	for i := range nodes {
		nodes[i].keep = leafKept(&nodes[i])
	}
	for i := len(nodes) - 1; i >= 0; i-- {
		if nodes[i].keep {
			any = true
			if p := nodes[i].parent; p >= 0 {
				nodes[p].keep = true
			}
		}
	}
	if !any {
		return nil
	}
	// The target's root.
	cat := c.dst.Catalog()
	droot := cat.Dict("StructTreeRoot")
	if droot == nil {
		nd := NewDict()
		nd.set("Type", Name("StructTreeRoot"))
		nd.set("K", NewArray())
		pt := NewDict()
		pt.set("Nums", NewArray())
		nd.set("ParentTree", pt)
		nd.set("ParentTreeNextKey", Int(0))
		r, err := c.dst.AddObject(nd)
		if err != nil {
			return err
		}
		if err := cat.Set("StructTreeRoot", r); err != nil {
			return err
		}
		droot = cat.Dict("StructTreeRoot")
	}
	droRef := droot.Ref()
	// Allocate the kept elements.
	smap := map[int]Ref{}
	for i := range nodes {
		if !nodes[i].keep {
			continue
		}
		r, err := c.alloc()
		if err != nil {
			return err
		}
		smap[i] = r
	}
	byNum := map[int]Ref{}
	for i, r := range smap {
		if nodes[i].num > 0 {
			byNum[nodes[i].num] = r
		}
	}
	index := map[*Dict]int{}
	for i := range nodes {
		index[nodes[i].d] = i
	}
	for i := range nodes {
		if !nodes[i].keep {
			continue
		}
		n := &nodes[i]
		d, err := c.dict(n.d, 0, map[string]bool{"K": true, "P": true})
		if err != nil {
			return err
		}
		parent := droRef
		if n.parent >= 0 {
			parent = smap[n.parent]
		}
		d.set("P", parent)
		var kids []Object
		var entries []Object
		single := false
		switch k := c.src.Resolve(n.d.Raw("K")).(type) {
		case *Array:
			entries = k.items
		case nil:
		default:
			entries = []Object{n.d.Raw("K")}
			single = true
		}
		for _, e := range entries {
			switch v := c.src.Resolve(e).(type) {
			case Int:
				if imported(n.pg) {
					kids = append(kids, v)
				}
			case *Dict:
				if j, isElem := index[v]; isElem {
					if nodes[j].keep {
						kids = append(kids, smap[j])
					}
					continue
				}
				t, _ := v.Name("Type")
				switch t {
				case "MCR":
					pg := v.Dict("Pg")
					if pg == nil {
						pg = n.pg
					}
					if imported(pg) {
						cd, err := c.dict(v, 1, nil)
						if err != nil {
							return err
						}
						cd.set("Pg", c.pageMap[pg.Ref().Number])
						kids = append(kids, cd)
					}
				case "OBJR":
					r, ok := v.Raw("Obj").(Ref)
					if !ok {
						continue
					}
					ar, in := c.annotInst[r.Number]
					if !in {
						continue
					}
					od := NewDict()
					od.set("Type", Name("OBJR"))
					od.set("Obj", ar)
					if pr, ok := c.annotPage[ar.Number]; ok {
						od.set("Pg", pr)
					}
					kids = append(kids, od)
				}
			}
		}
		switch {
		case len(kids) == 1 && single:
			d.set("K", kids[0])
		case len(kids) > 0:
			d.set("K", NewArray(kids...))
		}
		if err := c.dst.SetObject(smap[i].Number, d); err != nil {
			return err
		}
	}
	// New top-level elements go after the target's.
	var k *Array
	switch cur := droot.Get("K").(type) {
	case *Array:
		k = cur
	case *Dict:
		if err := droot.Set("K", NewArray(droot.Raw("K"))); err != nil {
			return err
		}
		k = droot.Array("K")
	default:
		if err := droot.Set("K", NewArray()); err != nil {
			return err
		}
		k = droot.Array("K")
	}
	for _, t := range tops {
		if nodes[t].keep {
			if err := k.Append(smap[t]); err != nil {
				return err
			}
		}
	}
	if err := c.structParents(droot, nodes, smap, byNum); err != nil {
		return err
	}
	c.mergeStructMaps(droot, sroot)
	mi := cat.Dict("MarkInfo")
	if mi == nil {
		if err := cat.Set("MarkInfo", NewDict()); err != nil {
			return err
		}
		mi = cat.Dict("MarkInfo")
	}
	return mi.Set("Marked", Bool(true))
}

// structParents maps the source's parent tree entries of the imported pages and annotations into new
// keys of the target's parent tree (ISO 32000-2 14.7.4.4).
func (c *pageopsCopier) structParents(droot *Dict, nodes []pageopsStructNode, smap map[int]Ref, byNum map[int]Ref) error {
	sroot := c.src.Catalog().Dict("StructTreeRoot")
	srcTree := map[int64]Object{}
	for k, v := range numberTree(sroot.Dict("ParentTree")) {
		if _, dup := srcTree[k]; !dup {
			srcTree[k] = v
		}
	}
	type entry struct {
		key int64
		v   Object
	}
	var dstEntries []entry
	var next int64
	for k, v := range numberTree(droot.Dict("ParentTree")) {
		cl, err := pageopsDetach(v)
		if err != nil {
			return err
		}
		dstEntries = append(dstEntries, entry{k, cl})
		if k+1 > next {
			next = k + 1
		}
	}
	if n := droot.IntOr("ParentTreeNextKey", 0); n > next {
		next = n
	}
	mapElem := func(o Object) Object {
		if r, ok := o.(Ref); ok {
			if nr, in := byNum[r.Number]; in {
				return nr
			}
		}
		return nil
	}
	var added []entry
	for _, in := range c.instances {
		key := int64(in.src.dict.IntOr("StructParents", -1))
		if key < 0 {
			continue
		}
		raw, ok := srcTree[key]
		if !ok {
			continue
		}
		arr, _ := c.src.Resolve(raw).(*Array)
		if arr == nil {
			continue
		}
		out := NewArray()
		hit := false
		for i := 0; i < arr.Len(); i++ {
			m := mapElem(arr.Raw(i))
			if m != nil {
				hit = true
			}
			out.push(m)
		}
		if !hit {
			continue
		}
		o, _ := c.dst.Object(in.copy.Number)
		pd, _ := o.(*Dict)
		if pd == nil {
			continue
		}
		if err := pd.Set("StructParents", Int(next)); err != nil {
			return err
		}
		added = append(added, entry{next, out})
		next++
	}
	refs := make([]Ref, 0, len(c.annotStruct))
	for r := range c.annotStruct {
		refs = append(refs, r)
	}
	sort.Slice(refs, func(i, j int) bool { return refs[i].Number < refs[j].Number })
	for _, ar := range refs {
		raw, ok := srcTree[int64(c.annotStruct[ar])]
		if !ok {
			continue
		}
		m := mapElem(raw)
		if m == nil {
			continue
		}
		o, _ := c.dst.Object(ar.Number)
		ad, _ := o.(*Dict)
		if ad == nil {
			continue
		}
		if err := ad.Set("StructParent", Int(next)); err != nil {
			return err
		}
		added = append(added, entry{next, m})
		next++
	}
	all := append(dstEntries, added...)
	sort.SliceStable(all, func(i, j int) bool { return all[i].key < all[j].key })
	nums := NewArray()
	for _, e := range all {
		nums.push(Int(e.key))
		nums.push(e.v)
	}
	pt := NewDict()
	pt.set("Nums", nums)
	if err := droot.Set("ParentTree", pt); err != nil {
		return err
	}
	return droot.Set("ParentTreeNextKey", Int(next))
}

// mergeStructMaps adds the source's role and class map entries the target does not have: the target's
// entry wins on a clash.
func (c *pageopsCopier) mergeStructMaps(droot, sroot *Dict) {
	for _, key := range [...]string{"RoleMap", "ClassMap"} {
		sm := sroot.Dict(key)
		if sm == nil {
			continue
		}
		dm := droot.Dict(key)
		if dm == nil {
			if droot.Set(key, NewDict()) != nil {
				continue
			}
			dm = droot.Dict(key)
		}
		for _, k := range sm.Keys() {
			if dm.Has(k) {
				continue
			}
			v, err := c.value(sm.Raw(k), 1)
			if err != nil || v == nil {
				continue
			}
			_ = dm.Set(k, v)
		}
	}
}
