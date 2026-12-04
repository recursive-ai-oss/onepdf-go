package cff

import (
	"math"
	"os"
	"testing"
)

// cffTable returns the CFF table of the OpenType test font.
func cffTable(t testing.TB) []byte {
	t.Helper()
	d, err := os.ReadFile("../../testdata/fonts/kit-cff.otf")
	if err != nil {
		t.Skip(err)
	}
	n := int(d[4])<<8 | int(d[5])
	for i := 0; i < n; i++ {
		e := 12 + i*16
		if string(d[e:e+4]) == "CFF " {
			off := int(d[e+8])<<24 | int(d[e+9])<<16 | int(d[e+10])<<8 | int(d[e+11])
			ln := int(d[e+12])<<24 | int(d[e+13])<<16 | int(d[e+14])<<8 | int(d[e+15])
			return d[off : off+ln]
		}
	}
	t.Skip("no CFF table")
	return nil
}

func TestParseKitFont(t *testing.T) {
	f, err := Parse(cffTable(t))
	if err != nil {
		t.Fatal(err)
	}
	if f.NumGlyphs < 2 {
		t.Fatalf("glyphs %d", f.NumGlyphs)
	}
	drawn := 0
	for i := 0; i < f.NumGlyphs; i++ {
		g, err := f.Outline(i)
		if err != nil {
			t.Fatal(err)
		}
		if !g.Path.Empty() {
			drawn++
		}
		if g.Width < 0 || math.IsNaN(g.Width) {
			t.Errorf("glyph %d width %v", i, g.Width)
		}
	}
	if drawn == 0 {
		t.Error("no glyph has an outline")
	}
	if _, err := f.Outline(f.NumGlyphs); err == nil {
		t.Error("glyph past the end accepted")
	}
}

func TestDictReal(t *testing.T) {
	// 30 e2 0a 5f: 2 . 5 e? nibble stream "-2.25" = e 2 a 2 5 f
	d, err := parseDict([]byte{30, 0xe2, 0xa2, 0x5f, 15})
	if err != nil || len(d[15]) != 1 || math.Abs(d[15][0]+2.25) > 1e-12 {
		t.Fatalf("%v %v", d, err)
	}
}

func FuzzParse(f *testing.F) {
	if d := cffTable(f); d != nil {
		f.Add(d)
		f.Add(d[:len(d)/2])
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		font, err := Parse(data)
		if err != nil {
			return
		}
		for g := 0; g < font.NumGlyphs && g < 64; g++ {
			font.Outline(g)
			font.GlyphName(g)
		}
		font.GIDByCID(1)
		font.CodeToGID(65)
	})
}

// TestParseNegativeROSString: the ROS operands come from the file, so a negative string id
// must not index the standard strings.
func TestParseNegativeROSString(t *testing.T) {
	data := []byte("\x010\x040\x00\x01\x01\x01\v0000000000\x00\x01\x01\x01\"000\f\x1e0000000000\x12\xd3\x11000000000000000\x00\x00\x00\x0000000000000\x00\a\x010000000000000000000000000000000000000000000000000000000")
	for i := 0; i < 2; i++ {
		Parse(data) // must not panic
	}
	f := &Font{}
	if f.sidString(-1) != "" {
		t.Fatal("negative sid")
	}
}
