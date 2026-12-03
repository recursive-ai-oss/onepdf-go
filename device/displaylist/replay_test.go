package displaylist_test

import (
	"errors"
	"strings"
	"sync"
	"testing"

	"recursiveai.org/go/onepdf/device"
	"recursiveai.org/go/onepdf/device/displaylist"
)

// logger records the calls it receives as short strings.
type logger struct {
	device.Base
	log []string
}

func (l *logger) add(s string) { l.log = append(l.log, s) }

func (l *logger) BeginPage(*device.Page) { l.add("page") }
func (l *logger) EndPage()               { l.add("end-page") }
func (l *logger) FillPath(p *device.Path, _ device.FillRule, st *device.State) {
	l.add("fill")
}
func (l *logger) StrokePath(*device.Path, *device.State) { l.add("stroke") }
func (l *logger) Clip(*device.Path, device.FillRule, *device.State) {
	l.add("clip")
}
func (l *logger) ClipText([]*device.GlyphRun, *device.State) { l.add("text-clip") }
func (l *logger) PopClip()                                   { l.add("pop-clip") }
func (l *logger) ShowText(*device.GlyphRun, *device.State)   { l.add("text") }
func (l *logger) DrawImage(*device.Image, *device.State)     { l.add("image") }
func (l *logger) BeginGroup(*device.Group, *device.State)    { l.add("group") }
func (l *logger) EndGroup()                                  { l.add("end-group") }
func (l *logger) BeginAnnotation(*device.Annotation)         { l.add("annot") }
func (l *logger) EndAnnotation()                             { l.add("end-annot") }
func (l *logger) BeginMarkedContent(*device.MarkedContent)   { l.add("mc") }
func (l *logger) EndMarkedContent()                          { l.add("end-mc") }
func (l *logger) NoteState(*device.State)                    { l.add("gs") }

func (l *logger) joined() string { return strings.Join(l.log, " ") }

// buildTiles records, in a 100x100 page with y down, one fill in each of
// four quadrants plus brackets that sit in one quadrant.
func buildTiles() *displaylist.List {
	rec := displaylist.NewRecorder()
	st := device.NewState()
	rec.BeginPage(&device.Page{Box: device.Rect{X1: 100, Y1: 100}, BoxName: device.CropBox, UserUnit: 1, Scale: 1,
		Width: 100, Height: 100, Base: device.Identity})
	rec.FillPath(rect(0, 0, 40, 40), device.NonZero, &st)  // top left
	rec.FillPath(rect(60, 0, 40, 40), device.NonZero, &st) // top right
	rec.Clip(rect(0, 60, 40, 40), device.NonZero, &st)     // bottom left clip
	rec.FillPath(rect(0, 60, 40, 40), device.NonZero, &st) // inside it
	rec.PopClip()
	rec.BeginGroup(&device.Group{BBox: device.Rect{X0: 60, Y0: 60, X1: 100, Y1: 100}}, &st) // bottom right
	rec.FillPath(rect(60, 60, 40, 40), device.NonZero, &st)
	rec.EndGroup()
	rec.BeginMarkedContent(&device.MarkedContent{Tag: "P"})
	rec.StrokePath(rect(0, 0, 100, 100), &st) // a frame, wider than any tile
	rec.EndMarkedContent()
	rec.BeginAnnotation(&device.Annotation{Subtype: "Text", Rect: device.Rect{X0: 70, Y0: 70, X1: 80, Y1: 80}})
	rec.FillPath(rect(70, 70, 10, 10), device.NonZero, &st)
	rec.EndAnnotation()
	rec.EndPage()
	return rec.List()
}

func TestReplayAll(t *testing.T) {
	var d logger
	buildTiles().Replay(&d, nil)
	want := "page fill fill clip fill pop-clip group fill end-group mc stroke end-mc annot fill end-annot end-page"
	if d.joined() != want {
		t.Fatalf("got  %s\nwant %s", d.joined(), want)
	}
}

