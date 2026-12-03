package onepdf

import (
	"bytes"
	"context"
	"errors"
	"testing"
)

// editSample is a two-page file with an information dictionary and an /ID.
func editSample() []byte {
	b := newPDF("1.4")
	offs := map[int]int{0: 0}
	offs[1] = b.obj(1, 0, "<</Type/Catalog/Pages 2 0 R>>")
	offs[2] = b.obj(2, 0, "<</Type/Pages/Kids[3 0 R 4 0 R]/Count 2>>")
	offs[3] = b.obj(3, 0, "<</Type/Page/Parent 2 0 R/MediaBox[0 0 200 200]/Contents 5 0 R>>")
	offs[4] = b.obj(4, 0, "<</Type/Page/Parent 2 0 R/MediaBox[0 0 100 100]>>")
	offs[5] = b.stream(5, "", []byte("0 0 m 10 10 l S"))
	offs[6] = b.obj(6, 0, "<</Orphan true>>")
	offs[7] = b.obj(7, 0, "<</Title (Old)>>")
	b.table(offs, "/Size 8/Root 1 0 R/Info 7 0 R/ID[<41424344454647484950515253545556><61626364656667686970717273747576>]")
	return b.buf.Bytes()
}

func openEdit(t testing.TB, data []byte, opts ...Option) *Document {
	t.Helper()
	d, err := OpenBytes(data, append([]Option{WithEditing()}, opts...)...)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func saveBytes(t testing.TB, d *Document, opts ...SaveOption) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := d.Save(&buf, opts...); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestSaveFullKeepsGraphAndDropsOrphans(t *testing.T) {
	for _, tc := range []struct {
		name string
		opts []SaveOption
		xs   bool
	}{
		{"table", []SaveOption{WithXRefFormat(XRefTable)}, false},
		{"stream", []SaveOption{WithXRefFormat(XRefStream)}, true},
		{"stream-no-objstm", []SaveOption{WithXRefFormat(XRefStream), WithObjectStreams(false)}, true},
		{"auto", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := openEdit(t, editSample())
			out := saveBytes(t, d, tc.opts...)
			if !bytes.Equal(out, saveBytes(t, d, tc.opts...)) {
				t.Error("two saves of one document differ")
			}
			r, err := OpenBytes(out)
			if err != nil {
				t.Fatal(err)
			}
			if r.PageCount() != 2 || len(r.Revisions()) != 1 {
				t.Errorf("pages %d revisions %d", r.PageCount(), len(r.Revisions()))
			}
			if got := r.Revisions()[0].IsXRefStream(); got != tc.xs {
				t.Errorf("xref stream %v, want %v", got, tc.xs)
			}
			if title := r.Trailer().Dict("Info").Get("Title"); title != String("Old") {
				t.Errorf("title %v", title)
			}
			if tc.xs && tc.name == "stream" && r.Version().Less(PDF15) {
				t.Errorf("version %s with a cross-reference stream", r.Version())
			}
			// The orphan (object 6) is gone: 7 objects were written without it... 1 catalog, tree, 2 pages, content, info.
			if n := r.ObjectCount(); n > 7+2 {
				t.Errorf("object count %d", n)
			}
			page, _ := r.Catalog().Dict("Pages").Array("Kids").Get(0).(*Dict)
			st := page.Stream("Contents")
			if st == nil {
				t.Fatal("content stream lost")
			}
			if data, _ := st.Decode(); string(data) != "0 0 m 10 10 l S" {
				t.Errorf("content %q", data)
			}
			ids := r.Trailer().Array("ID")
			if ids.Len() != 2 {
				t.Errorf("ID %v", ids)
			}
		})
	}
}

