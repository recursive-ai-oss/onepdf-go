package onepdf

// importOutlines appends the source's outline items that lead to imported pages after the target's
// top-level items. An item whose own target stayed behind but which has kept items below it stays as a
// heading without a target.
func (c *pageopsCopier) importOutlines() error {
	root := c.src.Catalog().Dict("Outlines")
	if root == nil || root.Dict("First") == nil {
		return nil
	}
	type node struct {
		d      *Dict
		parent int // index in nodes, -1 for the top level
		own    bool
		keep   bool
		kids   []int
		ref    Ref
	}
	var nodes []node
	var top []int
	visited := map[*Dict]bool{root: true}
	type frame struct {
		parent int
		next   *Dict
	}
	limit := int(bound(int64(c.src.limits.MaxObjects)))
	if limit <= 0 {
		limit = 1 << 22
	}
	stack := []frame{{-1, root.Dict("First")}}
	for len(stack) > 0 {
		f := &stack[len(stack)-1]
		if f.next == nil {
			stack = stack[:len(stack)-1]
			continue
		}
		cur := f.next
		f.next = cur.Dict("Next")
		if visited[cur] {
			f.next = nil
			continue
		}
		visited[cur] = true
		if len(nodes) >= limit {
			return limitErr("MaxObjects", int64(limit))
		}
		idx := len(nodes)
		nodes = append(nodes, node{d: cur, parent: f.parent, own: c.outlineTargetImported(cur)})
		nodes[idx].keep = nodes[idx].own
		if f.parent < 0 {
			top = append(top, idx)
		} else {
			nodes[f.parent].kids = append(nodes[f.parent].kids, idx)
		}
		if first := cur.Dict("First"); first != nil {
			stack = append(stack, frame{idx, first})
		}
	}
	for i := len(nodes) - 1; i >= 0; i-- {
		if nodes[i].keep && nodes[i].parent >= 0 {
			nodes[nodes[i].parent].keep = true
		}
	}
	var kept []int
	for i := range nodes {
		if nodes[i].keep {
			kept = append(kept, i)
		}
	}
	if len(kept) == 0 {
		return nil
	}
	for _, i := range kept {
		r, err := c.alloc()
		if err != nil {
			return err
		}
		nodes[i].ref = r
	}
	// The target's outline root.
	cat := c.dst.Catalog()
	droot := cat.Dict("Outlines")
	if droot == nil {
		nd := NewDict()
		nd.set("Type", Name("Outlines"))
		r, err := c.dst.AddObject(nd)
		if err != nil {
			return err
		}
		if err := cat.Set("Outlines", r); err != nil {
			return err
		}
		droot = cat.Dict("Outlines")
	}
	rootRef := droot.Ref()
	if rootRef.IsZero() {
		return editErr("the outline root is not an indirect object")
	}
	// visible counts the items shown when item i is open; the walk keeps its own stack.
	visible := func(i int) int64 {
		var total int64
		type fr struct{ idx, k int }
		st := []fr{{i, 0}}
		for len(st) > 0 {
			f := &st[len(st)-1]
			var kk []int
			for _, k := range nodes[f.idx].kids {
				if nodes[k].keep {
					kk = append(kk, k)
				}
			}
			if f.k >= len(kk) {
				st = st[:len(st)-1]
				continue
			}
			k := kk[f.k]
			f.k++
			total++
			if nodes[k].d.IntOr("Count", 0) > 0 {
				st = append(st, fr{k, 0})
			}
		}
		return total
	}
	keptKids := func(i int) []int {
		var out []int
		for _, k := range nodes[i].kids {
			if nodes[k].keep {
				out = append(out, k)
			}
		}
		return out
	}
	skip := map[string]bool{"First": true, "Last": true, "Next": true, "Prev": true, "Parent": true,
		"Count": true, "Dest": true, "A": true, "SE": true}
	for _, i := range kept {
		n := &nodes[i]
		d, err := c.dict(n.d, 0, skip)
		if err != nil {
			return err
		}
		if n.own {
			if v := n.d.Get("Dest"); v != nil {
				cv, err := c.value(v, 1)
				if err != nil {
					return err
				}
				if nv, ok := c.fixDest(cv); ok {
					d.set("Dest", nv)
				}
			} else if a := n.d.Dict("A"); a != nil {
				ad, err := c.dict(a, 1, nil)
				if err != nil {
					return err
				}
				if nv, ok := c.fixDest(ad.Raw("D")); ok {
					ad.set("D", nv)
					d.set("A", ad)
				}
			}
		}
		parentRef := rootRef
		var siblings []int
		if n.parent >= 0 {
			parentRef = nodes[n.parent].ref
			siblings = keptKids(n.parent)
		} else {
			for _, t := range top {
				if nodes[t].keep {
					siblings = append(siblings, t)
				}
			}
		}
		d.set("Parent", parentRef)
		for p, s := range siblings {
			if s != i {
				continue
			}
			if p > 0 {
				d.set("Prev", nodes[siblings[p-1]].ref)
			}
			if p+1 < len(siblings) {
				d.set("Next", nodes[siblings[p+1]].ref)
			}
		}
		if kk := keptKids(i); len(kk) > 0 {
			d.set("First", nodes[kk[0]].ref)
			d.set("Last", nodes[kk[len(kk)-1]].ref)
			cnt := visible(i)
			if n.d.IntOr("Count", 0) < 0 {
				cnt = -cnt
			}
			d.set("Count", Int(cnt))
		}
		if err := c.dst.SetObject(n.ref.Number, d); err != nil {
			return err
		}
	}
	var newTop []int
	for _, t := range top {
		if nodes[t].keep {
			newTop = append(newTop, t)
		}
	}
	firstNew, lastNew := nodes[newTop[0]].ref, nodes[newTop[len(newTop)-1]].ref
	var added int64
	for _, t := range newTop {
		added++
		if nodes[t].d.IntOr("Count", 0) > 0 {
			added += visible(t)
		}
	}
	if last := droot.Dict("Last"); last != nil && !last.Ref().IsZero() {
		if err := last.Set("Next", firstNew); err != nil {
			return err
		}
		fnode, _ := c.dst.Object(firstNew.Number)
		if fd, ok := fnode.(*Dict); ok {
			if err := fd.Set("Prev", last.Ref()); err != nil {
				return err
			}
		}
	} else if err := droot.Set("First", firstNew); err != nil {
		return err
	}
	if err := droot.Set("Last", lastNew); err != nil {
		return err
	}
	old := droot.IntOr("Count", 0)
	if old < 0 {
		old = -old
	}
	return droot.Set("Count", Int(old+added))
}

// outlineTargetImported says whether an outline item's destination or go-to action leads to an imported page.
func (c *pageopsCopier) outlineTargetImported(it *Dict) bool {
	dest := it.Get("Dest")
	if dest == nil {
		if a := it.Dict("A"); a != nil {
			if s, _ := a.Name("S"); s == "GoTo" {
				dest = a.Get("D")
			}
		}
	}
	return c.destImported(dest)
}

// destImported says whether a destination (explicit or named, ISO 32000-2 12.3.2) leads to an imported page.
func (c *pageopsCopier) destImported(dest Object) bool {
	switch x := dest.(type) {
	case String:
		dest = c.destArray(string(x))
	case Name:
		dest = c.destArray(string(x))
	}
	arr, _ := dest.(*Array)
	if arr == nil || arr.Len() == 0 {
		return false
	}
	r, ok := arr.Raw(0).(Ref)
	if !ok {
		return false
	}
	_, imported := c.pageMap[r.Number]
	return imported
}
