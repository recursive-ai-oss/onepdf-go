package onepdf

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestObjCacheEvictsLeastRecentlyUsed(t *testing.T) {
	var c objCache
	c.budget = 1000
	key := func(i int) cacheKey { return makeCacheKey(cacheObject, objKey{num: i}) }
	for i := 0; i < 10; i++ {
		c.putObject(key(i), i, 100)
	}
	if c.used != 1000 || len(c.m) != 10 {
		t.Fatalf("used %d, entries %d", c.used, len(c.m))
	}
	// Touch 0, so 1 is the oldest; one more entry pushes out exactly one.
	if _, ok := c.get(key(0)); !ok {
		t.Fatal("0 missing")
	}
	c.putObject(key(10), 10, 100)
	if _, ok := c.get(key(1)); ok {
		t.Error("the least recently used entry survived")
	}
	for _, i := range []int{0, 2, 9, 10} {
		if _, ok := c.get(key(i)); !ok {
			t.Errorf("entry %d was evicted too early", i)
		}
	}
	if len(c.m) != 10 || c.used != 1000 {
		t.Errorf("after eviction: used %d, entries %d: the cache must shed one entry, not empty", c.used, len(c.m))
	}
	// A value larger than the budget is not kept and evicts nothing.
	c.putObject(key(99), 99, 5000)
	if _, ok := c.get(key(99)); ok || len(c.m) != 10 {
		t.Errorf("an oversized value was kept or pushed others out (entries %d)", len(c.m))
	}
	// Replacing a key adjusts the size.
	c.putObject(key(0), 0, 300)
	if c.used > 1000 {
		t.Errorf("used %d exceeds the budget", c.used)
	}
	c.reset()
	if c.used != 0 || len(c.m) != 0 {
		t.Error("reset left entries")
	}
}

func TestObjCacheUnbounded(t *testing.T) {
	var c objCache
	c.budget = -1
	for i := 0; i < 1000; i++ {
		c.putObject(makeCacheKey(cacheObject, objKey{num: i}), i, 1<<20)
	}
	if len(c.m) != 1000 {
		t.Errorf("unbounded cache holds %d of 1000", len(c.m))
	}
}

// manyObjects is a file whose objects 10.. are small dictionaries.
func manyObjects(n int) []byte {
	b := newPDF("1.7")
	offs := map[int]int{0: 0}
	offs[1] = b.obj(1, 0, "<</Type /Catalog/Pages 2 0 R>>")
	offs[2] = b.obj(2, 0, "<</Type /Pages/Kids [3 0 R]/Count 1>>")
	offs[3] = b.obj(3, 0, "<</Type /Page/Parent 2 0 R/MediaBox [0 0 200 200]>>")
	for i := 10; i < 10+n; i++ {
		offs[i] = b.obj(i, 0, fmt.Sprintf("<</N %d/Pad [1 2 3 4 5 6 7 8]>>", i))
	}
	b.table(offs, fmt.Sprintf("/Size %d/Root 1 0 R", 10+n))
	return b.bytes()
}

func TestObjectCacheBudgetHolds(t *testing.T) {
	data := manyObjects(2000)
	doc, err := OpenBytes(data, WithObjectCacheBytes(32<<10))
	if err != nil {
		t.Fatal(err)
	}
	for i := 10; i < 2010; i++ {
		o, err := doc.Object(i)
		if err != nil || o.(*Dict).IntOr("N", -1) != int64(i) {
			t.Fatalf("object %d: %v %v", i, o, err)
		}
	}
	doc.cache.mu.Lock()
	used, n := doc.cache.used, len(doc.cache.m)
	doc.cache.mu.Unlock()
	if used > 32<<10 || n == 0 || n >= 2000 {
		t.Errorf("used %d bytes in %d entries with a budget of %d", used, n, 32<<10)
	}
	// The most recently read objects are the ones still held.
	doc.cache.mu.Lock()
	_, last := doc.cache.m[makeCacheKey(cacheObject, objKey{num: 2009, e: mustEntry(doc, 2009)})]
	doc.cache.mu.Unlock()
	if !last {
		t.Error("the newest object was evicted while older ones stayed")
	}
}

func mustEntry(d *Document, num int) xrefEntry {
	e, _ := d.entryAt(num, d.newest)
	return e
}

// slowReaderAt counts reads of the object region and makes each one slow, so
// that goroutines asking for the same object overlap.
type slowReaderAt struct {
	data  []byte
	reads atomic.Int64
	delay time.Duration
}

