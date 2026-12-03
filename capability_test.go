package onepdf

import (
	"bytes"
	"context"
	"errors"
	"os"
	"testing"

	"recursiveai.org/go/onepdf/internal/textlayout"
)

// annotPDF has a page with a text field, a square, a link and a stream with an external file.
func annotPDF() []byte {
	b := newPDF("1.7")
	offs := map[int]int{0: 0}
	offs[1] = b.obj(1, 0, "<</Type /Catalog/Pages 2 0 R/AcroForm 5 0 R>>")
	offs[2] = b.obj(2, 0, "<</Type /Pages/Kids [3 0 R]/Count 1>>")
	offs[3] = b.obj(3, 0, "<</Type /Page/Parent 2 0 R/MediaBox [0 0 200 200]/Annots [6 0 R 7 0 R 8 0 R]>>")
	offs[5] = b.obj(5, 0, "<</Fields [6 0 R]/DA (/Helv 12 Tf 0 g)/NeedAppearances true>>")
	offs[6] = b.obj(6, 0, "<</Type /Annot/Subtype /Widget/FT /Tx/T (a)/V (hello)/Rect [10 10 100 30]/P 3 0 R>>")
	offs[7] = b.obj(7, 0, "<</Type /Annot/Subtype /Square/Rect [20 50 120 90]/C [1 0 0]/IC [0 1 0]/BS <</W 3>>>>")
	offs[8] = b.obj(8, 0, "<</Type /Annot/Subtype /Link/Rect [20 100 120 120]/Border [0 0 1]>>")
	offs[9] = b.obj(9, 0, "<</Length 0/F (other.bin)>>\nstream\n\nendstream")
	b.table(offs, "/Size 10/Root 1 0 R")
	return b.bytes()
}

func TestGenerateAppearanceAsData(t *testing.T) {
	doc, err := OpenBytes(annotPDF())
	if err != nil {
		t.Fatal(err)
	}
	p, _ := doc.Page(0)
	by := map[string]*Annotation{}
	for _, a := range p.Annotations() {
		by[a.Subtype] = a
	}
	sq, err := by["Square"].GenerateAppearance()
	if err != nil {
		t.Fatal(err)
	}
	if sq.Stream == nil || sq.Dict != sq.Stream.Dict() || !bytes.Contains(sq.Content, []byte(" re")) {
		t.Errorf("square content %q", sq.Content)
	}
	if st, _ := sq.Dict.Name("Subtype"); st != "Form" || sq.Dict.Array("BBox") == nil {
		t.Errorf("not a form dictionary: %v", sq.Dict)
	}
	if sq.Rect.Right <= sq.Rect.Left || sq.Rect.Top <= sq.Rect.Bottom {
		t.Errorf("rect %+v", sq.Rect)
	}
	w, err := by["Widget"].GenerateAppearance()
	if err != nil || !bytes.Contains(w.Content, []byte("hello")) || w.Dict.Dict("Resources").Dict("Font") == nil {
		t.Errorf("widget: %v %q", err, w.Content)
	}
	if _, err := by["Link"].GenerateAppearance(); !errors.Is(err, ErrUnsupported) {
		t.Errorf("link: %v", err)
	}
	// The document is not changed: the annotation still has no appearance.
	if by["Square"].HasAppearance() {
		t.Error("GenerateAppearance changed the annotation")
	}
}

func TestStreamExternalAndOffsets(t *testing.T) {
	data := annotPDF()
	doc, err := OpenBytes(data)
	if err != nil {
		t.Fatal(err)
	}
	o, _ := doc.Object(9)
	s := o.(*Stream)
	if !s.IsExternal() {
		t.Error("a stream with /F is external")
	}
	if _, ok := s.DataOffset(); ok {
		t.Error("an external stream has no data in the source")
	}
	off, container, ok := doc.SourceOffset(s)
	if !ok || container != 0 || !bytes.HasPrefix(data[off:], []byte("9 0 obj")) {
		t.Errorf("offset %d %d %v", off, container, ok)
	}
	c, _ := doc.Object(1)
	if off, _, ok := doc.SourceOffset(c); !ok || !bytes.HasPrefix(data[off:], []byte("1 0 obj")) {
		t.Errorf("catalog offset %d %v", off, ok)
	}
	if _, _, ok := doc.SourceOffset(Int(3)); ok {
		t.Error("a direct value has no offset")
	}
	// Compressed members report their container.
	members := []string{"<</Type /Catalog/Pages 2 0 R>>", "<</Type /Pages/Kids [3 0 R]/Count 1>>", "<</Type /Page/Parent 2 0 R>>"}
	od, _ := OpenBytes(objStmPDF(members, []int{1, 2, 3}, true))
	cat, _ := od.Object(1)
	if _, container, ok := od.SourceOffset(cat); !ok || container != 4 {
		t.Errorf("compressed member: container %d ok %v", container, ok)
	}
	// An ordinary stream's data offset points at its bytes.
	plain := minimalPDF()
	pd, _ := OpenBytes(plain)
	ps, _ := pd.Object(4)
	if off, ok := ps.(*Stream).DataOffset(); !ok || string(plain[off:off+5]) != "BT ET" {
		t.Errorf("data offset %d %v", off, ok)
	}
}

