package onepdf

import (
	"bytes"
	"runtime"
	"strconv"
	"testing"

	"recursiveai.org/go/onepdf/device"
)

// The direct encoding of a structure element must equal what the dictionary
// encoder writes for the same element.
func TestStructObjectDirectMatchesDict(t *testing.T) {
	w := NewDocumentWriter(&bytes.Buffer{})
	w.structW.root = Ref{Number: 2}
	parent := &StructNode{ref: Ref{Number: 7}}
	m := NewDict()
	m.set("Type", Name("MCR"))
	m.set("Pg", Ref{Number: 9})
	m.set("MCID", Int(3))
	cases := []*StructNode{
		{ref: Ref{Number: 11}, typ: "P"},
		{ref: Ref{Number: 12}, typ: "TD", parent: parent, pg: Ref{Number: 4}, kids: []Object{Int(0)}},
		{ref: Ref{Number: 13}, typ: "Figure", parent: parent, pg: Ref{Number: 4}, kids: []Object{Int(0), m, Ref{Number: 20}},
			opts: &StructureOptions{ID: "i1", Title: "T (x)", Alt: "caf\u00e9 \u4e2d", ActualText: "a\\b", Lang: "en-US", Expansion: "Doctor"}},
		{ref: Ref{Number: 14}, typ: "Weird Name#", kids: []Object{Ref{Number: 21}, Ref{Number: 22}}},
	}
	for _, e := range cases {
		e.w = w
		direct := appendStructObject(nil, &objEncoder{maxDepth: 64}, w.structW.root, e)
		enc := objEncoder{maxDepth: 64}
		enc.buf = append(strconv.AppendInt(nil, int64(e.ref.Number), 10), " 0 obj\n"...)
		if err := enc.encode(w.structDict(e)); err != nil {
			t.Fatal(err)
		}
		want := append(enc.buf, "\nendobj\n"...)
		if !bytes.Equal(direct, want) {
			t.Errorf("element %d:\n direct %q\n   dict %q", e.ref.Number, direct, want)
		}
	}
}

// Ending elements out of order leaves the stack consistent.
func TestStructEndOutOfOrder(t *testing.T) {
	w := NewDocumentWriter(&bytes.Buffer{})
	root, err := w.BeginStructureElement("Document", StructureOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var kids []*StructNode
	for i := 0; i < 500; i++ {
		k, err := w.BeginStructureElementUnder(root, "P", StructureOptions{})
		if err != nil {
			t.Fatal(err)
		}
		kids = append(kids, k)
	}
	for i := 0; i < 499; i++ { // oldest first, the last one stays open
		if err := w.EndStructureElementFor(kids[i]); err != nil {
			t.Fatal(err)
		}
	}
	if got := w.CurrentStructureElement(); got != kids[499] {
		t.Fatalf("current element is not the open one")
	}
	if len(w.structW.stack) > 70 {
		t.Errorf("stack kept %d entries for 2 open elements", len(w.structW.stack))
	}
	if err := w.EndStructureElement(); err != nil {
		t.Fatal(err)
	}
	if got := w.CurrentStructureElement(); got != root {
		t.Fatalf("current element is not the root")
	}
}

// countingWriter counts the calls that reach the output.
type countingWriter struct {
	bytes.Buffer
	calls int
}

func (c *countingWriter) Write(p []byte) (int, error) {
	c.calls++
	return c.Buffer.Write(p)
}

// A tagged document with thousands of elements reaches the output in a few large writes, is the
// same bytes for any number of processors, and reads back whole: every element ended, in order,
// with the pages between them.
func TestStructElementsAreWrittenInBatches(t *testing.T) {
	const pages, perPage = 30, 400
	build := func() ([]byte, int) {
		out := &countingWriter{}
		w := NewDocumentWriter(out, WithDocumentID([]byte("0123456789abcdef")))
		root, err := w.BeginStructureElement("Document", StructureOptions{})
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < pages; i++ {
			p, err := w.BeginPage(100, 100, 0)
			if err != nil {
				t.Fatal(err)
			}
			for k := 0; k < perPage; k++ {
				opts := StructureOptions{}
				if k%97 == 0 {
					// An element with attributes is written on its own, after the ones queued before it.
					opts.Attributes = TableAttributes(2, 1)
				}
				e, err := w.BeginStructureElementUnder(root, "P", opts)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := p.BeginTaggedContent(e, ""); err != nil {
					t.Fatal(err)
				}
				p.Rectangle(float64(k%90), float64(i%90), 1, 1)
				p.Fill(device.NonZero)
				p.EndMarkedContent()
				if err := w.EndStructureElementFor(e); err != nil {
					t.Fatal(err)
				}
			}
			if err := p.Commit(); err != nil {
				t.Fatal(err)
			}
		}
		if err := w.EndStructureElementFor(root); err != nil {
			t.Fatal(err)
		}
		if err := w.Finish(); err != nil {
			t.Fatal(err)
		}
		return out.Bytes(), out.calls
	}
	old := runtime.GOMAXPROCS(1)
	defer runtime.GOMAXPROCS(old)
	serial, calls := build()
	// One write for each element, as before, would be 12000.
	if calls > pages*perPage/10 {
		t.Errorf("%d writes reached the output for %d elements", calls, pages*perPage)
	}
	for _, n := range []int{4, 8} {
		runtime.GOMAXPROCS(n)
		if got, _ := build(); !bytes.Equal(serial, got) {
			t.Fatalf("GOMAXPROCS=%d: output differs (%d bytes serial, %d parallel)", n, len(serial), len(got))
		}
	}
	d, err := OpenBytes(serial)
	if err != nil {
		t.Fatal(err)
	}
	if d.PageCount() != pages || len(d.Diagnostics()) != 0 {
		t.Fatalf("%d pages, diagnostics %v", d.PageCount(), d.Diagnostics())
	}
	if d.StructTreeRoot() == nil {
		t.Error("the file has no structure tree")
	}
}