func TestEditNestedValueMarksOwner(t *testing.T) {
	d := openEdit(t, editSample())
	page := d.Catalog().Dict("Pages").Array("Kids").Get(0).(*Dict)
	box := page.Array("MediaBox")
	if err := box.SetAt(2, Int(300)); err != nil {
		t.Fatal(err)
	}
	if !d.ed.dirty[3] || len(d.ed.dirty) != 1 {
		t.Fatalf("dirty = %v, want only object 3 (the page the array lives in)", d.ed.dirty)
	}
	var buf bytes.Buffer
	if err := d.SaveIncremental(&buf); err != nil {
		t.Fatal(err)
	}
	r, err := OpenBytes(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Revisions()) != 2 {
		t.Fatalf("revisions %d", len(r.Revisions()))
	}
	got := r.Catalog().Dict("Pages").Array("Kids").Get(0).(*Dict).Array("MediaBox").Int(2, 0)
	old := r.Revisions()[0].Catalog().Dict("Pages").Array("Kids").Get(0).(*Dict).Array("MediaBox").Int(2, 0)
	if got != 300 || old != 200 {
		t.Errorf("new %d old %d", got, old)
	}
}

func TestIncrementalIsPrefixPlusUpdate(t *testing.T) {
	src := editSample()
	d := openEdit(t, src)
	if err := d.SetInfo("Title", "New"); err != nil {
		t.Fatal(err)
	}
	ref, _ := d.AddObject(NewDict())
	if err := d.Catalog().Set("Extra", ref); err != nil {
		t.Fatal(err)
	}
	if err := d.RemoveObject(6); err != nil {
		t.Fatal(err)
	}
	var a, b bytes.Buffer
	if err := d.SaveIncremental(&a); err != nil {
		t.Fatal(err)
	}
	if err := d.SaveIncremental(&b); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a.Bytes(), b.Bytes()) {
		t.Error("incremental output is not repeatable")
	}
	if !bytes.HasPrefix(a.Bytes(), src) {
		t.Fatal("output does not start with the original bytes")
	}
	r, err := OpenBytes(a.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if e, _ := r.XRef(6); e.Kind != EntryFree {
		t.Errorf("removed object 6 is %v, want free", e.Kind)
	}
	if e, _ := r.XRef(0); e.Kind != EntryFree {
		t.Errorf("entry 0 is %v", e.Kind)
	}
	ids := r.Trailer().Array("ID")
	first, _ := ids.Get(0).(String)
	second, _ := ids.Get(1).(String)
	wantFirst := String("\x41\x42\x43\x44\x45\x46\x47\x48\x49\x50\x51\x52\x53\x54\x55\x56")
	oldSecond := String("\x61\x62\x63\x64\x65\x66\x67\x68\x69\x70\x71\x72\x73\x74\x75\x76")
	if first != wantFirst || second == oldSecond || len(second) != 16 {
		t.Errorf("ID first %x second %x", string(first), string(second))
	}
	if r.Revisions()[0].Trailer().Dict("Info").Get("Title") != String("Old") {
		t.Error("the first revision lost its title")
	}
}

func TestRefusals(t *testing.T) {
	ro, err := OpenBytes(editSample())
	if err != nil {
		t.Fatal(err)
	}
	if err := ro.SetInfo("Title", "x"); !errors.Is(err, ErrNotEditable) {
		t.Errorf("SetInfo on a read-only document: %v", err)
	}
	if err := ro.Catalog().Set("X", Int(1)); !errors.Is(err, ErrNotEditable) {
		t.Errorf("Put on a read-only document: %v", err)
	}
	d := openEdit(t, editSample())
	if err := d.Revisions()[0].Catalog().Set("X", Int(1)); err != nil {
		t.Errorf("revision 0 is the newest here, edits are fine: %v", err)
	}
	if _, err := d.AddObject(Ref{Number: 3}); !errors.Is(err, ErrArgument) {
		t.Errorf("AddObject(Ref): %v", err)
	}
	if _, err := d.AddObject(nil); !errors.Is(err, ErrArgument) {
		t.Errorf("AddObject(nil): %v", err)
	}
	if err := d.SetObject(999, NewDict()); !errors.Is(err, ErrArgument) {
		t.Errorf("SetObject(999): %v", err)
	}
	if err := d.RemoveObject(999); !errors.Is(err, ErrArgument) {
		t.Errorf("RemoveObject(999): %v", err)
	}
	other := openEdit(t, editSample())
	if err := d.Catalog().Set("Other", other.Catalog().Dict("Pages")); !errors.Is(err, ErrArgument) {
		t.Errorf("a dictionary of another document: %v", err)
	}
	arr := NewArray(Int(1), Int(2), Int(3))
	ref, _ := d.AddObject(arr)
	a := d.Resolve(ref).(*Array)
	for _, err := range []error{a.Insert(9, nil), a.RemoveAt(-1), a.SetAt(3, Int(1))} {
		if !errors.Is(err, ErrArgument) {
			t.Errorf("array position: %v", err)
		}
	}
	if err := d.InsertBlankPage(0, 0, 10); !errors.Is(err, ErrArgument) {
		t.Errorf("zero width: %v", err)
	}
	if err := d.InsertBlankPage(3, 10, 10); !errors.Is(err, ErrArgument) {
		t.Errorf("index past the end: %v", err)
	}
	if err := d.RemovePage(2); !errors.Is(err, ErrArgument) {
		t.Errorf("RemovePage(2): %v", err)
	}
	if err := d.SaveIncremental(&bytes.Buffer{}, WithEncryption(CipherAES256, "u", "")); !errors.Is(err, ErrArgument) {
		t.Errorf("incremental with new encryption: %v", err)
	}
	if err := d.Save(&bytes.Buffer{}, WithEncryption(CipherRC4, "u", "")); !errors.Is(err, ErrArgument) {
		t.Errorf("RC4 on write: %v", err)
	}
}

