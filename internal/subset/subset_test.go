package subset_test

import (
	"bytes"
	"math"
	"os"
	"testing"

	"recursiveai.org/go/onepdf/device"
	"recursiveai.org/go/onepdf/internal/cff"
	"recursiveai.org/go/onepdf/internal/subset"
	"recursiveai.org/go/onepdf/internal/truetype"
)

func load(t testing.TB, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("../../testdata/embed/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func samePath(t *testing.T, what string, a, b *device.Path) {
	t.Helper()
	if a == nil || b == nil || len(a.Points) != len(b.Points) || len(a.Verbs) != len(b.Verbs) {
		t.Errorf("%s: outlines differ in size", what)
		return
	}
	for i := range a.Points {
		if a.Points[i] != b.Points[i] {
			t.Errorf("%s: point %d differs", what, i)
			return
		}
	}
}

// A subset keeps the outlines of the glyphs asked for, renumbered densely,
// takes the components of a composite glyph along, and sets the advances it
// is told to.
func TestSubsetTrueType(t *testing.T) {
	src, err := truetype.ParseFace(load(t, "kit-text.ttf"), 0)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := src.GIDByName("A")
	ea, ok := src.GIDByName("eacute")
	if a == 0 || !ok {
		t.Fatal("test font lacks A or eacute")
	}
	if g := src.GlyphData(ea); len(g) < 10 || int16(int(g[0])<<8|int(g[1])) >= 0 {
		t.Skip("eacute is not a composite glyph in this font")
	}
	res, err := subset.Subset(src, []int{a, ea}, subset.Options{
		Advances: map[int]int{a: 777},
		Unicode:  []subset.CmapEntry{{Code: 'A', GID: a}},
		Symbol:   []subset.CmapEntry{{Code: 0xF041, GID: a}},
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := truetype.ParseFace(res.Data, 0)
	if err != nil {
		t.Fatalf("the subset does not read back: %v", err)
	}
	if got.NumGlyphs >= src.NumGlyphs {
		t.Errorf("subset has %d glyphs, the source %d", got.NumGlyphs, src.NumGlyphs)
	}
	for _, g := range []int{0, a, ea} {
		n, ok := res.GID[g]
		if !ok {
			t.Fatalf("glyph %d missing from the numbering", g)
		}
		po, _ := src.Outline(g)
		pn, _ := got.Outline(n)
		samePath(t, "glyph", po, pn)
	}
	if adv, _ := got.AdvanceUnits(res.GID[a]); adv != 777 {
		t.Errorf("advance of A is %d, want 777", adv)
	}
	if adv, _ := src.AdvanceUnits(ea); adv != func() int { v, _ := got.AdvanceUnits(res.GID[ea]); return v }() {
		t.Error("an advance nobody asked to change changed")
	}
	if c := got.FindCMap(3, 1); c == nil || c.Lookup('A') != res.GID[a] {
		t.Error("the (3,1) cmap does not map A to its glyph")
	}
	if c := got.FindCMap(3, 0); c == nil || c.Lookup(0xF041) != res.GID[a] {
		t.Error("the (3,0) cmap does not map 0xF041 to the glyph of A")
	}
	if got.HasTable("name") {
		t.Error("a subset must carry no name table")
	}
	// The same input gives the same bytes.
	again, _ := subset.Subset(src, []int{ea, a}, subset.Options{
		Advances: map[int]int{a: 777},
		Unicode:  []subset.CmapEntry{{Code: 'A', GID: a}},
		Symbol:   []subset.CmapEntry{{Code: 0xF041, GID: a}},
	})
	if !bytes.Equal(again.Data, res.Data) {
		t.Error("two subsets of the same glyphs differ")
	}
}

func TestSubsetRejectsCFFOutlines(t *testing.T) {
	f, err := truetype.ParseFace(load(t, "kit-text.otf"), 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := subset.Subset(f, []int{1}, subset.Options{}); err != subset.ErrUnsupported {
		t.Errorf("got %v, want ErrUnsupported", err)
	}
}

// A CFF subset is CID-keyed with the source glyph index as the CID, and its
// glyphs keep their outlines.
func TestSubsetCFF(t *testing.T) {
	src, err := cff.Parse(load(t, "kit-text.cff"))
	if err != nil {
		t.Fatal(err)
	}
	keep := []int{3, 5, 9}
	res, err := subset.CFF(src, keep, "KitSub")
	if err != nil {
		t.Fatal(err)
	}
	got, err := cff.Parse(res.Data)
	if err != nil {
		t.Fatalf("the subset does not read back: %v", err)
	}
	if !got.IsCID || got.NumGlyphs != len(keep)+1 {
		t.Fatalf("CID %v, %d glyphs", got.IsCID, got.NumGlyphs)
	}
	for _, g := range keep {
		n := res.GID[g]
		if got.CIDOf(n) != g {
			t.Errorf("glyph %d has CID %d", g, got.CIDOf(n))
		}
		if !bytes.Equal(src.CharString(g), got.CharString(n)) {
			t.Errorf("charstring of glyph %d changed", g)
		}
		ws, _ := subset.GlyphWidth(src, g)
		wg, _ := subset.GlyphWidth(got, n)
		if ws != wg {
			t.Errorf("width of glyph %d changed from %v to %v", g, ws, wg)
		}
	}
}

// RewidthCFF changes the width of the glyphs asked for and nothing else of
// them, and keeps names, charset and the other glyphs.
func TestRewidthCFF(t *testing.T) {
	data := load(t, "kit-text.cff")
	src, err := cff.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	def, _ := src.Widths(0)
	w3, _ := subset.GlyphWidth(src, 3)
	want := map[int]float64{3: w3 + 50, 5: 123.5, 9: def}
	out, err := subset.RewidthCFF(data, src, want)
	if err != nil {
		t.Fatal(err)
	}
	got, err := cff.Parse(out)
	if err != nil {
		t.Fatal(err)
	}
	for g := 0; g < src.NumGlyphs; g++ {
		wOld, _ := subset.GlyphWidth(src, g)
		wNew, err := subset.GlyphWidth(got, g)
		if err != nil {
			t.Fatalf("glyph %d: %v", g, err)
		}
		if w, ok := want[g]; ok {
			wOld = w
		}
		if math.Abs(wNew-wOld) > 1.0/65536 {
			t.Errorf("glyph %d has width %v, want %v", g, wNew, wOld)
		}
		if src.GlyphName(g) != got.GlyphName(g) {
			t.Errorf("glyph %d lost its name", g)
		}
		po, _ := src.Outline(g)
		pn, _ := got.Outline(g)
		if po.Path != nil && pn.Path != nil && len(po.Path.Points) != len(pn.Path.Points) {
			t.Errorf("glyph %d changed shape", g)
		}
	}
	// Writing the same widths again changes no width.
	again, err := subset.RewidthCFF(out, got, want)
	if err != nil {
		t.Fatal(err)
	}
	g2, _ := cff.Parse(again)
	for g := range want {
		if a, _ := subset.GlyphWidth(g2, g); math.Abs(a-want[g]) > 1.0/65536 {
			t.Errorf("second pass: glyph %d has width %v", g, a)
		}
	}
	if _, err := subset.RewidthCFF(data[:len(data)/2], src, want); err == nil {
		t.Error("a cut-off program was accepted")
	}
}