func TestReplayCulling(t *testing.T) {
	l := buildTiles()
	cases := []struct {
		name string
		clip device.Rect
		want string
	}{
		{"top left tile", device.Rect{X0: 0, Y0: 0, X1: 50, Y1: 50},
			"page fill mc stroke end-mc end-page"},
		{"bottom left tile", device.Rect{X0: 0, Y0: 50, X1: 50, Y1: 100},
			"page clip fill pop-clip mc stroke end-mc end-page"},
		{"bottom right tile", device.Rect{X0: 50, Y0: 50, X1: 100, Y1: 100},
			"page group fill end-group mc stroke end-mc annot fill end-annot end-page"},
		{"far away", device.Rect{X0: 500, Y0: 500, X1: 600, Y1: 600},
			"page mc end-mc end-page"},
		// The centre box touches the corner of every quadrant: touching
		// counts, so all four stay; the annotation inside the last does not.
		{"touching", device.Rect{X0: 40, Y0: 40, X1: 60, Y1: 60},
			"page fill fill clip fill pop-clip group fill end-group mc stroke end-mc end-page"},
	}
	for _, c := range cases {
		var d logger
		clip := c.clip
		l.Replay(&d, &clip)
		if d.joined() != c.want {
			t.Errorf("%s:\n got  %s\n want %s", c.name, d.joined(), c.want)
		}
	}
}

// Whatever is culled, brackets stay balanced.
func TestReplayBalanced(t *testing.T) {
	l := buildTiles()
	for x := -10.0; x < 110; x += 7 {
		for y := -10.0; y < 110; y += 7 {
			var d logger
			clip := device.Rect{X0: x, Y0: y, X1: x + 13, Y1: y + 13}
			l.Replay(&d, &clip)
			depth := map[string]int{}
			pairs := map[string]string{"end-page": "page", "pop-clip": "clip", "end-group": "group", "end-mc": "mc", "end-annot": "annot"}
			for _, c := range d.log {
				switch c {
				case "page", "clip", "group", "mc", "annot":
					depth[c]++
				case "end-page", "pop-clip", "end-group", "end-mc", "end-annot":
					depth[pairs[c]]--
					if depth[pairs[c]] < 0 {
						t.Fatalf("clip %v: %s without open bracket: %v", clip, c, d.log)
					}
				}
			}
			for k, v := range depth {
				if v != 0 {
					t.Fatalf("clip %v: %s unbalanced (%d): %v", clip, k, v, d.log)
				}
			}
		}
	}
}

func TestItemBounds(t *testing.T) {
	l := buildTiles()
	var got []displaylist.Item
	for it := range l.Items() {
		got = append(got, it)
	}
	if len(got) != l.Len() {
		t.Fatalf("Items gave %d of %d", len(got), l.Len())
	}
	if got[1].Kind != displaylist.KindFill || got[1].Bounds != (device.Rect{X1: 40, Y1: 40}) {
		t.Errorf("first fill = %+v", got[1])
	}
	// The stroked frame is grown by half the line width times the miter limit
	// (5 * 10 = 5 user units here... line width 1: 0.5*10) plus a pixel.
	var frame displaylist.Item
	for _, it := range got {
		if it.Kind == displaylist.KindStroke {
			frame = it
		}
	}
	if !frame.Bounds.Intersects(device.Rect{X0: -5, Y0: -5, X1: -1, Y1: 50}) || frame.Bounds.Intersects(device.Rect{X0: -7, Y0: 0, X1: -6.1, Y1: 50}) {
		t.Errorf("stroke bounds = %+v", frame.Bounds)
	}
}

