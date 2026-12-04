package onepdf

import "slices"

// xrefMap maps object numbers to cross-reference entries. A table with
// compact numbers, which is what nearly every file has, is a slice indexed by
// object number; numbers outside it, and every number of a table with wild
// gaps, go to a map. Building it costs one allocation instead of one map
// insertion per object.
type xrefMap struct {
	dense  []xrefEntry // entry for number i; b == xrefAbsent marks a gap
	sparse map[int]xrefEntry
	n      int
}

// xrefAbsent in an entry's b field marks an unused slot of the dense slice. A
// stored generation or index is never negative.
const xrefAbsent = -1

// newXrefMap returns a map expecting about count entries whose numbers go up
// to maxNum. It is dense only when that wastes little: a hostile maxNum must
// not cost a large slice.
func newXrefMap(count, maxNum int) *xrefMap {
	m := &xrefMap{}
	if maxNum >= 0 && maxNum < 2*count+1024 {
		m.dense = make([]xrefEntry, maxNum+1)
		for i := range m.dense {
			m.dense[i].b = xrefAbsent
		}
	}
	return m
}

// newXrefRecs builds a map from the records of a section, a later record
// replacing an earlier one for the same number.
func newXrefRecs(recs []xrefRec) *xrefMap {
	high := 0
	for _, r := range recs {
		if r.num > high {
			high = r.num
		}
	}
	m := newXrefMap(len(recs), high)
	for _, r := range recs {
		m.set(r.num, r.e)
	}
	return m
}

func (m *xrefMap) get(num int) (xrefEntry, bool) {
	// A document that has no table yet (the repair scan's copy, or one made empty) has no entries.
	if m == nil {
		return xrefEntry{}, false
	}
	if uint(num) < uint(len(m.dense)) {
		e := m.dense[num]
		return e, e.b != xrefAbsent
	}
	e, ok := m.sparse[num]
	return e, ok
}

func (m *xrefMap) set(num int, e xrefEntry) {
	if e.b < 0 {
		e.b = 0
	}
	if uint(num) < uint(len(m.dense)) {
		if m.dense[num].b == xrefAbsent {
			m.n++
		}
		m.dense[num] = e
		return
	}
	if m.sparse == nil {
		m.sparse = map[int]xrefEntry{}
	}
	if _, ok := m.sparse[num]; !ok {
		m.n++
	}
	m.sparse[num] = e
}

func (m *xrefMap) len() int { return m.n }

// highest returns the largest number present, or 0 for an empty map.
func (m *xrefMap) highest() int {
	h := 0
	for i := len(m.dense) - 1; i >= 0; i-- {
		if m.dense[i].b != xrefAbsent {
			h = i
			break
		}
	}
	for num := range m.sparse {
		if num > h {
			h = num
		}
	}
	return h
}

// each calls fn for every entry: the dense ones in order of number, then the
// others in no particular order.
func (m *xrefMap) each(fn func(num int, e xrefEntry)) {
	for i, e := range m.dense {
		if e.b != xrefAbsent {
			fn(i, e)
		}
	}
	for num, e := range m.sparse {
		fn(num, e)
	}
}

// nums returns the numbers present, in increasing order.
func (m *xrefMap) nums() []int {
	out := make([]int, 0, m.n)
	for i, e := range m.dense {
		if e.b != xrefAbsent {
			out = append(out, i)
		}
	}
	n := len(out)
	for num := range m.sparse {
		out = append(out, num)
	}
	slices.Sort(out[n:])
	return out
}

// mergedEntry returns the newest view's entry for num, or the zero entry.
func (d *Document) mergedEntry(num int) xrefEntry {
	e, _ := d.merged.get(num)
	return e
}
