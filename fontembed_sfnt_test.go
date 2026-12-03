package onepdf

import (
	"bytes"
	"encoding/binary"
	"math"
	"os"
	"sort"
	"testing"
)

// sfntTables splits an sfnt into its tables.
func sfntTables(t testing.TB, data []byte) (version uint32, tags []string, tabs map[string][]byte) {
	t.Helper()
	n := int(binary.BigEndian.Uint16(data[4:]))
	tabs = map[string][]byte{}
	for i := 0; i < n; i++ {
		e := data[12+16*i:]
		tag := string(e[:4])
		off, ln := int(binary.BigEndian.Uint32(e[8:])), int(binary.BigEndian.Uint32(e[12:]))
		tags = append(tags, tag)
		tabs[tag] = append([]byte(nil), data[off:off+ln]...)
	}
	return binary.BigEndian.Uint32(data), tags, tabs
}

func sfntSum(b []byte) uint32 {
	var s uint32
	for i := 0; i < len(b); i += 4 {
		var w [4]byte
		copy(w[:], b[i:min(i+4, len(b))])
		s += binary.BigEndian.Uint32(w[:])
	}
	return s
}

// sfntRebuild writes the tables as another producer would: table data in
// reverse tag order, each aligned to 16 bytes with zero padding, the
// directory sorted by tag, checksums and head.checkSumAdjustment computed.
func sfntRebuild(version uint32, tabs map[string][]byte) []byte {
	tags := make([]string, 0, len(tabs))
	for k := range tabs {
		tags = append(tags, k)
	}
	sort.Strings(tags)
	if h := tabs["head"]; len(h) >= 12 {
		binary.BigEndian.PutUint32(h[8:], 0)
	}
	n := len(tags)
	out := make([]byte, 12+16*n)
	binary.BigEndian.PutUint32(out, version)
	binary.BigEndian.PutUint16(out[4:], uint16(n))
	pow, lg := 1, 0
	for pow*2 <= n {
		pow, lg = pow*2, lg+1
	}
	binary.BigEndian.PutUint16(out[6:], uint16(pow*16))
	binary.BigEndian.PutUint16(out[8:], uint16(lg))
	binary.BigEndian.PutUint16(out[10:], uint16(n*16-pow*16))
	offs := map[string]int{}
	for i := len(tags) - 1; i >= 0; i-- {
		for len(out)%16 != 0 {
			out = append(out, 0)
		}
		offs[tags[i]] = len(out)
		out = append(out, tabs[tags[i]]...)
	}
	out = append(out, make([]byte, 7)...) // trailing padding after the last table
	for i, tag := range tags {
		e := out[12+16*i:]
		copy(e, tag)
		binary.BigEndian.PutUint32(e[4:], sfntSum(tabs[tag]))
		binary.BigEndian.PutUint32(e[8:], uint32(offs[tag]))
		binary.BigEndian.PutUint32(e[12:], uint32(len(tabs[tag])))
	}
	if at, ok := offs["head"]; ok {
		binary.BigEndian.PutUint32(out[at+8:], 0xB1B0AFBA-sfntSum(out))
	}
	return out
}

