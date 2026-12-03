package type1

import (
	"math"
	"os"
	"strconv"
	"strings"
	"testing"
)

func readFont(t testing.TB) []byte {
	t.Helper()
	b, err := os.ReadFile("../../testdata/fonts/kit-type1.pfa")
	if err != nil {
		t.Skip(err)
	}
	return b
}

func TestParseKitFont(t *testing.T) {
	f, err := Parse(readFont(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(f.GlyphNames()) < 3 {
		t.Fatalf("glyphs %v", f.GlyphNames())
	}
	g, ok := f.Outline("A")
	if !ok || g.Path.Empty() {
		t.Fatal("no outline for A")
	}
	if math.Abs(g.Width-0.6) > 1e-9 {
		t.Errorf("width %v", g.Width)
	}
	if got := g.Path.Points[0]; math.Abs(got.X-0.05) > 1e-9 || got.Y != 0 {
		t.Errorf("first point %v", got)
	}
	if _, ok := f.Outline("nothere"); ok {
		t.Error("found a glyph that is not there")
	}
}

// encrypt is the Type 1 cipher (Type 1 Font Format 7.2), for building fonts in tests.
func encrypt(plain []byte, r uint16) []byte {
	out := make([]byte, len(plain))
	for i, p := range plain {
		c := p ^ byte(r>>8)
		out[i] = c
		r = (uint16(c)+r)*52845 + 22719
	}
	return out
}

func charstring(b ...byte) []byte {
	return encrypt(append([]byte{0, 0, 0, 0}, b...), 4330)
}

func buildFont(glyph, subr0 []byte) []byte {
	var priv strings.Builder
	priv.WriteString("dup /Private 8 dict dup begin /RD {string currentfile exch readstring pop} executeonly def /ND {noaccess def} executeonly def /NP {noaccess put} executeonly def\n")
	priv.WriteString("/Subrs 1 array\ndup 0 ")
	priv.WriteString(strconv.Itoa(len(subr0)) + " RD ")
	priv.Write(subr0)
	priv.WriteString(" NP\nND\n2 index /CharStrings 1 dict dup begin\n/A ")
	priv.WriteString(strconv.Itoa(len(glyph)) + " RD ")
	priv.Write(glyph)
	priv.WriteString(" ND\nend\nend\nreadonly put\nnoaccess put\ndup /FontName get exch definefont pop\nmark currentfile closefile\n")
	enc := encrypt(append([]byte{1, 2, 3, 4}, priv.String()...), 55665)
	head := "%!PS-AdobeFont-1.0: T 1\n/FontName /T def\n/FontMatrix [0.001 0 0 0.001 0 0] readonly def\n/Encoding StandardEncoding def\ncurrentdict end\ncurrentfile eexec\n"
	return append([]byte(head), enc...)
}

// A subroutine that calls itself must stop at the call depth bound.
func TestRecursiveSubr(t *testing.T) {
	// 139 = number 0; callsubr (10): subr 0 calls itself forever.
	subr := charstring(139, 10)
	glyph := charstring(139, 200, 13, 139, 10, 14) // hsbw, callsubr 0, endchar
	f, err := Parse(buildFont(glyph, subr))
	if err != nil {
		t.Fatal(err)
	}
	g, ok := f.Outline("A")
	if !ok {
		t.Fatal("glyph missing")
	}
	_ = g
}

func FuzzParse(f *testing.F) {
	if b, err := os.ReadFile("../../testdata/fonts/kit-type1.pfa"); err == nil {
		f.Add(b)
		f.Add(b[:len(b)/2])
	}
	f.Add(buildFont(charstring(139, 200, 13, 14), charstring(11)))
	f.Fuzz(func(t *testing.T, data []byte) {
		font, err := Parse(data)
		if err != nil {
			return
		}
		for i, n := range font.GlyphNames() {
			if i >= 64 {
				break
			}
			a, _ := font.Outline(n)
			b, _ := font.Outline(n)
			if a.Width != b.Width && !(math.IsNaN(a.Width) && math.IsNaN(b.Width)) {
				t.Fatal("not deterministic")
			}
		}
	})
}
