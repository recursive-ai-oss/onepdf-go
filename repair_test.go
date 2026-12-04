package onepdf

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

func hasWarning(d *Document) bool {
	for _, x := range d.Diagnostics() {
		if x.Severity == DiagWarning {
			return true
		}
	}
	return false
}

func openRepaired(t *testing.T, data []byte, opts ...Option) *Document {
	t.Helper()
	doc, err := OpenBytes(data, opts...)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	return doc
}

func TestRebuildWhenStartxrefIsGone(t *testing.T) {
	data := bytes.Replace(minimalPDF(), []byte("startxref"), []byte("startxrex"), 1)
	doc := openRepaired(t, data)
	if !hasWarning(doc) || doc.PageCount() != 1 {
		t.Fatalf("pages %d, diagnostics %v", doc.PageCount(), doc.Diagnostics())
	}
	if o, _ := doc.Object(4); o == nil {
		t.Fatal("the contents stream was not found by the scan")
	}
	if _, err := OpenBytes(data, WithStrict()); !errors.Is(err, ErrFormat) {
		t.Fatalf("strict: %v", err)
	}
}

func TestWrongOffsetIsFoundByScan(t *testing.T) {
	b := newPDF("1.7")
	offs := map[int]int{0: 0}
	offs[1] = b.obj(1, 0, "<</Type /Catalog/Pages 2 0 R>>")
	offs[2] = b.obj(2, 0, "<</Type /Pages/Kids [3 0 R]/Count 1>>")
	offs[3] = b.obj(3, 0, "<</Type /Page/Parent 2 0 R/MediaBox [0 0 9 9]>>")
	offs[3] += 7 // into the middle of the object
	b.table(offs, "/Size 4/Root 1 0 R")
	doc := openRepaired(t, b.bytes())
	if doc.PageCount() != 1 || !hasWarning(doc) {
		t.Fatalf("pages %d, diagnostics %v", doc.PageCount(), doc.Diagnostics())
	}
	strict := openRepaired(t, b.bytes(), WithStrict())
	if _, err := strict.Object(3); !errors.Is(err, ErrFormat) {
		t.Fatalf("strict object: %v", err)
	}
}

func TestMissingObjectReadsAsNullWithAnError(t *testing.T) {
	b := newPDF("1.7")
	offs := map[int]int{0: 0}
	offs[1] = b.obj(1, 0, "<</Type /Catalog/Pages 2 0 R>>")
	offs[2] = b.obj(2, 0, "<</Type /Pages/Kids []/Count 0>>")
	offs[3] = 9999
	b.table(offs, "/Size 4/Root 1 0 R")
	doc := openRepaired(t, b.bytes())
	if o, err := doc.Object(3); o != nil || err != nil {
		t.Fatalf("object 3 = %v, %v", o, err)
	}
	found := false
	for _, d := range doc.Diagnostics() {
		found = found || (d.Severity == DiagError && d.Object == 3)
	}
	if !found {
		t.Fatalf("no error diagnostic: %v", doc.Diagnostics())
	}
}

func TestCatalogFallback(t *testing.T) {
	b := newPDF("1.7")
	offs := map[int]int{0: 0}
	offs[1] = b.obj(1, 0, "<</Type /Pages/Kids [2 0 R]/Count 1>>")
	offs[2] = b.obj(2, 0, "<</Type /Page/Parent 1 0 R/MediaBox [0 0 9 9]>>")
	offs[3] = b.obj(3, 0, "<</Type /Catalog/Pages 1 0 R>>")
	offs[4] = b.obj(4, 0, "<</Type /Catalog/Pages 1 0 R/Lang (en)>>")
	b.table(offs, "/Size 5/Root 7 0 R")
	doc := openRepaired(t, b.bytes())
	if doc.Catalog() == nil || doc.Catalog().Ref().Number != 4 {
		t.Fatalf("catalog %v, diagnostics %v", doc.Catalog(), doc.Diagnostics())
	}
	if doc.PageCount() != 1 {
		t.Fatalf("pages %d", doc.PageCount())
	}
	if _, err := OpenBytes(b.bytes(), WithStrict()); !errors.Is(err, ErrFormat) {
		t.Fatalf("strict: %v", err)
	}
	// With no catalog anywhere there is no document.
	none := bytes.ReplaceAll(b.bytes(), []byte("/Type /Catalog"), []byte("/Type /Catalox"))
	if _, err := OpenBytes(none); !errors.Is(err, ErrFormat) {
		t.Fatalf("no catalog: %v", err)
	}
}

