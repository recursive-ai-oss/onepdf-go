package pdfa_test

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/internal/ctxcheck"
	"recursiveai.org/go/onepdf/pdfa"
)

// A nil context.Context means context.Background in every exported function that takes one.
func TestNilContext(t *testing.T) {
	var nilCtx context.Context // a typed nil, so vet does not object to passing it
	src := examplePDF()
	edit := func() *onepdf.Document {
		d, err := onepdf.OpenBytes(src, onepdf.WithEditing())
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	dir := t.TempDir()
	in := filepath.Join(dir, "in.pdf")
	if err := os.WriteFile(in, src, 0o644); err != nil {
		t.Fatal(err)
	}
	cases := []ctxcheck.Case{
		{Name: "Convert", Call: func() { pdfa.Convert(nilCtx, io.Discard, bytes.NewReader(src), int64(len(src))) }},
		{Name: "ConvertFile", Call: func() { pdfa.ConvertFile(nilCtx, filepath.Join(dir, "out.pdf"), in) }},
		{Name: "ConvertDocument", Call: func() { pdfa.ConvertDocument(nilCtx, edit(), io.Discard) }},
		{Name: "CheckContext", Call: func() { pdfa.CheckContext(nilCtx, edit()) }},
		{Name: "PrepareContext", Call: func() { pdfa.PrepareContext(nilCtx, edit()) }},
	}
	ctxcheck.Run(t, ".", cases)
}
