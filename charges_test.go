package onepdf

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"recursiveai.org/go/onepdf/internal/hook"
)

const (
	chargedMembers = 500
	chargedSize    = 8000 // numbers the table lists
	chargedItems   = 4000
	chargedBytes   = 1 << 18
	chargedFields  = 100
)

// chargedFile is a file, and an update that stores an object stream of many
// members, with the offset where the update begins.
func chargedFile() (file []byte, from int) {
	file = []byte("%PDF-1.7\n")
	offs := map[int]int{}
	obj := func(num int, body string) {
		offs[num] = len(file)
		file = fmt.Appendf(file, "%d 0 obj\n%s\nendobj\n", num, body)
	}
	// section writes a cross-reference stream listing every number up to size.
	section := func(num, size int) int {
		at := len(file)
		var rows []byte
		for i := range size {
			kind, a := 0, 0
			if off, ok := offs[i]; ok {
				kind, a = 1, off
			} else if i == num {
				kind, a = 1, at
			}
			rows = append(rows, byte(kind), byte(a>>24), byte(a>>16), byte(a>>8), byte(a), 0, 0)
		}
		entries := fmt.Sprintf("/Size %d/Root 1 0 R/W[1 4 2]", size)
		file = fmt.Appendf(file, "%d 0 obj\n<</Type/XRef%s/Length %d>>\nstream\n%s\nendstream\nendobj\nstartxref\n%d\n%%%%EOF\n", num, entries, len(rows), rows, at)
		return at
	}
	var refs strings.Builder
	for i := range chargedFields {
		fmt.Fprintf(&refs, "%d 0 R ", 100+i)
	}
	obj(1, "<</Type/Catalog/AcroForm<</Fields["+refs.String()+"]>>>>")
	obj(2, "["+strings.Repeat(" 1", chargedItems)+"]")
	hexed := strings.Repeat("41", chargedBytes) + ">"
	obj(3, fmt.Sprintf("<</Filter/ASCIIHexDecode/Length %d>>\nstream\n%s\nendstream", len(hexed), hexed))
	for i := range chargedFields {
		obj(100+i, fmt.Sprintf("<</T(f%d)/Kids 2 0 R>>", i))
	}
	prev := section(4, chargedSize)
	from = len(file)
	offs = map[int]int{}
	var head, body strings.Builder
	for i := range chargedMembers {
		fmt.Fprintf(&head, "%d %d ", 1000+i, body.Len())
		body.WriteString("1 ")
	}
	obj(5, fmt.Sprintf("<</Type/ObjStm/N %d/First %d/Length %d>>\nstream\n%s%s\nendstream", chargedMembers, head.Len(), head.Len()+body.Len(), head.String(), body.String()))
	// The update's own table lists the stream, its members and itself.
	at := len(file)
	row := func(kind, a, b int) string {
		return string([]byte{byte(kind), byte(a >> 24), byte(a >> 16), byte(a >> 8), byte(a), byte(b >> 8), byte(b)})
	}
	rows := row(1, offs[5], 0) + row(1, at, 0)
	for i := range chargedMembers {
		rows += row(2, 5, i)
	}
	file = fmt.Appendf(file, "6 0 obj\n<</Type/XRef/Size %d/Root 1 0 R/W[1 4 2]/Index[5 2 1000 %d]/Prev %d/Length %d>>\nstream\n%s\nendstream\nendobj\nstartxref\n%d\n%%%%EOF\n",
		chargedSize, chargedMembers, prev, len(rows), rows, at)
	// A revision ends with its %%EOF.
	return file[:len(file)-1], from
}

