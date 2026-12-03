package onepdf

import (
	"slices"
	"sort"
)

// pageopsFindSlots locates the pages at the given indexes (a set) in the page tree with one walk, in page order.
func (d *Document) pageopsFindSlots(set map[int]bool) []pageSlot {
	root, _ := d.Catalog().Get("Pages").(*Dict)
	if root == nil {
		return nil
	}
	type frame struct {
		node *Dict
		kids *Array
		i    int
	}
	seen := map[*Dict]bool{root: true}
	stack := []frame{{node: root, kids: root.Array("Kids")}}
	var out []pageSlot
	count := 0
	for len(stack) > 0 && len(out) < len(set) {
		f := &stack[len(stack)-1]
		if f.kids == nil || f.i >= f.kids.Len() {
			stack = stack[:len(stack)-1]
			continue
		}
		at := f.i
		f.i++
		kid, _ := f.kids.Get(at).(*Dict)
		if kid == nil || seen[kid] {
			continue
		}
		seen[kid] = true
		if k := kid.Array("Kids"); k != nil || kid.Has("Kids") {
			stack = append(stack, frame{node: kid, kids: k})
			continue
		}
		if t, _ := kid.Name("Type"); t == "Pages" {
			continue
		}
		if set[count] {
			slot := pageSlot{kids: f.kids, at: at}
			for _, fr := range stack {
				slot.ancestors = append(slot.ancestors, fr.node)
			}
			out = append(out, slot)
		}
		count++
	}
	return out
}

// RemovePages removes the pages at indexes (in any order, repeats ignored) from the page tree and
// repairs what led to them:
//
//   - links on the remaining pages lose a destination or go-to action that led to a removed page;
//   - outline items that led to a removed page are removed, except that one with other items below it
//     stays as a heading without a target; /First, /Last, /Prev, /Next and /Count are rewritten;
//   - named destinations and the open action that led to a removed page are dropped, and the names tree
//     is rewritten as one sorted node when anything goes;
//   - form fields whose widgets were all on removed pages are removed from the form;
//   - page labels keep their pages, so the pages that remain are renumbered as before;
//   - the structure tree and article threads, which refer to pages from deep inside, are dropped, with a
//     diagnostic.
//
// A full save writes only what the remaining pages reach; an incremental save keeps the old objects. An
// index out of range is ErrArgument and nothing changes. The document must be opened with WithEditing.
// Views taken earlier are out of date afterwards.
func (d *Document) RemovePages(indexes ...int) error {
	if err := d.editCheck(d.newest); err != nil {
		return err
	}
	n := d.PageCount()
	set := map[int]bool{}
	for _, i := range indexes {
		if i < 0 || i >= n {
			return argErr("page index %d out of range 0..%d", i, n-1)
		}
		set[i] = true
	}
	if len(set) == 0 {
		return nil
	}
	pages := d.pagesFlat().pages
	removed := map[int]bool{}
	dead := map[int]bool{} // annotations on the removed pages
	for i := range set {
		if num := pages[i].dict.Ref().Number; num > 0 {
			removed[num] = true
		}
		if arr, _ := pages[i].dict.Get("Annots").(*Array); arr != nil {
			for k := 0; k < arr.Len(); k++ {
				if r, ok := arr.Raw(k).(Ref); ok {
					dead[r.Number] = true
				}
			}
		}
	}
	labels, anyLabels := pageopsLabelsOf(d, n)
	names := d.namedDests() // as the file had them, before anything changes
	slots := d.pageopsFindSlots(set)
	if len(slots) != len(set) {
		return editErr("the page tree cannot be walked")
	}
	for i := len(slots) - 1; i >= 0; i-- {
		if err := slots[i].kids.RemoveAt(slots[i].at); err != nil {
			return err
		}
		if err := slots[i].addCount(-1); err != nil {
			return err
		}
	}
	if err := d.breakPageTreeCycles(); err != nil {
		return err
	}
	r := &pageopsRepair{d: d, removed: removed, dead: dead, names: names}
	if err := r.run(); err != nil {
		return err
	}
	if anyLabels {
		var keep []pageopsLabel
		for i, l := range labels {
			if !set[i] {
				keep = append(keep, l)
			}
		}
		if err := d.pageopsWriteLabels(pageopsLabelSet{pages: keep, any: true}); err != nil {
			return err
		}
	}
	return nil
}

