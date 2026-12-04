package layout

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"recursiveai.org/go/onepdf/tag"
)

// mixedDoc has what makes drawing depend on layout state: a header and a footer with page
// counts, structure elements and a link that continue over pages, anchors and bookmarks, a
// table with a repeated header, and two sections.
func mixedDoc(t testing.TB) *Document {
	d := tableDoc(t, 400)
	var words []string
	for i := 0; i < 60; i++ {
		words = append(words, fmt.Sprintf("w%d", i))
	}
	para := strings.Join(words, " ")
	col := &Column{Spacing: 3}
	col.Items = append(col.Items, &Bookmark{Title: "Start", Child: Anchor{Name: "top", Child: Tagged{Role: tag.H1, Child: Text("Heading")}}})
	var inner []Element
	for i := 0; i < 60; i++ {
		inner = append(inner, Text(para))
	}
	col.Items = append(col.Items,
		Group{Role: tag.Sect, Child: &Column{Spacing: 2, Items: inner}},
		Linked{Link: Link{Anchor: "top"}, Child: Text(strings.Repeat(para+" ", 40))},
		Linked{Link: Link{Anchor: "missing"}, Child: Text("dangling")},
		&List{Items: []ListItem{{Content: Text("one")}, {Content: Text("two")}}})
	sec := d.Sections[0]
	sec.Header = Text("Header")
	sec.Footer = &PageNumberText{Format: "Page {page} of {total}"}
	second := &Section{Size: A5, Margin: All(30), Content: col, Footer: &PageNumberText{Format: "{page}"}, Header: Text("Second")}
	d.Sections = append(d.Sections, second)
	return d
}

func writeDoc(t testing.TB, d *Document) ([]byte, []Diagnostic) {
	var b bytes.Buffer
	diags, err := d.WritePDF(&b)
	if err != nil {
		t.Fatal(err)
	}
	return b.Bytes(), diags
}

// TestOverlapSameOutput checks that laying out the next page while one is drawn changes
// nothing: the bytes and the diagnostics are those of the serial path at every parallelism.
func TestOverlapSameOutput(t *testing.T) {
	docs := map[string]func() *Document{
		"invoice": func() *Document { return tableDoc(t, 20) },
		"report":  func() *Document { return tableDoc(t, 2300) },
		"mixed":   func() *Document { return mixedDoc(t) },
	}
	if !testing.Short() {
		docs["table10k"] = func() *Document { return tableDoc(t, 10000) }
	}
	for name, mk := range docs {
		t.Run(name, func(t *testing.T) {
			serialRender = true
			want, wantDiags := writeDoc(t, mk())
			serialRender = false
			if len(want) == 0 {
				t.Fatal("no output")
			}
			for _, procs := range []int{1, 4, 8} {
				old := runtime.GOMAXPROCS(procs)
				got, gotDiags := writeDoc(t, mk())
				runtime.GOMAXPROCS(old)
				if !bytes.Equal(got, want) {
					t.Errorf("GOMAXPROCS %d: %d bytes differ from the serial path's %d", procs, len(got), len(want))
				}
				if fmt.Sprint(gotDiags) != fmt.Sprint(wantDiags) {
					t.Errorf("GOMAXPROCS %d: diagnostics %v, serial path %v", procs, gotDiags, wantDiags)
				}
			}
		})
	}
}

// settled waits for goroutines started during a test to end and returns how many are left over
// the count before.
func settled(before int) int {
	for i := 0; i < 200; i++ {
		if runtime.NumGoroutine() <= before {
			return 0
		}
		time.Sleep(5 * time.Millisecond)
	}
	return runtime.NumGoroutine() - before
}

