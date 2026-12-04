package layout

import (
	"fmt"
	"os"
	"path/filepath"
	"recursiveai.org/go/onepdf/device"
	"strings"
	"testing"
)

// recorder is a Canvas that keeps what was drawn.
type recorder struct {
	runs   []GlyphRun
	rects  []Frame
	lines  int
	paths  []device.Path
	styles []PathStyle
	links  []Frame
	depth  int
	tags   []string
	bal    int
	// glyph boxes of the text drawn, for overlap checks
	boxes []Frame
}

func (r *recorder) GlyphRun(g *GlyphRun) {
	c := *g
	c.Glyphs = append([]Glyph(nil), g.Glyphs...)
	c.Clusters = append([]Cluster(nil), g.Clusters...)
	r.runs = append(r.runs, c)
	for _, gl := range g.Glyphs {
		r.boxes = append(r.boxes, Frame{X: gl.X, Y: g.Y - 0.8*g.Size, W: gl.Advance, H: g.Size})
	}
}
func (r *recorder) FillRect(rc Frame, c Color) { r.rects = append(r.rects, rc) }
func (r *recorder) FillRoundedRect(rc Frame, rad float64, c Color) {
	r.rects = append(r.rects, rc)
}
func (r *recorder) FillGradient(rc Frame, rad float64, g *Gradient) { r.rects = append(r.rects, rc) }
func (r *recorder) DrawPath(p *device.Path, s *PathStyle) {
	r.paths = append(r.paths, *p)
	r.styles = append(r.styles, *s)
}
func (r *recorder) ClipPath(p *device.Path, eo bool)                     {}
func (r *recorder) StrokeRoundedRect(rc Frame, rad, w float64, c Color)  {}
func (r *recorder) Line(x0, y0, x1, y1, w float64, c Color, s LineStyle) { r.lines++ }
func (r *recorder) Image(src any, rc Frame)                              { r.rects = append(r.rects, rc) }
func (r *recorder) Save()                                                { r.bal++ }
func (r *recorder) Restore()                                             { r.bal-- }
func (r *recorder) Concat(m device.Matrix)                               {}
func (r *recorder) ClipRect(rc Frame)                                    {}
func (r *recorder) ClipRoundedRect(rc Frame, rad float64)                {}
func (r *recorder) SetOpacity(a float64)                                 {}
func (r *recorder) BeginTag(t *Tag)                                      { r.tags = append(r.tags, t.Role.String()); r.depth++ }
func (r *recorder) EndTag()                                              { r.depth-- }
func (r *recorder) BeginArtifact(k ArtifactKind)                         { r.depth++ }
func (r *recorder) EndArtifact()                                         { r.depth-- }
func (r *recorder) Link(rc Frame, l Link)                                { r.links = append(r.links, rc) }
func (r *recorder) Anchor(n string, x, y float64)                        {}
func (r *recorder) Bookmark(t string, l int, x, y float64)               {}

type recTarget struct {
	pages []*recorder
	infos []PageInfo
}

func (t *recTarget) BeginPage(p PageInfo) Canvas {
	t.infos = append(t.infos, p)
	r := &recorder{}
	t.pages = append(t.pages, r)
	return r
}
func (t *recTarget) EndPage() error { return nil }

var fontCache = map[string][]byte{}

func fontData(t testing.TB, name string) []byte {
	if d, ok := fontCache[name]; ok {
		return d
	}
	d, err := os.ReadFile(filepath.Join("testdata", "fonts", name))
	if err != nil {
		t.Fatal(err)
	}
	fontCache[name] = d
	return d
}

// monoFonts has the kit-style test font: 1000 units per em, ascent 800,
// descent 200, every glyph 600 units wide.
func monoFonts(t testing.TB) *Fonts {
	f := NewFonts()
	if _, err := f.Add(fontData(t, "kit-mono-regular.ttf"), FontSpec{Family: "Mono", Weight: 400}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Add(fontData(t, "kit-mono-bold.ttf"), FontSpec{Family: "Mono", Weight: 700}); err != nil {
		t.Fatal(err)
	}
	f.Default = "Mono"
	return f
}

// monoStyle sets the line height to the test font's own (1 em), which a text element would otherwise replace with its default.
func monoStyle(size float64) TextStyle {
	return TextStyle{Size: size, Families: []string{"Mono"}, LineHeight: 1}
}

func newCtx(t testing.TB, f *Fonts) *Context {
	return NewContext(NewEngine(f), Options{})
}

func lineTexts(pl *ParagraphLayout) []string {
	var out []string
	for i := range pl.Lines {
		out = append(out, pl.Text(i))
	}
	return out
}

func shapeOK(t testing.TB, e *Engine, p Paragraph) *Shaped {
	sp, err := e.Shape(&p)
	if err != nil {
		t.Fatal(err)
	}
	return sp
}

// dump summarises a recorder's text in drawing order.
func (r *recorder) text() string {
	var parts []string
	for _, g := range r.runs {
		parts = append(parts, g.Text)
	}
	return strings.Join(parts, "|")
}

func approx(a, b float64) bool { d := a - b; return d < 1e-6 && d > -1e-6 }

var _ = fmt.Sprint
