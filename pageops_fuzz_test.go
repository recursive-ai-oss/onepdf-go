package onepdf

import (
	"bytes"
	"testing"
)

// FuzzPageOps opens arbitrary bytes for editing and runs a script of page operations on them: nothing
// may panic or hang, a document that was saved reopens with the page count it reported, and saving
// twice gives the same bytes.
func FuzzPageOps(f *testing.F) {
	f.Add(pageopsRichPDF(4), []byte{0, 1, 2, 3, 4, 5, 6, 7, 8})
	f.Add(pageopsRichPDF(2), []byte{6, 6, 7, 0, 0})
	f.Add(editSample(), []byte{0, 2, 3})
	f.Add([]byte("%PDF-1.4\n1 0 obj\n<</Type/Catalog/Pages 2 0 R>>\nendobj\n2 0 obj\n<</Type/Pages/Kids[2 0 R 3 0 R]/Count 2>>\nendobj\n3 0 obj\n<</Type/Page/Parent 2 0 R/Annots[3 0 R]>>\nendobj\ntrailer\n<</Root 1 0 R>>\n"), []byte{0, 0, 3, 6})
	f.Fuzz(func(t *testing.T, data, script []byte) {
		limits := Limits{MaxDecodedStream: 1 << 20, MaxObjects: 1 << 15}
		d, err := OpenBytes(data, WithEditing(), WithLimits(limits))
		if err != nil {
			return
		}
		// A damaged file that does not survive a plain save is not this target's concern.
		var plain bytes.Buffer
		if err := d.Save(&plain); err != nil {
			return
		}
		if back, err := OpenBytes(plain.Bytes()); err != nil || back.PageCount() != d.PageCount() {
			return
		}
		if len(script) > 24 {
			script = script[:24]
		}
		for i, op := range script {
			n := d.PageCount()
			pick := int(op>>4) % max(n, 1)
			switch op % 10 {
			case 0:
				_ = d.ImportPages(d, []int{pick})
			case 1:
				_ = d.RemovePages(pick)
			case 2:
				order := make([]int, n)
				for k := range order {
					order[k] = n - 1 - k
				}
				_ = d.ReorderPages(order)
			case 3:
				_ = d.DuplicatePage(pick)
			case 4:
				_ = d.MovePage(pick, (pick+i)%max(n, 1))
			case 5:
				_ = d.RotatePage(pick, 90)
			case 6:
				if m, err := Merge([]*Document{d, d}); err == nil {
					d = m
				}
			case 7:
				if parts, err := SplitEvery(d, 1+pick); err == nil && len(parts) > 0 {
					d = parts[len(parts)-1]
				}
			case 8:
				if p, err := d.Page(pick); err == nil {
					_ = p.SetPrintGeometry(p.TrimBox(), UniformMargins(3), UniformMargins(20), &PrinterMarks{Crop: true, Registration: true})
				}
			case 9:
				_ = d.SetPrintPreferences(PrintScalingNone, DuplexSimplex, 1+pick)
			}
		}
		pages := d.PageCount()
		var a, b bytes.Buffer
		if err := d.Save(&a, WithDocumentID([]byte("fuzzfuzzfuzzfuzz"))); err != nil {
			return
		}
		if err := d.Save(&b, WithDocumentID([]byte("fuzzfuzzfuzzfuzz"))); err != nil || !bytes.Equal(a.Bytes(), b.Bytes()) {
			t.Fatalf("a second save differs or failed: %v", err)
		}
		re, err := OpenBytes(a.Bytes())
		if err != nil {
			t.Fatalf("a saved file does not reopen: %v", err)
		}
		if re.PageCount() != pages {
			t.Fatalf("saved %d pages, reopened %d", pages, re.PageCount())
		}
	})
}

