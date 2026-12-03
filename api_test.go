package onepdf

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"go/ast"
	goparser "go/parser"
	"go/token"
	"os"
	"strings"
	"testing"

	"recursiveai.org/go/onepdf/device"
)

// parseRoot parses the root package's non-test files.
func parseRoot(t *testing.T) []*ast.File {
	t.Helper()
	ents, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	var files []*ast.File
	for _, e := range ents {
		n := e.Name()
		if !strings.HasSuffix(n, ".go") || strings.HasSuffix(n, "_test.go") {
			continue
		}
		f, err := goparser.ParseFile(fset, n, nil, goparser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, f)
	}
	return files
}

// Every exported integer enum prints as its name under %v and %s.
func TestExportedEnumsHaveString(t *testing.T) {
	ints := map[string]bool{"int": true, "int8": true, "int16": true, "int32": true, "int64": true,
		"uint": true, "uint8": true, "uint16": true, "uint32": true, "uint64": true}
	enums := map[string]bool{}
	hasString := map[string]bool{}
	for _, f := range parseRoot(t) {
		for _, d := range f.Decls {
			switch d := d.(type) {
			case *ast.GenDecl:
				for _, s := range d.Specs {
					ts, ok := s.(*ast.TypeSpec)
					if !ok || !ts.Name.IsExported() || ts.Assign.IsValid() {
						continue
					}
					if id, ok := ts.Type.(*ast.Ident); ok && ints[id.Name] {
						enums[ts.Name.Name] = true
					}
				}
			case *ast.FuncDecl:
				if d.Recv == nil || d.Name.Name != "String" || len(d.Recv.List) != 1 {
					continue
				}
				switch r := d.Recv.List[0].Type.(type) {
				case *ast.Ident:
					hasString[r.Name] = true
				case *ast.StarExpr:
					if id, ok := r.X.(*ast.Ident); ok {
						hasString[id.Name] = true
					}
				}
			}
		}
	}
	if len(enums) < 10 {
		t.Fatalf("found only %d enum types; the scan is broken", len(enums))
	}
	for name := range enums {
		if !hasString[name] {
			t.Errorf("exported integer type %s has no String method", name)
		}
	}
}

// Calls that loop over pages, objects or streams have an XxxContext twin whose first parameter is a context.
func TestContextTwins(t *testing.T) {
	want := []string{
		"Document.Save", "Document.SaveIncremental", "Document.SaveFile", "Document.Flatten", "Document.ImportPages",
		"Document.Redact", "Document.ApplyRedactAnnotations", "Document.Tag", "Document.ApplyTags", "Document.PlanTags",
		"Document.RemoveTags", "Document.CheckPDFA", "Document.PreparePDFA", "Document.CheckPDFUA", "Document.PreparePDFUA",
		"Document.ConvertToPDFA", "Document.ConvertToPDFAFile", "Document.EmbedSubstituteFonts",
		"Document.MatchEmbeddedFontWidths", "Document.FindNotdefText", "Document.RemoveNotdefText",
		"Document.AddTextStamp", "Document.AddImageStamp", "Document.AddMissingToUnicode",
		"AcroForm.GenerateMissingAppearances", "AcroForm.ResetAll", "AcroForm.Fill",
		"Page.Interpret", "Page.Text", "Document.Text", "Stream.Decode", "Stream.DecodePartial", "Stream.DecodeImage",
		"DocumentWriter.Finish", "TextExtractor.All", "TextExtractor.Page", "StructTree.FindMissingContent",
		"Open", "OpenBytes", "OpenFile", "OpenReader", "Merge", "Split", "SplitEvery", "ConvertPDFA", "ConvertPDFAFile", "ConvertPDFAReader",
	}
	have := map[string]*ast.FuncDecl{}
	for _, f := range parseRoot(t) {
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || !fd.Name.IsExported() {
				continue
			}
			key := fd.Name.Name
			if fd.Recv != nil {
				rt := fd.Recv.List[0].Type
				if st, ok := rt.(*ast.StarExpr); ok {
					rt = st.X
				}
				if id, ok := rt.(*ast.Ident); ok {
					key = id.Name + "." + key
				}
			}
			have[key] = fd
		}
	}
	for _, name := range want {
		if have[name] == nil {
			t.Errorf("%s is listed but does not exist", name)
			continue
		}
		tw := have[name+"Context"]
		if tw == nil {
			t.Errorf("%s has no Context twin", name)
			continue
		}
		ps := tw.Type.Params.List
		if len(ps) == 0 || len(ps[0].Names) == 0 || ps[0].Names[0].Name != "ctx" {
			t.Errorf("%sContext does not take ctx first", name)
		}
	}
}

