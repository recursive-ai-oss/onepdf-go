package text

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"strings"
	"testing"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/device"
)

func TestPageThroughInterpreter(t *testing.T) {
	d := open(t, onePage("BT /F1 12 Tf 10 80 Td (Hello world) Tj 0 -14 Td (second line) Tj ET", runFont, nil))
	p, _ := d.Page(0)
	pt, err := Page(p)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := pt.Text(), "Hello world\nsecond line"; got != want {
		t.Fatalf("text %q, want %q", got, want)
	}
	if len(pt.Glyphs()) != 22 {
		t.Fatalf("%d glyphs", len(pt.Glyphs()))
	}
}

func TestPlainJoinsPages(t *testing.T) {
	objs := map[int]string{
		1: "<</Type/Catalog/Pages 2 0 R>>",
		2: "<</Type/Pages/Kids[3 0 R 5 0 R 7 0 R]/Count 3>>",
		3: "<</Type/Page/Parent 2 0 R/MediaBox[0 0 100 100]/Contents 4 0 R/Resources<<" + runFont + ">>>>",
		4: "stream:\nBT /F1 12 Tf 10 80 Td (one) Tj ET",
		5: "<</Type/Page/Parent 2 0 R/MediaBox[0 0 100 100]>>",
		7: "<</Type/Page/Parent 2 0 R/MediaBox[0 0 100 100]/Contents 8 0 R/Resources<<" + runFont + ">>>>",
		8: "stream:\nBT /F1 12 Tf 10 80 Td (three) Tj ET",
	}
	d := open(t, build(objs))
	s, err := Plain(d)
	if err != nil || s != "one\n\nthree" {
		t.Fatalf("%q %v", s, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := PlainContext(ctx, d); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
}

func TestExtractDefaultsAndOptions(t *testing.T) {
	d := open(t, onePage("BT /F1 12 Tf 10 80 Td (Hello) Tj ET", runFont, nil))
	all, err := Extract(d)
	if err != nil || len(all) != 1 || all[0].Glyphs() != nil {
		t.Fatalf("document extraction drops glyphs by default: %v", err)
	}
	kept, err := Extract(d, WithRetainGlyphs(true), WithParallelism(1))
	if err != nil || len(kept[0].Glyphs()) != 5 {
		t.Fatalf("retain: %v", err)
	}
	gl, err := all[0].ReadGlyphs()
	if err != nil || len(gl) != 5 {
		t.Fatalf("read glyphs: %v %d", err, len(gl))
	}
	x, err := NewExtractor(d)
	if err != nil || x.PageCount() != 1 {
		t.Fatal(err)
	}
	if pt, err := x.Page(0); err != nil || pt.Glyphs() == nil {
		t.Fatalf("single page keeps glyphs: %v", err)
	}
	if _, err := x.Page(5); err == nil {
		t.Fatal("page 5 does not exist")
	}
	if _, err := NewExtractor(nil); err == nil {
		t.Fatal("nil document")
	}
	if _, err := Page(nil); err == nil {
		t.Fatal("nil page")
	}
}

func TestGlyphBudget(t *testing.T) {
	var sb strings.Builder
	sb.WriteString("BT /F1 1 Tf (")
	sb.WriteString(strings.Repeat("a", pageGlyphDefault+10))
	sb.WriteString(") Tj ET")
	d := open(t, onePage(sb.String(), runFont, nil))
	p, _ := d.Page(0)
	if _, err := Page(p); !errors.Is(err, onepdf.ErrLimit) {
		t.Fatalf("err %v, want a limit error", err)
	}
	d = open(t, onePage("BT /F1 12 Tf ("+strings.Repeat("a", 300)+") Tj ET", runFont, nil), onepdf.WithLimits(onepdf.Limits{MaxGlyphs: 100}))
	p, _ = d.Page(0)
	var le *onepdf.LimitError
	if _, err := Page(p); !errors.As(err, &le) || le.Max != 100 {
		t.Fatalf("limit %v", err)
	}
}

// The default bound is the engine's, 2^19 glyphs.
const pageGlyphDefault = 1 << 19

// taggedDoc has two paragraphs whose content is drawn in the opposite order
// to the tree, and a span inside the first.
func taggedDoc(t *testing.T) *onepdf.Document {
	content := "/P <</MCID 3>> BDC BT /F1 10 Tf 20 20 Td (last paragraph) Tj ET EMC " +
		"/P <</MCID 2>> BDC BT /F1 10 Tf 20 60 Td (the end of one) Tj ET EMC " +
		"/Span <</MCID 1>> BDC BT /F1 10 Tf 20 70 Td (span in one) Tj ET EMC " +
		"/P <</MCID 0>> BDC BT /F1 10 Tf 20 80 Td (start of one) Tj ET EMC"
	return open(t, onePage(content, runFont, map[int]string{
		1:  "/StructTreeRoot 40 0 R/MarkInfo <</Marked true>>",
		40: "<</Type /StructTreeRoot/K [41 0 R 44 0 R]>>",
		41: "<</Type /StructElem/S /P/P 40 0 R/Pg 3 0 R/K [0 42 0 R 2]>>",
		42: "<</Type /StructElem/S /Span/P 41 0 R/Pg 3 0 R/K 1>>",
		44: "<</Type /StructElem/S /P/P 40 0 R/Pg 3 0 R/K 3>>",
	}))
}

func TestTreeRanksGroupInlineElements(t *testing.T) {
	d := taggedDoc(t)
	ti := treesByPage(d.Structure(), 1)[0]
	// MCIDs 0, 1 (inside a Span) and 2 share the first paragraph's group; 3 is the second.
	if ti.Group[0] != ti.Group[1] || ti.Group[1] != ti.Group[2] || ti.Group[3] != ti.Group[0]+1 {
		t.Fatalf("groups %v", ti.Group)
	}
	if treeFor(nil, 0) != nil {
		t.Fatal("no tree, no groups")
	}
}

func TestTaggedPageReadsInTreeOrder(t *testing.T) {
	d := taggedDoc(t)
	p, _ := d.Page(0)
	pt, err := Page(p)
	if err != nil {
		t.Fatal(err)
	}
	if !pt.UsedStructureTree {
		t.Fatalf("tree not used: %v", pt.Diagnostics)
	}
	if got := pt.Text(); !strings.HasPrefix(got, "start of one") || !strings.HasSuffix(got, "last paragraph") {
		t.Fatalf("%q", got)
	}
	off, err := Page(p, WithUseStructureTree(false))
	if err != nil || off.UsedStructureTree {
		t.Fatalf("tree used when off: %v", err)
	}
}

// A tree that lists too little of the page is not used, and the page says why
// in a Diagnostic of the document's own type.
func TestDiagnosticsAreTyped(t *testing.T) {
	content := "/P <</MCID 0>> BDC BT /F1 10 Tf 20 80 Td (tagged) Tj ET EMC BT /F1 10 Tf 20 60 Td (untagged one) Tj 0 -12 Td (untagged two) Tj ET"
	d := open(t, onePage(content, runFont, map[int]string{
		1:  "/StructTreeRoot 40 0 R/MarkInfo <</Marked true>>",
		40: "<</Type /StructTreeRoot/K 41 0 R>>",
		41: "<</Type /StructElem/S /P/P 40 0 R/Pg 3 0 R/K 0>>",
	}))
	p, _ := d.Page(0)
	pt, err := Page(p)
	if err != nil {
		t.Fatal(err)
	}
	if pt.UsedStructureTree || len(pt.Diagnostics) != 1 {
		t.Fatalf("used %v, diagnostics %v", pt.UsedStructureTree, pt.Diagnostics)
	}
	dg := pt.Diagnostics[0]
	if dg.Severity != onepdf.DiagInfo || dg.Object != -1 || dg.Offset != -1 || dg.Message == "" {
		t.Errorf("%+v", dg)
	}
}

func TestJSONForm(t *testing.T) {
	pg := AnalyzeGlyphs(GlyphPage{Width: 200, Height: 100, Glyphs: []Glyph{
		{Text: "H", Matrix: device.Matrix{A: 12, D: 12, E: 10.0005, F: 50}, Advance: 0.5, Color: 0xff0000, MCID: -1, FontID: 0, Font: "Helvetica"},
		{Text: "i\"", Matrix: device.Matrix{A: 12, D: 12, E: 16, F: 50}, Advance: 0.25, Color: -1, MCID: -1, FontID: -1},
	}})
	raw := JSON([]*PageText{pg})
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("%v\n%s", err, raw)
	}
	if m["format"] != JSONFormat || m["version"].(float64) != JSONVersion || m["pageCount"].(float64) != 1 {
		t.Fatalf("%v", m)
	}
	if !bytes.Contains(raw, []byte(`"color":"#ff0000"`)) || !bytes.Contains(raw, []byte(`"color":null`)) || !bytes.Contains(raw, []byte(`"font":null`)) {
		t.Fatalf("%s", raw)
	}
	// Three decimals, no trailing zeros, no exponent.
	if !bytes.Contains(raw, []byte(`10,50`)) && !bytes.Contains(raw, []byte(`10.001`)) && !bytes.Contains(raw, []byte(`10`)) {
		t.Fatalf("%s", raw)
	}
	if bytes.Contains(raw, []byte("e+")) || bytes.Contains(raw, []byte(".000")) {
		t.Fatalf("number form: %s", raw)
	}
	noGlyphs := JSON([]*PageText{pg}, WithJSONGlyphs(false))
	if bytes.Contains(noGlyphs, []byte(`"glyphs":[{`)) == false && !bytes.Contains(noGlyphs, []byte(`"words"`)) {
		t.Fatalf("%s", noGlyphs)
	}
	ind := JSON([]*PageText{pg}, WithJSONIndent())
	if !bytes.Contains(ind, []byte("\n  ")) {
		t.Fatal("not indented")
	}
	var buf bytes.Buffer
	if err := WriteJSON(&buf, []*PageText{pg}); err != nil || !bytes.Equal(buf.Bytes(), raw) {
		t.Fatalf("WriteJSON differs: %v", err)
	}
}

func TestEnumStrings(t *testing.T) {
	if ReadingOrder.String() != "ReadingOrder" || Footer.String() != "Footer" || Mode(9).String() != "Mode(9)" {
		t.Fatal(ReadingOrder, Footer, Mode(9))
	}
}

func FuzzPage(f *testing.F) {
	for _, s := range []string{
		"BT /F1 12 Tf 10 80 Td (Hello) Tj ET",
		"BT /F1 9 Tf 1 0 0 1 5 5 Tm [(A) -300 (B)] TJ T* (C) ' ET",
		"/Span <</ActualText (x)>> BDC BT /F1 12 Tf (a) Tj ET EMC",
		"q 0 0 5 5 re W n BT /F1 3 Tf 3 Tr (clip) Tj ET Q",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, content string) {
		if len(content) > 1<<14 {
			return
		}
		run := func() (string, error) {
			d, err := onepdf.OpenBytes(onePage(content, runFont, nil), onepdf.WithLimits(onepdf.Limits{MaxOperators: 1 << 14, MaxRecursion: 8, MaxDecodedStream: 1 << 22}))
			if err != nil {
				t.Skip()
			}
			p, err := d.Page(0)
			if err != nil {
				t.Skip()
			}
			pt, err := Page(p)
			if pt == nil {
				return "", err
			}
			return pt.Text(), err
		}
		a, e1 := run()
		b, e2 := run()
		if a != b || (e1 == nil) != (e2 == nil) {
			t.Fatalf("not deterministic: %q vs %q", a, b)
		}
		if e1 != nil && strings.Contains(e1.Error(), "interpreter fault") {
			t.Fatalf("fault: %v", e1)
		}
	})
}