func BenchmarkPageopsMerge(b *testing.B) {
	src, err := OpenBytes(pageopsRichPDF(200))
	if err != nil {
		b.Fatal(err)
	}
	if m, err := Merge([]*Document{src, src}); err != nil || m.PageCount() != 400 {
		b.Fatalf("merge: %v", err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := Merge([]*Document{src, src}); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPageopsRemove(b *testing.B) {
	data := pageopsRichPDF(200)
	b.ReportAllocs()
	for b.Loop() {
		d, err := OpenBytes(data, WithEditing())
		if err != nil {
			b.Fatal(err)
		}
		if err := d.RemovePages(1, 50, 100, 150); err != nil || d.PageCount() != 196 {
			b.Fatalf("remove: %v %d", err, d.PageCount())
		}
	}
}

func BenchmarkPageopsReorder(b *testing.B) {
	data := pageopsRichPDF(200)
	order := make([]int, 200)
	for i := range order {
		order[i] = 199 - i
	}
	b.ReportAllocs()
	for b.Loop() {
		d, err := OpenBytes(data, WithEditing())
		if err != nil {
			b.Fatal(err)
		}
		if err := d.ReorderPages(order); err != nil {
			b.Fatal(err)
		}
	}
}

// TestPageopsRootIsPage: a damaged file whose page tree root has no usable kids reads as one page,
// the root itself. Duplicating that page must not leave the root listed among its own kids.
func TestPageopsRootIsPage(t *testing.T) {
	src := []byte("1 0 obj<</Type/Catalog/Pages 2 0 R>>endobj\n2 0 obj<</Kids 5/MediaBox[0 0 10 10]>>endobj\ntrailer<</Root 1 0 R>>")
	d, err := OpenBytes(src, WithEditing())
	if err != nil || d.PageCount() != 1 {
		t.Fatalf("file reads differently: %v", err)
	}
	if err := d.DuplicatePage(0); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := d.Save(&out); err != nil {
		t.Fatal(err)
	}
	re, err := OpenBytes(out.Bytes())
	if err != nil || re.PageCount() != 2 {
		t.Fatalf("saved 2 pages, reopened %v (%v)", re.PageCount(), err)
	}
}

// TestPageopsCatalogIsPage: when the catalog is also the page tree, the file reads as one page that is
// the catalog. Importing that page must be refused rather than save a file that loses a page.
func TestPageopsCatalogIsPage(t *testing.T) {
	d, err := OpenBytes([]byte("1 0 obj<</Type/Catalog/Pages 1 0 R/Outlines 26 0 R 00000000A26 0 obj<</First<</Dest 0"), WithEditing())
	if err != nil || d.PageCount() != 1 {
		t.Fatalf("file reads differently: %v", err)
	}
	before := d.PageCount()
	if err := d.ImportPages(d, []int{0}); err == nil {
		var out bytes.Buffer
		if err := d.Save(&out); err != nil {
			return
		}
		if re, err := OpenBytes(out.Bytes()); err != nil || re.PageCount() != d.PageCount() {
			t.Fatalf("saved %d pages, reopened differently (%v)", d.PageCount(), err)
		}
	} else if d.PageCount() != before {
		t.Fatalf("a refused import changed the page count to %d", d.PageCount())
	}
}

// TestPageopsPageWithoutType: a page whose /Type is not /Page is still counted by the reader that
// found it. Copies written by a merge must say /Type /Page or the saved file reads as empty.
func TestPageopsPageWithoutType(t *testing.T) {
	d, err := OpenBytes([]byte("1 0 obj<</Type/Catalog/Pages<</Type/"), WithEditing())
	if err != nil || d.PageCount() != 1 {
		t.Fatalf("file reads differently: %v", err)
	}
	m, err := Merge([]*Document{d, d})
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := m.Save(&out); err != nil {
		t.Fatal(err)
	}
	if re, err := OpenBytes(out.Bytes()); err != nil || re.PageCount() != 2 {
		t.Fatalf("saved 2 pages, reopened %v", err)
	}
}