func (s *slowReaderAt) ReadAt(p []byte, off int64) (int, error) {
	s.reads.Add(1)
	time.Sleep(s.delay)
	if off >= int64(len(s.data)) {
		return 0, io.EOF
	}
	n := copy(p, s.data[off:])
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

func TestSingleFlightLoad(t *testing.T) {
	data := manyObjects(4)
	count := func(goroutines int) int64 {
		r := &slowReaderAt{data: data, delay: 30 * time.Millisecond}
		doc, err := Open(r, int64(len(data)))
		if err != nil {
			t.Fatal(err)
		}
		before := r.reads.Load()
		var wg sync.WaitGroup
		objs := make([]Object, goroutines)
		for g := 0; g < goroutines; g++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				objs[g], _ = doc.Object(11)
			}()
		}
		wg.Wait()
		for _, o := range objs {
			if o != objs[0] || o == nil {
				t.Fatal("goroutines got different objects for one number")
			}
		}
		return r.reads.Load() - before
	}
	one, many := count(1), count(32)
	if many != one {
		t.Errorf("32 goroutines read the object with %d reads, one goroutine needs %d", many, one)
	}
}

func TestDecodedStreamsAreCached(t *testing.T) {
	plain := bytes.Repeat([]byte("0 0 m 10 10 l S\n"), 200)
	b := newPDF("1.7")
	offs := map[int]int{0: 0}
	offs[1] = b.obj(1, 0, "<</Type /Catalog/Pages 2 0 R>>")
	offs[2] = b.obj(2, 0, "<</Type /Pages/Kids [3 0 R]/Count 1>>")
	offs[3] = b.obj(3, 0, "<</Type /Page/Parent 2 0 R/MediaBox [0 0 200 200]/Contents 4 0 R>>")
	offs[4] = b.stream(4, "/Filter /FlateDecode", zlibBytes(plain))
	b.table(offs, "/Size 5/Root 1 0 R")
	decode := func(budget int64) ([]byte, []byte) {
		doc, err := OpenBytes(b.bytes(), WithObjectCacheBytes(budget))
		if err != nil {
			t.Fatal(err)
		}
		o, _ := doc.Object(4)
		s := o.(*Stream)
		x, err1 := s.Decode()
		y, err2 := s.Decode()
		if err1 != nil || err2 != nil || !bytes.Equal(x, plain) || !bytes.Equal(y, plain) {
			t.Fatalf("decode: %v %v", err1, err2)
		}
		return x, y
	}
	x, y := decode(0)
	if &x[0] != &y[0] {
		t.Error("a second Decode inflated the stream again")
	}
	// A budget too small for the data (a quarter of it is the most one entry may take) keeps nothing.
	x, y = decode(int64(len(plain)))
	if &x[0] == &y[0] {
		t.Error("data larger than a quarter of the budget was cached")
	}
	// An editable document caches too, under a stamp of the stored bytes and the filters: an edit to either
	// makes the old entry unusable, and the stream decodes afresh.
	doc, _ := OpenBytes(b.bytes(), WithEditing())
	o, _ := doc.Object(4)
	st := o.(*Stream)
	x1, _ := st.Decode()
	x2, _ := st.Decode()
	if &x1[0] != &x2[0] {
		t.Error("an editable document inflated an unchanged stream again")
	}
	if err := st.SetData([]byte("q Q"), true); err != nil {
		t.Fatal(err)
	}
	x3, _ := st.Decode()
	if string(x3) != "q Q" {
		t.Errorf("after SetData the stream decoded to %q", x3)
	}
	x4, _ := st.Decode()
	if &x3[0] != &x4[0] {
		t.Error("replaced data was not cached")
	}
	st.Dict().Delete("Filter")
	if x5, _ := st.Decode(); len(x5) == 0 || x5[0] != 0x78 {
		t.Errorf("after the filter was removed the stream decoded to %q, want its stored bytes", x5)
	}
}

func TestFileChangeDetectedByModTime(t *testing.T) {
	data := manyObjects(8)
	path := filepath.Join(t.TempDir(), "a.pdf")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(path)
	doc, err := OpenFile(path, WithObjectCacheBytes(1)) // nothing is cached: every Object reads the file
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()
	if _, err := doc.Object(10); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * mtimeInterval)
	// Same length, same time: nothing changed.
	if _, err := doc.Object(11); err != nil {
		t.Fatalf("unchanged file: %v", err)
	}
	// Same length, new time: the file was rewritten.
	if err := os.Chtimes(path, time.Now(), st.ModTime().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * mtimeInterval)
	if _, err := doc.Object(12); !errors.Is(err, ErrSourceChanged) {
		t.Fatalf("rewritten file at the same length: %v", err)
	}
}

