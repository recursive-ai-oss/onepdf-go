package onepdf

import (
	"sort"
	"strconv"
)

// pageopsDests collects the named destinations an import has to add to the target.
type pageopsDests struct {
	table    *destTable
	assigned map[string]string // source name to the name used in the target
	taken    map[string]bool
	adds     []pageopsDestAdd
}

type pageopsDestAdd struct {
	name string
	arr  *Array
}

func (c *pageopsCopier) destState() *pageopsDests {
	if c.dests == nil {
		c.dests = &pageopsDests{assigned: map[string]string{}, taken: map[string]bool{}}
		c.dests.table = c.dst.namedDests()
	}
	return c.dests
}

// destArray finds the destination array a source name leads to.
func (c *pageopsCopier) destArray(name string) *Array {
	if c.srcDests == nil {
		c.srcDests = c.src.namedDests()
	}
	v, ok := c.srcDests.vals[name]
	if !ok {
		return nil
	}
	switch x := c.src.Resolve(v).(type) {
	case *Array:
		return x
	case *Dict:
		a, _ := x.Get("D").(*Array)
		return a
	}
	return nil
}

// fixDest rewrites a copied destination (ISO 32000-2 12.3.2): an explicit one stays when its page came
// along; a named one is added to the target's names under a free name. ok is false when the destination
// leads to a page that was left behind.
func (c *pageopsCopier) fixDest(v Object) (Object, bool) {
	switch x := v.(type) {
	case *Array:
		return x, len(x.items) > 0 && x.items[0] != nil
	case String:
		if n := c.registerName(string(x)); n != "" {
			return String(n), true
		}
	case Name:
		if n := c.registerName(string(x)); n != "" {
			return Name(n), true
		}
	}
	return nil, false
}

func (c *pageopsCopier) registerName(srcName string) string {
	st := c.destState()
	if n, ok := st.assigned[srcName]; ok {
		return n
	}
	arr := c.destArray(srcName)
	if arr == nil {
		return ""
	}
	cp, err := c.value(arr, 1)
	if err != nil {
		return ""
	}
	out, _ := cp.(*Array)
	if out == nil || len(out.items) == 0 || out.items[0] == nil {
		return ""
	}
	name := srcName
	for k := 2; ; k++ {
		if _, in := st.table.vals[name]; !in && !st.taken[name] {
			break
		}
		name = srcName + "_" + strconv.Itoa(k)
	}
	st.taken[name] = true
	st.assigned[srcName] = name
	st.adds = append(st.adds, pageopsDestAdd{name: name, arr: out})
	return name
}

// fixLink drops the destination of a copied link whose page was left behind, and renames named ones.
func (c *pageopsCopier) fixLink(x, d *Dict) {
	if v := d.Raw("Dest"); v != nil {
		if nv, ok := c.fixDest(v); ok {
			d.Set("Dest", nv)
		} else {
			d.Delete("Dest")
		}
	}
	if a, ok := d.Raw("A").(*Dict); ok {
		if s, _ := a.Name("S"); s == "GoTo" {
			nv, keep := c.fixDest(a.Raw("D"))
			if keep {
				a.Set("D", nv)
			} else {
				d.Delete("A")
			}
		}
	}
}

// writeDests merges the added names into the target's /Names /Dests tree, written as one sorted node.
func (c *pageopsCopier) writeDests() error {
	st := c.dests
	if st == nil || len(st.adds) == 0 {
		return nil
	}
	cat := c.dst.Catalog()
	names := cat.Dict("Names")
	if names == nil {
		if err := cat.Put("Names", NewDict()); err != nil {
			return err
		}
		names = cat.Dict("Names")
	}
	type pair struct {
		k string
		v Object
	}
	var pairs []pair
	for k, v := range nameTree(names.Dict("Dests")) {
		if cl, err := pageopsDetach(v); err == nil {
			v = cl
		}
		pairs = append(pairs, pair{string(k), v})
	}
	for _, a := range st.adds {
		pairs = append(pairs, pair{a.name, a.arr})
	}
	sort.SliceStable(pairs, func(i, j int) bool { return pairs[i].k < pairs[j].k })
	arr := NewArray()
	for _, p := range pairs {
		arr.Append(String(p.k))
		arr.Append(p.v)
	}
	node := NewDict()
	node.Set("Names", arr)
	return names.Put("Dests", node)
}

// pageopsDetach copies a direct container so that it can be stored somewhere else; other values are returned as they are.
func pageopsDetach(v Object) (Object, error) {
	switch v.(type) {
	case *Dict, *Array:
		return editClone(v)
	}
	return v, nil
}
