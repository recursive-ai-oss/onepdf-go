package onepdf

import (
	"bytes"
	"compress/zlib"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"recursiveai.org/go/onepdf/internal/hook"
)

// tableFile writes the bodies as objects 1, 2 and so on, with a
// cross-reference table that pad follows.
func tableFile(pad string, bodies ...string) []byte {
	file := []byte("%PDF-1.7\n")
	var offs []int
	for i, body := range bodies {
		offs = append(offs, len(file))
		file = fmt.Appendf(file, "%d 0 obj\n%s\nendobj\n", i+1, body)
	}
	at := len(file)
	file = fmt.Appendf(file, "xref\n0 %d\n0000000000 65535 f \n", len(bodies)+1)
	for _, off := range offs {
		file = fmt.Appendf(file, "%010d 00000 n \n", off)
	}
	return fmt.Appendf(file, "%strailer\n<</Root 1 0 R/Size %d>>\nstartxref\n%d\n%%%%EOF\n", pad, len(bodies)+1, at)
}

// metered opens the whole of a file as a revision read under a budget.
func metered(t *testing.T, file []byte, steps int) (base, rev *Document, m *hook.Meter) {
	t.Helper()
	base, err := OpenBytes(file)
	if err != nil {
		t.Fatal(err)
	}
	m = &hook.Meter{Left: steps}
	opened, _, err := openPrefix(context.Background(), base, int64(len(file)), newSharedDecodes(base, m))
	if err != nil {
		t.Fatal(err)
	}
	return base, opened.(*Document), m
}

// What is read of the file is paid for, whatever it is read for.
func TestReadsArePaid(t *testing.T) {
	const n = 1 << 20
	const plenty = 1 << 30
	pad := strings.Repeat(" ", n)

	// Blank space in a cross-reference table.
	_, _, m := metered(t, tableFile(pad, "<</Type/Catalog>>"), plenty)
	if spent := plenty - m.Left; spent < n>>stepShift {
		t.Errorf("a padded table: %d steps", spent)
	}

	// The search for the end of a stream whose length is wrong.
	file := tableFile("", "<</Type/Catalog>>", "<</Length 0>>\nstream\nx\nendstream", "("+strings.Repeat("a", n)+")")
	file = []byte(strings.Replace(string(file), "x\nendstream", "x\nendstreaM", 1))
	_, rev, m := metered(t, file, plenty)
	before := m.Left
	if _, err := rev.Object(2); err != nil {
		t.Fatal(err)
	}
	if spent := before - m.Left; spent < n>>stepShift {
		t.Errorf("a search for endstream: %d steps", spent)
	}

	// The entries of the cross-reference data are paid for besides its bytes.
	const entries = 10_000
	free := fmt.Sprintf("100 %d\n", entries) + strings.Repeat("0000000000 65535 f \n", entries)
	_, _, m = metered(t, tableFile(free, "<</Type/Catalog>>"), plenty)
	if spent := plenty - m.Left; spent < entries*7/10 {
		t.Errorf("%d entries: %d steps", entries, spent)
	}

	// A source read under a spent budget hands out nothing.
	plain, err := OpenBytes(file)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := (meteredSource{plain.src, &hook.Meter{}}).window(0, 1024); !errors.Is(err, errSpent) {
		t.Errorf("a window past the budget: %v", err)
	}

	// A read that the budget has no room for does not happen.
	_, rev, m = metered(t, file, plenty)
	m.Left = 10
	if _, err := rev.Object(3); !errors.Is(err, errSpent) {
		t.Errorf("reading past the budget: %v", err)
	}
}

