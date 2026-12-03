package truetype

import (
	"math"
	"os"
	"path/filepath"
	"testing"

	"recursiveai.org/go/onepdf/device"
)

func load(t testing.TB, name string) *Font {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("../../testdata/fonts", name))
	if err != nil {
		t.Skip(err)
	}
	f, err := Parse(b)
	if err != nil {
		t.Fatal(name, err)
	}
	return f
}

func pathsEqual(a, b *device.Path) bool {
	if len(a.Verbs) != len(b.Verbs) || len(a.Points) != len(b.Points) {
		return false
	}
	for i := range a.Points {
		if math.Abs(a.Points[i].X-b.Points[i].X) > 1e-9 || math.Abs(a.Points[i].Y-b.Points[i].Y) > 1e-9 {
			return false
		}
	}
	return true
}

func TestCMapSubtables(t *testing.T) {
	f := load(t, "kit-tt.ttf")
	c := f.UnicodeCMap()
	if c == nil {
		t.Fatal("no Unicode cmap")
	}
	if g := c.Lookup('A'); g == 0 {
		t.Error("A not mapped")
	}
	if g := c.Lookup(0x10FFFF); g != 0 {
		t.Error("unmapped code gave a glyph")
	}
	if m := load(t, "kit-tt-mac.ttf"); m.FindCMap(1, 0) == nil {
		t.Error("no (1,0) cmap in the Macintosh font")
	}
	if s := load(t, "kit-tt-symbolic.ttf"); s.FindCMap(3, 0) == nil {
		t.Error("no (3,0) cmap in the symbol font")
	}
}

func TestTrickyDetection(t *testing.T) {
	for _, n := range []string{"kit-tricky-mingliu.ttf", "kit-tricky-dfkai-psname.ttf", "kit-tricky-dfkai-typographic.ttf", "kit-tricky-pmingliu-fullname.ttf"} {
		if !load(t, n).Tricky() {
			t.Errorf("%s not recognised", n)
		}
	}
	if load(t, "kit-tricky-control.ttf").Tricky() {
		t.Error("control font recognised")
	}
	if load(t, "kit-tt.ttf").Tricky() {
		t.Error("ordinary font recognised")
	}
}

// The composite of a recognised font is placed by its own instructions; the
// same glyph read without running them has its components elsewhere.
func TestTrickyRunsProgram(t *testing.T) {
	tricky, control := load(t, "kit-tricky-mingliu.ttf"), load(t, "kit-tricky-control.ttf")
	n := 0
	for g := 0; g < tricky.NumGlyphs; g++ {
		a, err1 := tricky.Outline(g)
		b, err2 := control.Outline(g)
		if err1 != nil || err2 != nil {
			t.Fatal(err1, err2)
		}
		if !pathsEqual(a, b) {
			n++
		}
	}
	if n == 0 {
		t.Error("running the glyph programs changed no glyph")
	}
}

func TestFailingProgramFallsBack(t *testing.T) {
	f := load(t, "kit-tricky-failing-program.ttf")
	var warned string
	f.Warn = func(m string) { warned = m }
	plain := load(t, "kit-tricky-control.ttf")
	for g := 0; g < f.NumGlyphs; g++ {
		if _, err := f.Outline(g); err != nil {
			t.Fatal(err)
		}
	}
	_ = plain
	if warned == "" {
		t.Error("no warning for a failing program")
	}
}

func FuzzParse(f *testing.F) {
	for _, n := range []string{"kit-tt.ttf", "kit-tt-mac.ttf", "kit-tt-symbolic.ttf", "kit-cff.otf", "kit-tricky-mingliu.ttf", "kit-tricky-failing-program.ttf"} {
		if b, err := os.ReadFile(filepath.Join("../../testdata/fonts", n)); err == nil {
			f.Add(b)
		}
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		font, err := Parse(data)
		if err != nil {
			return
		}
		font.Tricky()
		for g := 0; g < font.NumGlyphs && g < 32; g++ {
			p1, err1 := font.Outline(g)
			font.Advance(g)
			p2, err2 := font.Outline(g)
			if (err1 == nil) != (err2 == nil) {
				t.Fatal("not deterministic")
			}
			if err1 == nil && !pathsEqual(p1, p2) {
				t.Fatal("not deterministic")
			}
		}
		for _, c := range font.CMaps() {
			c.Lookup('A')
			c.Lookup(0xF041)
			c.ReverseUnicode(font.NumGlyphs)
		}
		font.GIDByName("A")
	})
}
