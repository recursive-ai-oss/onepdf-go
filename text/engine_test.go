package text

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/device"
	"recursiveai.org/go/onepdf/internal/pagetext"
	"recursiveai.org/go/onepdf/internal/textlayout"
)

var errLimit = errors.New("glyph limit")

// fakeSource shows the lines of pages[i] on page i, a running head first and
// body text well below it.
type fakeSource struct {
	doc   *onepdf.Document
	pages [][]string
	run   func(ctx context.Context, i int, dev device.Device) error
}

func (f *fakeSource) Owner() *onepdf.Document   { return f.doc }
func (f *fakeSource) NumPages() int             { return len(f.pages) }
func (f *fakeSource) Page(i int) (any, error)   { return i, nil }
func (f *fakeSource) GlyphLimit() int           { return 0 }
func (f *fakeSource) GlyphLimitError(int) error { return errLimit }
func (f *fakeSource) Run(ctx context.Context, page any, dev device.Device) error {
	i := page.(int)
	if f.run != nil {
		return f.run(ctx, i, dev)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	dev.BeginPage(&device.Page{Width: 300, Height: 400})
	font := &device.Font{Name: "F1", BaseFont: "Helvetica"}
	for k, line := range f.pages[i] {
		y := 380.0 - float64(k)*180
		dev.ShowText(fakeRun(font, line, 20, y, 10), fakeState(400))
	}
	dev.EndPage()
	return nil
}

func threePages() *fakeSource {
	return &fakeSource{pages: [][]string{
		{"Report 1", "first page text"},
		{"Report 2", "second page text"},
		{"Report 3", "third page text"},
	}}
}

func newTestExtractor(src pageSource, mod func(*config), tree map[int]*textlayout.TreeInfo) *engine {
	cfg := defaultConfig()
	if mod != nil {
		mod(&cfg)
	}
	return newEngine(src, cfg, tree)
}

func TestPageAndDocumentText(t *testing.T) {
	x := newTestExtractor(threePages(), nil, nil)
	one, err := x.Page(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if one.Index != 1 || one.Glyphs() == nil || one.Width != 300 {
		t.Fatalf("single page keeps glyphs: %d", len(one.Glyphs()))
	}
	if !strings.Contains(one.Text(), "second page text") {
		t.Fatalf("%q", one.Text())
	}
	all, err := x.All(context.Background())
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
		if pg.Blocks[0].Role != Header {
			t.Errorf("page %d: first block role %v", i, pg.Blocks[0].Role)
		}
	}
	yes := true
	kept, err := newTestExtractor(threePages(), func(c *config) {
		c.Retain, c.Parallelism, c.Opts.DetectHeadersAndFooters = &yes, 1, false
	}, nil).All(context.Background())
	if err != nil || kept[0].Glyphs() == nil || kept[0].Blocks[0].Role != Body {
		t.Fatalf("retain/detect options: %v", err)
	}
	// The same result at every degree.
	var got [2]string
	for k, n := range []int{1, 4} {
		pages, err := newTestExtractor(threePages(), func(c *config) { c.Parallelism = n }, nil).All(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range pages {
			got[k] += fmt.Sprintf("%v|%v;", p.Text(), p.Blocks[0].Role)
		}
	}
	if got[0] != got[1] {
		t.Fatal("result depends on the degree of parallelism")
	}
}

func TestDocumentTextErrors(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := newTestExtractor(threePages(), nil, nil).All(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
	// A page that shows too many glyphs fails with the source's limit error naming the page.
	src := threePages()
	src.run = func(ctx context.Context, i int, dev device.Device) error {
		dev.BeginPage(&device.Page{Width: 10, Height: 10})
		big := &device.GlyphRun{Size: 1, HScale: 1, Matrix: device.Identity, Glyphs: make([]device.Glyph, pagetext.DefaultMaxGlyphs+1)}
		for i := range big.Glyphs {
			big.Glyphs[i] = device.Glyph{Unicode: "a", Width: 0.5}
		}
		dev.ShowText(big, fakeState(10))
		return nil
	}
	if _, err := newTestExtractor(src, nil, nil).All(context.Background()); !errors.Is(err, errLimit) || !strings.Contains(err.Error(), "page 0") {
		t.Fatalf("limit: %v", err)
	}
}

func TestEngineTaggedPageReadsInTreeOrder(t *testing.T) {
	src := &fakeSource{pages: [][]string{nil}}
	src.run = func(ctx context.Context, i int, dev device.Device) error {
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
	tree := map[int]*textlayout.TreeInfo{0: {Group: map[int]int{0: 0, 1: 0, 2: 0, 3: 1}}}
	pt, err := newTestExtractor(src, nil, tree).Page(context.Background(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if !pt.UsedStructureTree {
		t.Fatalf("tree not used: %v", pt.Diagnostics)
	}
	if got := pt.Text(); !strings.HasPrefix(got, "start of one") || !strings.HasSuffix(got, "last paragraph") {
		t.Fatalf("%q", got)
	}
	off, err := newTestExtractor(src, nil, nil).Page(context.Background(), 0)
	if err != nil || off.UsedStructureTree {
		t.Fatalf("tree used when none is given: %v", err)
	}
}

func TestPageReportsOwnerAndSlots(t *testing.T) {
	doc := &onepdf.Document{}
	src := threePages()
	src.doc = doc
	pt, err := newTestExtractor(src, nil, nil).Page(context.Background(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if pt.Document() != doc || !pt.GlyphsKept() || pt.GlyphSlots() != len("Report 1")+len("first page text") {
		t.Fatalf("%v %v %d", pt.Document(), pt.GlyphsKept(), pt.GlyphSlots())
	}
}

func TestPageDiagnosticsAreInfoNotes(t *testing.T) {
	p := newPage(&textlayout.Page{Diagnostics: []string{"the tree covers too little"}}, defaultConfig(), false)
	if len(p.Diagnostics) != 1 || p.Diagnostics[0].Message != "the tree covers too little" || p.Diagnostics[0].Severity != onepdf.DiagInfo {
		t.Errorf("%v", p.Diagnostics)
	}
}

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