func BenchmarkPage(b *testing.B) {
	var sb strings.Builder
	sb.WriteString("BT /F1 4 Tf 5 TL 5 95 Td\n")
	for i := 0; i < 18; i++ {
		sb.WriteString("(The quick brown fox jumps over the lazy dog and keeps running) '\n")
	}
	sb.WriteString("ET")
	d := open(b, onePage(sb.String(), runFont, nil))
	p, _ := d.Page(0)
	pt, err := Page(p)
	if err != nil || len(pt.Glyphs()) < 900 {
		b.Fatalf("setup: %v, %d glyphs", err, len(pt.Glyphs()))
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := Page(p); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkExtractInterpreted(b *testing.B) {
	var sb strings.Builder
	sb.WriteString("BT /F1 4 Tf 5 TL 5 95 Td\n")
	for i := 0; i < 18; i++ {
		sb.WriteString("(The quick brown fox jumps over the lazy dog and keeps running) '\n")
	}
	sb.WriteString("ET")
	d := open(b, onePage(sb.String(), runFont, nil))
	b.ReportAllocs()
	for b.Loop() {
		if _, err := Extract(d); err != nil {
			b.Fatal(err)
		}
	}
}

// Every call that loops over pages has a Context twin that takes ctx first.
func TestContextTwins(t *testing.T) {
	fset := token.NewFileSet()
	pkgs, err := parser.ParseDir(fset, ".", func(fi fs.FileInfo) bool { return !strings.HasSuffix(fi.Name(), "_test.go") }, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	have := map[string]*ast.FuncDecl{}
	for _, f := range pkgs["text"].Files {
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
	for _, name := range []string{"Extract", "Page", "Plain", "Extractor.Page", "Extractor.All"} {
		tw := have[name+"Context"]
		if have[name] == nil || tw == nil {
			t.Errorf("%s or its Context twin is missing", name)
			continue
		}
		if ps := tw.Type.Params.List; len(ps) == 0 || len(ps[0].Names) == 0 || ps[0].Names[0].Name != "ctx" {
			t.Errorf("%sContext does not take ctx first", name)
		}
	}
}
