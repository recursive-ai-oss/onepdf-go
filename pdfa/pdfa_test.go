package pdfa_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/pdfa"
)

// The engine's own tests are in the root package; these cover what this package adds: the types, the error
// and the options reaching the engine through every entry point.

// scriptPDF is a one-page file whose catalog opens with JavaScript, which PDF/A forbids.
func scriptPDF() []byte {
	var b bytes.Buffer
	b.WriteString("%PDF-1.7\n")
	offs := map[int]int{}
	obj := func(n int, body string) {
		offs[n] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", n, body)
	}
	obj(1, "<</Type /Catalog/Pages 2 0 R/OpenAction <</S /JavaScript/JS (app.alert\\(1\\))>>>>")
	obj(2, "<</Type /Pages/Kids [3 0 R]/Count 1>>")
	obj(3, "<</Type /Page/Parent 2 0 R/MediaBox [0 0 200 200]>>")
	x := b.Len()
	fmt.Fprintf(&b, "xref\n0 4\n0000000000 65535 f \n%010d 00000 n \n%010d 00000 n \n%010d 00000 n \ntrailer\n<</Size 4/Root 1 0 R>>\nstartxref\n%d\n%%%%EOF\n", offs[1], offs[2], offs[3], x)
	return b.Bytes()
}

func convert(t testing.TB, src []byte, opts ...pdfa.Option) ([]byte, *pdfa.Conversion, error) {
	t.Helper()
	var out bytes.Buffer
	res, err := pdfa.Convert(context.Background(), &out, bytes.NewReader(src), int64(len(src)), opts...)
	return out.Bytes(), res, err
}

func TestTypesAndNames(t *testing.T) {
	if pdfa.Part2.String() != "2" || pdfa.Part3.String() != "3" || pdfa.Part(7).String() != "Part(7)" {
		t.Error("Part.String")
	}
	if pdfa.ConformanceB.String() != "B" || pdfa.ConformanceU.String() != "U" || pdfa.ConformanceA.String() != "A" {
		t.Error("Conformance.String")
	}
	if pdfa.ChangeEncryptionRemoved.String() != "EncryptionRemoved" || pdfa.ChangeMetadataRemoved.String() != "MetadataRemoved" ||
		pdfa.ChangeKind(99).String() != "Unknown" {
		t.Error("ChangeKind.String")
	}
	if got := pdfa.Name(pdfa.WithPart(pdfa.Part3), pdfa.WithConformance(pdfa.ConformanceA)); got != "PDF/A-3a" {
		t.Errorf("name %q", got)
	}
	v := pdfa.Violation{Clause: "6.1.3", Message: "m", Object: 4, Page: 0}
	if v.String() != "6.1.3: m (object 4, page 1)" {
		t.Errorf("violation %q", v)
	}
}

