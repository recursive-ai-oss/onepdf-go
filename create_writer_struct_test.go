package onepdf

import (
	"bytes"
	"strconv"
	"testing"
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
		direct := w.appendStructObject(nil, e)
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
