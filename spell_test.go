package onepdf

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

// A document that keeps how its objects are written counts those bytes, and
// the object streams read for it, in what its cache holds.
func TestSpellingCountsAsHeld(t *testing.T) {
	const n = 100_000
	long := "(" + strings.Repeat("a", n) + ")"
	member := "<</K " + long + ">>"
	header := "5 0 "
	file := []byte("%PDF-1.7\n")
	var offs []int
	for i, body := range []string{
		"<</Type/Catalog/Pages 2 0 R>>",
		"<</Type/Pages/Kids[]/Count 0>>",
		"<</K " + long + "/L[" + long + "]>>",
		fmt.Sprintf("<</Type/ObjStm/N 1/First %d/Length %d>>\nstream\n%s%s\nendstream", len(header), len(header)+len(member), header, member),
	} {
		offs = append(offs, len(file))
		file = fmt.Appendf(file, "%d 0 obj\n%s\nendobj\n", i+1, body)
	}
	// A cross-reference stream, to place object 5 in the object stream.
	start := len(file)
	row := func(kind byte, a, b int) []byte {
		return []byte{kind, byte(a >> 24), byte(a >> 16), byte(a >> 8), byte(a), byte(b)}
	}
	data := row(0, 0, 0)
	for _, off := range offs {
		data = append(data, row(1, off, 0)...)
	}
	data = append(data, row(2, 4, 0)...)
	data = append(data, row(1, start, 0)...)
	file = fmt.Appendf(file, "6 0 obj\n<</Type/XRef/Size 7/Root 1 0 R/W[1 4 1]/Length %d>>\nstream\n%s\nendstream\nendobj\nstartxref\n%d\n%%%%EOF\n", len(data), data, start)

	base, err := OpenBytes(file)
	if err != nil {
		t.Fatal(err)
	}
	shared := newSharedDecodes(base, nil)
	opened, _, err := openPrefix(context.Background(), base, int64(len(file)), shared)
	if err != nil {
		t.Fatal(err)
	}
	d := opened.(*Document)
	grows := func(name string, least int, read func()) {
		before := d.cache.held()
		read()
		if got := d.cache.held() - before; got < int64(least) {
			t.Errorf("%s: %d bytes counted, want at least %d", name, got, least)
		}
	}
	// Each long string is held as a value and as written.
	grows("object", 4*n, func() {
		if _, err := d.Object(3); err != nil {
			t.Fatal(err)
		}
	})
	tokens := objectTokens(d)
	grows("object stream", n, func() {
		if got, _, ok := tokens(5); !ok || len(got) < n {
			t.Fatalf("tokens of the member: %d bytes, %v", len(got), ok)
		}
	})
}

// Two dictionaries of parameters that differ do not stamp alike, whatever
// their names spell.
func TestDecodeStampNames(t *testing.T) {
	stamp := func(params string) string {
		file := "%PDF-1.7\n1 0 obj\n<</Type/Catalog>>\nendobj\n2 0 obj\n<</Length 1/Filter/FlateDecode/DecodeParms" + params + ">>\nstream\nx\nendstream\nendobj\ntrailer\n<</Root 1 0 R>>\n"
		doc, err := OpenBytes([]byte(file))
		if err != nil {
			t.Fatal(err)
		}
		o, err := doc.Object(2)
		if err != nil {
			t.Fatal(err)
		}
		st, ok := o.(*Stream).decodeStamp()
		if !ok {
			t.Fatal("no stamp")
		}
		return st.filt
	}
	if a, b := stamp("<</Columns 4/Predictor 12>>"), stamp("<</Columns#3D4#2CPredictor 12>>"); a == b {
		t.Errorf("both stamp as %s", a)
	}
}
