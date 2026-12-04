package onepdf

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// pcBuild writes a file whose objects are the given bodies, numbered from 1,
// with a correct cross-reference table.
func pcBuild(bodies []string) []byte {
	var sb strings.Builder
	sb.WriteString("%PDF-1.7\n")
	offs := make([]int, len(bodies))
	for i, b := range bodies {
		offs[i] = sb.Len()
		fmt.Fprintf(&sb, "%d 0 obj\n%s\nendobj\n", i+1, b)
	}
	x := sb.Len()
	fmt.Fprintf(&sb, "xref\n0 %d\n0000000000 65535 f \n", len(bodies)+1)
	for _, o := range offs {
		fmt.Fprintf(&sb, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&sb, "trailer\n<</Size %d/Root 1 0 R>>\nstartxref\n%d\n%%%%EOF\n", len(bodies)+1, x)
	return []byte(sb.String())
}

func pcTree(kids string, leaves ...string) []byte {
	b := []string{"<</Type/Catalog/Pages 2 0 R>>", "<</Type/Pages/Kids [" + kids + "]/Count 9>>"}
	return pcBuild(append(b, leaves...))
}

// The light scan must answer what the full flattening answers, or give up.
func TestPageCountFastMatchesFull(t *testing.T) {
	page := "<</Type/Page/Parent 2 0 R/MediaBox[0 0 612 792]/Resources<</Font<</F1 5 0 R>>>>/Annots[<<>>]>>"
	cases := []struct {
		name string
		data []byte
		fast bool // the scan is expected to answer
	}{
		{"flat", pcTree("3 0 R 4 0 R", page, page), true},
		{"nested", pcBuild([]string{"<</Type/Catalog/Pages 2 0 R>>", "<</Type/Pages/Kids [3 0 R 4 0 R]>>",
			"<</Type/Pages/Kids [5 0 R 6 0 R]/Parent 2 0 R>>", page, page, page}), true},
		{"repeated kid", pcTree("3 0 R 3 0 R", page), false},
		{"missing kid", pcTree("3 0 R 9 0 R", page), false},
		{"no type", pcTree("3 0 R", "<</MediaBox[0 0 1 1]>>"), false},
		{"kids null on leaf", pcTree("3 0 R", "<</Type/Page/Kids null>>"), true},
		{"type twice", pcTree("3 0 R", "<</Type/Page/Type/Pages>>"), false},
		{"type pages leaf", pcTree("3 0 R 4 0 R", "<</Type/Pages>>", page), false},
		{"escaped name", pcTree("3 0 R", "<</Type/#50age>>"), true},
		{"stray closer", pcTree("3 0 R", "<</Type/Page/A[1 2>>]>>"), true},
		{"junk keyword", pcTree("3 0 R", "<</Type/Page/A[1 foo]>>"), true},
		{"direct kid", pcTree("<</Type/Page>>"), false},
		{"not a dictionary", pcTree("3 0 R", "[1 2]"), false},
		{"empty kids", pcTree(""), true},
		{"stream leaf", pcTree("3 0 R", "<</Type/Page/Length 0>>\nstream\n\nendstream"), false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			full, err := OpenBytes(c.data)
			if err != nil {
				t.Fatal(err)
			}
			want := full.numPages()
			fwant := len(full.Diagnostics())
			d, err := OpenBytes(c.data)
			if err != nil {
				t.Fatal(err)
			}
			n, ok := d.pcFast()
			if ok != c.fast {
				t.Errorf("scan answered = %v, want %v", ok, c.fast)
			}
			if ok && n != want {
				t.Errorf("scan counted %d, full walk %d", n, want)
			}
			if got := d.PageCount(); got != want {
				t.Errorf("PageCount = %d, want %d", got, want)
			}
			_ = fwant
		})
	}
}

// Every file in the test data gives the same count either way.
func TestPageCountFastOnFiles(t *testing.T) {
	files, _ := filepath.Glob("testdata/*/*.pdf")
	files2, _ := filepath.Glob("testdata/*.pdf")
	for _, f := range append(files, files2...) {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		a, err := OpenBytes(data)
		if err != nil {
			continue
		}
		b, _ := OpenBytes(data)
		want := a.numPages()
		if n, ok := b.pcFast(); ok && n != want {
			t.Errorf("%s: scan %d, full walk %d", f, n, want)
		}
	}
}

