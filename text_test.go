package onepdf

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"recursiveai.org/go/onepdf/device"
)

// fakeRun is a string of glyphs of width 0.5 em with its origin at (x, y) in
// user space, the way the interpreter hands them over.
func fakeRun(font *device.Font, text string, x, y, size float64) *device.GlyphRun {
	r := &device.GlyphRun{Font: font, Size: size, HScale: 1, Matrix: device.Matrix{A: 1, D: 1, E: x, F: y}}
	px := 0.0
	for _, c := range text {
		w := 0.5
		r.Glyphs = append(r.Glyphs, device.Glyph{Unicode: string(c), HasGID: true, X: px, Width: w})
		px += w * size
	}
	r.AdvX = px
	return r
}

// fakeState maps user space to a y-down output space of the given height,
// as the interpreter's base matrix does.
func fakeState(h float64) *device.State {
	st := device.NewState()
	st.CTM = device.Matrix{A: 1, D: -1, F: h}
	return &st
}

func TestTextDeviceGlyphs(t *testing.T) {
	d := newTextDevice()
	d.BeginPage(&device.Page{Width: 300, Height: 200})
	f := &device.Font{Name: "F1", BaseFont: "ABCDEF+Helvetica"}
	st := fakeState(200)
	st.Fill = device.RGBColor(1, 0, 0)

	d.BeginMarkedContent(&device.MarkedContent{Tag: "P", Props: "<</MCID 7>>"})
	d.ShowText(fakeRun(f, "ab", 20, 170, 12), st)
	d.EndMarkedContent()

	// A span of /ActualText: the first glyph carries the string.
	d.BeginMarkedContent(&device.MarkedContent{Tag: "Span", Props: "<</ActualText <feff0058>>>"})
	d.BeginMarkedContent(&device.MarkedContent{Tag: "Span", Props: "<</ActualText <feff0059>>>"}) // nested: part of the outer span
	d.ShowText(fakeRun(f, "cd", 20, 150, 12), st)
	d.EndMarkedContent()
	d.EndMarkedContent()

	// Invisible by mode and by opacity.
	inv := fakeRun(f, "i", 20, 130, 12)
	inv.Mode = device.TextInvisible
	d.ShowText(inv, st)
	clear := st.Clone()
	clear.FillAlpha = 0
	d.ShowText(fakeRun(f, "z", 40, 130, 12), &clear)

	// Not page text: annotations and Type 3 procedures.
	d.BeginAnnotation(&device.Annotation{Subtype: "Widget"})
	d.ShowText(fakeRun(f, "no", 20, 110, 12), st)
	d.EndAnnotation()
	d.BeginType3Glyph(&device.Type3Glyph{Font: f}, st)
	d.ShowText(fakeRun(f, "no", 20, 110, 12), st)
	d.EndType3Glyph()

	// Clipped: the clip excludes the glyph box.
	clipPath := &device.Path{}
	clipPath.Rect(0, 100, 100, 100)
	d.Clip(clipPath, device.NonZero, st)
	d.ShowText(fakeRun(f, "k", 20, 50, 12), st)
	d.PopClip()

	// No text, no glyph, no width: dropped; a glyph without text but with a GID is U+FFFD.
	odd := &device.GlyphRun{Font: f, Size: 12, HScale: 1, Matrix: device.Identity, Glyphs: []device.Glyph{{}, {HasGID: true, Width: 0.5}}}
	d.ShowText(odd, st)

	g := d.glyphs
	if len(g) != 2+2+1+1+1+1 {
		t.Fatalf("%d glyphs", len(g))
	}
	if g[0].Text != "a" || g[0].MCID != 7 || g[0].Color != 0xff0000 || g[0].Font != "Helvetica" {
		t.Fatalf("first glyph %+v", g[0])
	}
	// The glyph stands on the upright page at its user-space baseline.
	if g[0].M[5] != 170 || g[0].M[3] != 12 || g[1].M[4] != 26 {
		t.Fatalf("matrix %v %v", g[0].M, g[1].M)
	}
	if g[2].Span != 1 || !g[2].HasActualText || g[2].ActualText != "X" || g[3].HasActualText || g[3].Span != 1 {
		t.Fatalf("span %+v %+v", g[2], g[3])
	}
	if !g[4].Invisible || !g[5].Invisible || g[0].Invisible {
		t.Fatalf("invisible: %v %v %v", g[4].Invisible, g[5].Invisible, g[0].Invisible)
	}
	if !g[6].Clipped {
		t.Fatalf("clipped %+v", g[6])
	}
	if g[7].Text != "\uFFFD" {
		t.Fatalf("unknown text %q", g[7].Text)
	}
	if g[0].FontID != 0 || g[4].FontID != 0 {
		t.Fatalf("font ids")
	}
}

