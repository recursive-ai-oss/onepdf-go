package onepdf

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

func TestOpenMinimal(t *testing.T) {
	doc, err := OpenBytes(minimalPDF())
	if err != nil {
		t.Fatal(err)
	}
	if doc.Version() != PDF17 || doc.PageCount() != 1 || doc.ObjectCount() != 5 || len(doc.Revisions()) != 1 {
		t.Fatalf("version %q pages %d objects %d revisions %d", doc.Version(), doc.PageCount(), doc.ObjectCount(), len(doc.Revisions()))
	}
	if n, _ := doc.Catalog().Name("Type"); n != "Catalog" {
		t.Fatalf("catalog type %q", n)
	}
	s, ok := doc.Catalog().Dict("Pages").Array("Kids").Get(0).(*Dict)
	if !ok || s.Ref() != (Ref{3, 0}) {
		t.Fatalf("first kid %v", s)
	}
	obj, _ := doc.Object(4)
	st := obj.(*Stream)
	if data, err := st.Decode(); err != nil || string(data) != "BT ET" {
		t.Fatalf("contents %q %v", data, err)
	}
	if e, ok := doc.XRef(4); !ok || e.Kind != EntryInUse || e.Offset == 0 {
		t.Fatalf("entry %+v", e)
	}
	if o, err := doc.Object(99); o != nil || err != nil {
		t.Fatalf("missing object: %v %v", o, err)
	}
}