func TestStreamAndObjectEdits(t *testing.T) {
	d := openEdit(t, editSample())
	page := d.Catalog().Dict("Pages").Array("Kids").Get(0).(*Dict)
	st := page.Stream("Contents")
	if err := st.SetData(bytes.Repeat([]byte("q Q "), 500), true); err != nil {
		t.Fatal(err)
	}
	fresh := NewStream(NewDict(), nil)
	if err := fresh.SetData([]byte("hello"), false); err != nil {
		t.Fatal(err)
	}
	if err := d.Catalog().Set("Loose", fresh); err != nil {
		t.Fatal(err)
	}
	if _, isRef := d.Catalog().Raw("Loose").(Ref); !isRef {
		t.Fatal("a loose stream is stored by reference")
	}
	if err := d.SetObject(6, NewArray(Int(1))); err != nil {
		t.Fatal(err)
	}
	r, err := OpenBytes(saveBytes(t, d, WithCompressedStreams(true)))
	if err != nil {
		t.Fatal(err)
	}
	page = r.Catalog().Dict("Pages").Array("Kids").Get(0).(*Dict)
	c := page.Stream("Contents")
	if f := c.Filters(); len(f) != 1 || f[0].Name != "FlateDecode" {
		t.Errorf("filters %v", f)
	}
	if data, _ := c.Decode(); len(data) != 2000 {
		t.Errorf("decoded %d bytes", len(data))
	}
	loose := r.Catalog().Stream("Loose")
	if data, _ := loose.Decode(); string(data) != "hello" {
		t.Errorf("loose stream %q", data)
	}
	if f := loose.Filters(); len(f) != 0 {
		t.Errorf("compression must not be used when it does not make five bytes smaller: %v", f)
	}
}

func TestPagesInsertAndRemove(t *testing.T) {
	d := openEdit(t, editSample())
	for _, at := range []int{0, 3, 1} {
		if err := d.InsertBlankPage(at, 50, 60.5); err != nil {
			t.Fatal(err)
		}
	}
	if d.PageCount() != 5 {
		t.Fatalf("pages %d", d.PageCount())
	}
	if err := d.RemovePage(4); err != nil {
		t.Fatal(err)
	}
	r, err := OpenBytes(saveBytes(t, d))
	if err != nil {
		t.Fatal(err)
	}
	if r.PageCount() != 4 || r.Catalog().Dict("Pages").IntOr("Count", 0) != 4 {
		t.Errorf("pages %d count %d", r.PageCount(), r.Catalog().Dict("Pages").IntOr("Count", 0))
	}
	kids := r.Catalog().Dict("Pages").Array("Kids")
	first := kids.Get(0).(*Dict)
	if first.Array("MediaBox").Real(3, 0) != 60.5 {
		t.Errorf("first page box %v", first.Array("MediaBox"))
	}
	e, err := New()
	if err != nil {
		t.Fatal(err)
	}
	if err := e.InsertBlankPage(0, 10, 10); err != nil {
		t.Fatal(err)
	}
	if e.PageCount() != 1 {
		t.Errorf("a new document has %d pages after one insert", e.PageCount())
	}
}