// pageopsRepair repairs the document after pages were removed.
type pageopsRepair struct {
	d       *Document
	removed map[int]bool // object numbers of the removed pages
	dead    map[int]bool // object numbers of the annotations on them
	names   *destTable
}

// leadsToRemoved says whether a destination (explicit or named) names a removed page.
func (r *pageopsRepair) leadsToRemoved(dest Object) bool {
	switch x := dest.(type) {
	case String:
		dest = r.named(string(x))
	case Name:
		dest = r.named(string(x))
	}
	arr, _ := dest.(*Array)
	if arr == nil || arr.Len() == 0 {
		return false
	}
	ref, ok := arr.Raw(0).(Ref)
	return ok && r.removed[ref.Number]
}

func (r *pageopsRepair) named(name string) Object {
	v, ok := r.names.vals[name]
	if !ok {
		return nil
	}
	switch x := r.d.Resolve(v).(type) {
	case *Array:
		return x
	case *Dict:
		a, _ := x.Get("D").(*Array)
		return a
	}
	return nil
}

func (r *pageopsRepair) actionRemoved(a *Dict) bool {
	if a == nil {
		return false
	}
	if s, _ := a.Name("S"); s != "GoTo" {
		return false
	}
	return r.leadsToRemoved(a.Get("D"))
}

func (r *pageopsRepair) run() error {
	d := r.d
	if err := r.links(); err != nil {
		return err
	}
	if err := r.outlines(); err != nil {
		return err
	}
	if err := r.dests(); err != nil {
		return err
	}
	if err := r.fields(); err != nil {
		return err
	}
	cat := d.Catalog()
	if cat.Has("StructTreeRoot") || cat.Has("Threads") {
		d.note(DiagInfo, -1, -1, "the structure tree and article threads were dropped with the removed pages")
		if err := cat.Delete("StructTreeRoot"); err != nil {
			return err
		}
		if err := cat.Delete("Threads"); err != nil {
			return err
		}
	}
	return nil
}