func TestSources(t *testing.T) {
	data := minimalPDF()
	path := filepath.Join(t.TempDir(), "a.pdf")
	os.WriteFile(path, data, 0o600)
	d1, err := OpenFile(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d1.Close()
	d2, err := Open(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	d3, err := OpenReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	for i, d := range []*Document{d1, d2, d3} {
		if d.PageCount() != 1 || d.Version() != PDF17 {
			t.Errorf("source %d: pages %d version %q", i, d.PageCount(), d.Version())
		}
	}
	var got bytes.Buffer
	got.ReadFrom(d1.Source())
	if !bytes.Equal(got.Bytes(), data) {
		t.Error("Source does not return the file")
	}
}

func TestSourceChanged(t *testing.T) {
	data := minimalPDF()
	path := filepath.Join(t.TempDir(), "a.pdf")
	os.WriteFile(path, data, 0o600)
	d, err := OpenFile(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	os.Truncate(path, int64(len(data)-1))
	if _, err := d.Object(4); !errors.Is(err, ErrSourceChanged) {
		t.Fatalf("err = %v", err)
	}
	// A shorter reader than the size claimed is the same condition.
	short, err := Open(bytes.NewReader(data[:len(data)-30]), int64(len(data)))
	if err == nil {
		_, err = short.Object(4)
	}
	if !errors.Is(err, ErrSourceChanged) && !errors.Is(err, ErrFormat) {
		t.Fatalf("short reader: %v", err)
	}
}

func TestNotAPDF(t *testing.T) {
	for _, in := range []string{"", "hello", "%PDF-1.7\n", "%PDF-1.7\nstartxref\n5\n%%EOF", strings.Repeat("\x00\xff", 3000)} {
		_, err := OpenBytes([]byte(in))
		if !errors.Is(err, ErrFormat) {
			t.Errorf("%q: err = %v", in[:min(len(in), 20)], err)
		}
	}
}

func TestIncrementalRevisions(t *testing.T) {
	b := newPDF("1.7")
	offs := map[int]int{0: 0}
	offs[1] = b.obj(1, 0, "<</Type /Catalog/Pages 2 0 R>>")
	offs[2] = b.obj(2, 0, "<</Type /Pages/Kids [3 0 R]/Count 1>>")
	offs[3] = b.obj(3, 0, "<</Type /Page/Parent 2 0 R/V 1>>")
	first := b.table(offs, "/Size 4/Root 1 0 R")
	up := map[int]int{}
	up[2] = b.obj(2, 0, "<</Type /Pages/Kids [3 0 R 4 0 R]/Count 2>>")
	up[3] = b.obj(3, 0, "<</Type /Page/Parent 2 0 R/V 2>>")
	up[4] = b.obj(4, 0, "<</Type /Page/Parent 2 0 R/V 3>>")
	b.table(up, fmt.Sprintf("/Size 5/Root 1 0 R/Prev %d", first))
	doc, err := OpenBytes(b.bytes())
	if err != nil {
		t.Fatal(err)
	}
	revs := doc.Revisions()
	if len(revs) != 2 || doc.PageCount() != 2 || revs[0].PageCount() != 1 || revs[1].PageCount() != 2 {
		t.Fatalf("revisions %d pages %d / %d / %d", len(revs), doc.PageCount(), revs[0].PageCount(), revs[1].PageCount())
	}
	for i, want := range []int64{1, 2} {
		o, _ := revs[i].Object(3)
		if got := o.(*Dict).IntOr("V", 0); got != want {
			t.Errorf("revision %d: V = %d, want %d", i, got, want)
		}
	}
	if o, _ := revs[0].Object(4); o != nil {
		t.Error("object 4 must not exist in the first revision")
	}
	if revs[0].XRefOffset() != int64(first) || revs[0].EndOffset() <= revs[0].XRefOffset() || revs[1].EndOffset() < int64(len(b.bytes())-1) {
		t.Errorf("offsets %d %d %d", revs[0].XRefOffset(), revs[0].EndOffset(), revs[1].EndOffset())
	}
	if len(slices.Collect(revs[0].Objects())) != 3 {
		t.Errorf("revision 0 objects %v", slices.Collect(revs[0].Objects()))
	}
}

func TestXRefStreamAndObjectStream(t *testing.T) {
	members := []string{"<</Type /Catalog/Pages 2 0 R>>", "<</Type /Pages/Kids [3 0 R]/Count 1>>", "<</Type /Page/Parent 2 0 R>>"}
	for _, compress := range []bool{true, false} {
		doc, err := OpenBytes(objStmPDF(members, []int{1, 2, 3}, compress))
		if err != nil {
			t.Fatalf("compress=%v: %v", compress, err)
		}
		if doc.PageCount() != 1 || !doc.Revisions()[0].IsXRefStream() {
			t.Fatalf("pages %d", doc.PageCount())
		}
		e, _ := doc.XRef(2)
		if e.Kind != EntryCompressed || e.Container != 4 || e.Index != 1 {
			t.Fatalf("entry %+v", e)
		}
		o, _ := doc.Object(3)
		if o.(*Dict).Ref() != (Ref{3, 0}) {
			t.Fatalf("identity %v", o.(*Dict).Ref())
		}
	}
	// A wrong index in the cross-reference entry is a hint only: the stream's own header decides.
	pdf := objStmPDF([]string{members[2], members[0], members[1]}, []int{3, 1, 2}, false)
	doc, err := OpenBytes(pdf)
	if err != nil || doc.PageCount() != 1 {
		t.Fatalf("shuffled members: %v", err)
	}
}

func TestHybrid(t *testing.T) {
	// The table hides object 5 (in object stream 4) behind a free entry; the /XRefStm stream supplies it.
	b := newPDF("1.5")
	offs := map[int]int{0: 0}
	offs[1] = b.obj(1, 0, "<</Type /Catalog/Pages 2 0 R>>")
	offs[2] = b.obj(2, 0, "<</Type /Pages/Kids [3 0 R]/Count 1>>")
	offs[3] = b.obj(3, 0, "<</Type /Page/Parent 2 0 R/Hidden 5 0 R>>")
	hdr := "5 0 "
	data := hdr + "(hidden)"
	offs[4] = b.stream(4, fmt.Sprintf("/Type /ObjStm/N 1/First %d", len(hdr)), []byte(data))
	var x bytes.Buffer
	x.Write([]byte{2, 0, 4, 0}) // object 5: compressed in 4, index 0
	xs := b.buf.Len()
	b.stream(6, "/Type /XRef/Size 7/W [1 2 1]/Index [5 1]/Root 1 0 R", x.Bytes())
	offs[5] = 0 // written below as a free entry
	table := b.buf.Len()
	b.buf.WriteString("xref\n0 5\n")
	b.buf.WriteString("0000000000 65535 f \n")
	for n := 1; n <= 4; n++ {
		fmt.Fprintf(&b.buf, "%010d 00000 n \n", offs[n])
	}
	b.buf.WriteString("5 1\n0000000000 00001 f \n")
	fmt.Fprintf(&b.buf, "trailer\n<</Size 7/Root 1 0 R/XRefStm %d>>\nstartxref\n%d\n%%%%EOF\n", xs, table)
	doc, err := OpenBytes(b.bytes())
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := doc.Object(5); got != String("hidden") {
		t.Fatalf("object 5 = %v", got)
	}
	if len(doc.Revisions()) != 1 {
		t.Fatalf("a hybrid section is one revision, got %d", len(doc.Revisions()))
	}
}

func TestPrevLoopIsRepaired(t *testing.T) {
	b := newPDF("1.7")
	offs := map[int]int{0: 0}
	offs[1] = b.obj(1, 0, "<</Type /Catalog/Pages 2 0 R>>")
	offs[2] = b.obj(2, 0, "<</Type /Pages/Kids []/Count 0>>")
	start := b.buf.Len()
	b.table(offs, fmt.Sprintf("/Size 3/Root 1 0 R/Prev %d", start))
	// The loop makes the cross-reference data unusable: the file is rebuilt by scanning, with a warning.
	doc, err := OpenBytes(b.bytes())
	if err != nil {
		t.Fatal(err)
	}
	if ds := doc.Diagnostics(); len(ds) == 0 || ds[0].Severity != DiagWarning {
		t.Fatalf("diagnostics = %v", ds)
	}
	// Strict mode refuses the damage instead.
	if _, err := OpenBytes(b.bytes(), WithStrict()); !errors.Is(err, ErrFormat) {
		t.Fatalf("strict err = %v", err)
	}
}

func TestNestingNeverRecurses(t *testing.T) {
	deep := strings.Repeat("[", 2_000_000)
	b := newPDF("1.7")
	offs := map[int]int{0: 0}
	offs[1] = b.obj(1, 0, "<</Type /Catalog/Pages 2 0 R>>")
	offs[2] = b.obj(2, 0, "<</Type /Pages/Kids []/Count 0>>")
	offs[3] = b.obj(3, 0, deep)
	b.table(offs, "/Size 4/Root 1 0 R")
	doc, err := OpenBytes(b.bytes())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := doc.Object(3); !errors.Is(err, ErrLimit) {
		t.Fatalf("err = %v, want ErrLimit", err)
	}
	var le *LimitError
	if _, err := doc.Object(3); !errors.As(err, &le) || le.Limit != "MaxNesting" {
		t.Fatalf("limit error %v", err)
	}
	// With the bound lifted the parser still uses no call stack for depth.
	doc2, _ := OpenBytes(b.bytes(), WithLimits(Limits{MaxNesting: -1}))
	if o, err := doc2.Object(3); err != nil || o == nil {
		t.Fatalf("unbounded: %v %v", o, err)
	}
}

func TestMaxObjects(t *testing.T) {
	_, err := OpenBytes(minimalPDF(), WithLimits(Limits{MaxObjects: 4}))
	if !errors.Is(err, ErrLimit) {
		t.Fatalf("err = %v", err)
	}
	if _, err := OpenBytes(minimalPDF(), WithLimits(Limits{MaxObjects: 5})); err != nil {
		t.Fatal(err)
	}
}

func TestHugeXRefIndexDoesNotAllocate(t *testing.T) {
	// An /Index asking for four billion entries from a stream that holds four must fail before allocating them.
	b := newPDF("1.5")
	b.obj(1, 0, "<</Type /Catalog/Pages 2 0 R>>")
	b.obj(2, 0, "<</Type /Pages/Kids []/Count 0>>")
	xs := b.buf.Len()
	b.stream(3, "/Type /XRef/Size 4000000000/W [1 2 1]/Index [0 4000000000]/Root 1 0 R", make([]byte, 16))
	fmt.Fprintf(&b.buf, "startxref\n%d\n%%%%EOF\n", xs)
	// The stream cannot hold the entries it claims, so the table is unusable and the file is
	// rebuilt by scanning: it opens, with a warning, and nothing like four billion entries exists.
	doc, err := OpenBytes(b.bytes(), WithLimits(Limits{MaxObjects: -1}))
	if err != nil {
		t.Fatal(err)
	}
	if doc.ObjectCount() > 10 || len(doc.Diagnostics()) == 0 {
		t.Fatalf("object count %d, diagnostics %v", doc.ObjectCount(), doc.Diagnostics())
	}
	// A count past the default limit is a limit error, never repaired.
	_, err = OpenBytes(b.bytes())
	if !errors.Is(err, ErrLimit) {
		t.Fatalf("default limits: %v", err)
	}
}

func TestDecodeBombStopsAtLimit(t *testing.T) {
	b := newPDF("1.7")
	offs := map[int]int{0: 0}
	offs[1] = b.obj(1, 0, "<</Type /Catalog/Pages 2 0 R>>")
	offs[2] = b.obj(2, 0, "<</Type /Pages/Kids []/Count 0>>")
	offs[3] = b.stream(3, "/Filter /FlateDecode", zlibBytes(make([]byte, 32<<20)))
	b.table(offs, "/Size 4/Root 1 0 R")
	doc, err := OpenBytes(b.bytes(), WithLimits(Limits{MaxDecodedStream: 1 << 20}))
	if err != nil {
		t.Fatal(err)
	}
	o, _ := doc.Object(3)
	data, err := o.(*Stream).Decode()
	if !errors.Is(err, ErrLimit) || len(data) > 1<<20 {
		t.Fatalf("err %v len %d", err, len(data))
	}
}

func TestStreamLengthRepairs(t *testing.T) {
	// A wrong /Length falls back to finding endstream; a right one wins over "endstream" inside the data.
	for _, c := range []struct{ length, data string }{
		{"3", "abcdef"}, {"99", "abcdef"}, {"15", "xx\nendstream\nyy"}, {"7 0 R", "abcdef"}, {"-4", "abcdef"},
	} {
		b := newPDF("1.7")
		offs := map[int]int{0: 0}
		offs[1] = b.obj(1, 0, "<</Type /Catalog/Pages 2 0 R>>")
		offs[2] = b.obj(2, 0, "<</Type /Pages/Kids []/Count 0>>")
		offs[3] = b.obj(3, 0, fmt.Sprintf("<</Length %s>>\nstream\n%s\nendstream", c.length, c.data))
		offs[7] = b.obj(7, 0, fmt.Sprint(len(c.data)))
		b.table(offs, "/Size 8/Root 1 0 R")
		doc, err := OpenBytes(b.bytes())
		if err != nil {
			t.Fatal(err)
		}
		o, _ := doc.Object(3)
		raw, _ := o.(*Stream).Raw()
		if string(raw) != c.data {
			t.Errorf("length %s: got %q want %q", c.length, raw, c.data)
		}
	}
}

func TestDictAccessors(t *testing.T) {
	b := newPDF("1.7")
	offs := map[int]int{0: 0}
	offs[1] = b.obj(1, 0, "<</Type /Catalog/Pages 2 0 R/Int 7/Real 2.5/N /Nm/S (x)/Ref 9 0 R/Nul null/A [1 2.5 /N]/D <</K 1>>/B true>>")
	offs[2] = b.obj(2, 0, "<</Type /Pages/Kids []/Count 0>>")
	offs[9] = b.obj(9, 0, "12")
	b.table(offs, "/Size 10/Root 1 0 R")
	doc, _ := OpenBytes(b.bytes())
	c := doc.Catalog()
	if c.IntOr("Int", -1) != 7 || c.IntOr("Real", -1) != 2 || c.IntOr("Ref", -1) != 12 || c.IntOr("Nul", -1) != -1 || c.IntOr("S", -1) != -1 {
		t.Error("Int")
	}
	if c.RealOr("Int", 0) != 7 || c.RealOr("Real", 0) != 2.5 || c.RealOr("N", 0.25) != 0.25 {
		t.Error("Real")
	}
	if !c.BoolOr("B", false) || c.BoolOr("Int", true) != true || c.Has("Nul") || !c.Has("Ref") {
		t.Error("Bool/Has")
	}
	if _, ok := c.Name("S"); ok {
		t.Error("Name of a string")
	}
	if got := c.Array("A").Int(1, 0); got != 2 {
		t.Errorf("array int %d", got)
	}
	if fmt.Sprint(c.Keys()) != "[Type Pages Int Real N S Ref A D B]" {
		t.Errorf("keys %v", c.Keys())
	}
	if c.Raw("Ref") != (Ref{9, 0}) || c.Get("Ref") != Int(12) {
		t.Error("Raw/Get")
	}
}

func TestTextString(t *testing.T) {
	for _, s := range []string{"", "plain", "café ½ ÿ", "• † ‡ … Œ", "日本語", "😀 pair", "\u02d8\u02c7", "a\tb\nc"} {
		if got := TextString(s).Text(); got != s {
			t.Errorf("%q round-trips to %q", s, got)
		}
	}
	if TextString("plain") != "plain" || !strings.HasPrefix(string(TextString("日本")), "\xfe\xff") {
		t.Error("encoding choice")
	}
	if got := String("\xfe\xff\x00\x1b\x00e\x00n\x00\x1b\x00H\x00i").Text(); got != "Hi" {
		t.Errorf("language escape: %q", got)
	}
}

func FuzzOpen(f *testing.F) {
	f.Add(minimalPDF())
	members := []string{"<</Type /Catalog/Pages 2 0 R>>", "<</Type /Pages/Kids [3 0 R]/Count 1>>", "<</Type /Page/Parent 2 0 R>>"}
	f.Add(objStmPDF(members, []int{1, 2, 3}, true))
	f.Add(objStmPDF(members, []int{1, 2, 3}, false))
	f.Fuzz(func(t *testing.T, data []byte) {
		lim := Limits{MaxObjects: 5000, MaxDecodedStream: 1 << 20, MaxNesting: 64}
		doc, err := OpenBytes(data, WithLimits(lim))
		if err != nil {
			return
		}
		pages := doc.PageCount()
		for n := 0; n < min(doc.ObjectCount(), 200); n++ {
			o, _ := doc.Object(n)
			if s, ok := o.(*Stream); ok {
				s.Decode()
			}
		}
		for _, r := range doc.Revisions() {
			r.PageCount()
		}
		doc2, err := OpenBytes(data, WithLimits(lim))
		if err != nil || doc2.PageCount() != pages {
			t.Fatal("not deterministic")
		}
	})
}

func FuzzParse(f *testing.F) {
	for _, s := range []string{"<</A 1/B[1 2 0 R (x)]/C<</D /E>>>>", "[[[[ ]]]]", "<</A", "1 0 R 2", "<</A /B /C 1 2 3>>", "(unterminated"} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, in []byte) {
		doc := &Document{limits: Limits{MaxNesting: 32}}
		a, _, ea := newParser(in, doc, 0).next()
		b, _, eb := newParser(in, doc, 0).next()
		if (ea == nil) != (eb == nil) || dumpObj(a) != dumpObj(b) {
			t.Fatal("not deterministic")
		}
	})
}

func FuzzObjStm(f *testing.F) {
	f.Add([]byte("1 0 2 20 <</Type /Catalog>> <</K 1>>"), 8)
	f.Add([]byte("1 0 1 0 1 0 [[[("), 8)
	f.Fuzz(func(t *testing.T, data []byte, first int) {
		if first < 0 || first > len(data) {
			first = len(data)
		}
		b := newPDF("1.5")
		offs := map[int]int{0: 0}
		offs[1] = b.obj(1, 0, "<</Type /Catalog/Pages 2 0 R>>")
		offs[2] = b.obj(2, 0, "<</Type /Pages/Kids []/Count 0>>")
		offs[3] = b.stream(3, fmt.Sprintf("/Type /ObjStm/N 4/First %d", first), data)
		start := b.buf.Len()
		// A table cannot say "compressed", so use a cross-reference stream for the members.
		var x bytes.Buffer
		for n := 0; n <= 3; n++ {
			if n == 0 {
				x.Write([]byte{0, 0, 0, 255})
			} else {
				x.Write([]byte{1, byte(offs[n] >> 8), byte(offs[n]), 0})
			}
		}
		x.Write([]byte{2, 0, 3, 0, 2, 0, 3, 1, 2, 0, 3, 2})
		x.Write([]byte{1, byte(start >> 8), byte(start), 0})
		b.stream(8, "/Type /XRef/Size 9/W [1 2 1]/Index [0 4 4 4 8 1]/Root 1 0 R", x.Bytes())
		fmt.Fprintf(&b.buf, "startxref\n%d\n%%%%EOF\n", start)
		doc, err := OpenBytes(b.bytes(), WithLimits(Limits{MaxNesting: 32}))
		if err != nil {
			return
		}
		for n := 1; n < 8; n++ {
			doc.Object(n)
		}
	})
}

func BenchmarkOpen(b *testing.B) {
	// 1,000 pages in a flat tree.
	bd := newPDF("1.7")
	offs := map[int]int{0: 0}
	offs[1] = bd.obj(1, 0, "<</Type /Catalog/Pages 2 0 R>>")
	var kids strings.Builder
	for i := 0; i < 1000; i++ {
		fmt.Fprintf(&kids, "%d 0 R ", 3+i)
		offs[3+i] = bd.obj(3+i, 0, "<</Type /Page/Parent 2 0 R/MediaBox [0 0 612 792]/Resources <</Font <</F1 3 0 R>>>>>>")
	}
	offs[2] = bd.obj(2, 0, fmt.Sprintf("<</Type /Pages/Kids [%s]/Count 1000>>", kids.String()))
	bd.table(offs, "/Size 1003/Root 1 0 R")
	data := bd.bytes()
	if doc, err := OpenBytes(data); err != nil || doc.PageCount() != 1000 {
		b.Fatal("setup")
	}
	b.ReportAllocs()
	b.SetBytes(int64(len(data)))
	for b.Loop() {
		doc, _ := OpenBytes(data)
		doc.PageCount()
	}
}

// dumpObj writes an object as text for comparisons. It recurses, so use it on shallow objects only.
func dumpObj(o Object) string {
	switch v := o.(type) {
	case *Array:
		var sb strings.Builder
		sb.WriteString("[")
		for _, x := range v.items {
			sb.WriteString(dumpObj(x) + " ")
		}
		return sb.String() + "]"
	case *Dict:
		var sb strings.Builder
		sb.WriteString("<<")
		for i, k := range v.keys {
			sb.WriteString(k + "=" + dumpObj(v.vals[i]) + " ")
		}
		return sb.String() + ">>"
	}
	return fmt.Sprintf("%T:%v", o, o)
}

func TestConcurrentReads(t *testing.T) {
	members := []string{"<</Type /Catalog/Pages 2 0 R>>", "<</Type /Pages/Kids [3 0 R]/Count 1>>", "<</Type /Page/Parent 2 0 R>>"}
	for _, data := range [][]byte{minimalPDF(), objStmPDF(members, []int{1, 2, 3}, true)} {
		doc, err := OpenBytes(data)
		if err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		for g := 0; g < 8; g++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := 0; i < 200; i++ {
					if doc.PageCount() != 1 || doc.Version() == (Version{}) {
						t.Error("wrong answer under concurrency")
					}
					for n := 1; n <= 4; n++ {
						if o, _ := doc.Object(n); o == nil && n <= 3 {
							t.Error("object missing")
						}
					}
					doc.Revisions()[0].PageCount()
				}
			}()
		}
		wg.Wait()
	}
}
