package onepdf

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

// pageopsRichPDF builds a document of n pages that has what page operations have to carry along: a link
// to the next page, a text field per page, an outline, named destinations, page labels and shared
// resources inherited from the page tree.
func pageopsRichPDF(n int) []byte {
	b := newPDF("1.7")
	offs := map[int]int{0: 0}
	// Object numbers: pages, their content streams, links, widgets, then the outline.
	page, content, link, widget, outline := 10, 10+n, 10+2*n, 10+3*n, 10+4*n
	var kids, names, fields strings.Builder
	for i := 0; i < n; i++ {
		fmt.Fprintf(&kids, "%d 0 R ", page+i)
		fmt.Fprintf(&fields, "%d 0 R ", widget+i)
		fmt.Fprintf(&names, "(d%d) [%d 0 R /Fit] ", i, page+i)
	}
	offs[1] = b.obj(1, 0, fmt.Sprintf("<</Type/Catalog/Pages 2 0 R/Outlines %d 0 R/PageLabels<</Nums[0<</S/r>> %d<</S/D>>]>>"+
		"/Names<</Dests<</Names[%s]>>>>/AcroForm<</Fields[%s]/DA(/Helv 0 Tf 0 g)/DR<</Font<</Helv 5 0 R>>>>>>>>", outline, min(2, n), names.String(), fields.String()))
	offs[2] = b.obj(2, 0, fmt.Sprintf("<</Type/Pages/Kids[%s]/Count %d/MediaBox[0 0 200 200]/Resources<</Font<</F1 5 0 R>>>>/Rotate 90>>", kids.String(), n))
	offs[5] = b.obj(5, 0, "<</Type/Font/Subtype/Type1/BaseFont/Helvetica>>")
	for i := 0; i < n; i++ {
		offs[page+i] = b.obj(page+i, 0, fmt.Sprintf("<</Type/Page/Parent 2 0 R/Contents %d 0 R/Annots[%d 0 R %d 0 R]>>", content+i, link+i, widget+i))
		offs[content+i] = b.stream(content+i, "", []byte(fmt.Sprintf("BT /F1 12 Tf 10 100 Td (Page %d) Tj ET", i+1)))
		offs[link+i] = b.obj(link+i, 0, fmt.Sprintf("<</Type/Annot/Subtype/Link/Rect[10 10 60 30]/P %d 0 R/Dest[%d 0 R /Fit]>>", page+i, page+(i+1)%n))
		offs[widget+i] = b.obj(widget+i, 0, fmt.Sprintf("<</Type/Annot/Subtype/Widget/FT/Tx/T(f%d)/V(v%d)/Rect[10 40 90 60]/P %d 0 R/DA(/Helv 12 Tf 0 g)>>", i, i, page+i))
	}
	offs[outline] = b.obj(outline, 0, fmt.Sprintf("<</Type/Outlines/First %d 0 R/Last %d 0 R/Count %d>>", outline+1, outline+n, n))
	for i := 0; i < n; i++ {
		var l string
		if i > 0 {
			l += fmt.Sprintf("/Prev %d 0 R", outline+i)
		}
		if i+1 < n {
			l += fmt.Sprintf("/Next %d 0 R", outline+2+i)
		}
		offs[outline+1+i] = b.obj(outline+1+i, 0, fmt.Sprintf("<</Title(Chapter %d)/Parent %d 0 R%s/Dest[%d 0 R /Fit]>>", i+1, outline, l, page+i))
	}
	b.table(offs, fmt.Sprintf("/Size %d/Root 1 0 R", outline+n+2))
	return b.buf.Bytes()
}

