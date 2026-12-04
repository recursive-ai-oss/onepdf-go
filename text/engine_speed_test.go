package text

import (
	"context"
	"runtime"
	"testing"

	"recursiveai.org/go/onepdf"
)

// A text page of 40 lines should cost a bounded number of allocations; the
// bound is generous against today's figure, so that only a return to per-word
// or per-glyph garbage trips it.
func TestExtractAllocationBound(t *testing.T) {
	const pages = 20
	data := benchDocument(pages, 40)
	doc, err := onepdf.OpenBytes(data)
	if err != nil {
		t.Fatal(err)
	}
	// Warm the document's own caches (fonts, parsed page tree) first.
	if _, err := Extract(doc, WithParallelism(1)); err != nil {
		t.Fatal(err)
	}
	allocs := testing.AllocsPerRun(3, func() {
		if _, err := Extract(doc, WithParallelism(1)); err != nil {
			t.Fatal(err)
		}
	})
	if perPage := allocs / pages; perPage > 1200 {
		t.Fatalf("%.0f allocations per page, want at most 1200", perPage)
	}
}

// The plain-text forms made on demand must equal the ones of a page that kept
// its glyphs, in every mode.
func TestPlainFormsOnDemand(t *testing.T) {
	data := benchDocument(3, 12)
	doc, err := onepdf.OpenBytes(data)
	if err != nil {
		t.Fatal(err)
	}
	dropped, err := Extract(doc) // glyphs dropped: the forms re-read the page
	if err != nil {
		t.Fatal(err)
	}
	kept, err := Extract(doc, WithRetainGlyphs(true))
	if err != nil {
		t.Fatal(err)
	}
	for i := range dropped {
		for _, m := range []Mode{ReadingOrder, ContentOrder, Layout} {
			a, b := dropped[i].TextIn(m), kept[i].TextIn(m)
			if a == "" || a != b {
				t.Fatalf("page %d mode %v: %q != %q", i, m, a, b)
			}
		}
	}
}

// Plain in content order skips the layout; its text must equal the content
// text of a full extraction, at every degree of parallelism.
func TestPlainContentOrderSkipsLayout(t *testing.T) {
	doc, err := onepdf.OpenBytes(benchDocument(5, 12))
	if err != nil {
		t.Fatal(err)
	}
	full, err := Extract(doc, WithMode(ContentOrder))
	if err != nil {
		t.Fatal(err)
	}
	var want string
	for _, p := range full {
		if t := p.Text(); t != "" {
			if want != "" {
				want += "\n\n"
			}
			want += t
		}
	}
	for _, n := range []int{1, 3} {
		got, err := Plain(doc, WithMode(ContentOrder), WithParallelism(n))
		if err != nil {
			t.Fatal(err)
		}
		if got == "" || got != want {
			t.Fatalf("degree %d: %q != %q", n, got, want)
		}
	}
}

// The same, with a context that is already over: the error comes back.
func TestPlainContentOrderCancelled(t *testing.T) {
	doc, err := onepdf.OpenBytes(benchDocument(2, 4))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := PlainContext(ctx, doc, WithMode(ContentOrder)); err == nil {
		t.Fatal("want an error from a cancelled context")
	}
}

// The layout's work arrays and the words of its lines live in the worker's
// scratch, so a page of 40 lines allocates a bounded number of bytes: about
// 60 KB now, 160 KB before the arrays moved there.
func TestExtractBytesBound(t *testing.T) {
	const pages = 150
	doc, err := onepdf.OpenBytes(benchDocument(pages, 40))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Extract(doc, WithParallelism(1)); err != nil { // warm the document's caches
		t.Fatal(err)
	}
	var a, b runtime.MemStats
	runtime.ReadMemStats(&a)
	if _, err := Extract(doc, WithParallelism(1)); err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&b)
	if per := (b.TotalAlloc - a.TotalAlloc) / pages; per > 130<<10 {
		t.Fatalf("%d bytes allocated per page, want at most 130 KiB", per)
	}
}