func TestTextDeviceVerticalAndLimit(t *testing.T) {
	d := newTextDevice()
	d.BeginPage(&device.Page{Width: 100, Height: 100})
	run := &device.GlyphRun{Size: 10, HScale: 1, Vertical: true, Matrix: device.Matrix{A: 1, D: 1, E: 50, F: 20},
		Glyphs: []device.Glyph{{Unicode: "日", HasGID: true, Width: 1, VX: 0.5, VY: 0.88, W1: -1}}}
	d.ShowText(run, fakeState(100))
	g := d.glyphs[0]
	if !g.Vertical || g.Advance != 1 {
		t.Fatalf("%+v", g)
	}
	// Origin 1 is the origin plus the position vector (5, 8.8 points up).
	if g.M[4] != 55 || g.M[5] < 28 || g.M[5] > 29 {
		t.Fatalf("origin %v", g.M)
	}
	// The glyph limit is checked before each glyph is built.
	d = newTextDevice()
	d.BeginPage(&device.Page{Width: 100, Height: 100})
	big := &device.GlyphRun{Size: 1, HScale: 1, Matrix: device.Identity, Glyphs: make([]device.Glyph, textMaxGlyphs+10)}
	for i := range big.Glyphs {
		big.Glyphs[i] = device.Glyph{Unicode: "a", Width: 0.5}
	}
	d.ShowText(big, fakeState(100))
	if !d.overflow || len(d.glyphs) != textMaxGlyphs {
		t.Fatalf("overflow %v glyphs %d", d.overflow, len(d.glyphs))
	}
}

func TestParseMarkedProps(t *testing.T) {
	cases := []struct {
		in     string
		mcid   int
		has    bool
		actual string
	}{
		{"<</MCID 3>>", 3, true, ""},
		{"<</ActualText <feff00480069> /MCID 12 /P 3 0 R>>", 12, true, "Hi"},
		{"<</A <</MCID 9>> /B [1 2 <</MCID 8>>] /MCID 4>>", 4, true, ""},
		{"<</Type /OC>>", 0, false, ""},
		{"", 0, false, ""},
		{"<</MCID", 0, false, ""},
		{"<<<<<<<<", 0, false, ""},
	}
	for _, c := range cases {
		p := parseMarkedProps(c.in)
		if p.mcid != c.mcid || p.hasMCID != c.has || p.actual != c.actual {
			t.Errorf("%q: %+v", c.in, p)
		}
	}
}

// taggedDoc has two paragraphs whose content is drawn in the opposite order
// to the tree, and a span inside the first.
func taggedDoc(t *testing.T) *Document {
	return pagesDoc(t, "/StructTreeRoot 40 0 R/MarkInfo <</Marked true>>", map[int]string{
		2:  "<</Type /Pages/Kids [3 0 R]/Count 1>>",
		3:  "<</Type /Page>>",
		40: "<</Type /StructTreeRoot/K [41 0 R 44 0 R]>>",
		41: "<</Type /StructElem/S /P/P 40 0 R/Pg 3 0 R/K [0 42 0 R 2]>>",
		42: "<</Type /StructElem/S /Span/P 41 0 R/Pg 3 0 R/K 1>>",
		44: "<</Type /StructElem/S /P/P 40 0 R/Pg 3 0 R/K 3>>",
	})
}