// Text with an outline is bounded by it; without one by a generous em box.
func TestTextBounds(t *testing.T) {
	st := device.NewState()
	var o device.Path
	o.Rect(0, 0, 0.5, 0.7)
	run := &device.GlyphRun{Size: 10, HScale: 1, Matrix: device.Translate(20, 30),
		Glyphs: []device.Glyph{{Code: 1, Outline: &o}, {Code: 2, X: 6}}}
	rec := displaylist.NewRecorder()
	rec.ShowText(run, &st)
	var b device.Rect
	for it := range rec.List().Items() {
		b = it.Bounds
	}
	// Second glyph has no outline: its box is [-1, 2] em around x=26.
	if b.X0 != 16 || b.X1 != 46 || b.Y0 != 20 || b.Y1 != 50 {
		t.Errorf("bounds = %+v", b)
	}
}

func TestStateNotes(t *testing.T) {
	rec := displaylist.NewRecorder()
	st := device.NewState()
	device.NoteState(rec, &st)
	rec.FillPath(rect(0, 0, 1, 1), device.NonZero, &st)
	l := rec.List()
	var d logger
	l.Replay(&d, nil)
	if d.joined() != "gs fill" {
		t.Errorf("replay = %s", d.joined())
	}
	// A device without StateNoter just does not hear it.
	var base struct{ device.Base }
	l.Replay(&base, nil)
	// One gs line, written once: the fill that follows uses it.
	if got, want := l.Text(), header+gsLine(ident, "gray(0)", "gray(0)")+"fill nonzero M 0 0 L 1 0 L 1 1 L 0 1 Z\n"; got != want {
		t.Errorf("text = %q", got)
	}
}

// A list is immutable and Replay is safe from many goroutines (run with
// -race).
func TestReplayConcurrent(t *testing.T) {
	l := buildTiles()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			clip := device.Rect{X0: float64(i * 10), Y0: 0, X1: float64(i*10 + 30), Y1: 100}
			for j := 0; j < 200; j++ {
				var d logger
				l.Replay(&d, &clip)
				_ = l.Text()
			}
		}(i)
	}
	wg.Wait()
}

// The recorder takes copies of what a device may not keep.
func TestRecorderCopies(t *testing.T) {
	rec := displaylist.NewRecorder()
	st := device.NewState()
	st.Dash = []float64{1, 2}
	var p device.Path
	p.Rect(0, 0, 1, 1)
	rec.FillPath(&p, device.NonZero, &st)
	p.Reset()
	p.Rect(5, 5, 1, 1)
	st.Dash[0] = 9
	run := &device.GlyphRun{Codes: []byte{1}, Glyphs: []device.Glyph{{Code: 1}}}
	rec.ShowText(run, &st)
	run.Codes[0] = 7
	run.Glyphs[0].Code = 7
	text := rec.List().Text()
	for _, want := range []string{"M 0 0 L 1 0 L 1 1 L 0 1 Z", "dash=[1 2]", "codes=01", "glyphs=[1@"} {
		if !strings.Contains(text, want) {
			t.Errorf("text lacks %q:\n%s", want, text)
		}
	}
}

func TestParseRejects(t *testing.T) {
	cases := []struct {
		name, text string
		want       error
	}{
		{"empty", "", displaylist.ErrFormat},
		{"no header", "page box=0 0 1 1\n", displaylist.ErrFormat},
		{"newer version", "onepdf-display-list 7\n", displaylist.ErrVersion},
		{"older version", "onepdf-display-list 5\n", displaylist.ErrVersion},
		{"unknown record", header + "frobnicate 1 2\n", displaylist.ErrFormat},
		{"bad number", header + "fill nonzero M x 0\n", displaylist.ErrFormat},
		{"short path", header + "fill nonzero M 1\n", displaylist.ErrFormat},
		{"unbalanced", header + "gs ctm=[1 0 0 1\n", displaylist.ErrFormat},
		{"undefined pattern", header + "gs fill=pattern(#9 /P)\n", displaylist.ErrFormat},
		{"unterminated def", header + "begin-softmask id=1 type=alpha bbox=0 0 1 1 bc=null tr=null trtable=none\n", displaylist.ErrFormat},
		{"end without begin", header + "end-pattern-def\n", displaylist.ErrFormat},
	}
	for _, c := range cases {
		_, err := displaylist.ParseText([]byte(c.text))
		if !errors.Is(err, c.want) {
			t.Errorf("%s: err = %v, want %v", c.name, err, c.want)
		}
		var pe *displaylist.ParseError
		if err != nil && !errors.As(err, &pe) {
			t.Errorf("%s: %T is not a *ParseError", c.name, err)
		}
	}
}

