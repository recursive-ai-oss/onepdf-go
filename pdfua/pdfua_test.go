package pdfua_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"testing"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/pdfa"
	"recursiveai.org/go/onepdf/pdfua"
)

// The engine's own tests are in the root package; these cover what this package adds: the types, the error
// and the options reaching the engine through every entry point.

func clauses(vs []pdfua.Violation) map[string]bool {
	m := map[string]bool{}
	for _, v := range vs {
		m[v.Clause] = true
	}
	return m
}

func TestCheckPartsAndFindings(t *testing.T) {
	for _, tc := range []struct {
		file   string
		part   pdfua.Part
		clause string // "" means no findings
	}{{"ok1", pdfua.Part1, ""}, {"ok2", pdfua.Part2, ""}, {"untagged", pdfua.Part1, "7.1"},
		{"page-dest", pdfua.Part2, "8.8"}, {"ok1", pdfua.Part2, "5"}} {
		vs := pdfua.Check(openUA(tc.file), tc.part)
		if tc.clause == "" {
			if len(vs) != 0 {
				t.Errorf("%s: %v", tc.file, vs)
			}
			continue
		}
		if !clauses(vs)[tc.clause] {
			t.Errorf("%s: no %s in %v", tc.file, tc.clause, vs)
		}
	}
	// A part that is neither means part 1.
	a, b := pdfua.Check(openUA("untagged"), pdfua.Part(9)), pdfua.Check(openUA("untagged"), pdfua.Part1)
	if len(a) == 0 || len(a) != len(b) {
		t.Errorf("an unknown part: %d findings against %d for part 1", len(a), len(b))
	}
	if pdfua.Part1.String() != "1" || pdfua.Part2.String() != "2" || pdfua.Part(5).String() != "Part(5)" {
		t.Error("Part.String")
	}
}

func TestNilAndCancelled(t *testing.T) {
	if vs := pdfua.Check(nil, pdfua.Part1); vs != nil {
		t.Errorf("nil document: %v", vs)
	}
	if _, err := pdfua.Prepare(nil); !errors.Is(err, onepdf.ErrArgument) {
		t.Errorf("nil document: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := pdfua.CheckContext(ctx, openUA("ok-rich"), pdfua.Part1); !errors.Is(err, context.Canceled) {
		t.Errorf("check: %v", err)
	}
	if _, err := pdfua.PrepareContext(ctx, openUAEditing("ok-rich")); !errors.Is(err, context.Canceled) {
		t.Errorf("prepare: %v", err)
	}
	if _, err := pdfua.Prepare(openUA("clerical")); !errors.Is(err, onepdf.ErrNotEditable) {
		t.Errorf("read-only: %v", err)
	}
}

func TestOptionsReachTheEngine(t *testing.T) {
	left, err := pdfua.Prepare(openUAEditing("lang-missing"))
	if err != nil || !clauses(left)["7.2"] {
		t.Fatalf("without a language: %v %v", left, err)
	}
	left, err = pdfua.Prepare(openUAEditing("lang-missing"), pdfua.WithLanguage("en-US"))
	if err != nil || len(left) != 0 {
		t.Fatalf("with a language: %v %v", left, err)
	}
	left, _ = pdfua.Prepare(openUAEditing("page-dest"), pdfua.WithPart(pdfua.Part2))
	if !clauses(left)["8.8"] {
		t.Errorf("part 2 preparation: %v", left)
	}
	var out bytes.Buffer
	err = openUAEditing("notdef-invisible").Save(&out, pdfua.WithPDFUA())
	if !errors.Is(err, pdfua.ErrViolation) {
		t.Fatalf("notdef text without the option: %v", err)
	}
	out.Reset()
	if err := openUAEditing("notdef-invisible").Save(&out, pdfua.WithPDFUA(pdfua.WithRemoveInvisibleNotdef())); err != nil {
		t.Fatalf("with the option: %v", err)
	}
}

func TestSaveRefusal(t *testing.T) {
	var out bytes.Buffer
	err := openUAEditing("every-finding").Save(&out, pdfua.WithPDFUA())
	var ue *pdfua.Error
	if !errors.Is(err, pdfua.ErrViolation) || !errors.As(err, &ue) || len(ue.Violations) != 4 || out.Len() != 0 {
		t.Fatalf("got %v, %d bytes", err, out.Len())
	}
	if msg := err.Error(); len(msg) < 20 || msg[:6] != "pdfua:" {
		t.Errorf("message %q", msg)
	}
	if err := openUA("ok1").Save(&out, pdfua.WithPDFUA()); !errors.Is(err, onepdf.ErrNotEditable) {
		t.Errorf("read-only save: %v", err)
	}
	if err := openUAEditing("ok1").SaveIncremental(&out, pdfua.WithPDFUA()); !errors.Is(err, onepdf.ErrArgument) {
		t.Errorf("incremental save: %v", err)
	}
}

func TestSaveRepeatsByteForByte(t *testing.T) {
	var a, b bytes.Buffer
	for _, out := range []*bytes.Buffer{&a, &b} {
		if err := openUAEditing("clerical").Save(out, pdfua.WithPDFUA(pdfua.WithLanguage("fr"))); err != nil {
			t.Fatal(err)
		}
	}
	if !bytes.Equal(a.Bytes(), b.Bytes()) {
		t.Fatal("two saves differ")
	}
	back, err := onepdf.OpenBytes(a.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if vs := pdfua.Check(back, pdfua.Part1); len(vs) != 0 {
		t.Fatalf("the saved file fails the check: %v", vs)
	}
}

func TestWithPDFAAndPDFUAInOneSave(t *testing.T) {
	var out bytes.Buffer
	// PDF/UA-2 output is PDF 2.0, which PDF/A-2 and -3 do not allow: refused as a PDF/A error.
	err := openUAEditing("ok1").Save(&out, pdfa.WithPDFA(), pdfua.WithPDFUA(pdfua.WithPart(pdfua.Part2)))
	var pe *pdfa.Error
	if !errors.As(err, &pe) || out.Len() != 0 {
		t.Fatalf("want *pdfa.Error, got %v", err)
	}
}

func openUAEditing(name string) *onepdf.Document { return openUAFile(name, true) }

func openUAFile(name string, edit bool) *onepdf.Document {
	b, err := os.ReadFile("../testdata/pdfua/" + name + ".pdf")
	if err != nil {
		panic(err)
	}
	var opts []onepdf.Option
	if edit {
		opts = append(opts, onepdf.WithEditing())
	}
	d, err := onepdf.Open(bytes.NewReader(b), int64(len(b)), opts...)
	if err != nil {
		panic(err)
	}
	return d
}