func TestVersion(t *testing.T) {
	v, err := ParseVersion("1.7")
	if err != nil || v != PDF17 || v.String() != "1.7" || PDF20.String() != "2.0" {
		t.Fatalf("ParseVersion: %v %v", v, err)
	}
	for _, bad := range []string{"", "1", "1.10", "x.y", "1,7", "1.7.1"} {
		if _, err := ParseVersion(bad); !errors.Is(err, ErrArgument) {
			t.Errorf("ParseVersion(%q) = %v", bad, err)
		}
	}
	if !PDF14.Less(PDF17) || PDF20.Less(PDF17) || PDF17.Less(PDF17) {
		t.Error("Less")
	}
	if (Version{}).String() != "" {
		t.Error("the zero version prints as empty")
	}
}

// The shared options reach every call that understands them.
func TestSharedOptions(t *testing.T) {
	id := bytes.Repeat([]byte{9}, 16)
	// Writer: version, id, limits.
	var w1, w2 bytes.Buffer
	for i, out := range []*bytes.Buffer{&w1, &w2} {
		dw := NewDocumentWriter(out, WithDocumentID(id), WithMinimumVersion(PDF20), WithLimits(UnboundedLimits()))
		pg, err := dw.BeginPage(100, 100, 0)
		if err != nil {
			t.Fatal(i, err)
		}
		if err := pg.Commit(); err != nil {
			t.Fatal(err)
		}
		if err := dw.Finish(); err != nil {
			t.Fatal(err)
		}
	}
	if !bytes.Equal(w1.Bytes(), w2.Bytes()) {
		t.Error("the writer is not deterministic with a fixed id")
	}
	back, err := OpenBytes(w1.Bytes(), WithLimits(UnboundedLimits()))
	if err != nil || back.Version() != PDF20 {
		t.Fatalf("writer version %v, %v", back.Version(), err)
	}
	if got := back.Limits(); got.MaxObjects >= 0 {
		t.Errorf("WithLimits did not reach Open: %+v", got)
	}
	// Save: version and id.
	d, err := OpenBytes(minimalPDF(), WithEditing())
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := d.Save(&out, WithMinimumVersion(PDF20), WithDocumentID(id)); err != nil {
		t.Fatal(err)
	}
	saved, err := OpenBytes(out.Bytes())
	if err != nil || saved.Version() != PDF20 {
		t.Fatalf("save version %v, %v", saved.Version(), err)
	}
	// A Version that cannot be written is ignored.
	out.Reset()
	if err := d.Save(&out, WithMinimumVersion(Version{12, 3})); err != nil {
		t.Fatal(err)
	}
}

// A document that needs a password says so, and a wrong one says that.
func TestPasswordError(t *testing.T) {
	d, err := New()
	if err != nil {
		t.Fatal(err)
	}
	if err := d.InsertBlankPage(0, 100, 100); err != nil {
		t.Fatal(err)
	}
	var enc bytes.Buffer
	if err := d.Save(&enc, WithEncryption(CipherAES256, "open", "owner")); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		opts     []Option
		required bool
	}{{nil, true}, {[]Option{WithPassword("wrong")}, false}} {
		_, err := OpenBytes(enc.Bytes(), tc.opts...)
		var pe *PasswordError
		if !errors.Is(err, ErrPassword) || !errors.As(err, &pe) || pe.Required != tc.required {
			t.Errorf("password %v: %v", tc.opts, err)
		}
	}
	if _, err := OpenBytes(enc.Bytes(), WithPassword("open")); err != nil {
		t.Errorf("the right password: %v", err)
	}
}

// Dict lookups report absence with ok; the Or forms give a default.
func TestDictLookups(t *testing.T) {
	d := NewDict()
	d.Set("I", Int(7))
	d.Set("R", Real(2.5))
	d.Set("B", Bool(true))
	d.Set("S", String("x"))
	if n, ok := d.Int("I"); !ok || n != 7 {
		t.Error("Int")
	}
	if n, ok := d.Int("R"); !ok || n != 2 {
		t.Error("Int of a real truncates")
	}
	if _, ok := d.Int("S"); ok {
		t.Error("Int of a string")
	}
	if f, ok := d.Real("I"); !ok || f != 7 {
		t.Error("Real of an integer")
	}
	if b, ok := d.Bool("B"); !ok || !b {
		t.Error("Bool")
	}
	if _, ok := d.Bool("I"); ok {
		t.Error("Bool of an integer")
	}
	if d.IntOr("missing", 3) != 3 || d.RealOr("missing", 1.5) != 1.5 || !d.BoolOr("missing", true) {
		t.Error("Or defaults")
	}
	if s, ok := d.Text("S"); !ok || s != "x" {
		t.Error("Text")
	}
}

