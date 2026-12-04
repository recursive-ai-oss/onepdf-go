package textlayout

import (
	"encoding/binary"
	"fmt"
	"math"
	"testing"
)

// glyphsFromBytes builds a page of glyphs from fuzz data: 12 bytes per glyph
// give a position, a size, a direction, a rune and some flags.
func glyphsFromBytes(data []byte) ([]Glyph, *Side) {
	texts := []string{"a", "b", " ", "x", "\u05d0", "\u05d1", "1", "(", ")", "\u0627", "\u0640", "\u200d", "\u202e", "\ufb01", "\u65e5", "\u2f00", "", "-", "\u00ad", "\ufffd"}
	var gs []Glyph
	side := &Side{}
	for len(data) >= 12 && len(gs) < 4096 {
		b := data[:12]
		data = data[12:]
		x := float64(binary.LittleEndian.Uint16(b[0:2])) / 100
		y := float64(binary.LittleEndian.Uint16(b[2:4])) / 100
		size := float64(b[4]%40) + 0.5
		ang := float64(b[5]) * math.Pi / 128
		cs, sn := math.Cos(ang), math.Sin(ang)
		if b[5]%4 != 0 {
			cs, sn = float64(int(b[5]%3)-1), 0 // mostly axis aligned
			if cs == 0 {
				sn = 1
			}
		}
		g := Glyph{
			Text: texts[int(b[6])%len(texts)], M: [6]float64{size * cs, size * sn, -size * sn, size * cs, x, y},
			Advance: float64(b[7]) / 128, Vertical: b[8]&1 == 1, RenderMode: int8(b[8] >> 1 & 7), Invisible: b[8]&16 != 0,
			Clipped: b[8]&32 != 0, Color: -1, MCID: int32(b[9]%8) - 1, FontID: int32(b[10] % 4),
		}
		if b[11]&1 == 1 {
			g.Span = int32(b[11]>>1)%3 + 1
			if b[11]&16 != 0 {
				side.Actuals = append(side.Actuals, texts[int(b[11])%len(texts)])
				g.Actual = int32(len(side.Actuals))
			}
		}
		gs = append(gs, g)
	}
	return gs, side
}

func checkPage(t testing.TB, p *Page) {
	n := len(p.Glyphs)
	seen := make(map[int]bool, n)
	for _, b := range p.Blocks {
		if len(b.Lines) == 0 {
			t.Fatal("empty block")
		}
		for _, l := range b.Lines {
			if len(l.Words) == 0 || len(l.Cells) == 0 || l.Cells[0] != 0 {
				t.Fatalf("line %+v", l)
			}
			for _, c := range l.Cells {
				if c < 0 || c >= len(l.Words) {
					t.Fatalf("cell %d of %d words", c, len(l.Words))
				}
			}
			for _, w := range l.Words {
				for _, g := range w.Glyphs {
					if g < 0 || g >= n {
						t.Fatalf("glyph index %d of %d", g, n)
					}
					if seen[g] {
						t.Fatalf("glyph %d in two words", g)
					}
					seen[g] = true
				}
			}
		}
	}
}

func FuzzAnalyze(f *testing.F) {
	f.Add([]byte{})
	var seed []byte
	for i := 0; i < 40; i++ {
		seed = append(seed, byte(i*10), 0, byte(i), 1, 12, 0, byte(i%3), 64, 0, 0, 0, 0)
	}
	f.Add(seed)
	f.Fuzz(func(t *testing.T, data []byte) {
		gs, side := glyphsFromBytes(data)
		o := DefaultOptions()
		if len(data) > 0 {
			o.CollapseDuplicates = data[0]&1 == 0
			o.JoinHyphenatedWords = data[0]&2 != 0
			o.RemoveBidiControls = data[0]&4 != 0
			o.IncludeClippedAndOffPage = data[0]&8 != 0
			o.UseStructureTree = data[0]&16 != 0
		}
		in := Input{Width: 600, Height: 800, Glyphs: gs, Side: side}
		if o.UseStructureTree {
			in.Tree = &TreeInfo{Group: map[int]int{0: 0, 1: 1, 2: 0}}
		}
		a := Analyze(in, o)
		checkPage(t, a)
		b := Analyze(in, o)
		if fmt.Sprint(a.Blocks) != fmt.Sprint(b.Blocks) || a.Content != b.Content || a.Layout != b.Layout {
			t.Fatal("not deterministic")
		}
		_ = ReadingText(a.Blocks, &o)
		FlagHeadersAndFooters([]*Page{a, b})
	})
}

func TestBidiResolveRandomized(t *testing.T) {
	// A smoke check that bidi never panics or loops on odd mixes of classes.
	alphabet := []rune("ab \u05d0\u05d11(){}[]\u0627\u0660\u202a\u202b\u202c\u202d\u202e\u2066\u2067\u2068\u2069\u200f\u200e\t\n.,+-%$")
	seed := uint32(1)
	for n := 0; n < 3000; n++ {
		l := int(seed%40) + 1
		rs := make([]rune, l)
		for i := range rs {
			seed = seed*1664525 + 1013904223
			rs[i] = alphabet[int(seed>>16)%len(alphabet)]
		}
		for _, dir := range []int{bidiLTR, bidiRTL, bidiAuto} {
			lv, _ := bidiResolve(rs, dir)
			if len(lv) != len(rs) {
				t.Fatal("levels length")
			}
			o := bidiVisualOrder(lv)
			if len(o) != len(rs) {
				t.Fatal("order length")
			}
		}
	}
}