func TestAttachFileSortsNames(t *testing.T) {
	d := openEdit(t, editSample())
	for _, n := range []string{"b.txt", "a.txt", "c.txt", "a.txt"} {
		if _, err := d.AttachFile(Attachment{Name: n, Data: []byte(n), Relationship: RelData}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.AttachFile(Attachment{Data: []byte("x")}); !errors.Is(err, ErrArgument) {
		t.Errorf("empty name: %v", err)
	}
	if _, err := d.AttachFile(Attachment{Name: "x", Relationship: "Bogus"}); !errors.Is(err, ErrArgument) {
		t.Errorf("bad relationship: %v", err)
	}
	r, err := OpenBytes(saveBytes(t, d))
	if err != nil {
		t.Fatal(err)
	}
	names := r.Catalog().Dict("Names").Dict("EmbeddedFiles").Array("Names")
	if names.Len() != 6 {
		t.Fatalf("%d name-tree items, want 3 pairs (the repeated name replaces)", names.Len())
	}
	for i, want := range []string{"a.txt", "b.txt", "c.txt"} {
		if got, _ := names.Get(2 * i).(String); got != String(want) {
			t.Errorf("name %d is %q", i, got)
		}
	}
	if r.Catalog().Array("AF").Len() != 4 {
		t.Errorf("/AF has %d entries", r.Catalog().Array("AF").Len())
	}
}

func TestEncryptionRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		name   string
		c      Cipher
		rev    int
		opts   []EncryptOption
		xs     bool
		clearM bool
	}{
		{"aes128", CipherAES128, 4, nil, false, false},
		{"aes128-packed", CipherAES128, 4, nil, true, false},
		{"aes256", CipherAES256, 6, nil, false, false},
		{"aes256-packed-clear-metadata", CipherAES256, 6, []EncryptOption{WithClearMetadata(), WithPermissions(PermPrint | PermCopy)}, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := openEdit(t, editSample())
			if err := d.SetInfo("Author", "Müller"); err != nil {
				t.Fatal(err)
			}
			opts := []SaveOption{WithEncryption(tc.c, "user", "owner", tc.opts...)}
			if tc.xs {
				opts = append(opts, WithXRefFormat(XRefStream))
			}
			out := saveBytes(t, d, opts...)
			if _, err := OpenBytes(out); !errors.Is(err, ErrPassword) {
				t.Fatalf("no password: %v", err)
			}
			if _, err := OpenBytes(out, WithPassword("nope")); !errors.Is(err, ErrPassword) {
				t.Fatalf("wrong password: %v", err)
			}
			r, err := OpenBytes(out, WithPassword("user"))
			if err != nil {
				t.Fatal(err)
			}
			info, _ := r.Encryption()
			if info.Revision != tc.rev || info.EncryptMetadata == tc.clearM {
				t.Errorf("info %+v", info)
			}
			if r.Access() != AccessUser {
				t.Errorf("access %v", r.Access())
			}
			if r.Trailer().Dict("Info").Get("Author").(String).Text() != "Müller" {
				t.Error("an encrypted string did not survive")
			}
			page := r.Catalog().Dict("Pages").Array("Kids").Get(0).(*Dict)
			if data, err := page.Stream("Contents").Decode(); err != nil || string(data) != "0 0 m 10 10 l S" {
				t.Errorf("content %q %v", data, err)
			}
			if o, err := OpenBytes(out, WithPassword("owner")); err != nil || o.Access() != AccessOwner {
				t.Errorf("owner password: %v", err)
			}
			if len(tc.opts) > 0 && r.Permissions() != Permissions(uint32(storedPermissions(PermPrint|PermCopy))) {
				t.Errorf("permissions %x", uint32(r.Permissions()))
			}
			// Keep: the same passwords, re-encrypted.
			kept := openEdit(t, out, WithPassword("user"))
			again := saveBytes(t, kept)
			if _, err := OpenBytes(again, WithPassword("user")); err != nil {
				t.Errorf("kept encryption: %v", err)
			}
			// Remove: plain output.
			plain := saveBytes(t, kept, WithoutEncryption())
			if p, err := OpenBytes(plain); err != nil || p.Encrypted() {
				t.Errorf("removed encryption: %v", err)
			}
			// An incremental update of an encrypted file is encrypted like the file.
			if err := kept.SetInfo("Title", "Secret"); err != nil {
				t.Fatal(err)
			}
			var inc bytes.Buffer
			if err := kept.SaveIncremental(&inc); err != nil {
				t.Fatal(err)
			}
			u, err := OpenBytes(inc.Bytes(), WithPassword("user"))
			if err != nil {
				t.Fatal(err)
			}
			if got := u.Trailer().Dict("Info").Get("Title").(String).Text(); got != "Secret" {
				t.Errorf("incremental title %q", got)
			}
			if !bytes.Contains(inc.Bytes()[len(out):], []byte("/Prev")) || bytes.Contains(inc.Bytes()[len(out):], []byte("Secret")) {
				t.Error("the update is missing /Prev or carries clear text")
			}
		})
	}
}

