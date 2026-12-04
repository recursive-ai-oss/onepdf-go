package onepdf

import (
	"context"
	"testing"
)

// pageopsTableMatches fails unless the flattened page tree the document holds is what a fresh walk of
// its page tree gives: same pages in order, same inherited values, same object index.
func pageopsTableMatches(t *testing.T, d *Document) {
	t.Helper()
	held := d.pagesFlat()
	var fresh pageTable
	d.buildPages(&fresh)
	if len(held.pages) != len(fresh.pages) {
		t.Fatalf("held table has %d pages, a fresh walk %d", len(held.pages), len(fresh.pages))
	}
	for i, p := range held.pages {
		f := fresh.pages[i]
		if p.dict != f.dict || p.index != i {
			t.Fatalf("page %d: held dict %p index %d, fresh dict %p", i, p.dict, p.index, f.dict)
		}
		for k, pair := range [...][2]Object{{p.inhMedia, f.inhMedia}, {p.inhCrop, f.inhCrop}, {p.inhRotate, f.inhRotate}, {p.inhRes, f.inhRes}} {
			if !pageopsSameObject(pair[0], pair[1]) {
				t.Fatalf("page %d: inherited entry %d is %v, a fresh walk gives %v", i, k, pair[0], pair[1])
			}
		}
	}
	for n, i := range fresh.byObj {
		if held.byObj[n] != i {
			t.Fatalf("object %d: held index %d, fresh %d", n, held.byObj[n], i)
		}
	}
	if len(held.byObj) != len(fresh.byObj) {
		t.Fatalf("held index has %d objects, fresh %d", len(held.byObj), len(fresh.byObj))
	}
}

func pageopsSameObject(a, b Object) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	if ra, ok := a.(Ref); ok {
		rb, ok := b.(Ref)
		return ok && ra == rb
	}
	return a == b
}

// A page operation hands the next one a flattened page tree that is exactly what reading the tree gives.
func TestPageopsInstalledTableMatchesTree(t *testing.T) {
	src := pageopsOpen(t, pageopsRichPDF(40))
	dst := pageopsOpen(t, pageopsRichPDF(5))
	pageopsTableMatches(t, dst)
	steps := []struct {
		name string
		do   func() error
	}{
		{"append", func() error { return dst.ImportPages(src, []int{3, 1, 2}) }},
		{"insert", func() error { return dst.ImportPages(src, nil, WithImportAt(2)) }},
		{"move", func() error { return dst.MovePage(0, 20) }},
		{"duplicate", func() error { return dst.DuplicatePage(7) }},
		{"rotate", func() error { return dst.RotatePage(9, 90) }},
		{"remove", func() error { return dst.RemovePage(4) }},
		{"append again", func() error { return dst.ImportPages(src, []int{39}) }},
	}
	for _, s := range steps {
		if err := s.do(); err != nil {
			t.Fatalf("%s: %v", s.name, err)
		}
		pageopsTableMatches(t, dst)
		if got, want := dst.PageCount(), len(dst.pagesFlat().pages); got != want {
			t.Fatalf("%s: PageCount %d, table %d", s.name, got, want)
		}
	}
	// What was held through all of it saves and reads back as the same pages.
	out := pageopsOpen(t, pageopsSave(t, dst))
	if out.PageCount() != dst.PageCount() {
		t.Fatalf("saved %d pages, held %d", out.PageCount(), dst.PageCount())
	}
	pageopsEqual(t, pageopsTexts(t, out), pageopsTexts(t, dst))
}

// A failed import leaves the document with the page tree it had, read afresh.
func TestPageopsFailedImportKeepsTree(t *testing.T) {
	src := pageopsOpen(t, pageopsRichPDF(6))
	dst := pageopsOpen(t, pageopsRichPDF(3))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := dst.ImportPagesContext(ctx, src, nil); err == nil {
		t.Fatal("a cancelled import succeeded")
	}
	pageopsTableMatches(t, dst)
	if dst.PageCount() != 3 {
		t.Fatalf("%d pages after a failed import", dst.PageCount())
	}
}

// Rotating every page of a document reads its page tree once, not once per page, and the page that was
// rotated reports it.
func TestPageopsRotateLoopBounds(t *testing.T) {
	d := pageopsOpen(t, pageopsRichPDF(300))
	pages := d.pagesFlat().pages
	allocs := testing.AllocsPerRun(1, func() {
		for i := 0; i < d.PageCount(); i++ {
			if err := d.RotatePage(i, 90); err != nil {
				t.Fatal(err)
			}
		}
	})
	// Rebuilding the tree per page allocated over 100,000 times; the loop itself needs a few per page.
	if allocs > 300*40 {
		t.Fatalf("rotating 300 pages made %.0f allocations", allocs)
	}
	if d.pageTab.pages[0] != pages[0] {
		t.Fatal("the page tree was rebuilt")
	}
	pageopsTableMatches(t, d)
	// The pages inherit 90; the loop ran twice, adding 90 each time.
	if got := pages[299].Rotate(); got != 270 {
		t.Fatalf("rotate %d, want 270", got)
	}
}

func BenchmarkPageopsRotateAll(b *testing.B) {
	data := pageopsRichPDF(300)
	b.ReportAllocs()
	for b.Loop() {
		d, err := OpenBytes(data, WithEditing())
		if err != nil {
			b.Fatal(err)
		}
		for i := 0; i < d.PageCount(); i++ {
			if err := d.RotatePage(i, 90); err != nil {
				b.Fatal(err)
			}
		}
	}
}