func TestLimitErrorNamesTheObject(t *testing.T) {
	b := newPDF("1.7")
	offs := map[int]int{0: 0}
	offs[1] = b.obj(1, 0, "<</Type /Catalog/Pages 2 0 R>>")
	offs[2] = b.obj(2, 0, "<</Type /Pages/Kids []/Count 0>>")
	offs[4] = b.stream(4, "", bytes.Repeat([]byte("x"), 5000))
	b.table(offs, "/Size 5/Root 1 0 R")
	doc, err := OpenBytes(b.bytes(), WithLimits(Limits{MaxDecodedStream: 1000}))
	if err != nil {
		t.Fatal(err)
	}
	o, _ := doc.Object(4)
	_, err = o.(*Stream).Raw()
	var le *LimitError
	if !errors.As(err, &le) || le.Object != 4 || le.Offset <= 0 || !errors.Is(err, ErrLimit) {
		t.Fatalf("limit error %#v", err)
	}
}

func TestPageTextDiagnosticsAreTyped(t *testing.T) {
	pt := newPageText(&textlayout.Page{Diagnostics: []string{"the tree covers too little"}}, textConfig{}, false)
	if len(pt.Diagnostics) != 1 || pt.Diagnostics[0].Message != "the tree covers too little" ||
		pt.Diagnostics[0].Severity != DiagInfo || pt.Diagnostics[0].Object != -1 || pt.Diagnostics[0].Offset != -1 {
		t.Errorf("%+v", pt.Diagnostics)
	}
}