// The search of the whole file pays from the report's budget for the objects
// it has to load, and a budget that ends it is no finding about the file.
func TestRebuildSearchIsMetered(t *testing.T) {
	const n = 1 << 16
	file := tableFile("", "<</Type/Catalog>>", "<</Type/ObjStm/N 1/First 4/Length 3 0 R>>\nstream\n9 0 1\nendstream", "["+strings.Repeat("0 ", n)+"]")
	base, err := OpenBytes(file)
	if err != nil {
		t.Fatal(err)
	}
	unbounded := func(int) bool { return true }
	m := &hook.Meter{Left: 1 << 30}
	num, why := checkRebuild(context.Background(), base, newSharedDecodes(base, m), unbounded)
	if m.Parsed < 2*n {
		t.Errorf("%d bytes parsed under the budget", m.Parsed)
	}
	need := 1<<30 - m.Left
	for _, steps := range []int{0, 10, len(file) >> stepShift, need / 4, need / 2, need - 1} {
		m := &hook.Meter{Left: steps}
		_, got := checkRebuild(context.Background(), base, newSharedDecodes(base, m), unbounded)
		if got != rebuildStopped {
			t.Errorf("%d of %d steps: %q", steps, need, got)
		}
	}
	if n2, w2 := checkRebuild(context.Background(), base, newSharedDecodes(base, &hook.Meter{Left: need}), unbounded); n2 != num || w2 != why {
		t.Errorf("with just enough: %d %q, want %d %q", n2, w2, num, why)
	}
}

// A decoding shared between revisions still obeys a tighter bound.
func TestSharedDecodingBound(t *testing.T) {
	// A stage stopped at its bound is paid as if it ran up to it, also where
	// it gives nothing back.
	var packed bytes.Buffer
	z := zlib.NewWriter(&packed)
	_, _ = z.Write(make([]byte, 1<<20))
	_ = z.Close()
	_, rev, m := metered(t, tableFile("", "<</Type/Catalog>>", fmt.Sprintf("<</Filter/FlateDecode/Length %d>>\nstream\n%s\nendstream", packed.Len(), packed.Bytes())), 1<<30)
	o, err := rev.Object(2)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := decodeWithin(o.(*Stream), 1<<19); !errors.Is(err, ErrLimit) || m.Decoded < 1<<19 {
		t.Errorf("stopped at the bound: %d bytes counted, %v", m.Decoded, err)
	}

	hexed := strings.Repeat("41", 1000) + ">"
	file := tableFile("", "<</Type/Catalog>>", fmt.Sprintf("<</Filter/ASCIIHexDecode/Length %d>>\nstream\n%s\nendstream", len(hexed), hexed))
	_, rev, m = metered(t, file, 1<<30)
	o, err = rev.Object(2)
	if err != nil {
		t.Fatal(err)
	}
	s := o.(*Stream)
	// A failure under a bound is not kept.
	if _, err := decodeWithin(s, 999); !errors.Is(err, ErrLimit) {
		t.Fatalf("under the bound: %v", err)
	}
	if data, err := decodeWithin(s, 1000); err != nil || len(data) != 1000 {
		t.Fatalf("at the bound: %d %v", len(data), err)
	}
	decoded := m.Decoded
	if data, err := s.Decode(); err != nil || len(data) != 1000 {
		t.Fatalf("%d %v", len(data), err)
	}
	if _, err := decodeWithin(s, 999); !errors.Is(err, ErrLimit) {
		t.Errorf("under the bound, once decoded: %v", err)
	}
	if m.Decoded != decoded {
		t.Errorf("decoded again: %d bytes more", m.Decoded-decoded)
	}
}

// Field names grow with depth, and a revision pays for the bytes it builds.
func TestFieldNamesArePaid(t *testing.T) {
	const depth = 500
	partial := strings.Repeat("n", 100)
	bodies := []string{"<</Type/Catalog/AcroForm<</Fields[2 0 R]>>>>"}
	for i := range depth {
		kids := ""
		if i < depth-1 {
			kids = fmt.Sprintf("/Kids[%d 0 R]", i+3)
		}
		bodies = append(bodies, "<</T("+partial+")"+kids+">>")
	}
	_, rev, m := metered(t, tableFile("", bodies...), 1<<30)
	before := m.Left
	if f := rev.Form(); f == nil {
		t.Fatal("no form")
	}
	if spent, least := before-m.Left, depth*depth/2*len(partial)>>stepShift; spent < least {
		t.Errorf("%d steps, want at least %d", spent, least)
	}
}