// A thousand clean pages must be counted without parsing their dictionaries.
func TestPageCountFastAllocs(t *testing.T) {
	var kids strings.Builder
	bodies := []string{"<</Type/Catalog/Pages 2 0 R>>", ""}
	for i := 0; i < 1000; i++ {
		fmt.Fprintf(&kids, "%d 0 R ", i+3)
		bodies = append(bodies, "<</Type/Page/Parent 2 0 R/MediaBox[0 0 612 792]/Resources<</Font<</F1 1 0 R>>>>>>")
	}
	bodies[1] = "<</Type/Pages/Kids [" + kids.String() + "]/Count 1000>>"
	data := pcBuild(bodies)
	n := testing.AllocsPerRun(5, func() {
		d, err := OpenBytes(data)
		if err != nil || d.PageCount() != 1000 {
			t.Fatal(err)
		}
	})
	// Opening, the root and its kids array cost about 1,100 allocations; parsing every page would cost 10,000 or more.
	if n > 2500 {
		t.Errorf("%v allocations to open and count 1000 pages", n)
	}
}

// Whatever the bytes are, the light scan either gives up or agrees with the full walk.
func FuzzPageCountFast(f *testing.F) {
	page := "<</Type/Page/Parent 2 0 R/MediaBox[0 0 612 792]/Resources<</Font<</F1 1 0 R>>>>/Annots[<<>>]>>"
	f.Add(pcTree("3 0 R 4 0 R", page, page))
	f.Add(pcBuild([]string{"<</Type/Catalog/Pages 2 0 R>>", "<</Type/Pages/Kids [3 0 R 4 0 R]>>",
		"<</Type/Pages/Kids [5 0 R]/Parent 2 0 R>>", page, page}))
	f.Add(pcTree("3 0 R 3 0 R 9 0 R", "<</Type/Page/A(x\\)y)/B<4142>/C[1 -2.5 .5 true null 4 0 R]>>"))
	f.Fuzz(func(t *testing.T, data []byte) {
		a, err := OpenBytes(data)
		if err != nil {
			return
		}
		b, _ := OpenBytes(data)
		want := a.numPages()
		if n, ok := b.pcFast(); ok && n != want {
			t.Fatalf("scan %d, full walk %d", n, want)
		}
		c, _ := OpenBytes(data)
		var heads []*Page
		for i := 0; i < pcHeadMax; i++ {
			heads = append(heads, c.pcHead(i))
		}
		if c.numPages() != want {
			t.Fatalf("count %d after heads, %d without", c.numPages(), want)
		}
		for i, h := range heads {
			if h == nil {
				continue
			}
			p, err := a.Page(i)
			if err != nil || c.pageTab.pages[i] != h || p.Ref() != h.Ref() || p.MediaBox() != h.MediaBox() || p.Rotate() != h.Rotate() || p.CropBox() != h.CropBox() {
				t.Fatalf("head page %d differs from the flattened page", i)
			}
		}
	})
}

func TestXrefMap(t *testing.T) {
	m := newXrefMap(3, 5)
	m.set(2, xrefEntry{kind: 1, a: 10})
	m.set(5, xrefEntry{kind: 2, a: 7, b: 1})
	m.set(1<<30, xrefEntry{kind: 1, a: 99}) // far outside: sparse
	m.set(2, xrefEntry{kind: 1, a: 11})     // replaced, not counted twice
	if m.len() != 3 || m.highest() != 1<<30 {
		t.Fatalf("len %d highest %d", m.len(), m.highest())
	}
	if e, ok := m.get(2); !ok || e.a != 11 {
		t.Errorf("get(2) = %v %v", e, ok)
	}
	if _, ok := m.get(3); ok {
		t.Error("a gap reads as present")
	}
	if _, ok := m.get(-1); ok {
		t.Error("a negative number reads as present")
	}
	if got := m.nums(); len(got) != 3 || got[0] != 2 || got[1] != 5 || got[2] != 1<<30 {
		t.Errorf("nums = %v", got)
	}
	// A free entry (kind 0) is present.
	m.set(4, xrefEntry{})
	if _, ok := m.get(4); !ok {
		t.Error("a free entry reads as absent")
	}
	// A hostile highest number does not allocate a slice for it.
	if h := newXrefMap(2, 1<<30); h.dense != nil {
		t.Error("huge sparse table allocated densely")
	}
}