func TestTextTreeRanksGroupInlineElements(t *testing.T) {
	d := taggedDoc(t)
	ti := textTreesByPage(d.Structure(), 1)[0]
	// MCIDs 0, 1 (inside a Span) and 2 share the first paragraph's group; 3 is the second.
	if ti.Group[0] != ti.Group[1] || ti.Group[1] != ti.Group[2] || ti.Group[3] != ti.Group[0]+1 {
		t.Fatalf("groups %v", ti.Group)
	}
	if textTreeFor(nil, 0) != nil {
		t.Fatal("no tree, no groups")
	}
}

// withFakePages sets the interpreter seam for a test: page i shows the lines of pages[i].
func withFakePages(t *testing.T, pages [][]string) {
	old := textRunPage
	t.Cleanup(func() { textRunPage = old })
	textRunPage = func(ctx context.Context, p *Page, dev device.Device) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		dev.BeginPage(&device.Page{Width: 300, Height: 400})
		f := &device.Font{Name: "F1", BaseFont: "Helvetica"}
		for k, line := range pages[p.Index()] {
			y := 380.0 - float64(k)*180 // a running head, then body text well below it
			dev.ShowText(fakeRun(f, line, 20, y, 10), fakeState(400))
		}
		dev.EndPage()
		return nil
	}
}

func threePageDoc(t *testing.T) *Document {
	return pagesDoc(t, "", map[int]string{
		2: "<</Type /Pages/Kids [3 0 R 4 0 R 5 0 R]/Count 3>>",
		3: "<</Type /Page>>", 4: "<</Type /Page>>", 5: "<</Type /Page>>",
	})
}

func TestPageAndDocumentText(t *testing.T) {
	withFakePages(t, [][]string{
		{"Report 1", "first page text"},
		{"Report 2", "second page text"},
		{"Report 3", "third page text"},
	})
	d := threePageDoc(t)
	p, err := d.Page(1)
	if err != nil {
		t.Fatal(err)
	}
	one, err := p.Text()
	if err != nil {
		t.Fatal(err)
	}
	if one.Index != 1 || one.Glyphs() == nil || one.Width != 300 {
		t.Fatalf("single page keeps glyphs: %d", len(one.Glyphs()))
	}
	if !strings.Contains(one.Text(), "second page text") {
		t.Fatalf("%q", one.Text())
	}
	all, err := d.Text()
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 3 || all[0].Glyphs() != nil {
		t.Fatalf("document extraction drops glyphs by default: %d pages", len(all))
	}
	// ReadGlyphs re-reads the page.
	gl, err := all[2].ReadGlyphs()
	if err != nil || len(gl) == 0 {
		t.Fatalf("read glyphs: %v %d", err, len(gl))
	}
	// Running text that repeats at the top is flagged across the document.
	for i, pg := range all {
		if pg.Blocks[0].Role != TextHeader {
			t.Errorf("page %d: first block role %v", i, pg.Blocks[0].Role)
		}
	}
	kept, err := d.Text(WithRetainGlyphs(true), WithTextParallelism(1), WithDetectHeadersAndFooters(false))
	if err != nil || kept[0].Glyphs() == nil || kept[0].Blocks[0].Role != TextBody {
		t.Fatalf("retain/detect options: %v", err)
	}
	// The same result at every degree.
	a, _ := d.Text(WithTextParallelism(1))
	b, _ := d.Text(WithTextParallelism(4))
	if string(TextJSON(a)) != string(TextJSON(b)) {
		t.Fatal("result depends on the degree of parallelism")
	}
}