func TestCheckPrepareNilAndCancelled(t *testing.T) {
	if vs := pdfa.Check(nil); vs != nil {
		t.Errorf("nil document: %v", vs)
	}
	if _, err := pdfa.Prepare(nil); !errors.Is(err, onepdf.ErrArgument) {
		t.Errorf("nil document: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	doc, _ := onepdf.OpenBytes(examplePDF(), onepdf.WithEditing())
	if _, err := pdfa.CheckContext(ctx, doc); !errors.Is(err, context.Canceled) {
		t.Errorf("check: %v", err)
	}
	if _, err := pdfa.PrepareContext(ctx, doc); !errors.Is(err, context.Canceled) {
		t.Errorf("prepare: %v", err)
	}
	ro, _ := onepdf.OpenBytes(examplePDF())
	if _, err := pdfa.Prepare(ro); !errors.Is(err, onepdf.ErrNotEditable) {
		t.Errorf("read-only: %v", err)
	}
}

func TestSaveRefusalIsAnError(t *testing.T) {
	doc, _ := onepdf.OpenBytes(scriptPDF(), onepdf.WithEditing())
	var out bytes.Buffer
	err := doc.Save(&out, pdfa.WithPDFA())
	var pe *pdfa.Error
	if !errors.As(err, &pe) || !errors.Is(err, pdfa.ErrViolation) || len(pe.Violations) == 0 || out.Len() != 0 {
		t.Fatalf("got %v, %d bytes", err, out.Len())
	}
	if msg := err.Error(); msg[:5] != "pdfa:" {
		t.Errorf("message %q", msg)
	}
	if err := doc.SaveIncremental(&out, pdfa.WithPDFA()); !errors.Is(err, onepdf.ErrArgument) {
		t.Errorf("incremental: %v", err)
	}
}

func TestConvertOptions(t *testing.T) {
	id := pdfa.WithDocumentID(bytes.Repeat([]byte{3}, 16))
	out, res, err := convert(t, scriptPDF(), id, pdfa.WithPart(pdfa.Part3), pdfa.WithConformance(pdfa.ConformanceU), pdfa.WithLanguage("de"))
	if err != nil {
		t.Fatal(err)
	}
	if res.Profile != "PDF/A-3u" {
		t.Errorf("profile %q", res.Profile)
	}
	kinds := map[pdfa.ChangeKind]bool{}
	for _, c := range res.Changes {
		kinds[c.Kind] = true
	}
	if !kinds[pdfa.ChangeActionsRemoved] {
		t.Errorf("the script was not reported: %v", res.Changes)
	}
	back, err := onepdf.OpenBytes(out)
	if err != nil {
		t.Fatal(err)
	}
	if vs := pdfa.Check(back, pdfa.WithPart(pdfa.Part3), pdfa.WithConformance(pdfa.ConformanceU)); len(vs) != 0 {
		t.Errorf("the converted file fails its own check: %v", vs)
	}
	if again, _, err := convert(t, scriptPDF(), id, pdfa.WithPart(pdfa.Part3), pdfa.WithConformance(pdfa.ConformanceU), pdfa.WithLanguage("de")); err != nil || !bytes.Equal(again, out) {
		t.Errorf("conversion is not repeatable (%v)", err)
	}

	// With the removal off the script stays, so the file is refused with every reason and nothing is written.
	out, _, err = convert(t, scriptPDF(), pdfa.WithRemoveForbidden(false))
	var pe *pdfa.Error
	if !errors.As(err, &pe) || len(pe.Violations) == 0 || len(out) != 0 {
		t.Errorf("want a refusal, got %v (%d bytes)", err, len(out))
	}
	// Level A needs a structure the converter does not invent.
	if _, _, err := convert(t, scriptPDF(), pdfa.WithConformance(pdfa.ConformanceA)); !errors.Is(err, onepdf.ErrArgument) {
		t.Errorf("level A: %v", err)
	}
}

func TestConvertFile(t *testing.T) {
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "in.pdf"), filepath.Join(dir, "out.pdf")
	if err := os.WriteFile(src, scriptPDF(), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := pdfa.ConvertFile(context.Background(), dst, src); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	// A refusal and a cancellation leave the existing output as it was, and no temporary file behind.
	if _, err := pdfa.ConvertFile(context.Background(), dst, src, pdfa.WithRemoveForbidden(false)); err == nil {
		t.Fatal("not refused")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := pdfa.ConvertFile(ctx, dst, src); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
	if now, _ := os.ReadFile(dst); !bytes.Equal(now, b) {
		t.Error("the output was changed")
	}
	if ents, _ := os.ReadDir(dir); len(ents) != 2 {
		t.Errorf("%d files in the directory, want 2", len(ents))
	}
	if _, err := pdfa.ConvertFile(context.Background(), dst, filepath.Join(dir, "missing.pdf")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing input: %v", err)
	}
}

func TestConvertEncryptedNeedsPassword(t *testing.T) {
	doc, _ := onepdf.OpenBytes(examplePDF(), onepdf.WithEditing())
	var enc bytes.Buffer
	if err := doc.Save(&enc, onepdf.WithEncryption(onepdf.CipherAES128, "user", "owner")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := convert(t, enc.Bytes()); err == nil {
		t.Error("converted an encrypted file without its password")
	}
	out, _, err := convert(t, enc.Bytes(), pdfa.WithPassword("user"))
	if err != nil {
		t.Fatal(err)
	}
	back, _ := onepdf.OpenBytes(out)
	if back.Encrypted() {
		t.Error("the converted file is still encrypted")
	}
}