// links removes the destinations of annotations that led to removed pages.
func (r *pageopsRepair) links() error {
	for _, p := range r.d.pagesFlat().pages {
		arr, _ := p.dict.Get("Annots").(*Array)
		for i := 0; arr != nil && i < arr.Len(); i++ {
			a, _ := arr.Get(i).(*Dict)
			if a == nil {
				continue
			}
			if v := a.Get("Dest"); v != nil && r.leadsToRemoved(v) {
				if err := a.Delete("Dest"); err != nil {
					return err
				}
			}
			if act := a.Dict("A"); act != nil && r.actionRemoved(act) {
				if err := a.Delete("A"); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// outlines drops items that led to removed pages; one with kept items below it stays as a heading.
func (r *pageopsRepair) outlines() error {
	cat := r.d.Catalog()
	root := cat.Dict("Outlines")
	if root == nil || root.Dict("First") == nil {
		return nil
	}
	type node struct {
		d      *Dict
		parent int
		kids   []int
		hit    bool // its target was removed
		keep   bool
	}
	var nodes []node
	var top []int
	visited := map[*Dict]bool{root: true}
	type frame struct {
		parent int
		next   *Dict
	}
	stack := []frame{{-1, root.Dict("First")}}
	limit := int(bound(int64(r.d.limits.MaxObjects)))
	if limit <= 0 {
		limit = 1 << 22
	}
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
		hit := false
		if v := cur.Get("Dest"); v != nil {
			hit = r.leadsToRemoved(v)
		} else if a := cur.Dict("A"); a != nil {
			hit = r.actionRemoved(a)
		}
		idx := len(nodes)
		nodes = append(nodes, node{d: cur, parent: f.parent, hit: hit, keep: !hit})
		if f.parent < 0 {
			top = append(top, idx)
		} else {
			nodes[f.parent].kids = append(nodes[f.parent].kids, idx)
		}
		if first := cur.Dict("First"); first != nil {
			stack = append(stack, frame{idx, first})
		}
	}
	any := false
	for i := len(nodes) - 1; i >= 0; i-- {
		if nodes[i].keep && nodes[i].parent >= 0 {
			nodes[nodes[i].parent].keep = true
		}
		if nodes[i].hit {
			any = true
		}
	}
	if !any {
		return nil
	}
	keptOf := func(list []int) []int {
		var out []int
		for _, k := range list {
			if nodes[k].keep {
				out = append(out, k)
			}
		}
		return out
	}
	visible := func(i int) int64 {
		var total int64
		type fr struct{ idx, k int }
		st := []fr{{i, 0}}
		for len(st) > 0 {
			f := &st[len(st)-1]
			kk := keptOf(nodes[f.idx].kids)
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
	link := func(parent *Dict, list []int) error {
		if len(list) == 0 {
			if err := parent.Delete("First"); err != nil {
				return err
			}
			return parent.Delete("Last")
		}
		for p, k := range list {
			nd := nodes[k].d
			if p > 0 {
				if err := nd.Set("Prev", nodes[list[p-1]].d.Ref()); err != nil {
					return err
				}
			} else if err := nd.Delete("Prev"); err != nil {
				return err
			}
			if p+1 < len(list) {
				if err := nd.Set("Next", nodes[list[p+1]].d.Ref()); err != nil {
					return err
				}
			} else if err := nd.Delete("Next"); err != nil {
				return err
			}
		}
		if err := parent.Set("First", nodes[list[0]].d.Ref()); err != nil {
			return err
		}
		return parent.Set("Last", nodes[list[len(list)-1]].d.Ref())
	}
	for i := range nodes {
		n := &nodes[i]
		if !n.keep {
			continue
		}
		if n.hit {
			if err := n.d.Delete("Dest"); err != nil {
				return err
			}
			if err := n.d.Delete("A"); err != nil {
				return err
			}
		}
		kk := keptOf(n.kids)
		if len(kk) != len(n.kids) || n.hit {
			if err := link(n.d, kk); err != nil {
				return err
			}
			if len(kk) == 0 {
				if err := n.d.Delete("Count"); err != nil {
					return err
				}
			} else {
				cnt := visible(i)
				if n.d.IntOr("Count", 0) < 0 {
					cnt = -cnt
				}
				if err := n.d.Set("Count", Int(cnt)); err != nil {
					return err
				}
			}
		}
	}
	tk := keptOf(top)
	if len(tk) == 0 {
		return cat.Delete("Outlines")
	}
	if err := link(root, tk); err != nil {
		return err
	}
	var total int64
	for _, t := range tk {
		total++
		if nodes[t].d.IntOr("Count", 0) > 0 {
			total += visible(t)
		}
	}
	return root.Set("Count", Int(total))
}

// dests drops the named destinations and the open action that led to removed pages.
func (r *pageopsRepair) dests() error {
	cat := r.d.Catalog()
	if oa := cat.Get("OpenAction"); oa != nil {
		gone := false
		switch x := oa.(type) {
		case *Array:
			gone = r.leadsToRemoved(x)
		case *Dict:
			gone = r.actionRemoved(x)
		}
		if gone {
			if err := cat.Delete("OpenAction"); err != nil {
				return err
			}
		}
	}
	valueGone := func(v Object) bool {
		switch x := r.d.Resolve(v).(type) {
		case *Array:
			return r.leadsToRemoved(x)
		case *Dict:
			a, _ := x.Get("D").(*Array)
			return r.leadsToRemoved(a)
		}
		return false
	}
	if old := cat.Dict("Dests"); old != nil {
		for _, k := range old.Keys() {
			if valueGone(old.Raw(k)) {
				if err := old.Delete(k); err != nil {
					return err
				}
			}
		}
	}
	names := cat.Dict("Names")
	if names == nil {
		return nil
	}
	tree := names.Dict("Dests")
	if tree == nil {
		return nil
	}
	type pair struct {
		k string
		v Object
	}
	var keep []pair
	changed := false
	for k, v := range nameTree(tree) {
		if valueGone(v) {
			changed = true
			continue
		}
		cl, err := pageopsDetach(v)
		if err != nil {
			return err
		}
		keep = append(keep, pair{string(k), cl})
	}
	if !changed {
		return nil
	}
	sort.SliceStable(keep, func(i, j int) bool { return keep[i].k < keep[j].k })
	arr := NewArray()
	for _, p := range keep {
		arr.push(String(p.k))
		arr.push(p.v)
	}
	node := NewDict()
	node.set("Names", arr)
	return names.Set("Dests", node)
}

// fields removes the form fields whose widgets were all on removed pages.
func (r *pageopsRepair) fields() error {
	form := r.d.Catalog().Dict("AcroForm")
	if form == nil || len(r.dead) == 0 {
		return nil
	}
	top := form.Array("Fields")
	if top == nil {
		return nil
	}
	type node struct {
		d      *Dict
		num    int
		parent int
		kids   []int
		self   bool // it is a widget annotation on a removed page
		alive  bool
	}
	var nodes []node
	visited := map[*Dict]bool{}
	var roots []int
	limit := int(bound(int64(r.d.limits.MaxObjects)))
	if limit <= 0 {
		limit = 1 << 22
	}
	var stack []int
	push := func(d *Dict, num, parent int) int {
		idx := len(nodes)
		nodes = append(nodes, node{d: d, num: num, parent: parent, self: r.dead[num]})
		if parent < 0 {
			roots = append(roots, idx)
		} else {
			nodes[parent].kids = append(nodes[parent].kids, idx)
		}
		return idx
	}
	for i := 0; i < top.Len(); i++ {
		fd, _ := top.Get(i).(*Dict)
		if fd == nil || visited[fd] {
			continue
		}
		visited[fd] = true
		num := 0
		if ref, ok := top.Raw(i).(Ref); ok {
			num = ref.Number
		}
		stack = append(stack, push(fd, num, -1))
		for len(stack) > 0 {
			idx := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if len(nodes) > limit {
				return limitErr("MaxObjects", int64(limit))
			}
			kids := nodes[idx].d.Array("Kids")
			for k := 0; kids != nil && k < kids.Len(); k++ {
				kd, _ := kids.Get(k).(*Dict)
				if kd == nil || visited[kd] {
					continue
				}
				visited[kd] = true
				kn := 0
				if ref, ok := kids.Raw(k).(Ref); ok {
					kn = ref.Number
				}
				stack = append(stack, push(kd, kn, idx))
			}
		}
	}
	// A node lives when it is not a widget on a removed page and has no kids or a living kid. Kids come
	// after their parent in the list, so one pass from the end settles every node.
	for i := len(nodes) - 1; i >= 0; i-- {
		n := &nodes[i]
		if n.self {
			continue
		}
		n.alive = len(n.kids) == 0
		for _, k := range n.kids {
			if nodes[k].alive {
				n.alive = true
			}
		}
	}
	changed := false
	for i := range nodes {
		n := &nodes[i]
		if !n.alive || len(n.kids) == 0 {
			continue
		}
		var keep []Ref
		for _, k := range n.kids {
			if nodes[k].alive {
				keep = append(keep, nodes[k].d.Ref())
			}
		}
		if len(keep) != len(n.kids) {
			changed = true
			arr := NewArray()
			for _, rf := range keep {
				arr.push(rf)
			}
			if err := n.d.Set("Kids", arr); err != nil {
				return err
			}
		}
	}
	var keepTop []Object
	for k := 0; k < top.Len(); k++ {
		fd, _ := top.Get(k).(*Dict)
		alive := true
		for _, id := range roots {
			if nodes[id].d == fd {
				alive = nodes[id].alive
			}
		}
		if alive {
			keepTop = append(keepTop, top.Raw(k))
		} else {
			changed = true
		}
	}
	if !changed {
		return nil
	}
	arr := NewArray(slices.Clone(keepTop)...)
	return form.Set("Fields", arr)
}

// breakPageTreeCycles removes every /Kids entry that leads back to a node on
// the way down from the root, a node that is its own kid included, so the
// page tree is a tree again (ISO 32000-2 7.7.3.2: a page tree node is the
// child of one parent). Such an entry holds no page the reader counts, so the
// pages and their order do not change. A node reached twice without a cycle
// is left alone. The walk uses an explicit stack.
func (d *Document) breakPageTreeCycles() error {
	cat := d.Catalog()
	if cat == nil {
		return nil
	}
	root, _ := cat.Get("Pages").(*Dict)
	if root == nil {
		return nil
	}
	type frame struct {
		node *Dict
		kids *Array
		i    int
	}
	onPath := map[*Dict]bool{root: true}
	done := map[*Dict]bool{}
	stack := []frame{{node: root, kids: root.Array("Kids")}}
	for len(stack) > 0 {
		f := &stack[len(stack)-1]
		if f.kids == nil || f.i >= f.kids.Len() {
			onPath[f.node] = false
			done[f.node] = true
			stack = stack[:len(stack)-1]
			continue
		}
		kid, _ := f.kids.Get(f.i).(*Dict)
		switch {
		case kid != nil && onPath[kid]:
			if err := f.kids.RemoveAt(f.i); err != nil {
				return err
			}
		case kid != nil && !done[kid] && (kid.Has("Kids")):
			f.i++
			onPath[kid] = true
			stack = append(stack, frame{node: kid, kids: kid.Array("Kids")})
		default:
			f.i++
		}
	}
	return nil
}