func TestRebuildReadsObjectStreams(t *testing.T) {
	data := objStmPDF([]string{
		"<</Type /Catalog/Pages 2 0 R>>",
		"<</Type /Pages/Kids [3 0 R]/Count 1>>",
		"<</Type /Page/Parent 2 0 R/MediaBox [0 0 5 5]>>",
	}, []int{1, 2, 3}, true)
	broken := bytes.Replace(data, []byte("startxref"), []byte("startxrex"), 1)
	doc := openRepaired(t, broken)
	if doc.PageCount() != 1 || !hasWarning(doc) {
		t.Fatalf("pages %d, diagnostics %v", doc.PageCount(), doc.Diagnostics())
	}
	if e, _ := doc.XRef(3); e.Kind != EntryCompressed {
		t.Fatalf("object 3 entry %+v", e)
	}
}

func TestObjectStreamHeaderIsSalvaged(t *testing.T) {
	members := []string{"<</Type /Catalog/Pages 2 0 R>>", "<</Type /Pages/Kids [3 0 R]/Count 1>>", "<</Type /Page/Parent 2 0 R/MediaBox [0 0 5 5]>>"}
	data := objStmPDF(members, []int{1, 2, 3}, false)
	for _, damage := range []string{"/N -1/First", "/N 3/First 2", "/N 999/First"} {
		d := bytes.Replace(data, []byte("/N 3/First"), []byte(damage), 1)
		if damage == "/N 3/First 2" {
			d = bytes.Replace(data, []byte("/First "), []byte("/First 2 /Pad "), 1)
		}
		doc := openRepaired(t, d)
		if doc.PageCount() != 1 {
			t.Fatalf("%s: pages %d, diagnostics %v", damage, doc.PageCount(), doc.Diagnostics())
		}
		if !hasWarning(doc) {
			t.Fatalf("%s: no warning", damage)
		}
		if _, err := OpenBytes(d, WithStrict()); err == nil {
			if o, err := mustDoc(t, d, WithStrict()).Object(3); err == nil {
				t.Fatalf("%s: strict read %v", damage, o)
			}
		}
	}
}