func pageopsOpen(t testing.TB, data []byte, opts ...Option) *Document {
	t.Helper()
	d, err := OpenBytes(data, append(opts, WithEditing())...)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// pageopsTexts returns the text shown by each page's content: "Page 3" for the third page of the builder's file.
func pageopsTexts(t testing.TB, d *Document) []string {
	t.Helper()
	var out []string
	for p := range d.Pages() {
		var s strings.Builder
		for _, c := range p.Contents() {
			b, err := c.Decode()
			if err != nil {
				t.Fatal(err)
			}
			s.Write(b)
		}
		txt := s.String()
		if i := strings.Index(txt, "("); i >= 0 {
			txt = txt[i+1 : strings.Index(txt, ")")]
		}
		out = append(out, txt)
	}
	return out
}

func pageopsSave(t testing.TB, d *Document) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := d.Save(&buf, WithDocumentID([]byte("0123456789abcdef"))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func pageopsEqual(t testing.TB, got, want []string) {
	t.Helper()
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestPageopsReorderAndMove(t *testing.T) {
	d := pageopsOpen(t, pageopsRichPDF(5))
	if err := d.ReorderPages([]int{4, 3, 2, 1, 0}); err != nil {
		t.Fatal(err)
	}
	pageopsEqual(t, pageopsTexts(t, d), []string{"Page 5", "Page 4", "Page 3", "Page 2", "Page 1"})
	if err := d.MovePage(0, 4); err != nil {
		t.Fatal(err)
	}
	pageopsEqual(t, pageopsTexts(t, d), []string{"Page 4", "Page 3", "Page 2", "Page 1", "Page 5"})
	// Inherited values are written on the pages, so nothing changes what a page shows.
	p, _ := d.Page(0)
	if p.Rotate() != 90 || p.MediaBox().Width() != 200 {
		t.Fatalf("a moved page lost its inherited values: rotate %d media %v", p.Rotate(), p.MediaBox())
	}
	re := pageopsOpen(t, pageopsSave(t, d))
	pageopsEqual(t, pageopsTexts(t, re), []string{"Page 4", "Page 3", "Page 2", "Page 1", "Page 5"})
	for _, bad := range [][]int{{0, 1}, {0, 0, 1, 2, 3}, {0, 1, 2, 3, 9}, {-1, 1, 2, 3, 4}} {
		if err := d.ReorderPages(bad); !errors.Is(err, ErrArgument) {
			t.Errorf("order %v: %v", bad, err)
		}
	}
	if err := d.MovePage(0, 5); !errors.Is(err, ErrArgument) {
		t.Errorf("move out of range: %v", err)
	}
}

func TestPageopsNeedsEditing(t *testing.T) {
	d, err := OpenBytes(pageopsRichPDF(3))
	if err != nil {
		t.Fatal(err)
	}
	for name, err := range map[string]error{
		"move": d.MovePage(0, 1), "reorder": d.ReorderPages([]int{0, 1, 2}), "remove": d.RemovePages(0),
		"duplicate": d.DuplicatePage(0), "rotate": d.RotatePage(0, 90), "import": d.ImportPages(d, nil),
		"prefs": d.SetViewerPreferences(ViewerPreferences{}),
	} {
		if !errors.Is(err, ErrNotEditable) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestPageopsRemoveRepairs(t *testing.T) {
	d := pageopsOpen(t, pageopsRichPDF(5))
	if err := d.RemovePages(3, 1); err != nil {
		t.Fatal(err)
	}
	re := pageopsOpen(t, pageopsSave(t, d))
	pageopsEqual(t, pageopsTexts(t, re), []string{"Page 1", "Page 3", "Page 5"})
	// Links to a removed page lose their destination, the others still lead to their page.
	var targets []int
	for p := range re.Pages() {
		for _, a := range p.Links() {
			if dst := re.Destination(a.Dict.Get("Dest")); dst != nil {
				targets = append(targets, dst.Page)
			} else {
				targets = append(targets, -1)
			}
		}
	}
	if fmt.Sprint(targets) != "[-1 -1 0]" {
		t.Errorf("link targets %v, want [-1 -1 0]", targets)
	}
	var titles []string
	for _, it := range re.Outline() {
		titles = append(titles, fmt.Sprintf("%s>%d", it.Title, it.Destination.Page))
	}
	if strings.Join(titles, ",") != "Chapter 1>0,Chapter 3>1,Chapter 5>2" {
		t.Errorf("outline %v", titles)
	}
	if re.Catalog().Dict("Outlines").IntOr("Count", 0) != 3 {
		t.Errorf("outline count %d", re.Catalog().Dict("Outlines").IntOr("Count", 0))
	}
	var names []string
	for n := range re.NamedDestinations() {
		names = append(names, n)
	}
	if strings.Join(names, ",") != "d0,d2,d4" {
		t.Errorf("named destinations %v", names)
	}
	var fields []string
	for f := range re.Form().All() {
		fields = append(fields, f.fullName)
	}
	if strings.Join(fields, ",") != "f0,f2,f4" {
		t.Errorf("fields %v", fields)
	}
	// The labels stay with their pages: the first two pages were roman, the rest decimal.
	var labels []string
	for p := range re.Pages() {
		l, _ := p.Label()
		labels = append(labels, l)
	}
	if strings.Join(labels, ",") != "i,1,3" {
		t.Errorf("labels %v", labels)
	}
	if err := d.RemovePages(7); !errors.Is(err, ErrArgument) {
		t.Errorf("remove out of range: %v", err)
	}
}

func TestPageopsImport(t *testing.T) {
	src := pageopsOpen(t, pageopsRichPDF(4))
	dst, err := New()
	if err != nil {
		t.Fatal(err)
	}
	if err := dst.ImportPages(src, []int{3, 1}); err != nil {
		t.Fatal(err)
	}
	if err := dst.ImportPages(src, []int{1}, WithImportAt(0)); err != nil {
		t.Fatal(err)
	}
	re := pageopsOpen(t, pageopsSave(t, dst))
	pageopsEqual(t, pageopsTexts(t, re), []string{"Page 2", "Page 4", "Page 2"})
	p, _ := re.Page(0)
	if p.Rotate() != 90 || p.MediaBox().X1 != 200 || p.Resources() == nil {
		t.Errorf("inherited values were not written on the copy: %d %v", p.Rotate(), p.MediaBox())
	}
	// The same field imported twice gets a new name; each page copy has its own widget.
	var fields []string
	for f := range re.Form().All() {
		fields = append(fields, f.fullName)
	}
	if strings.Join(fields, ",") != "f1,f3,f1_2" {
		t.Errorf("fields %v", fields)
	}
	// Source page 4 links to page 1 and page 2 links to page 3, both left behind: no destination is kept.
	for i := 0; i < 3; i++ {
		pg, _ := re.Page(i)
		if pg.Links()[0].Dict.Has("Dest") {
			t.Errorf("page %d: a link to a page that stayed behind kept its destination", i)
		}
	}
	var titles []string
	for _, it := range re.Outline() {
		titles = append(titles, it.Title)
	}
	if strings.Join(titles, ",") != "Chapter 2,Chapter 4,Chapter 2" {
		t.Errorf("outline %v", titles)
	}
	if err := dst.ImportPages(src, []int{9}); !errors.Is(err, ErrArgument) {
		t.Errorf("import out of range: %v", err)
	}
	if err := dst.ImportPages(src, nil, WithImportAt(99)); !errors.Is(err, ErrArgument) {
		t.Errorf("import at out of range: %v", err)
	}
}

func TestPageopsImportDoesNotCopyThePageTree(t *testing.T) {
	// A link whose destination names the page tree root, and an annotation that points at another page,
	// must not drag the other pages in.
	b := newPDF("1.7")
	offs := map[int]int{0: 0}
	offs[1] = b.obj(1, 0, "<</Type/Catalog/Pages 2 0 R>>")
	offs[2] = b.obj(2, 0, "<</Type/Pages/Kids[3 0 R 4 0 R]/Count 2/MediaBox[0 0 10 10]>>")
	offs[3] = b.obj(3, 0, "<</Type/Page/Parent 2 0 R/Annots[5 0 R]>>")
	offs[4] = b.obj(4, 0, "<</Type/Page/Parent 2 0 R>>")
	offs[5] = b.obj(5, 0, "<</Type/Annot/Subtype/Link/Rect[0 0 5 5]/P 3 0 R/Dest[2 0 R /Fit]/Popup 5 0 R/Parent 2 0 R>>")
	b.table(offs, "/Size 6/Root 1 0 R")
	src := pageopsOpen(t, b.buf.Bytes())
	dst, _ := New()
	before := dst.ObjectCount()
	if err := dst.ImportPages(src, []int{0}); err != nil {
		t.Fatal(err)
	}
	if got := dst.PageCount(); got != 1 {
		t.Fatalf("%d pages", got)
	}
	if grown := dst.ObjectCount() - before; grown > 6 {
		t.Errorf("the import created %d objects, the page tree was followed", grown)
	}
}

func TestPageopsLimitLeavesNoTrace(t *testing.T) {
	src := pageopsOpen(t, pageopsRichPDF(6))
	dst, err := New(WithLimits(Limits{MaxObjects: 20}))
	if err != nil {
		t.Fatal(err)
	}
	count, before := dst.PageCount(), dst.ObjectCount()
	err = dst.ImportPages(src, nil)
	if !errors.Is(err, ErrLimit) {
		t.Fatalf("got %v, want a limit error", err)
	}
	if dst.PageCount() != count || dst.ObjectCount() != before {
		t.Errorf("a failed import left pages %d (was %d) and objects %d (was %d)", dst.PageCount(), count, dst.ObjectCount(), before)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	dst2, _ := New()
	if err := dst2.ImportPagesContext(ctx, src, nil); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled import: %v", err)
	}
	if dst2.PageCount() != 0 {
		t.Errorf("cancelled import left %d pages", dst2.PageCount())
	}
}

func TestPageopsMergeSplitDeterministic(t *testing.T) {
	a := pageopsOpen(t, pageopsRichPDF(3))
	b := pageopsOpen(t, pageopsRichPDF(2))
	m1, err := Merge([]*Document{a, b, a})
	if err != nil {
		t.Fatal(err)
	}
	m2, _ := Merge([]*Document{a, b, a})
	if !bytes.Equal(pageopsSave(t, m1), pageopsSave(t, m2)) {
		t.Error("two merges of the same sources differ")
	}
	re := pageopsOpen(t, pageopsSave(t, m1))
	if re.PageCount() != 8 {
		t.Fatalf("%d pages", re.PageCount())
	}
	var fields []string
	for f := range re.Form().All() {
		fields = append(fields, f.fullName)
	}
	if len(fields) != 8 {
		t.Errorf("fields %v", fields)
	}
	seen := map[string]bool{}
	for _, f := range fields {
		if seen[f] {
			t.Errorf("field name %s twice", f)
		}
		seen[f] = true
	}
	parts, err := SplitEvery(m1, 3)
	if err != nil || len(parts) != 3 {
		t.Fatalf("split: %v %d", err, len(parts))
	}
	if parts[2].PageCount() != 2 {
		t.Errorf("last part has %d pages", parts[2].PageCount())
	}
	for _, bad := range []PageRange{{-1, 2}, {0, 0}, {7, 2}, {8, 1}} {
		if _, err := Split(m1, bad); !errors.Is(err, ErrArgument) {
			t.Errorf("range %v: %v", bad, err)
		}
	}
	if _, err := SplitEvery(m1, 0); !errors.Is(err, ErrArgument) {
		t.Errorf("per part 0: %v", err)
	}
	if _, err := Merge(nil); !errors.Is(err, ErrArgument) {
		t.Errorf("merge of nothing: %v", err)
	}
}

func TestPageopsDuplicateKeepsFieldsTogether(t *testing.T) {
	d := pageopsOpen(t, pageopsRichPDF(3))
	if err := d.DuplicatePage(1); err != nil {
		t.Fatal(err)
	}
	re := pageopsOpen(t, pageopsSave(t, d))
	pageopsEqual(t, pageopsTexts(t, re), []string{"Page 1", "Page 2", "Page 2", "Page 3"})
	var fields []string
	for f := range re.Form().All() {
		fields = append(fields, f.fullName)
	}
	if strings.Join(fields, ",") != "f0,f1,f2,f1_2" {
		t.Errorf("fields %v: the copy's widget must be a field of its own name, reachable from the form", fields)
	}
	p1, _ := re.Page(1)
	p2, _ := re.Page(2)
	if p1.Dict().Get("Contents") == nil || p1.Dict().Raw("Contents") != p2.Dict().Raw("Contents") {
		t.Error("the copy does not share the content stream")
	}
	if p1.Dict().Raw("Annots") == nil || p1.Annotations()[0].Dict == p2.Annotations()[0].Dict {
		t.Error("the copy shares its annotation objects")
	}
}

func TestPageopsTreeFanOut(t *testing.T) {
	d, _ := New()
	for i := 0; i < 100; i++ {
		if err := d.InsertBlankPage(i, float64(10+i), 10); err != nil {
			t.Fatal(err)
		}
	}
	order := make([]int, 100)
	for i := range order {
		order[i] = 99 - i
	}
	if err := d.ReorderPages(order); err != nil {
		t.Fatal(err)
	}
	re := pageopsOpen(t, pageopsSave(t, d))
	if re.PageCount() != 100 {
		t.Fatalf("%d pages", re.PageCount())
	}
	for i := 0; i < 100; i++ {
		p, _ := re.Page(i)
		if p.MediaBox().Width() != float64(109-i) {
			t.Fatalf("page %d is %v wide", i, p.MediaBox().Width())
		}
	}
	root := re.Catalog().Dict("Pages")
	if k := root.Array("Kids"); k.Len() > 32 || root.IntOr("Count", 0) != 100 {
		t.Errorf("root has %d kids and count %d", k.Len(), root.IntOr("Count", 0))
	}
}

func TestPageopsGeometry(t *testing.T) {
	d := pageopsOpen(t, pageopsRichPDF(2))
	p, _ := d.Page(0)
	if err := p.SetBox(TrimBox, Rect{X0: 170, Y0: 170, X1: 30, Y1: 30}); err != nil {
		t.Fatal(err)
	}
	if p.TrimBox() != (Rect{X0: 30, Y0: 30, X1: 170, Y1: 170}) {
		t.Errorf("trim box %v", p.TrimBox())
	}
	// Shrinking the media box clips the boxes that were set.
	if err := p.SetBox(MediaBox, Rect{X0: 0, Y0: 0, X1: 100, Y1: 100}); err != nil {
		t.Fatal(err)
	}
	if p.TrimBox() != (Rect{X0: 30, Y0: 30, X1: 100, Y1: 100}) {
		t.Errorf("trim box after shrinking %v", p.TrimBox())
	}
	for name, err := range map[string]error{
		"empty box":   p.SetBox(CropBox, Rect{X0: 1, Y0: 1, X1: 1, Y1: 5}),
		"nan box":     p.SetBox(CropBox, Rect{X0: 0, Y0: 0, X1: nan(), Y1: 5}),
		"clear media": p.ClearBox(MediaBox),
		"rotation":    p.SetRotate(45),
		"user unit":   p.SetUserUnit(0),
		"box colour":  p.SetBoxColor(MediaBox, BoxColor{}),
		"bad colour":  p.SetBoxColor(TrimBox, BoxColor{R: 2}),
	} {
		if !errors.Is(err, ErrArgument) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := d.RotatePage(1, -90); err != nil {
		t.Fatal(err)
	}
	if q, _ := d.Page(1); q.Rotate() != 0 {
		t.Errorf("90 inherited, -90 added: %d", q.Rotate())
	}
	if err := p.SetUserUnit(2); err != nil {
		t.Fatal(err)
	}
	if v := pageopsOpen(t, pageopsSave(t, d)).Version(); v != PDF17 {
		t.Errorf("version %s", v)
	}
}

func nan() float64 { var z float64; return z / z }

func TestPageopsPrintGeometry(t *testing.T) {
	d := pageopsOpen(t, pageopsRichPDF(1))
	p, _ := d.Page(0)
	trim := Rect{X0: 36, Y0: 36, X1: 164, Y1: 164}
	if err := p.SetPrintGeometry(trim, UniformMargins(9), UniformMargins(10), &PrinterMarks{Crop: true, Registration: true}); !errors.Is(err, ErrArgument) {
		t.Fatalf("a slug of 10 holds no marks: %v", err)
	}
	if p.MediaBox().Width() != 200 {
		t.Error("a refused call changed the page")
	}
	if got := (PrinterMarks{Crop: true, Registration: true}).MinimumSlug(); got != 18.125 {
		t.Errorf("minimum slug %v", got)
	}
	if err := p.SetPrintGeometry(trim, PrintMargins{1, 2, 3, 4}, PrintMargins{5, 6, 7, 8}, &PrinterMarks{Crop: true, Registration: true, Length: 5, Circle: 5}); !errors.Is(err, ErrArgument) {
		t.Fatalf("a slug of 5 on the left: %v", err)
	}
	if err := p.SetPrintGeometry(trim, UniformMargins(9), UniformMargins(20), &PrinterMarks{Crop: true, Registration: true}); err != nil {
		t.Fatal(err)
	}
	if p.MediaBox() != (Rect{X0: 7, Y0: 7, X1: 193, Y1: 193}) || p.BleedBox() != (Rect{X0: 27, Y0: 27, X1: 173, Y1: 173}) || p.CropBox() != p.MediaBox() {
		t.Errorf("boxes %v %v %v", p.MediaBox(), p.BleedBox(), p.CropBox())
	}
	re := pageopsOpen(t, pageopsSave(t, d))
	q, _ := re.Page(0)
	cs := q.Contents()
	if len(cs) != 3 {
		t.Fatalf("%d content streams, want the original between two new ones", len(cs))
	}
	var all strings.Builder
	for _, c := range cs {
		b, _ := c.Decode()
		all.Write(b)
	}
	if !strings.Contains(all.String(), "/Artifact <</Type /Page>> BDC") || !strings.Contains(all.String(), "(Page 1)") {
		t.Errorf("marks missing from content:\n%s", all.String())
	}
}

func TestPageopsViewerPreferences(t *testing.T) {
	d := pageopsOpen(t, pageopsRichPDF(3))
	if err := d.SetViewerPreferences(ViewerPreferences{HideToolbar: Opt[bool]{true, true}, NumCopies: Opt[int]{3, true},
		PrintPageRange: [][2]int{{1, 1}, {3, 3}}, PrintArea: Opt[PageBox]{TrimBox, true}}); err != nil {
		t.Fatal(err)
	}
	// An entry that is not set stays as it was.
	if err := d.SetPrintPreferences(PrintScalingNone, DuplexFlipLongEdge, 0); err != nil {
		t.Fatal(err)
	}
	vp := d.ViewerPreferences()
	if !vp.HideToolbar.Value || vp.NumCopies.Value != 3 || vp.PrintScaling.Value != PrintScalingNone || vp.Duplex.Value != DuplexFlipLongEdge || vp.PrintArea.Value != TrimBox {
		t.Errorf("preferences %+v", vp)
	}
	for name, v := range map[string]ViewerPreferences{
		"copies":   {NumCopies: Opt[int]{0, true}},
		"scaling":  {PrintScaling: Opt[PrintScaling]{99, true}},
		"duplex":   {Duplex: Opt[Duplex]{99, true}},
		"reversed": {PrintPageRange: [][2]int{{3, 1}}},
		"overlap":  {PrintPageRange: [][2]int{{1, 3}, {2, 3}}},
		"beyond":   {PrintPageRange: [][2]int{{1, 4}}},
		"zero":     {PrintPageRange: [][2]int{{0, 1}}},
	} {
		v.HideMenubar = Opt[bool]{true, true}
		if err := d.SetViewerPreferences(v); !errors.Is(err, ErrArgument) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if d.ViewerPreferences().HideMenubar.Valid {
		t.Error("a refused call changed the dictionary")
	}
}

func TestPageopsSelfImportTerminates(t *testing.T) {
	d := pageopsOpen(t, pageopsRichPDF(3))
	if err := d.ImportPages(d, []int{0, 1, 2}); err != nil {
		t.Fatal(err)
	}
	if err := d.ImportPages(d, nil); err != nil {
		t.Fatal(err)
	}
	if d.PageCount() != 12 {
		t.Errorf("%d pages", d.PageCount())
	}
	re := pageopsOpen(t, pageopsSave(t, d))
	if re.PageCount() != 12 {
		t.Errorf("%d pages after saving", re.PageCount())
	}
}

// A widget that is one of several kids of a field joins that field when its page is duplicated.
func TestPageopsDuplicateWidgetKid(t *testing.T) {
	b := newPDF("1.7")
	offs := map[int]int{0: 0}
	offs[1] = b.obj(1, 0, "<</Type/Catalog/Pages 2 0 R/AcroForm<</Fields[7 0 R]>>>>")
	offs[2] = b.obj(2, 0, "<</Type/Pages/Kids[3 0 R 4 0 R]/Count 2/MediaBox[0 0 10 10]>>")
	offs[3] = b.obj(3, 0, "<</Type/Page/Parent 2 0 R/Annots[8 0 R]>>")
	offs[4] = b.obj(4, 0, "<</Type/Page/Parent 2 0 R/Annots[9 0 R]>>")
	offs[7] = b.obj(7, 0, "<</FT/Tx/T(f)/Kids[8 0 R 9 0 R]>>")
	offs[8] = b.obj(8, 0, "<</Type/Annot/Subtype/Widget/Parent 7 0 R/P 3 0 R/Rect[0 0 5 5]>>")
	offs[9] = b.obj(9, 0, "<</Type/Annot/Subtype/Widget/Parent 7 0 R/P 4 0 R/Rect[0 0 5 5]>>")
	b.table(offs, "/Size 10/Root 1 0 R")
	d := pageopsOpen(t, b.buf.Bytes())
	if err := d.DuplicatePage(0); err != nil {
		t.Fatal(err)
	}
	re := pageopsOpen(t, pageopsSave(t, d))
	f := re.Form().Find("f")
	if f == nil || len(f.widgets) != 3 {
		t.Fatalf("the field has %v widgets, want 3", f)
	}
	if n := len(re.Form().Fields()); n != 1 {
		t.Errorf("%d top-level fields, want 1", n)
	}
}