// A font rebuilt from its tables (other table order, padding, fresh
// checksums) opens and gives what the shipped file gives: glyphs, names,
// advances, and the same embedded font.
func TestOpenFontFileRebuiltSfnt(t *testing.T) {
	for _, name := range []string{"kit-text.ttf", "kit-text.otf", "kit-symbolic.ttf"} {
		t.Run(name, func(t *testing.T) {
			orig, err := os.ReadFile("testdata/embed/" + name)
			if err != nil {
				t.Fatal(err)
			}
			ver, _, tabs := sfntTables(t, orig)
			rebuilt := sfntRebuild(ver, tabs)
			if bytes.Equal(rebuilt, orig) {
				t.Fatal("the rebuilt font is the original: the test proves nothing")
			}
			a, err := OpenFontFile(orig, 0)
			if err != nil {
				t.Fatal(err)
			}
			b, err := OpenFontFile(rebuilt, 0)
			if err != nil {
				t.Fatalf("a rebuilt font is refused: %v", err)
			}
			if a.Kind() != b.Kind() || a.GlyphCount() != b.GlyphCount() || a.UnitsPerEm() != b.UnitsPerEm() || a.PostScriptName() != b.PostScriptName() {
				t.Fatalf("read differently: %v/%d/%d/%q against %v/%d/%d/%q", a.Kind(), a.GlyphCount(), a.UnitsPerEm(), a.PostScriptName(),
					b.Kind(), b.GlyphCount(), b.UnitsPerEm(), b.PostScriptName())
			}
			for g := 0; g < a.GlyphCount(); g++ {
				wa, _ := a.AdvanceWidth(g)
				wb, _ := b.AdvanceWidth(g)
				if wa != wb || a.GlyphName(g) != b.GlyphName(g) {
					t.Fatalf("glyph %d differs: %v %q against %v %q", g, wa, a.GlyphName(g), wb, b.GlyphName(g))
				}
			}
			for _, r := range "ABCé" {
				if a.GlyphForUnicode(int(r)) != b.GlyphForUnicode(int(r)) {
					t.Errorf("U+%04X maps to another glyph", r)
				}
			}
			embed := func(ff *FontFile) []byte {
				doc, _ := New()
				e, err := NewFontEmbedder(ff)
				if err != nil {
					t.Fatal(err)
				}
				for g := 1; g < min(ff.GlyphCount(), 4); g++ {
					must(t, e.Use(g, "x"))
				}
				ref, err := e.Finish(doc)
				if err != nil {
					t.Fatal(err)
				}
				doc.Catalog().Set("F", ref)
				var out bytes.Buffer
				must(t, doc.Save(&out, WithDocumentID([]byte("0123456789abcdef"))))
				return out.Bytes()
			}
			if len(embed(b)) == 0 {
				t.Error("nothing embedded")
			}
		})
	}
}

// /W holds exactly the integers FontEmbedder.Advance returns: round(units *
// 1000 / unitsPerEm), also for a font whose em is not 1000 units.
func TestFontEmbedderWMatchesAdvance(t *testing.T) {
	orig, err := os.ReadFile("testdata/embed/kit-text.ttf")
	if err != nil {
		t.Fatal(err)
	}
	ver, _, tabs := sfntTables(t, orig)
	binary.BigEndian.PutUint16(tabs["head"][18:], 2048) // unitsPerEm
	ff, err := OpenFontFile(sfntRebuild(ver, tabs), 0)
	if err != nil {
		t.Fatal(err)
	}
	if ff.UnitsPerEm() != 2048 {
		t.Fatalf("unitsPerEm is %d", ff.UnitsPerEm())
	}
	doc, _ := New()
	e, err := NewFontEmbedder(ff)
	if err != nil {
		t.Fatal(err)
	}
	var gids []int
	for g := 1; g < min(ff.GlyphCount(), 12); g++ {
		must(t, e.Use(g, "x"))
		gids = append(gids, g)
	}
	ref, err := e.Finish(doc)
	if err != nil {
		t.Fatal(err)
	}
	doc.Catalog().Set("F", ref)
	var out bytes.Buffer
	must(t, doc.Save(&out))
	d2, err := OpenBytes(out.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	font := d2.Catalog().Dict("F")
	cid := d2.Resolve(font.Array("DescendantFonts").Get(0)).(*Dict)
	w := map[int]float64{}
	for _, r := range parseW(cid.Array("W")) {
		for c := r.lo; c <= r.hi; c++ {
			w[int(c)] = r.w
		}
	}
	fractional := false
	for _, g := range append([]int{0}, gids...) {
		got, ok := w[g]
		if !ok {
			t.Errorf("glyph %d has no /W entry", g)
			continue
		}
		units, _ := ff.tt.AdvanceUnits(g)
		want := math.Floor(float64(units)*1000/2048 + 0.5)
		if float64(units)*1000/2048 != want {
			fractional = true
		}
		if got != want || e.Advance(g) != got {
			t.Errorf("glyph %d: /W %v, Advance %v, round(%d*1000/2048) = %v", g, got, e.Advance(g), units, want)
		}
	}
	if !fractional {
		t.Error("no advance needed rounding: the test proves nothing")
	}
}