// Reading a revision under a budget pays for what it reads, every time.
func TestReadingIsPaid(t *testing.T) {
	file, from := chargedFile()
	base, err := OpenBytes(file)
	if err != nil {
		t.Fatal(err)
	}
	meter := &hook.Meter{Left: 1 << 30}
	shared := newSharedDecodes(base, meter)
	var d *Document
	paid := func(name string, least int, read func()) {
		before := meter.Left
		read()
		if got := before - meter.Left; got < least {
			t.Errorf("%s: %d steps, want at least %d", name, got, least)
		}
	}
	load := func(num int) Object {
		o, err := d.Object(num)
		if err != nil {
			t.Fatal(err)
		}
		return o
	}
	paid("opening a revision", chargedSize/4, func() {
		opened, _, err := openPrefix(context.Background(), base, int64(len(file)), shared)
		if err != nil {
			t.Fatal(err)
		}
		d = opened.(*Document)
	})
	paid("parsing", 2*chargedItems, func() { load(2) })
	paid("loading what is held", 1, func() { load(2) })
	var s *Stream
	paid("reading a stream's dictionary", 1, func() { s = load(3).(*Stream) })
	paid("stored bytes", 2*chargedBytes>>stepShift, func() { _, _ = s.Raw() })
	paid("decoding", 5*chargedBytes>>stepShift, func() { _, _ = s.Decode() })
	paid("a member and its stream's header", parseSteps*chargedMembers, func() { load(1000) })
	_, _, _, ok := d.objStmIndex(5)
	paid("an object stream's header again", parseSteps*chargedMembers, func() { d.objStmIndex(5) })
	if !ok {
		t.Fatal("the object stream does not read")
	}
	paid("tokens", chargedItems/2, func() { objectTokens(d)(2) })
	paid("fields that share a list", chargedFields*chargedItems/2, func() { d.Form() })
	paid("searching the file", len(file)>>stepShift, func() { d.scanned() })

	var asked []int
	work := func(n int) bool { asked = append(asked, n); return true }
	if num, problem := d.checkUpdate(int64(from), work); problem != "" {
		t.Fatalf("%d %s", num, problem)
	}
	ones := 0
	for _, n := range asked {
		if n == 1 {
			ones++
		}
	}
	if want := (len(file)-from)>>stepShift + d.merged.len()>>4; asked[0] != want {
		t.Errorf("the update's bytes: asked %d, want %d", asked[0], want)
	}
	if !slices.Contains(asked, chargedMembers) {
		t.Error("the members of an object stream were not paid for when listed")
	}
	// The entries of the table and the members read one by one.
	if ones < 2*chargedMembers {
		t.Errorf("%d single steps for %d entries and members", ones, chargedMembers)
	}
	asked = nil
	checkRebuild(context.Background(), base, nil, work)
	if len(asked) == 0 || asked[0] < len(file)>>stepShift {
		t.Errorf("the search of the whole file: asked %v", asked[:min(len(asked), 3)])
	}
}

// A revision keeps less than the caller's document may, however much that is,
// and the decodings that revisions share are bounded too.
func TestRevisionCachesAreBounded(t *testing.T) {
	file, _ := chargedFile()
	for _, budget := range []int64{-1, 1 << 30} {
		base, err := OpenBytes(file, WithObjectCacheBytes(budget))
		if err != nil {
			t.Fatal(err)
		}
		opened, _, err := openPrefix(context.Background(), base, int64(len(file)), nil)
		if err != nil {
			t.Fatal(err)
		}
		if got := opened.(*Document).cache.limit(); got != prefixCacheBytes {
			t.Errorf("caller's limit %d: a revision keeps %d bytes", budget, got)
		}
		c := newSharedDecodes(base, nil).(*sharedDecodes)
		if c.budget != defaultObjectCacheBytes {
			t.Errorf("caller's limit %d: %d bytes shared", budget, c.budget)
		}
		c.budget = 3000
		for i := range 10 {
			c.put(sharedKey{off: int64(i)}, make([]byte, 1000), nil)
		}
		if c.used > c.budget || len(c.m) != 2 {
			t.Errorf("%d entries of %d bytes kept", len(c.m), c.used)
		}
	}
}

// Revisions share a decoding only where the filters are the same: they may be
// named indirectly, and by another object in a later revision.
func TestSharedDecodeFilters(t *testing.T) {
	file := []byte("%PDF-1.7\n1 0 obj\n<</Type/Catalog>>\nendobj\n2 0 obj\n<</Length 5/Filter 3 0 R>>\nstream\n4142>\nendstream\nendobj\n3 0 obj\n/ASCIIHexDecode\nendobj\ntrailer\n<</Root 1 0 R>>\n")
	first := len(file)
	file = append(file, "3 0 obj\n[]\nendobj\ntrailer\n<</Root 1 0 R>>\n"...)
	base, err := OpenBytes(file)
	if err != nil {
		t.Fatal(err)
	}
	shared := newSharedDecodes(base, nil)
	for _, c := range []struct {
		end  int
		want string
	}{{first, "AB"}, {len(file), "4142>"}} {
		opened, _, err := openPrefix(context.Background(), base, int64(c.end), shared)
		if err != nil {
			t.Fatal(err)
		}
		o, err := opened.(*Document).Object(2)
		if err != nil {
			t.Fatal(err)
		}
		if data, err := o.(*Stream).Decode(); err != nil || string(data) != c.want {
			t.Errorf("revision ending at %d: %q, %v, want %q", c.end, data, err, c.want)
		}
	}
}
