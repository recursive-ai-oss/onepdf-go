package onepdf

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"testing"

	"recursiveai.org/go/onepdf/device"
)

// fontDoc builds a one-page file whose resources hold font F1 given by body
// (object 5) and the extra stream objects (numbers 6 onward).
func fontDoc(body string, streams ...[]byte) *Document {
	b := newPDF("1.7")
	offs := map[int]int{0: 0}
	offs[1] = b.obj(1, 0, "<</Type /Catalog/Pages 2 0 R>>")
	offs[2] = b.obj(2, 0, "<</Type /Pages/Kids [3 0 R]/Count 1>>")
	offs[3] = b.obj(3, 0, "<</Type /Page/Parent 2 0 R/MediaBox [0 0 200 200]/Resources <</Font <</F1 5 0 R>>>>/Contents 4 0 R>>")
	offs[4] = b.stream(4, "", []byte("BT ET"))
	offs[5] = b.obj(5, 0, body)
	for i, s := range streams {
		offs[6+i] = b.stream(6+i, "", s)
	}
	b.table(offs, fmt.Sprintf("/Size %d/Root 1 0 R", 6+len(streams)))
	d, err := OpenBytes(b.bytes())
	if err != nil {
		panic(err)
	}
	return d
}

func loadF1(t testing.TB, d *Document) textFont {
	t.Helper()
	f, err := loadTextFont(d, d.Catalog().Dict("Pages").Array("Kids").Get(0).(*Dict).Dict("Resources").Dict("Font").Dict("F1"))
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func testFont(t testing.TB, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata/fonts", name))
	if err != nil {
		t.Skip(err)
	}
	return b
}

func TestStandard14Widths(t *testing.T) {
	d := fontDoc("<</Type /Font/Subtype /Type1/BaseFont /Helvetica>>")
	f := loadF1(t, d)
	for code, want := range map[uint32]float64{'A': 0.667, 'i': 0.222, ' ': 0.278} {
		if w, _ := f.advance(code); math.Abs(w-want) > 1e-9 {
			t.Errorf("Helvetica %q: %v, want %v", rune(code), w, want)
		}
		if g := f.glyph(code); g.Width != want || g.Unicode != string(rune(code)) {
			t.Errorf("glyph %q: %+v", rune(code), g)
		}
	}
	// An alias and a style suffix name the same face.
	d = fontDoc("<</Type /Font/Subtype /TrueType/BaseFont /ABCDEF+Arial-BoldMT/Encoding /WinAnsiEncoding>>")
	if w, _ := loadF1(t, d).advance('A'); math.Abs(w-0.722) > 1e-9 {
		t.Errorf("Arial Bold A: %v", w)
	}
	// /Widths win over the metrics; codes outside them take /MissingWidth.
	d = fontDoc("<</Type /Font/Subtype /Type1/BaseFont /Helvetica/FirstChar 65/Widths [500 510]/FontDescriptor <</Type /FontDescriptor/MissingWidth 123>>>>")
	f = loadF1(t, d)
	for code, want := range map[uint32]float64{65: 0.5, 66: 0.51, 67: 0.123} {
		if w, _ := f.advance(code); math.Abs(w-want) > 1e-9 {
			t.Errorf("code %d: %v, want %v", code, w, want)
		}
	}
}

func TestDifferencesAndNames(t *testing.T) {
	d := fontDoc("<</Type /Font/Subtype /Type1/BaseFont /Times-Roman/Encoding <</BaseEncoding /WinAnsiEncoding/Differences [65 /Euro /uni0416 /a1]>>>>")
	f := loadF1(t, d)
	for code, want := range map[uint32]string{65: "€", 66: "Ж", 67: "✁", 68: "D", 0x93: "“"} {
		if got := f.glyph(code).Unicode; got != want {
			t.Errorf("code %d: %q, want %q", code, got, want)
		}
	}
}

func TestToUnicodeWins(t *testing.T) {
	tu := []byte("1 begincodespacerange <00> <FF> endcodespacerange 1 beginbfchar <41> <0058> endbfchar")
	d := fontDoc("<</Type /Font/Subtype /Type1/BaseFont /Helvetica/ToUnicode 6 0 R>>", tu)
	f := loadF1(t, d)
	if got := f.glyph('A').Unicode; got != "X" {
		t.Errorf("A: %q", got)
	}
	if got := f.glyph('B').Unicode; got != "B" {
		t.Errorf("B: %q", got)
	}
}

func TestType3Seam(t *testing.T) {
	d := fontDoc("<</Type /Font/Subtype /Type3/FontBBox [0 0 1000 1000]/FontMatrix [0.002 0 0 0.002 0 0]/CharProcs <</sq 6 0 R>>/Encoding <</Type /Encoding/Differences [65 /sq]>>/FirstChar 65/LastChar 65/Widths [500]/Resources <<>>>>", []byte("500 0 d0 0 0 500 500 re f"))
	f := loadF1(t, d)
	proc, m, res, ok := f.type3(65)
	if !ok || proc == nil || res == nil || m.A != 0.002 {
		t.Fatalf("type3: %v %v %v %v", proc, m, res, ok)
	}
	if w, _ := f.advance(65); math.Abs(w-1) > 1e-9 { // 500 * 0.002
		t.Errorf("advance %v", w)
	}
	if _, _, _, ok := f.type3(66); ok {
		t.Error("a code with no procedure has one")
	}
}

func TestCIDFontCodes(t *testing.T) {
	d := fontDoc("<</Type /Font/Subtype /Type0/BaseFont /X/Encoding /Identity-V/DescendantFonts [<</Type /Font/Subtype /CIDFontType2/BaseFont /X/DW 800/W [1 [500 600] 5 6 700]/DW2 [900 -1100]/W2 [2 [-500 250 880]]/CIDSystemInfo <</Registry (Adobe)/Ordering (Identity)/Supplement 0>>>>]>>")
	f := loadF1(t, d)
	if !f.vertical() {
		t.Fatal("Identity-V is not vertical")
	}
	code, n := f.nextCode([]byte{0, 1, 0, 2})
	if code != 1 || n != 2 {
		t.Fatalf("code %d n %d", code, n)
	}
	for _, c := range []struct {
		code           uint32
		w0, w1, vx, vy float64
	}{
		{1, 0.5, -1.1, 0.25, 0.9},
		{2, 0.6, -0.5, 0.25, 0.88},
		{5, 0.7, -1.1, 0.35, 0.9},
		{9, 0.8, -1.1, 0.4, 0.9},
	} {
		w0, w1 := f.advance(c.code)
		vx, vy := f.verticalOrigin(c.code)
		if math.Abs(w0-c.w0) > 1e-9 || math.Abs(w1-c.w1) > 1e-9 || math.Abs(vx-c.vx) > 1e-9 || math.Abs(vy-c.vy) > 1e-9 {
			t.Errorf("cid %d: %v %v %v %v, want %+v", c.code, w0, w1, vx, vy, c)
		}
	}
}

func TestPredefinedCMapFont(t *testing.T) {
	d := fontDoc("<</Type /Font/Subtype /Type0/BaseFont /X/Encoding /90ms-RKSJ-H/DescendantFonts [<</Type /Font/Subtype /CIDFontType0/BaseFont /X/CIDSystemInfo <</Registry (Adobe)/Ordering (Japan1)/Supplement 2>>>>]>>")
	f := loadF1(t, d)
	code, n := f.nextCode([]byte{0x82, 0xA0, 'A'})
	if code != 0x82A0 || n != 2 {
		t.Fatalf("code %x n %d", code, n)
	}
	// Hiragana A: CID 843 of Adobe-Japan1, which the collection's table maps to U+3042.
	if g := f.glyph(code); g.Unicode != "あ" || g.Width != 1 {
		t.Errorf("%+v", g)
	}
	if code, n = f.nextCode([]byte{'A'}); n != 1 || f.glyph(code).Unicode != "A" {
		t.Errorf("single byte code %d n %d: %+v", code, n, f.glyph(code))
	}
}

func TestEmbeddedTrueTypeWithoutEncoding(t *testing.T) {
	ttf := testFont(t, "kit-tt.ttf")
	d := fontDoc("<</Type /Font/Subtype /TrueType/BaseFont /T/FirstChar 65/Widths [610 700 800]/FontDescriptor <</Type /FontDescriptor/Flags 32/FontFile2 6 0 R>>/Encoding /WinAnsiEncoding>>", ttf)
	f := loadF1(t, d)
	g := f.glyph('A')
	if !g.HasGID || g.GID == 0 || g.Outline == nil || g.Unicode != "A" || g.Width != 0.61 {
		t.Errorf("A: %+v", g)
	}
	if g := f.glyph('Z'); g.HasGID && g.GID != 0 {
		t.Errorf("Z has glyph %d", g.GID)
	}
}

type memProvider struct{ prog []byte }

func (p memProvider) FindFont(r FontRequest) (*Substitute, bool) {
	if r.Standard14 == "Helvetica" {
		return &Substitute{Name: "mem", Data: p.prog}, true
	}
	return nil, false
}

// A provider's stand-in gives a non-embedded font outlines scaled to its widths.
func TestFontProvider(t *testing.T) {
	ttf := testFont(t, "kit-tt.ttf")
	d := fontDoc("<</Type /Font/Subtype /Type1/BaseFont /Helvetica/FirstChar 65/Widths [1220]/Encoding /WinAnsiEncoding>>")
	before := loadF1(t, d).glyph('A')
	if before.Outline != nil {
		t.Fatal("outline without a provider")
	}
	providerMu.Lock()
	saved := providers
	providers = nil
	providerMu.Unlock()
	defer func() { providerMu.Lock(); providers = saved; providerMu.Unlock() }()
	RegisterFontProvider(memProvider{ttf})
	g := loadF1(t, d).glyph('A')
	if g.Outline == nil || g.Width != 1.22 {
		t.Fatalf("%+v", g)
	}
	// The kit font's A is 0.61 wide: twice that width doubles the outline.
	maxX := 0.0
	for _, p := range g.Outline.Points {
		maxX = math.Max(maxX, p.X)
	}
	if maxX < 0.9 {
		t.Errorf("outline not scaled to the width: right edge %v", maxX)
	}
}

func TestStandard14Names(t *testing.T) {
	for in, want := range map[string]string{
		"Helvetica": "Helvetica", "Arial": "Helvetica", "Arial,BoldItalic": "Helvetica-BoldOblique",
		"ABCDEF+TimesNewRomanPS-BoldMT": "Times-Bold", "TimesNewRoman": "Times-Roman", "CourierNew,Italic": "Courier-Oblique",
		"Symbol": "Symbol", "ZapfDingbats": "ZapfDingbats", "ArialNarrow": "", "Verdana": "", "": "",
	} {
		if got := standard14Name(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func FuzzLoadFont(f *testing.F) {
	f.Add(uint8(0), testFontSeed("kit-tt.ttf"), []byte("1 begincodespacerange <00> <FF> endcodespacerange 1 beginbfchar <41> <0058> endbfchar"))
	f.Add(uint8(1), testFontSeed("kit-cff.otf"), []byte(""))
	f.Add(uint8(2), testFontSeed("kit-type1.pfa"), []byte(""))
	f.Add(uint8(3), testFontSeed("kit-tricky-mingliu.ttf"), []byte("1 begincidrange <0000> <ffff> 0 endcidrange"))
	f.Fuzz(func(t *testing.T, mode uint8, prog, aux []byte) {
		var d *Document
		switch mode % 4 {
		case 0:
			d = fontDoc("<</Type /Font/Subtype /TrueType/BaseFont /T/FontDescriptor <</Type /FontDescriptor/Flags 4/FontFile2 6 0 R>>/ToUnicode 7 0 R>>", prog, aux)
		case 1:
			d = fontDoc("<</Type /Font/Subtype /Type1/BaseFont /T/FontDescriptor <</Type /FontDescriptor/FontFile3 6 0 R>>/ToUnicode 7 0 R/Encoding <</Differences [1 /A /uni0042]>>>>", prog, aux)
		case 2:
			d = fontDoc("<</Type /Font/Subtype /Type1/BaseFont /T/FontDescriptor <</Type /FontDescriptor/FontFile 6 0 R>>/ToUnicode 7 0 R>>", prog, aux)
		default:
			d = fontDoc("<</Type /Font/Subtype /Type0/BaseFont /T/Encoding 7 0 R/DescendantFonts [<</Type /Font/Subtype /CIDFontType2/BaseFont /T/CIDToGIDMap 7 0 R/FontDescriptor <</Type /FontDescriptor/FontFile2 6 0 R>>>>]>>", prog, aux)
		}
		fd := d.Catalog().Dict("Pages").Array("Kids").Get(0).(*Dict).Dict("Resources").Dict("Font").Dict("F1")
		tf, err := loadTextFont(d, fd)
		if err != nil {
			return
		}
		s := append([]byte{0, 1, 0, 2, 'A', 0x82, 0xA0}, aux...)
		for i := 0; i < 16 && len(s) > 0; i++ {
			code, n := tf.nextCode(s)
			if n < 1 || n > len(s) {
				t.Fatalf("nextCode consumed %d of %d", n, len(s))
			}
			g1 := tf.glyph(code)
			tf.advance(code)
			tf.verticalOrigin(code)
			tf.type3(code)
			g2 := tf.glyph(code)
			if g1.GID != g2.GID || g1.Unicode != g2.Unicode || g1.Width != g2.Width {
				t.Fatal("glyph changes between calls")
			}
			s = s[n:]
		}
	})
}

func testFontSeed(name string) []byte {
	b, _ := os.ReadFile(filepath.Join("testdata/fonts", name))
	return b
}

var _ = device.Identity

// First use of a font: build it from its dictionary and read one glyph.
func BenchmarkLoadFontFirstGlyph(b *testing.B) {
	ttf := testFont(b, "kit-tt.ttf")
	d := fontDoc("<</Type /Font/Subtype /TrueType/BaseFont /T/FirstChar 65/Widths [610 700 800]/FontDescriptor <</Type /FontDescriptor/Flags 32/FontFile2 6 0 R>>/Encoding /WinAnsiEncoding>>", ttf)
	if g := loadF1(b, d).glyph('A'); g.Outline == nil {
		b.Fatal("no outline")
	}
	b.ReportAllocs()
	for b.Loop() {
		loadF1(b, d).glyph('A')
	}
}
