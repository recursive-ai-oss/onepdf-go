package onepdf

import (
	"bytes"
	"testing"
)

// FuzzEditSave opens arbitrary bytes for editing, makes edits, saves in full and incrementally and
// reads both back: nothing may panic, and a full save must repeat byte for byte.
func FuzzEditSave(f *testing.F) {
	f.Add(editSample())
	f.Add([]byte("%PDF-1.4\n1 0 obj\n<</Type/Catalog>>\nendobj\ntrailer\n<</Root 1 0 R>>\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		d, err := OpenBytes(data, WithEditing(), WithLimits(Limits{MaxDecodedStream: 1 << 20, MaxObjects: 1 << 16}))
		if err != nil {
			return
		}
		_ = d.SetInfo("Title", "fuzz")
		_ = d.InsertBlankPage(0, 10, 10)
		if ref, err := d.AddObject(NewDict()); err == nil {
			if cat := d.Catalog(); cat != nil {
				_ = cat.Set("F", ref)
			}
		}
		_ = d.RemoveObject(2)
		var a, b bytes.Buffer
		if err := d.Save(&a, WithXRefFormat(XRefStream)); err != nil {
			return
		}
		if err := d.Save(&b, WithXRefFormat(XRefStream)); err != nil || !bytes.Equal(a.Bytes(), b.Bytes()) {
			t.Fatalf("second save differs or failed: %v", err)
		}
		if _, err := OpenBytes(a.Bytes()); err != nil {
			t.Fatalf("a saved file does not reopen: %v", err)
		}
		var inc bytes.Buffer
		if err := d.SaveIncremental(&inc); err == nil {
			if !bytes.HasPrefix(inc.Bytes(), data) {
				t.Fatal("incremental output lost the original bytes")
			}
			OpenBytes(inc.Bytes())
		}
	})
}

func BenchmarkSaveFull(b *testing.B) {
	d := benchDoc(b)
	var out bytes.Buffer
	d.Save(&out)
	b.SetBytes(int64(out.Len()))
	b.ReportAllocs()
	for b.Loop() {
		out.Reset()
		if err := d.Save(&out, WithXRefFormat(XRefStream)); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkSaveFullTable(b *testing.B) {
	d := benchDoc(b)
	var out bytes.Buffer
	b.ReportAllocs()
	for b.Loop() {
		out.Reset()
		if err := d.Save(&out, WithXRefFormat(XRefTable)); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkSaveIncremental(b *testing.B) {
	d := benchDoc(b)
	d.SetInfo("Title", "bench")
	var out bytes.Buffer
	b.ReportAllocs()
	for b.Loop() {
		out.Reset()
		if err := d.SaveIncremental(&out); err != nil {
			b.Fatal(err)
		}
	}
}

// benchDoc is a document of 2,000 pages in a flat tree, each with a small content stream.
func benchDoc(b testing.TB) *Document {
	d, err := New()
	if err != nil {
		b.Fatal(err)
	}
	for i := 0; i < 2000; i++ {
		if err := d.InsertBlankPage(i, 612, 792); err != nil {
			b.Fatal(err)
		}
	}
	for i := 0; i < 2000; i++ {
		page := d.Catalog().Dict("Pages").Array("Kids").Get(i).(*Dict)
		st := NewStream(NewDict(), nil)
		st.SetData(bytes.Repeat([]byte("0 0 m 100 100 l S\n"), 20), false)
		if err := page.Set("Contents", st); err != nil {
			b.Fatal(err)
		}
	}
	if d.PageCount() != 2000 {
		b.Fatal("page count")
	}
	return d
}

// TestEditRemoveCatalogThroughChain: /Root names an object that is itself a reference to the
// dictionary; removing the dictionary's object must be refused, or the saved file has no catalog.
func TestEditRemoveCatalogThroughChain(t *testing.T) {
	data := []byte("0000000001 0 obj 2 0 R 2 0 obj %0trailer\n<</Root 1 0 R")
	d, err := OpenBytes(data, WithEditing())
	if err != nil {
		t.Skip("file does not open")
	}
	if err := d.RemoveObject(d.Catalog().Ref().Number); err == nil {
		t.Fatal("removed the catalog object")
	}
}
