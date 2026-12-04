package onepdf

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"

	"recursiveai.org/go/onepdf/device"
	"recursiveai.org/go/onepdf/internal/ctxcheck"
)

// A nil context.Context means context.Background in every exported function
// that takes one. The table is checked against the source, so a new
// context-taking function fails the test until it is added.
func TestNilContext(t *testing.T) {
	var nilCtx context.Context // a typed nil, so vet does not object to passing it
	fixture := concurrentFixture(t, 3)
	edit := func() *Document {
		d, err := OpenBytes(fixture, WithEditing())
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	path := filepath.Join(t.TempDir(), "in.pdf")
	if err := os.WriteFile(path, fixture, 0o644); err != nil {
		t.Fatal(err)
	}
	form := func() *AcroForm {
		d, err := OpenBytes(annotPDF(), WithEditing())
		if err != nil {
			t.Fatal(err)
		}
		return d.Form()
	}
	imageStream := func() *Stream {
		d, err := OpenBytes(fixture)
		if err != nil {
			t.Fatal(err)
		}
		p, err := d.Page(0)
		if err != nil {
			t.Fatal(err)
		}
		xo := p.Resources().Dict("XObject")
		for name := range xo.All() {
			if s := xo.Stream(name); s != nil {
				return s
			}
		}
		t.Fatal("no image on the fixture page")
		return nil
	}
	stamps := func() (*Document, CreatedFont, *CreatedImage) {
		d := edit()
		f, err := d.AddStandardFont(FontHelvetica)
		if err != nil {
			t.Fatal(err)
		}
		im, err := d.AddRawImage(1, 1, ImageGray, []byte{0}, nil)
		if err != nil {
			t.Fatal(err)
		}
		return d, f, im
	}
	cases := []ctxcheck.Case{
		{Name: "OpenContext", Call: func() { OpenContext(nilCtx, bytes.NewReader(fixture), int64(len(fixture))) }},
		{Name: "OpenBytesContext", Call: func() { OpenBytesContext(nilCtx, fixture) }},
		{Name: "OpenReaderContext", Call: func() { OpenReaderContext(nilCtx, bytes.NewReader(fixture)) }},
		{Name: "OpenFileContext", Call: func() { OpenFileContext(nilCtx, path) }},
		{Name: "MergeContext", Call: func() { MergeContext(nilCtx, []*Document{edit(), edit()}) }},
		{Name: "SplitContext", Call: func() { SplitContext(nilCtx, edit(), PageRange{Start: 0, Count: 1}) }},
		{Name: "SplitEveryContext", Call: func() { SplitEveryContext(nilCtx, edit(), 1) }},
		{Name: "Document.SaveContext", Call: func() { edit().SaveContext(nilCtx, io.Discard) }},
		{Name: "Document.SaveFileContext", Call: func() { edit().SaveFileContext(nilCtx, filepath.Join(t.TempDir(), "out.pdf")) }},
		{Name: "Document.SaveIncrementalContext", Call: func() { edit().SaveIncrementalContext(nilCtx, io.Discard) }},
		{Name: "Document.FlattenContext", Call: func() { annotDoc(t).FlattenContext(nilCtx) }},
		{Name: "Document.ImportPagesContext", Call: func() { edit().ImportPagesContext(nilCtx, edit(), []int{0}) }},
		{Name: "Document.EmbedSubstituteFontsContext", Call: func() { edit().EmbedSubstituteFontsContext(nilCtx) }},
		{Name: "Document.MatchEmbeddedFontWidthsContext", Call: func() { edit().MatchEmbeddedFontWidthsContext(nilCtx) }},
		{Name: "Document.FindNotdefTextContext", Call: func() { edit().FindNotdefTextContext(nilCtx) }},
		{Name: "Document.RemoveNotdefTextContext", Call: func() { edit().RemoveNotdefTextContext(nilCtx) }},
		{Name: "Document.AddMissingToUnicodeContext", Call: func() { edit().AddMissingToUnicodeContext(nilCtx) }},
		{Name: "Document.AddTextStampContext", Call: func() {
			d, f, _ := stamps()
			d.AddTextStampContext(nilCtx, "DRAFT", f, 20)
		}},
		{Name: "Document.AddImageStampContext", Call: func() {
			d, _, im := stamps()
			d.AddImageStampContext(nilCtx, im, 10, 10)
		}},
		{Name: "DocumentWriter.FinishContext", Call: func() {
			w := NewDocumentWriter(io.Discard)
			w.FinishContext(nilCtx)
		}},
		{Name: "AcroForm.FillContext", Call: func() { form().FillContext(nilCtx, map[string]any{"a": "x"}) }},
		{Name: "AcroForm.ResetAllContext", Call: func() { form().ResetAllContext(nilCtx) }},
		{Name: "AcroForm.GenerateMissingAppearancesContext", Call: func() { form().GenerateMissingAppearancesContext(nilCtx) }},
		{Name: "Page.InterpretContext", Call: func() {
			d, _ := OpenBytes(fixture)
			p, _ := d.Page(0)
			p.InterpretContext(nilCtx, device.Base{})
		}},
		{Name: "Stream.DecodeContext", Call: func() { imageStream().DecodeContext(nilCtx) }},
		{Name: "Stream.DecodePartialContext", Call: func() { imageStream().DecodePartialContext(nilCtx) }},
		{Name: "Stream.DecodeImageContext", Call: func() { imageStream().DecodeImageContext(nilCtx, ImageOptions{}) }},
	}
	ctxcheck.Run(t, ".", cases)
}

func annotDoc(t *testing.T) *Document {
	t.Helper()
	d, err := OpenBytes(annotPDF(), WithEditing())
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// Every package with a context-taking exported function has its own nil-context test.
func TestNilContextEveryPackage(t *testing.T) {
	err := filepath.WalkDir(".", func(p string, d os.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return err
		}
		switch d.Name() {
		case "testdata", "bench", "tools", "fonts", ".git":
			return filepath.SkipDir
		}
		if len(ctxcheck.Exported(t, p)) == 0 {
			return nil
		}
		if _, err := os.Stat(filepath.Join(p, "nilctx_test.go")); err != nil {
			t.Errorf("%s: exported functions take a context but there is no nilctx_test.go", p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