func mustDoc(t *testing.T, data []byte, opts ...Option) *Document {
	t.Helper()
	d, err := OpenBytes(data, opts...)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestLostPages(t *testing.T) {
	b := newPDF("1.7")
	offs := map[int]int{0: 0}
	offs[1] = b.obj(1, 0, "<</Type /Catalog/Pages 2 0 R>>")
	offs[2] = b.obj(2, 0, "<</Type /Pages/Kids [3 0 R 90 0 R null 3 0 R 5 0 R 6 0 R 2 0 R]/Count 7>>")
	offs[3] = b.obj(3, 0, "<</Type /Page/Parent 2 0 R/MediaBox [0 0 9 9]/Rotate 450>>")
	offs[5] = b.obj(5, 0, "<</Type /Font>>")
	offs[6] = b.obj(6, 0, "42")
	b.table(offs, "/Size 7/Root 1 0 R")
	doc := openRepaired(t, b.bytes())
	if doc.numPages() != 1 || doc.PageCount() != 1 {
		t.Fatalf("pages %d / %d", doc.numPages(), doc.PageCount())
	}
	if pg, err := doc.Page(0); err != nil || pg.Rotate() != 90 {
		t.Fatalf("page 0: %v, %v", pg, err)
	}
	var got []string
	for _, l := range doc.LostPages() {
		got = append(got, fmt.Sprintf("%d:%s:%d:%d", l.Index, l.Reason, l.Object, l.Parent))
	}
	want := "1:missing-object:90:2 2:null:0:2 3:repeated:3:2 4:not-a-page:5:2 5:not-a-dictionary:6:2 6:repeated:2:2"
	if strings.Join(got, " ") != want {
		t.Fatalf("lost pages\n got %s\nwant %s", strings.Join(got, " "), want)
	}
	strict := mustDoc(t, b.bytes(), WithStrict())
	strict.numPages()
	if !errors.Is(strict.StrictError(), ErrFormat) {
		t.Fatalf("strict: %v", strict.StrictError())
	}
}

func TestDamagedLexicalForms(t *testing.T) {
	b := newPDF("1.7")
	offs := map[int]int{0: 0}
	offs[1] = b.obj(1, 0, "<</Type /Catalog/Pages 2 0 R>>")
	offs[2] = b.obj(2, 0, "<</Type /Pages/Kids []/Count 0>>")
	offs[3] = b.obj(3, 0, "[--5 1.2.3 5-3 1e5 99999999999999999999 ++7]")
	offs[4] = b.obj(4, 0, "<</A 1 ] /B 2 5 /C>>")
	offs[5] = b.obj(5, 0, "[1 >> 2]")
	b.table(offs, "/Size 6/Root 1 0 R")
	doc := openRepaired(t, b.bytes())
	o3, _ := doc.Object(3)
	a := o3.(*Array)
	want := []Object{Int(-5), Real(1.2), Int(5), Int(1), Real(1e20), Int(7)}
	for i, w := range want {
		if a.Raw(i) != w {
			t.Errorf("item %d = %v (%T), want %v", i, a.Raw(i), a.Raw(i), w)
		}
	}
	o4, _ := doc.Object(4)
	d4 := o4.(*Dict)
	if d4.IntOr("A", 0) != 1 || d4.IntOr("B", 0) != 2 || d4.Has("C") {
		t.Errorf("dict %v", d4.Keys())
	}
	o5, _ := doc.Object(5)
	if a5 := o5.(*Array); a5.Len() != 2 {
		t.Errorf("array has %d items", a5.Len())
	}
	if !hasWarning(doc) {
		t.Error("damaged containers raised no warning")
	}
}

func TestJunkBeforeHeaderAndAfterEOF(t *testing.T) {
	data := append([]byte("junk line\n\n"), minimalPDF()...)
	data = append(data, []byte("\ntrailing garbage 1 0 obj")...)
	doc := openRepaired(t, data, WithStrict()) // information only: strict still opens
	if doc.PageCount() != 1 {
		t.Fatalf("pages %d", doc.PageCount())
	}
	var info bool
	for _, d := range doc.Diagnostics() {
		info = info || d.Severity == DiagInfo
		if d.Severity != DiagInfo {
			t.Errorf("unexpected %v", d)
		}
	}
	if !info {
		t.Error("no information note for the junk")
	}
}

func TestResolveChainBoundAndLoop(t *testing.T) {
	b := newPDF("1.7")
	offs := map[int]int{0: 0}
	offs[1] = b.obj(1, 0, "<</Type /Catalog/Pages 2 0 R>>")
	offs[2] = b.obj(2, 0, "<</Type /Pages/Kids []/Count 0>>")
	offs[3] = b.obj(3, 0, "4 0 R")
	offs[4] = b.obj(4, 0, "3 0 R")
	offs[5] = b.obj(5, 0, "6 0 R")
	offs[6] = b.obj(6, 0, "7 0 R")
	offs[7] = b.obj(7, 0, "42")
	b.table(offs, "/Size 8/Root 1 0 R")
	doc := openRepaired(t, b.bytes())
	if v := doc.Resolve(Ref{Number: 3}); v != nil {
		t.Fatalf("loop resolved to %v", v)
	}
	if v := doc.Resolve(Ref{Number: 5}); v != Int(42) {
		t.Fatalf("chain resolved to %v", v)
	}
	short := mustDoc(t, b.bytes(), WithLimits(Limits{MaxRecursion: 1}), WithStrict())
	if v := short.Resolve(Ref{Number: 5}); v != nil || short.StrictError() == nil {
		t.Fatalf("chain past the limit: %v, %v", v, short.StrictError())
	}
}

// A file made of headers that each start an unterminated string must not cost quadratic time.
func TestScanOfUnterminatedObjectsIsLinear(t *testing.T) {
	if testing.Short() {
		t.Skip("stress")
	}
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.7\n1 0 obj\n<</Type /Catalog/Pages 2 0 R>>\nendobj\n2 0 obj\n<</Type /Pages/Kids []/Count 0>>\nendobj\n")
	for i := 3; buf.Len() < 4<<20; i++ {
		fmt.Fprintf(&buf, "%d 0 obj (", i)
	}
	start := time.Now()
	doc, err := OpenBytes(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if time.Since(start) > 10*time.Second || doc.PageCount() != 0 {
		t.Fatalf("took %v", time.Since(start))
	}
}

func FuzzOpenRepair(f *testing.F) {
	f.Add(minimalPDF())
	f.Add(objStmPDF([]string{"<</Type /Catalog/Pages 2 0 R>>", "<</Type /Pages/Kids [3 0 R]/Count 1>>", "<</Type /Page/Parent 2 0 R/MediaBox [0 0 5 5]>>"}, []int{1, 2, 3}, true))
	m := minimalPDF()
	f.Add(m[:len(m)/2])
	f.Add(bytes.Replace(m, []byte("startxref"), []byte("startxrex"), 1))
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 1<<16 {
			return
		}
		lim := WithLimits(Limits{MaxObjects: 1 << 16, MaxDecodedStream: 1 << 22})
		read := func() (int, int, error) {
			doc, err := OpenBytes(data, lim)
			if err != nil {
				return 0, 0, err
			}
			defer doc.Close()
			doc.LostPages()
			npages := doc.numPages()
			n := doc.ObjectCount()
			if n > 2000 {
				n = 2000
			}
			for i := 1; i < n; i++ {
				o, _ := doc.Object(i)
				if s, ok := o.(*Stream); ok {
					s.Decode()
				}
			}
			return npages, len(doc.Diagnostics()), nil
		}
		p1, d1, e1 := read()
		p2, d2, e2 := read()
		if p1 != p2 || d1 != d2 || (e1 == nil) != (e2 == nil) {
			t.Fatalf("not deterministic: %d/%d/%v then %d/%d/%v", p1, d1, e1, p2, d2, e2)
		}
		if _, err := OpenBytes(data, lim, WithStrict()); err == nil && d1 != 0 {
			// A strict open may succeed only where the lenient open noted nothing worse than information.
			doc, _ := OpenBytes(data, lim)
			for _, d := range doc.Diagnostics() {
				if d.Severity == DiagWarning {
					t.Fatalf("strict opened a file that needed a repair: %v", d)
				}
			}
		}
	})
}

// A damaged file whose objects name their type through a reference: the repair scan reads
// objects with no table, so resolving that reference must find nothing, not fail. The
// file is a reduced fuzz finding.
func TestRepairScanReferenceInType(t *testing.T) {
	data, err := os.ReadFile("testdata/repair/type-through-reference.pdf")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := OpenBytes(data)
	if err != nil {
		if !errors.Is(err, ErrFormat) {
			t.Fatalf("error %v does not match ErrFormat", err)
		}
		return
	}
	defer doc.Close()
	doc.PageCount()
}

// A nil table has no entries, whichever document it belongs to.
func TestXrefMapNil(t *testing.T) {
	var m *xrefMap
	if _, ok := m.get(1); ok {
		t.Fatal("entry in a nil table")
	}
}
