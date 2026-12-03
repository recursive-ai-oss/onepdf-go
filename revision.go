package onepdf

import (
	"iter"
	"slices"
)

// Revision is the file as it stood at the end of one cross-reference section
// (ISO 32000-2 7.5.6): the original write or one incremental update. The
// objects, trailer and catalog it returns are those of that revision, whatever
// later updates replaced or deleted.
type Revision struct {
	doc *Document
	idx int
}

// Revisions returns every revision, oldest first. A hybrid-reference file's
// table and its cross-reference stream count as one. A linearized file reads as
// an ordinary file: its first-page section is one more revision.
func (d *Document) Revisions() []Revision {
	out := make([]Revision, len(d.sections))
	for i := range out {
		out[i] = Revision{d, i}
	}
	return out
}

// RevisionCount returns the number of revisions.
func (d *Document) RevisionCount() int { return len(d.sections) }

// Revision returns revision i, 0 being the oldest. It panics if i is out of range.
func (d *Document) Revision(i int) Revision {
	if i < 0 || i >= len(d.sections) {
		panic("onepdf: revision index out of range")
	}
	return Revision{d, i}
}

// Index returns the revision's position, 0 being the oldest.
func (r Revision) Index() int { return r.idx }

// Trailer returns the trailer dictionary of the revision.
func (r Revision) Trailer() *Dict { return r.doc.sections[r.idx].trailer }

// XRefOffset returns the offset the revision's cross-reference section is
// stated at (the startxref or /Prev value).
func (r Revision) XRefOffset() int64 { return r.doc.sections[r.idx].offset }

// IsXRefStream reports whether the revision's cross-reference data is a stream rather than a table.
func (r Revision) IsXRefStream() bool { return r.doc.sections[r.idx].stream }

// EndOffset returns the offset just past the %%EOF that ends the revision.
func (r Revision) EndOffset() int64 { return r.doc.sections[r.idx].end }

// Object returns object number num as this revision has it; see Document.Object.
func (r Revision) Object(num int) (Object, error) { return r.doc.loadObject(num, r.idx, 0) }

// Resolve follows references as this revision has them.
func (r Revision) Resolve(o Object) Object { return r.doc.resolveAt(o, r.idx) }

// Lookup returns the cross-reference entry for num as this revision has it.
func (r Revision) Lookup(num int) (XRefEntry, bool) { return r.doc.lookupAt(num, r.idx) }

// Catalog returns the catalog this revision's trailer names, or nil.
func (r Revision) Catalog() *Dict { return r.Trailer().Dict("Root") }

// Objects yields the number of every object the revision holds that is not
// free, in increasing order.
func (r Revision) Objects() iter.Seq[int] {
	return func(yield func(int) bool) {
		nums := make([]int, 0)
		seen := map[int]bool{}
		for i := r.idx; i >= 0; i-- {
			for n := range r.doc.sections[i].entries {
				if !seen[n] {
					seen[n] = true
					nums = append(nums, n)
				}
			}
		}
		slices.Sort(nums)
		for _, n := range nums {
			if e, ok := r.doc.entryAt(n, r.idx); ok && e.kind != 0 {
				if !yield(n) {
					return
				}
			}
		}
	}
}

// PageCount returns the number of pages in the revision's page tree. It
// counts leaves, not the /Count entries, which files often get wrong, and
// never follows a cycle.
func (r Revision) PageCount() int { return r.doc.pageCountAt(r.idx) }

// PageCount returns the number of pages in the newest revision.
func (d *Document) PageCount() int { return d.pageCountAt(d.newest) }

func (d *Document) pageCountAt(rev int) int {
	if rev == d.newest {
		pages, _ := d.PageInfos()
		return len(pages)
	}
	d.mu.Lock()
	if n, ok := d.pages[rev]; ok {
		d.mu.Unlock()
		return n
	}
	d.mu.Unlock()
	n := d.countPages(rev)
	d.mu.Lock()
	if d.pages == nil {
		d.pages = map[int]int{}
	}
	d.pages[rev] = n
	d.mu.Unlock()
	return n
}

// countPages walks the page tree (7.7.3) with an explicit stack. A node
// reached twice, by a cycle or by sharing, counts once.
func (d *Document) countPages(rev int) int {
	cat, ok := d.sections[rev].trailer.Get("Root").(*Dict)
	if !ok {
		return 0
	}
	top := d.resolveAt(cat.Raw("Pages"), rev)
	topDict, ok := top.(*Dict)
	if !ok {
		return 0
	}
	visited := map[int]bool{}
	if r, ok := cat.Raw("Pages").(Ref); ok {
		visited[r.Number] = true
	}
	stack := []*Dict{topDict}
	count := 0
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		kids, hasKids := n.Raw("Kids"), n.Has("Kids")
		kidsArr, _ := d.resolveAt(kids, rev).(*Array)
		if !hasKids || kidsArr == nil {
			if t, ok := n.Name("Type"); ok && t == "Pages" {
				continue // an interior node with no kids holds no page
			}
			count++
			continue
		}
		// Push kids in reverse so that they are visited in order.
		for i := kidsArr.Len() - 1; i >= 0; i-- {
			raw := kidsArr.Raw(i)
			if r, ok := raw.(Ref); ok {
				if visited[r.Number] {
					continue
				}
				visited[r.Number] = true
			}
			if k, ok := d.resolveAt(raw, rev).(*Dict); ok {
				stack = append(stack, k)
			}
		}
		if count > d.limits.MaxObjects && d.limits.MaxObjects > 0 {
			break
		}
	}
	return count
}
