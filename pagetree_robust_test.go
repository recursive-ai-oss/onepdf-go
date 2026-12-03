package onepdf

import (
	"bytes"
	"testing"
)

// A page with no /Type whose only evidence is a dangling /Contents is not a
// page: the key is gone once the file is written, so counting it would make
// a plain save change the page count (ISO 32000-2 7.7.3).
func TestPlainSaveKeepsPageCountOfRepairedFile(t *testing.T) {
	b := newPDF("1.7")
	b.obj(1, 0, "<</Type/Catalog/Pages 2 0 R>>")
	b.obj(2, 0, "<</Type/Pages/Kids[3 0 R 4 0 R 5 0 R]/Count 3>>")
	b.obj(3, 0, "<</Type/Page/Parent 2 0 R/MediaBox[0 0 9 9]>>")
	b.obj(4, 0, "<</Contents 99 0 R>>")
	b.obj(5, 0, "<</Parent 2 0 R/Contents 99 0 R>>")
	data := append(b.bytes(), "trailer\n<</Root 1 0 R>>\n"...) // no xref: repair
	d, err := OpenBytes(data)
	if err != nil {
		t.Fatal(err)
	}
	n := d.NumPages()
	var buf bytes.Buffer
	if err := d.Save(&buf); err != nil {
		t.Fatal(err)
	}
	d2, err := OpenBytes(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if got := d2.NumPages(); got != n || n != 2 {
		t.Fatalf("pages %d before the save, %d after (want 2)", n, got)
	}
}

// Removing a page from a tree that has a cycle leaves a tree: the entries that
// lead back to a node above them are gone, the pages are what they were.
func TestRemovePageBreaksPageTreeCycles(t *testing.T) {
	b := newPDF("1.7")
	offs := map[int]int{0: 0}
	offs[1] = b.obj(1, 0, "<</Type/Catalog/Pages 2 0 R>>")
	offs[2] = b.obj(2, 0, "<</Type/Pages/Kids[3 0 R 6 0 R 4 0 R 2 0 R 5 0 R]/Count 3>>")
	offs[3] = b.obj(3, 0, "<</Type/Page/Parent 2 0 R/MediaBox[0 0 1 1]>>")
	offs[4] = b.obj(4, 0, "<</Type/Page/Parent 2 0 R/MediaBox[0 0 2 2]>>")
	offs[5] = b.obj(5, 0, "<</Type/Page/Parent 2 0 R/MediaBox[0 0 3 3]>>")
	offs[6] = b.obj(6, 0, "<</Type/Pages/Parent 2 0 R/Kids[6 0 R 2 0 R]/Count 0>>") // its own kid, and its parent
	b.table(offs, "/Size 7/Root 1 0 R")
	d, err := OpenBytes(b.bytes(), WithEditing())
	if err != nil {
		t.Fatal(err)
	}
	if d.NumPages() != 3 {
		t.Fatalf("pages %d", d.NumPages())
	}
	if err := d.RemovePages(1); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := d.Save(&buf); err != nil {
		t.Fatal(err)
	}
	d2, err := OpenBytes(buf.Bytes(), WithStrict())
	if err != nil {
		t.Fatal(err)
	}
	if d2.NumPages() != 2 || len(d2.LostPages()) != 0 {
		t.Fatalf("pages %d, lost %v", d2.NumPages(), d2.LostPages())
	}
	if p, _ := d2.Page(1); p.MediaBox().Right != 3 {
		t.Fatalf("second page is %v", p.MediaBox())
	}
	// The tree has no cycle: every kid entry of every node is a page or a node not above it.
	for _, n := range []int{2, 6} {
		o, _ := d2.Object(n)
		dd, _ := o.(*Dict)
		if dd == nil {
			continue
		}
		kids := dd.Array("Kids")
		for i := 0; i < kids.Len(); i++ {
			if r, ok := kids.Raw(i).(Ref); ok && (r.Number == 2 || r.Number == n) {
				t.Fatalf("node %d still lists %d", n, r.Number)
			}
		}
	}
}