func TestOverlapCancel(t *testing.T) {
	d := tableDoc(t, 10000)
	before := runtime.NumGoroutine()
	for _, wait := range []time.Duration{0, time.Millisecond, 5 * time.Millisecond, 20 * time.Millisecond} {
		ctx, cancel := context.WithTimeout(context.Background(), wait)
		_, err := d.WritePDFContext(ctx, io.Discard)
		cancel()
		if err == nil || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("wait %v: error %v, want one wrapping context.DeadlineExceeded", wait, err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := d.WritePDFContext(ctx, io.Discard); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled before the start: %v", err)
	}
	if n := settled(before); n > 0 {
		t.Fatalf("%d goroutines left after cancellation", n)
	}
}

// failTarget fails the page it is asked to end.
type failTarget struct {
	n, at int
}

func (f *failTarget) BeginPage(PageInfo) Canvas { return CanvasBase{} }
func (f *failTarget) EndPage() error {
	f.n++
	if f.n == f.at {
		return errors.New("target failed")
	}
	return nil
}

func TestOverlapTargetError(t *testing.T) {
	d := tableDoc(t, 10000)
	before := runtime.NumGoroutine()
	_, err := d.Render(&failTarget{at: 3})
	if err == nil || err.Error() != "target failed" {
		t.Fatalf("error %v", err)
	}
	if n := settled(before); n > 0 {
		t.Fatalf("%d goroutines left after a target error", n)
	}
}

// explode panics when laid out.
type explode struct{}

func (explode) Layout(*Context, Constraint) Result { panic("boom") }

func TestOverlapLayoutPanic(t *testing.T) {
	d := tableDoc(t, 10)
	col := &Column{}
	for i := 0; i < 300; i++ {
		col.Items = append(col.Items, Text("filler line of text for the page"))
	}
	col.Items = append(col.Items, explode{})
	d.Sections[0].Content = col
	before := runtime.NumGoroutine()
	func() {
		defer func() {
			if r := recover(); r != "boom" {
				t.Fatalf("recovered %v, want the layout panic raised in the caller", r)
			}
		}()
		d.Render(&failTarget{})
	}()
	if n := settled(before); n > 0 {
		t.Fatalf("%d goroutines left after a panic", n)
	}
}

// counter counts how often it is laid out; as a header it is laid out once per page.
type counter struct{ n *atomic.Int64 }

func (c counter) Layout(ctx *Context, cs Constraint) Result {
	c.n.Add(1)
	return Spacer{H: 1}.Layout(ctx, cs)
}

// slowTarget draws slowly and notes how far layout is ahead each time a page ends.
type slowTarget struct {
	laid     *atomic.Int64
	drawn    int64
	maxAhead int64
}

func (s *slowTarget) BeginPage(PageInfo) Canvas { return CanvasBase{} }
func (s *slowTarget) EndPage() error {
	time.Sleep(time.Millisecond)
	s.drawn++
	s.maxAhead = max(s.maxAhead, s.laid.Load()-s.drawn)
	return nil
}

// TestOverlapBounded checks that layout stays a few pages ahead of drawing.
func TestOverlapBounded(t *testing.T) {
	d := tableDoc(t, 10000)
	var laid atomic.Int64
	d.Sections[0].Header = counter{&laid}
	old := runtime.GOMAXPROCS(4)
	defer runtime.GOMAXPROCS(old)
	tg := &slowTarget{laid: &laid}
	if _, err := d.Render(tg); err != nil {
		t.Fatal(err)
	}
	if tg.drawn < 100 {
		t.Fatalf("%d pages", tg.drawn)
	}
	if tg.maxAhead > renderDepth+3 {
		t.Fatalf("layout got %d pages ahead of drawing, want at most %d", tg.maxAhead, renderDepth+3)
	}
	if tg.maxAhead < 1 {
		t.Fatalf("layout never ran ahead of drawing")
	}
}

// TestOverlapRandomTrees writes random element trees both ways and compares what comes out:
// the bytes or the error, and the diagnostics.
func TestOverlapRandomTrees(t *testing.T) {
	fonts := NewFonts()
	for _, n := range []string{"kit-mono-regular.ttf", "NotoSansArabic-Subset-Regular.ttf", "NotoSansDevanagari-Subset-Regular.ttf"} {
		if _, err := fonts.Add(fontData(t, n), FontSpec{}); err != nil {
			t.Fatal(err)
		}
	}
	fonts.Default = fonts.Faces()[0].Family
	fonts.Fallback = []string{fonts.Faces()[1].Family, fonts.Faces()[2].Family}
	text := strings.Repeat("alpha beta gamma delta \u0645\u0631\u062d\u0628\u0627 \u0928\u092e\u0938\u094d\u0924\u0947 epsilon\n", 40)
	seeds := 300
	if testing.Short() {
		seeds = 60
	}
	old := runtime.GOMAXPROCS(4)
	defer runtime.GOMAXPROCS(old)
	for seed := int64(1); seed <= int64(seeds); seed++ {
		build := func() *Document {
			r := rand.New(rand.NewSource(seed))
			return &Document{Fonts: fonts, DefaultStyle: TextStyle{Size: 10}, Direction: Direction(r.Intn(3)),
				Options:  Options{MaxPages: 60, MaxDepth: 32},
				Sections: []*Section{{Size: Size{200, 250}, Margin: All(10), Content: fuzzTree(r, text, 4), Header: Text("h"), Footer: &PageNumberText{Format: "{page}/{total}"}}}}
		}
		out := func(serial bool) string {
			serialRender = serial
			defer func() { serialRender = false }()
			var b bytes.Buffer
			diags, err := build().WritePDF(&b)
			return fmt.Sprint(err, diags, b.Len(), sha256.Sum256(b.Bytes()))
		}
		if a, b := out(true), out(false); a != b {
			t.Fatalf("seed %d: the overlapped run differs from the serial one:\n%s\n%s", seed, a, b)
		}
	}
}