func TestDocumentIDOption(t *testing.T) {
	d := openEdit(t, editSample())
	id := []byte("0123456789ABCDEF")
	r, err := OpenBytes(saveBytes(t, d, WithDocumentID(id)))
	if err != nil {
		t.Fatal(err)
	}
	ids := r.Trailer().Array("ID")
	if ids.Get(0) != String(id) || ids.Get(1) != String(id) {
		t.Errorf("ID %v", ids)
	}
	n, _ := New()
	n.InsertBlankPage(0, 1, 1)
	a, b := saveBytes(t, n), saveBytes(t, n)
	if !bytes.Equal(a, b) {
		t.Error("a derived ID makes saves differ")
	}
	r2, _ := OpenBytes(a)
	if r2.Trailer().Array("ID").Len() != 2 {
		t.Error("no derived ID")
	}
}

// A value nested far deeper than the limit must stop the save with a limit error, not the stack.
func TestSaveRefusesDeepNesting(t *testing.T) {
	d := openEdit(t, editSample())
	deep := NewArray()
	cur := deep
	for i := 0; i < 5000; i++ {
		next := NewArray()
		cur.push(next)
		cur = next
	}
	if err := d.Catalog().Set("Deep", deep); err != nil {
		t.Fatal(err)
	}
	err := d.Save(&bytes.Buffer{})
	if !errors.Is(err, ErrLimit) {
		t.Fatalf("got %v, want a limit error", err)
	}
	if err := d.SaveContext(canceled(), &bytes.Buffer{}); err == nil {
		t.Error("a canceled context saved")
	}
}

func canceled() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}

func TestOpenSourceUnchangedByEdits(t *testing.T) {
	src := editSample()
	d := openEdit(t, src)
	d.SetInfo("Title", "x")
	d.RemoveObject(6)
	var got bytes.Buffer
	got.ReadFrom(d.Source())
	if !bytes.Equal(got.Bytes(), src) {
		t.Error("Source changed after edits")
	}
}

// The page table and the page count are cached on first use; an edit must not leave them stale.
func TestEditsRefreshPageViews(t *testing.T) {
	d := openEdit(t, editSample())
	p0, err := d.Page(0)
	if err != nil {
		t.Fatal(err)
	}
	if d.PageCount() != 2 {
		t.Fatal("count")
	}
	if err := d.InsertBlankPage(0, 33, 44); err != nil {
		t.Fatal(err)
	}
	if d.PageCount() != 3 {
		t.Fatalf("page count %d after an insert", d.PageCount())
	}
	first, err := d.Page(0)
	if err != nil {
		t.Fatal(err)
	}
	if first == p0 || first.Dict().Array("MediaBox").Int(2, 0) != 33 {
		t.Errorf("Page(0) is still the old first page")
	}
	if err := d.RemovePage(0); err != nil {
		t.Fatal(err)
	}
	again, _ := d.Page(0)
	if again.Dict().Array("MediaBox").Int(2, 0) != 200 {
		t.Errorf("after the removal page 0 is %v", again.Dict().Array("MediaBox"))
	}
}