func TestOpenContextCancelsRepair(t *testing.T) {
	// A file with no cross-reference data: opening scans it all for objects.
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.7\n1 0 obj\n<</Type /Catalog/Pages 2 0 R>>\nendobj\n2 0 obj\n<</Type /Pages/Kids []/Count 0>>\nendobj\n")
	for i := 1; i <= 40000; i++ {
		fmt.Fprintf(&buf, "%d 0 obj\n<</N %d/Pad (%s)>>\nendobj\n", i+10, i, bytes.Repeat([]byte("x"), 100))
	}
	buf.WriteString("trailer\n<</Root 1 0 R>>\n")
	data := buf.Bytes()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := &cancelAfter{data: data, after: 3, cancel: cancel}
	_, err := OpenContext(ctx, r, int64(len(data)))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("OpenContext after cancel: %v", err)
	}
	// Without cancellation the same file opens (by repair).
	doc, err := OpenBytes(data)
	if err != nil || doc == nil {
		t.Fatalf("control: %v", err)
	}
	// An already cancelled context never reads.
	ctx2, cancel2 := context.WithCancel(context.Background())
	cancel2()
	if _, err := OpenBytesContext(ctx2, data); !errors.Is(err, context.Canceled) {
		t.Errorf("OpenBytesContext on a done context: %v", err)
	}
	if _, err := OpenReaderContext(ctx2, bytes.NewReader(data)); !errors.Is(err, context.Canceled) {
		t.Errorf("OpenReaderContext on a done context: %v", err)
	}
	if _, err := OpenFileContext(ctx2, "does-not-matter.pdf"); !errors.Is(err, context.Canceled) && err == nil {
		t.Errorf("OpenFileContext: %v", err)
	}
}

// cancelAfter cancels its context on the nth read.
type cancelAfter struct {
	data   []byte
	after  int64
	reads  atomic.Int64
	cancel func()
}

func (c *cancelAfter) ReadAt(p []byte, off int64) (int, error) {
	if c.reads.Add(1) == c.after {
		c.cancel()
	}
	if off >= int64(len(c.data)) {
		return 0, io.EOF
	}
	n := copy(p, c.data[off:])
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

// A stream written with SetData is decoded from the bytes it was given, not by inflating what was just
// deflated, whether the document already owns it or adopts it later.
func TestSetDataPrimesDecodedCache(t *testing.T) {
	plain := bytes.Repeat([]byte("BT /F1 12 Tf (x) Tj ET\n"), 100)
	b := newPDF("1.7")
	offs := map[int]int{0: 0}
	offs[1] = b.obj(1, 0, "<</Type /Catalog/Pages 2 0 R>>")
	offs[2] = b.obj(2, 0, "<</Type /Pages/Kids []/Count 0>>")
	b.table(offs, "/Size 3/Root 1 0 R")
	doc, err := OpenBytes(b.bytes(), WithEditing())
	if err != nil {
		t.Fatal(err)
	}
	s := NewStream(NewDict(), nil)
	if err := s.SetData(plain, true); err != nil {
		t.Fatal(err)
	}
	if _, err := doc.AddObject(s); err != nil {
		t.Fatal(err)
	}
	x, err1 := s.Decode()
	y, err2 := s.Decode()
	if err1 != nil || err2 != nil || !bytes.Equal(x, plain) || &x[0] != &y[0] {
		t.Fatalf("adopted stream: %v %v, equal=%v", err1, err2, bytes.Equal(x, plain))
	}
	ref, _ := doc.AddObject(NewStream(NewDict(), nil))
	o, _ := doc.Object(ref.Number)
	owned := o.(*Stream)
	if err := owned.SetData(plain, true); err != nil {
		t.Fatal(err)
	}
	x, _ = owned.Decode()
	y, _ = owned.Decode()
	if !bytes.Equal(x, plain) || &x[0] != &y[0] {
		t.Error("owned stream did not serve the data it was given from the cache")
	}
	// Changing the stored bytes drops what was primed.
	if err := owned.SetData([]byte("q Q"), true); err != nil {
		t.Fatal(err)
	}
	if z, _ := owned.Decode(); string(z) != "q Q" {
		t.Errorf("after a second SetData the stream decoded to %q", z)
	}
}