// A mutator on a read-only document fails and changes nothing; on a built dictionary it never fails.
func TestMutatorsReportReadOnly(t *testing.T) {
	d, err := OpenBytes(minimalPDF())
	if err != nil {
		t.Fatal(err)
	}
	cat := d.Catalog()
	if err := cat.Set("X", Int(1)); !errors.Is(err, ErrNotEditable) {
		t.Errorf("Set on a read-only document: %v", err)
	}
	if err := cat.Delete("Type"); !errors.Is(err, ErrNotEditable) {
		t.Errorf("Delete on a read-only document: %v", err)
	}
	if err := d.Catalog().Array("Nope").Append(Int(1)); !errors.Is(err, ErrArgument) {
		t.Errorf("Append on nil: %v", err)
	}
	a := NewArray()
	if err := a.Append(Int(1), Int(2), Int(3)); err != nil || a.Len() != 3 {
		t.Errorf("Append on a built array: %v %d", err, a.Len())
	}
	if err := NewDict().Set("k", Int(1)); err != nil {
		t.Errorf("Set on a built dictionary: %v", err)
	}
}

// Form on a file without one is nil, and using it reports ErrForm instead of panicking.
func TestNilForm(t *testing.T) {
	d, err := OpenBytes(minimalPDF(), WithEditing())
	if err != nil {
		t.Fatal(err)
	}
	f := d.Form()
	if f != nil {
		t.Fatal("the file has a form")
	}
	if err := f.Fill(map[string]any{"a": "b"}); !errors.Is(err, ErrForm) {
		t.Errorf("Fill: %v", err)
	}
	if err := f.FillContext(context.Background(), nil); err != nil {
		t.Errorf("an empty Fill: %v", err)
	}
	if f.Find("a") != nil || len(f.Fields()) != 0 {
		t.Error("a nil form has fields")
	}
	for range f.All() {
		t.Error("a nil form yields fields")
	}
	for range f.Terminal() {
		t.Error("a nil form yields terminal fields")
	}
	if n, err := f.ResetAll(); n != 0 || err != nil {
		t.Errorf("ResetAll: %d %v", n, err)
	}
	if err := f.SetValue("a", "b"); !errors.Is(err, ErrForm) {
		t.Errorf("SetValue: %v", err)
	}
}

// Builder misuse is ErrBuilderState, not ErrNotEditable.
func TestBuilderState(t *testing.T) {
	var out bytes.Buffer
	w := NewDocumentWriter(&out)
	if err := w.Finish(); err != nil {
		t.Fatal(err)
	}
	if err := w.Finish(); !errors.Is(err, ErrBuilderState) || errors.Is(err, ErrNotEditable) {
		t.Errorf("a second Finish: %v", err)
	}
	d, err := OpenBytes(minimalPDF(), WithEditing())
	if err != nil {
		t.Fatal(err)
	}
	pc, err := d.BeginContent(0, PlaceOver)
	if err != nil {
		t.Fatal(err)
	}
	pc.Restore()
	if err := pc.Err(); !errors.Is(err, ErrBuilderState) {
		t.Errorf("Restore without Save: %v", err)
	}
}

// Installed fonts are off unless the document asks.
func TestSystemFontsOffByDefault(t *testing.T) {
	d, _ := OpenBytes(minimalPDF())
	if d.SystemFonts() {
		t.Error("on by default")
	}
	d, _ = OpenBytes(minimalPDF(), WithSystemFonts())
	if !d.SystemFonts() {
		t.Error("WithSystemFonts did not reach the document")
	}
}

// The root types that mean the same as the device package's are the same types.
func TestAliasesOfDevice(t *testing.T) {
	var r Rect = device.Rect{X0: 1, Y0: 2, X1: 3, Y1: 4}
	var pb PageBox = device.CropBox
	var bm BlendMode = device.BlendMultiply
	var lc LineCap = device.RoundCap
	var lj LineJoin = device.BevelJoin
	var ik ImageKind = device.ImageStencil
	if r.X1 != 3 || pb != CropBox || bm != BlendMultiply || lc != CapRound || lj != JoinBevel || ik != ImageStencil {
		t.Error("constants differ from device's")
	}
	d, err := OpenBytes(minimalPDF())
	if err != nil {
		t.Fatal(err)
	}
	p, _ := d.Page(0)
	if got := p.Box(device.MediaBox); got != (device.Rect{X0: 0, Y0: 0, X1: 200, Y1: 200}) {
		t.Errorf("media box %v", got)
	}
	if p.Box("") != p.CropBox() || p.Box("Bogus") != p.CropBox() {
		t.Error("the zero and unknown boxes read as the crop box")
	}
	if fmt.Sprint(device.ArtBox) != "ArtBox" {
		t.Error("PageBox String")
	}
}

// Print enums parse and print by their PDF names.
func TestPrintEnums(t *testing.T) {
	for _, n := range []string{"AppDefault", "None"} {
		s, err := ParsePrintScaling(n)
		if err != nil || s.String() != n {
			t.Errorf("%s: %v %v", n, s, err)
		}
	}
	for _, n := range []string{"Simplex", "DuplexFlipShortEdge", "DuplexFlipLongEdge"} {
		s, err := ParseDuplex(n)
		if err != nil || s.String() != n {
			t.Errorf("%s: %v %v", n, s, err)
		}
	}
	if _, err := ParseDuplex("bogus"); !errors.Is(err, ErrArgument) {
		t.Error("bogus duplex")
	}
}