func TestXrefFixedEntry(t *testing.T) {
	for _, c := range []struct {
		in   string
		off  int64
		gen  int64
		typ  byte
		ok   bool
		name string
	}{
		{"0000000017 00000 n \n0000000000", 17, 0, 'n', true, "standard"},
		{"\r\n0000000017 00002 f\r\n", 17, 2, 'f', true, "leading line break"},
		{"0000000017 00000 nx", 0, 0, 0, false, "keyword longer than n"},
		{"000000017 000000 n \n", 0, 0, 0, false, "wrong field widths"},
		{"0000000017 00000 n", 0, 0, 0, false, "cut off"},
		{"00000000x7 00000 n \n", 0, 0, 0, false, "not a digit"},
	} {
		off, gen, typ, _, ok := xrefFixedEntry([]byte(c.in), 0)
		if ok != c.ok || off != c.off || gen != c.gen || typ != c.typ {
			t.Errorf("%s: got %d %d %c %v", c.name, off, gen, typ, ok)
		}
	}
}

// An editable document is counted by the scan until something is changed.
func TestPageCountFastEditable(t *testing.T) {
	data := benchPages(5)
	d, err := OpenBytes(data, WithEditing())
	if err != nil {
		t.Fatal(err)
	}
	if n, ok := d.pcFast(); !ok || n != 5 {
		t.Fatalf("untouched editable document: %d %v", n, ok)
	}
	p, err := d.Page(0)
	if err != nil {
		t.Fatal(err)
	}
	p.Dict().Set("Rotate", Int(90))
	if _, ok := d.pcFast(); ok {
		t.Error("the scan answered after an edit")
	}
	if d.PageCount() != 5 {
		t.Errorf("PageCount = %d after the edit", d.PageCount())
	}
}

// The first pages made before the tree is flattened are the pages flattening makes.
func TestPageHeadMatchesFlattening(t *testing.T) {
	leaf := func(extra string) string { return "<</Type/Page/Parent 2 0 R" + extra + ">>" }
	data := pcBuild([]string{
		"<</Type/Catalog/Pages 2 0 R>>",
		"<</Type/Pages/Kids [3 0 R 6 0 R]/MediaBox[0 0 200 300]/Rotate 90>>",
		"<</Type/Pages/Kids [4 0 R 5 0 R]/Parent 2 0 R/CropBox[1 1 99 99]>>",
		leaf("/MediaBox[0 0 10 20]"), leaf(""), leaf("/Rotate 180"),
	})
	flat, err := OpenBytes(data)
	if err != nil {
		t.Fatal(err)
	}
	n := flat.numPages()
	lazy, _ := OpenBytes(data)
	var heads []*Page
	for i := 0; i < n; i++ {
		p, err := lazy.Page(i)
		if err != nil {
			t.Fatal(err)
		}
		heads = append(heads, p)
	}
	lazy.numPages() // flatten now: the pages made before must be the table's pages
	for i := 0; i < n; i++ {
		p, _ := flat.Page(i)
		q, _ := lazy.Page(i)
		if q != heads[i] {
			t.Errorf("page %d: Page returned a different *Page after flattening", i)
		}
		if p.MediaBox() != q.MediaBox() || p.CropBox() != q.CropBox() || p.Rotate() != q.Rotate() || p.Index() != q.Index() || p.Ref() != q.Ref() {
			t.Errorf("page %d: %v %v %d vs %v %v %d", i, p.MediaBox(), p.CropBox(), p.Rotate(), q.MediaBox(), q.CropBox(), q.Rotate())
		}
	}
	if _, err := lazy.Page(n); err == nil {
		t.Error("page past the end")
	}
}