func TestStreamPageBoxColorKeepsDashAndStyle(t *testing.T) {
	var out bytes.Buffer
	w := NewDocumentWriter(&out)
	p, err := w.BeginPage(200, 200, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.SetBoxColor(TrimBox, BoxColor{R: 1, G: 0.5, B: 0, LineWidth: 2, Style: BoxDashed, Dash: []float64{4, 2}}); err != nil {
		t.Fatal(err)
	}
	if err := p.SetBoxColor(CropBox, BoxColor{R: 2}); !errors.Is(err, ErrArgument) {
		t.Errorf("component out of range: %v", err)
	}
	if err := p.SetBoxColor(MediaBox, BoxColor{}); !errors.Is(err, ErrArgument) {
		t.Errorf("media box: %v", err)
	}
	if err := p.SetBoxColorInfo(BleedBox, 0, 0, 1, 1); err != nil {
		t.Fatal(err)
	}
	if err := p.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := w.Finish(); err != nil {
		t.Fatal(err)
	}
	doc, err := OpenBytes(out.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	pg, _ := doc.Page(0)
	got, ok := pg.BoxColor(TrimBox)
	if !ok || got.Style != BoxDashed || len(got.Dash) != 2 || got.Dash[0] != 4 || got.LineWidth != 2 || got.G != 0.5 {
		t.Errorf("trim colour %+v %v", got, ok)
	}
	if got, ok := pg.BoxColor(BleedBox); !ok || got.B != 1 {
		t.Errorf("bleed colour %+v %v", got, ok)
	}
}

func TestFinishContextStopsTheWriter(t *testing.T) {
	var out bytes.Buffer
	w := NewDocumentWriter(&out)
	p, _ := w.BeginPage(100, 100, 0)
	p.Commit()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := w.FinishContext(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("FinishContext on a done context: %v", err)
	}
	if err := w.Finish(); !errors.Is(err, context.Canceled) {
		t.Errorf("a writer that stopped for its context is failed; Finish gave %v", err)
	}
	// With a live context it finishes as Finish does.
	var out2 bytes.Buffer
	w2 := NewDocumentWriter(&out2)
	p2, _ := w2.BeginPage(100, 100, 0)
	p2.Commit()
	if err := w2.FinishContext(context.Background()); err != nil {
		t.Fatal(err)
	}
	if d, err := OpenBytes(out2.Bytes()); err != nil || d.PageCount() != 1 {
		t.Errorf("output: %v", err)
	}
}

func TestContextTwinsStopWhenDone(t *testing.T) {
	ctx := canceled()
	fixture := concurrentFixture(t, 4)
	edit := func(data []byte) *Document {
		d, err := OpenBytes(data, WithEditing())
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	is := func(name string, err error) {
		t.Helper()
		if !errors.Is(err, context.Canceled) {
			t.Errorf("%s: %v", name, err)
		}
	}
	d := edit(fixture)
	_, err := SplitEveryContext(ctx, d, 2)
	is("SplitEveryContext", err)
	_, err = d.FlattenContext(ctx)
	is("FlattenContext", err)
	_, err = d.AddMissingToUnicodeContext(ctx)
	is("AddMissingToUnicodeContext", err)

	font, _ := d.AddStandardFont("Helvetica")
	is("AddTextStampContext", d.AddTextStampContext(ctx, "DRAFT", font, 20, StampOptions{}))
	img, _ := d.AddRawImage(1, 1, ImageGray, []byte{0}, nil)
	is("AddImageStampContext", d.AddImageStampContext(ctx, img, 10, 10, StampOptions{}))
	_, err = d.ArtifactUntaggedGraphicsContext(ctx)
	is("ArtifactUntaggedGraphicsContext", err)

	var pages []*PageText
	for p := range d.Pages() {
		pt, err := p.Text()
		if err != nil {
			t.Fatal(err)
		}
		pages = append(pages, pt)
	}
	para := func(TagBlockInfo) BlockRole { return BlockParagraph() }
	_, err = d.PlanTagsContext(ctx, pages, para)
	is("PlanTagsContext", err)
	if _, err := d.Tag(pages, para); err != nil {
		t.Fatal(err)
	}
	tree := d.Structure()
	if tree == nil {
		t.Fatal("no structure tree after tagging")
	}
	_, err = tree.FindMissingContentContext(ctx)
	is("FindMissingContentContext", err)
	elem := firstElem(tree.Children)
	if elem == nil {
		t.Fatal("no element")
	}
	_, err = elem.TextContext(ctx)
	is("TextContext", err)
	if s, err := elem.TextContext(context.Background()); err != nil || s != elem.Text() || s == "" {
		t.Errorf("TextContext with a live context: %q %v", s, err)
	}

	form := edit(annotPDF()).Form()
	if form == nil {
		t.Fatal("no form")
	}
	_, err = form.GenerateMissingAppearancesContext(ctx)
	is("GenerateMissingAppearancesContext", err)
	_, err = form.ResetAllContext(ctx)
	is("ResetAllContext", err)
	// With a live context the same calls work.
	if n, err := form.GenerateMissingAppearancesContext(context.Background()); err != nil || n != 1 {
		t.Errorf("GenerateMissingAppearancesContext: %d %v", n, err)
	}
}

func firstElem(kids []StructChild) *StructElem {
	for _, c := range kids {
		if c.Kind == StructElement {
			if c.Elem.Text() != "" {
				return c.Elem
			}
			if e := firstElem(c.Elem.Children); e != nil {
				return e
			}
		}
	}
	return nil
}

// lazyProvider offers a face through Load and counts the loads.
type lazyProvider struct {
	data  []byte
	loads int
}

func (p *lazyProvider) FindFont(req FontRequest) (*Substitute, bool) {
	return &Substitute{Name: "Lazy", CacheKey: "lazy", Load: func() ([]byte, error) {
		p.loads++
		return p.data, nil
	}}, true
}

func TestSubstituteLoadsOnFirstUse(t *testing.T) {
	data := mustRead(t, "testdata/embed/kit-text.ttf")
	p := &lazyProvider{data: data}
	s, ok := p.FindFont(FontRequest{})
	if !ok || p.loads != 0 {
		t.Fatalf("finding the face loaded it (%d loads)", p.loads)
	}
	if !s.usable() {
		t.Fatal("a face with Load is usable")
	}
	if b := s.Bytes(); !bytes.Equal(b, data) || s.Bytes() == nil || p.loads != 1 {
		t.Errorf("Bytes: %d loads", p.loads)
	}
	// The provider chain uses it: a font program is found through Load.
	if prog := findSubstitute(nil, FontRequest{Name: "Whatever", Family: "x"}); prog != nil {
		t.Skip("another provider is registered")
	}
	doc, _ := OpenBytes(minimalPDF())
	doc.SetFontProvider(p)
	prog := findSubstitute(doc, FontRequest{Name: "Whatever"})
	if prog == nil || p.loads != 2 {
		t.Errorf("provider chain: program %v, loads %d", prog != nil, p.loads)
	}
	// Failing Load makes the face unusable, not a crash.
	bad := &Substitute{Name: "bad", Load: func() ([]byte, error) { return nil, errors.New("gone") }}
	if bad.Bytes() != nil {
		t.Error("a failed Load gave bytes")
	}
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
