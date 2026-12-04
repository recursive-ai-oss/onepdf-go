package bench

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"testing"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"

	"recursiveai.org/go/onepdf"
)

var fixedID = []byte("onepdf-bench-id-01")

// pagesOf opens out and returns its page count, so every writer's output is
// read back by the library under test before it is timed.
func pagesOf(out []byte) (int, error) {
	d, err := onepdf.OpenBytes(out)
	if err != nil {
		return 0, err
	}
	return d.PageCount(), nil
}

func checkPages(b *testing.B, out []byte, want int) {
	b.Helper()
	n, err := pagesOf(out)
	if err != nil || n != want {
		b.Fatalf("output has %d pages (%v), want %d", n, err, want)
	}
}

// ---- save (rewrite), incremental save, encrypt on write ----

func BenchmarkSave(b *testing.B) {
	data := input(b, "text300.pdf")
	b.Run("text300/onepdf", func(b *testing.B) {
		save := func(w io.Writer) error {
			d, err := onepdf.OpenBytes(data, onepdf.WithEditing())
			if err != nil {
				return err
			}
			return d.Save(w, onepdf.WithDocumentID(fixedID))
		}
		var buf bytes.Buffer
		must(b, save(&buf))
		checkPages(b, buf.Bytes(), 300)
		b.ReportAllocs()
		for b.Loop() {
			if err := save(&discard{}); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("text300/pdfcpu", func(b *testing.B) {
		save := func(w io.Writer) error { return api.Optimize(ctx(), rd(data), w, pdfcpuConf(), nil) }
		var buf bytes.Buffer
		if err := save(&buf); err != nil {
			na(b, "pdfcpu optimize fails: "+err.Error())
		}
		checkPages(b, buf.Bytes(), 300)
		b.ReportAllocs()
		for b.Loop() {
			if err := save(&discard{}); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkSaveIncremental(b *testing.B) {
	data := input(b, "text300.pdf")
	b.Run("text300/onepdf", func(b *testing.B) {
		save := func(w io.Writer) error {
			d, err := onepdf.OpenBytes(data, onepdf.WithEditing())
			if err != nil {
				return err
			}
			if err := d.SetInfo("Title", "Benchmark"); err != nil {
				return err
			}
			return d.SaveIncremental(w, onepdf.WithDocumentID(fixedID))
		}
		var buf bytes.Buffer
		must(b, save(&buf))
		if !bytes.HasPrefix(buf.Bytes(), data) {
			b.Fatal("incremental save changed the original bytes")
		}
		d, err := onepdf.OpenBytes(buf.Bytes())
		must(b, err)
		if len(d.Revisions()) != 2 || d.PageCount() != 300 {
			b.Fatalf("revisions %d pages %d", len(d.Revisions()), d.PageCount())
		}
		b.ReportAllocs()
		for b.Loop() {
			if err := save(&discard{}); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("text300/pdfcpu", func(b *testing.B) {
		na(b, "pdfcpu appends increments only for annotations (AddAnnotationsAsIncrement); it has no incremental save of an edited document")
	})
}

func BenchmarkEncrypt(b *testing.B) {
	data := input(b, "text300.pdf")
	b.Run("text300/onepdf", func(b *testing.B) {
		save := func(w io.Writer) error {
			d, err := onepdf.OpenBytes(data, onepdf.WithEditing())
			if err != nil {
				return err
			}
			return d.Save(w, onepdf.WithDocumentID(fixedID), onepdf.WithEncryption(onepdf.CipherAES256, "user", "owner"))
		}
		var buf bytes.Buffer
		must(b, save(&buf))
		d, err := onepdf.OpenBytes(buf.Bytes(), onepdf.WithPassword("user"))
		must(b, err)
		if !d.Encrypted() || d.PageCount() != 300 {
			b.Fatalf("encrypted %v pages %d", d.Encrypted(), d.PageCount())
		}
		b.ReportAllocs()
		for b.Loop() {
			if err := save(&discard{}); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("text300/pdfcpu", func(b *testing.B) {
		save := func(w io.Writer) error {
			return api.Encrypt(ctx(), rd(data), w, model.NewAESConfiguration("user", "owner", 256))
		}
		var buf bytes.Buffer
		if err := save(&buf); err != nil {
			na(b, "pdfcpu encrypt fails: "+err.Error())
		}
		d, err := onepdf.OpenBytes(buf.Bytes(), onepdf.WithPassword("user"))
		if err != nil || !d.Encrypted() || d.PageCount() != 300 {
			b.Fatalf("pdfcpu output does not read back encrypted: %v", err)
		}
		b.ReportAllocs()
		for b.Loop() {
			if err := save(&discard{}); err != nil {
				b.Fatal(err)
			}
		}
	})
}

// ---- merge 100, split, rotate, import ----

func parts(tb testing.TB) [][]byte {
	out := make([][]byte, 100)
	for i := range out {
		out[i] = input(tb, fmt.Sprintf("part%03d.pdf", i))
	}
	return out
}

func BenchmarkMerge100(b *testing.B) {
	in := parts(b)
	b.Run("onepdf", func(b *testing.B) {
		merge := func(w io.Writer) error {
			docs := make([]*onepdf.Document, len(in))
			for i, p := range in {
				d, err := onepdf.OpenBytes(p)
				if err != nil {
					return err
				}
				docs[i] = d
			}
			m, err := onepdf.Merge(docs)
			if err != nil {
				return err
			}
			return m.Save(w, onepdf.WithDocumentID(fixedID))
		}
		var buf bytes.Buffer
		must(b, merge(&buf))
		checkPages(b, buf.Bytes(), 300)
		b.ReportAllocs()
		for b.Loop() {
			if err := merge(&discard{}); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("pdfcpu", func(b *testing.B) {
		merge := func(w io.Writer) error {
			rs := make([]io.ReadSeeker, len(in))
			for i, p := range in {
				rs[i] = rd(p)
			}
			return api.MergeRaw(ctx(), rs, w, false, pdfcpuConf())
		}
		var buf bytes.Buffer
		if err := merge(&buf); err != nil {
			na(b, "pdfcpu merge fails: "+err.Error())
		}
		checkPages(b, buf.Bytes(), 300)
		b.ReportAllocs()
		for b.Loop() {
			if err := merge(&discard{}); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkSplit(b *testing.B) {
	data := input(b, "text300.pdf")
	b.Run("text300/onepdf", func(b *testing.B) {
		split := func() (int, error) {
			d, err := onepdf.OpenBytes(data)
			if err != nil {
				return 0, err
			}
			ds, err := onepdf.SplitEvery(d, 1)
			if err != nil {
				return 0, err
			}
			for _, p := range ds {
				if err := p.Save(&discard{}, onepdf.WithDocumentID(fixedID)); err != nil {
					return 0, err
				}
			}
			return len(ds), nil
		}
		n, err := split()
		must(b, err)
		if n != 300 {
			b.Fatalf("%d parts", n)
		}
		b.ReportAllocs()
		for b.Loop() {
			if _, err := split(); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("text300/pdfcpu", func(b *testing.B) {
		dir := b.TempDir()
		split := func() error { return api.Split(ctx(), rd(data), dir, "part", 1, pdfcpuConf()) }
		if err := split(); err != nil {
			na(b, "pdfcpu split fails: "+err.Error())
		}
		files, _ := os.ReadDir(dir)
		if len(files) != 300 {
			b.Fatalf("pdfcpu wrote %d parts", len(files))
		}
		b.ReportAllocs()
		for b.Loop() {
			if err := split(); err != nil {
				b.Fatal(err)
			}
		}
		// pdfcpu writes its parts to files; onepdf keeps them in memory.
	})
}

func BenchmarkRotate(b *testing.B) {
	data := input(b, "text300.pdf")
	b.Run("text300/onepdf", func(b *testing.B) {
		rot := func(w io.Writer) error {
			d, err := onepdf.OpenBytes(data, onepdf.WithEditing())
			if err != nil {
				return err
			}
			for i := 0; i < d.PageCount(); i++ {
				if err := d.RotatePage(i, 90); err != nil {
					return err
				}
			}
			return d.Save(w, onepdf.WithDocumentID(fixedID))
		}
		var buf bytes.Buffer
		must(b, rot(&buf))
		d, err := onepdf.OpenBytes(buf.Bytes())
		must(b, err)
		p, _ := d.Page(299)
		if d.PageCount() != 300 || p.Rotate() != 90 {
			b.Fatalf("pages %d rotate %d", d.PageCount(), p.Rotate())
		}
		b.ReportAllocs()
		for b.Loop() {
			if err := rot(&discard{}); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("text300/pdfcpu", func(b *testing.B) {
		rot := func(w io.Writer) error { return api.Rotate(ctx(), rd(data), w, 90, nil, pdfcpuConf()) }
		var buf bytes.Buffer
		if err := rot(&buf); err != nil {
			na(b, "pdfcpu rotate fails: "+err.Error())
		}
		d, err := onepdf.OpenBytes(buf.Bytes())
		must(b, err)
		p, _ := d.Page(299)
		if d.PageCount() != 300 || p.Rotate() != 90 {
			b.Fatalf("pdfcpu output: pages %d rotate %d", d.PageCount(), p.Rotate())
		}
		b.ReportAllocs()
		for b.Loop() {
			if err := rot(&discard{}); err != nil {
				b.Fatal(err)
			}
		}
	})
}

// BenchmarkImport copies 100 pages of one document into another.
// pdfcpu has no call that imports pages into an open document; Collect, which
// writes the selected pages as a new file, is the nearest operation.
func BenchmarkImport(b *testing.B) {
	src := input(b, "text300.pdf")
	dst := input(b, "part000.pdf")
	idx := make([]int, 100)
	for i := range idx {
		idx[i] = 100 + i
	}
	b.Run("100pages/onepdf", func(b *testing.B) {
		imp := func(w io.Writer) error {
			s, err := onepdf.OpenBytes(src)
			if err != nil {
				return err
			}
			d, err := onepdf.OpenBytes(dst, onepdf.WithEditing())
			if err != nil {
				return err
			}
			if err := d.ImportPages(s, idx); err != nil {
				return err
			}
			return d.Save(w, onepdf.WithDocumentID(fixedID))
		}
		var buf bytes.Buffer
		must(b, imp(&buf))
		checkPages(b, buf.Bytes(), 103)
		b.ReportAllocs()
		for b.Loop() {
			if err := imp(&discard{}); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("100pages/pdfcpu", func(b *testing.B) {
		col := func(w io.Writer) error { return api.Collect(ctx(), rd(src), w, []string{"101-200"}, pdfcpuConf()) }
		var buf bytes.Buffer
		if err := col(&buf); err != nil {
			na(b, "pdfcpu collect fails: "+err.Error())
		}
		checkPages(b, buf.Bytes(), 100)
		b.ReportAllocs()
		for b.Loop() {
			if err := col(&discard{}); err != nil {
				b.Fatal(err)
			}
		}
	})
}