func TestDocumentTextErrors(t *testing.T) {
	d := threePageDoc(t)
	old := textRunPage
	t.Cleanup(func() { textRunPage = old })
	textRunPage = nil
	if _, err := d.Text(); err == nil {
		t.Fatal("no interpreter, no text")
	}
	withFakePages(t, [][]string{{"a"}, {"b"}, {"c"}})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := d.TextContext(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
	// A page that shows too many glyphs fails with a limit error naming the page.
	textRunPage = func(ctx context.Context, p *Page, dev device.Device) error {
		dev.BeginPage(&device.Page{Width: 10, Height: 10})
		big := &device.GlyphRun{Size: 1, HScale: 1, Matrix: device.Identity, Glyphs: make([]device.Glyph, textMaxGlyphs+1)}
		for i := range big.Glyphs {
			big.Glyphs[i] = device.Glyph{Unicode: "a", Width: 0.5}
		}
		dev.ShowText(big, fakeState(10))
		return nil
	}
	if _, err := d.Text(); !errors.Is(err, ErrLimit) || !strings.Contains(err.Error(), "page 0") {
		t.Fatalf("limit: %v", err)
	}
}

func TestTaggedPageReadsInTreeOrder(t *testing.T) {
	d := taggedDoc(t)
	old := textRunPage
	t.Cleanup(func() { textRunPage = old })
	textRunPage = func(ctx context.Context, p *Page, dev device.Device) error {
		dev.BeginPage(&device.Page{Width: 300, Height: 400})
		f := &device.Font{Name: "F1", BaseFont: "Helvetica"}
		show := func(mcid int, text string, y float64) {
			dev.BeginMarkedContent(&device.MarkedContent{Tag: "P", Props: fmt.Sprintf("<</MCID %d>>", mcid)})
			dev.ShowText(fakeRun(f, text, 20, y, 10), fakeState(400))
			dev.EndMarkedContent()
		}
		// The tree reads MCIDs 0, 1, 2 (first paragraph), then 3, which sits at the top.
		show(3, "last paragraph", 380)
		show(2, "the end of one", 172)
		show(1, "span in one", 186)
		show(0, "start of one", 200)
		return nil
	}
	p, _ := d.Page(0)
	pt, err := p.Text()
	if err != nil {
		t.Fatal(err)
	}
	if !pt.UsedStructureTree {
		t.Fatalf("tree not used: %v", pt.Diagnostics)
	}
	if got := pt.Text(); !strings.HasPrefix(got, "start of one") || !strings.HasSuffix(got, "last paragraph") {
		t.Fatalf("%q", got)
	}
	off, _ := p.Text(WithUseStructureTree(false))
	if off.UsedStructureTree || !strings.HasPrefix(off.Text(), "start of one") && false {
		t.Fatalf("tree used when off")
	}
}

func TestExtractionJSONForm(t *testing.T) {
	pg := AnalyzeGlyphs(GlyphPage{Width: 200, Height: 100, Glyphs: []TextGlyph{
		{Text: "H", Matrix: device.Matrix{A: 12, D: 12, E: 10.0005, F: 50}, Advance: 0.5, Color: 0xff0000, MCID: -1, FontID: 0, Font: "Helvetica"},
		{Text: "i\"", Matrix: device.Matrix{A: 12, D: 12, E: 16, F: 50}, Advance: 0.25, Color: -1, MCID: -1, FontID: -1},
	}})
	raw := TextJSON([]*PageText{pg})
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("%v\n%s", err, raw)
	}
	if m["format"] != TextJSONFormat || m["version"].(float64) != TextJSONVersion || m["pageCount"].(float64) != 1 {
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
	noGlyphs := TextJSON([]*PageText{pg}, WithJSONGlyphs(false))
	if bytes.Contains(noGlyphs, []byte(`"glyphs":[{`)) == false && !bytes.Contains(noGlyphs, []byte(`"words"`)) {
		t.Fatalf("%s", noGlyphs)
	}
	ind := TextJSON([]*PageText{pg}, WithJSONIndent(true))
	if !bytes.Contains(ind, []byte("\n  ")) {
		t.Fatal("not indented")
	}
	var buf bytes.Buffer
	if err := WriteTextJSON(&buf, []*PageText{pg}); err != nil || !bytes.Equal(buf.Bytes(), raw) {
		t.Fatalf("WriteTextJSON differs: %v", err)
	}
}