// Nesting and size are bounded: a hostile text cannot make the parser
// recurse or allocate from claimed counts.
func TestParseLimits(t *testing.T) {
	var sb strings.Builder
	sb.WriteString(header)
	for i := 1; i <= 200; i++ {
		sb.WriteString("pattern-def #")
		sb.WriteString(itoa(i))
		sb.WriteString(" /P tiling paint=1 tile=1 bbox=0 0 1 1 step=1 1 matrix=[1 0 0 1 0 0]\n")
	}
	if _, err := displaylist.ParseText([]byte(sb.String())); !errors.Is(err, displaylist.ErrLimit) {
		t.Errorf("deep definitions: %v", err)
	}
	// Counts in a mesh line are only numbers; nothing is allocated from them.
	huge := header + "shading type=4 cs=rgb fn=0 bbox=none bg=none aa=0 vertices=999999999999 triangles=999999999999\n"
	l, err := displaylist.ParseText([]byte(huge))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(l.Text(), "vertices=999999999999 triangles=999999999999") {
		t.Error("counts not kept")
	}
	// A very deep clip nesting replays and writes without recursion.
	var deep strings.Builder
	deep.WriteString(header)
	for i := 0; i < 20000; i++ {
		deep.WriteString("clip nonzero M 0 0 L 1 1\n")
	}
	for i := 0; i < 20000; i++ {
		deep.WriteString("pop-clip\n")
	}
	l, err = displaylist.ParseText([]byte(deep.String()))
	if err != nil {
		t.Fatal(err)
	}
	var d logger
	l.Replay(&d, &device.Rect{X1: 1, Y1: 1})
	if len(d.log) != 40000 {
		t.Errorf("replayed %d calls", len(d.log))
	}
	_ = l.Text()
}

func itoa(i int) string {
	var b [20]byte
	n := len(b)
	for i > 0 {
		n--
		b[n] = byte('0' + i%10)
		i /= 10
	}
	return string(b[n:])
}

func TestParseCRLFAndBlankLines(t *testing.T) {
	text := "onepdf-display-list 6\r\n\r\n  gs ctm=[1 0 0 1 0 0]\r\n  fill nonzero M 0 0 L 1 1\r\n"
	l, err := displaylist.ParseText([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(l.Text(), "fill nonzero M 0 0 L 1 1\n") {
		t.Errorf("text = %q", l.Text())
	}
}

// Shadings read from text reproduce the printed colours through the
// evaluator.
func TestParsedShadingEvaluates(t *testing.T) {
	text := header + "shading type=2 cs=rgb fn=1 bbox=none bg=none aa=0 coords=(0 0 100 0) domain=(0 1) extend=11 at-start=(1 0 0) at-mid=(0 1 0) at-end=(0 0 1)\n"
	l, err := displaylist.ParseText([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	var got *device.Shading
	l.Replay(shadingCatcher{get: func(s *device.Shading) { got = s }}, nil)
	if got == nil {
		t.Fatal("no shading")
	}
	out := make([]float64, 3)
	if !got.EvalAt(25, 0, out) || out[0] != 0.5 || out[1] != 0.5 || out[2] != 0 {
		t.Errorf("at 25%% = %v", out)
	}
}

type shadingCatcher struct {
	device.Base
	get func(*device.Shading)
}

func (s shadingCatcher) PaintShading(sh *device.Shading, _ *device.State) { s.get(sh) }
