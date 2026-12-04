package text

import (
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
