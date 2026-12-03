package layout

import (
	"errors"
	"strings"
	"testing"
)

func rowString(s *Symbol) string {
	var b strings.Builder
	for _, d := range s.Modules[0] {
		if d {
			b.WriteByte('1')
		} else {
			b.WriteByte('0')
		}
	}
	return b.String()
}

func TestBarcodeTables(t *testing.T) {
	// Every Code 128 pattern is 11 modules wide (13 for the stop).
	for i, w := range code128Widths {
		n := 0
		for _, c := range w {
			n += int(c - '0')
		}
		want := 11
		if i == 106 {
			want = 13
		}
		if n != want {
			t.Errorf("code 128 pattern %d is %d modules wide", i, n)
		}
	}
	// Every Code 39 pattern has three wide elements out of nine.
	for i, p := range code39Pat {
		if strings.Count(p, "w") != 3 || len(p) != 9 {
			t.Errorf("code 39 pattern %d (%q) is %q", i, string(code39Chars[i]), p)
		}
	}
	// QR capacity: version 1 holds 26 codewords, version 40 holds 3706.
	if qrRawModules(1)/8 != 26 || qrRawModules(40)/8 != 3706 {
		t.Errorf("raw codewords %d %d", qrRawModules(1)/8, qrRawModules(40)/8)
	}
	// Data codewords of known versions (ISO/IEC 18004 table 7).
	for _, c := range []struct{ ver, li, want int }{{1, 0, 19}, {1, 3, 9}, {40, 0, 2956}, {40, 3, 1276}, {10, 1, 216}} {
		if got := qrDataCodewords(c.ver, c.li); got != c.want {
			t.Errorf("version %d level %d: %d data codewords, want %d", c.ver, c.li, got, c.want)
		}
	}
}

func TestEAN13Pattern(t *testing.T) {
	s, err := EncodeBarcode(EAN13, "400638133393", 0)
	if err != nil {
		t.Fatal(err)
	}
	got := rowString(s)
	if len(got) != 95 || !strings.HasPrefix(got, "101") || !strings.HasSuffix(got, "101") || got[45:50] != "01010" {
		t.Errorf("EAN-13 layout %s", got)
	}
	// The first digit 4 selects parity LGLLGG: the first left digit 0 is L.
	if got[3:10] != "0001101" {
		t.Errorf("first left digit %s", got[3:10])
	}
	if s.Text != "4006381333931" {
		t.Errorf("text %q", s.Text)
	}
	// UPC-A is EAN-13 with a leading zero.
	u, err := EncodeBarcode(UPCA, "03600029145", 0)
	if err != nil || u.Text != "036000291452" {
		t.Errorf("UPC-A %v %q", err, u.Text)
	}
}

func TestBarcodeErrors(t *testing.T) {
	for _, c := range []struct {
		sym Symbology
		v   string
	}{
		{EAN13, "12345"}, {EAN13, "4006381333932"}, {EAN13, "40063813339x"}, {EAN8, "123"}, {UPCA, "1"},
		{Code39, "abc"}, {Code39, "A*B"}, {Code39, ""}, {Code128, "h\u00e9"}, {Code128, ""},
		{GS1128, "0109501101530003"}, {GS1128, "(01)123"}, {GS1128, "(01)"}, {QRCode, strings.Repeat("x", 3000)}, {Symbology(99), "x"},
	} {
		_, err := EncodeBarcode(c.sym, c.v, QRHigh)
		if !errors.Is(err, ErrBarcode) || !errors.Is(err, ErrInvalid) {
			t.Errorf("%d %q: %v", c.sym, c.v, err)
		}
	}
}

func TestQRStructure(t *testing.T) {
	s, err := EncodeBarcode(QRCode, "HELLO WORLD", QRQuartile)
	if err != nil {
		t.Fatal(err)
	}
	m := s.Modules
	if len(m) != 21 || len(m[0]) != 21 {
		t.Fatalf("size %d", len(m))
	}
	// Finder patterns in three corners and the always-dark module.
	for _, o := range [][2]int{{0, 0}, {14, 0}, {0, 14}} {
		for y := 0; y < 7; y++ {
			for x := 0; x < 7; x++ {
				d := max(absInt(x-3), absInt(y-3))
				if m[o[1]+y][o[0]+x] != (d != 2) {
					t.Fatalf("finder at %v broken at %d,%d", o, x, y)
				}
			}
		}
	}
	if !m[13][8] {
		t.Error("dark module missing")
	}
	s2, _ := EncodeBarcode(QRCode, "HELLO WORLD", QRQuartile)
	for y := range m {
		for x := range m[y] {
			if m[y][x] != s2.Modules[y][x] {
				t.Fatal("not deterministic")
			}
		}
	}
}

func TestBarcodeElement(t *testing.T) {
	ctx := newCtx(t, monoFonts(t))
	ctx.Engine.Defaults = monoStyle(10)
	b := &Barcode{Symbology: EAN13, Value: "400638133393", ModuleSize: 1, Height: 30, HumanReadable: true, Alt: "EAN"}
	r := b.Layout(ctx, Constraint{W: 300, H: 200})
	if r.Status != Complete || !approx(r.W, 95+11+7) || r.H < 30+9 {
		t.Fatalf("EAN: %v %v x %v", r.Status, r.W, r.H)
	}
	rec := &recorder{}
	r.Node.Draw(rec, &DrawState{}, 0, 0)
	if len(rec.rects) < 20 || len(rec.runs) != 3 || rec.runs[0].Text+rec.runs[1].Text+rec.runs[2].Text != "4006381333931" {
		t.Errorf("drawn %d bars, runs %d", len(rec.rects), len(rec.runs))
	}
	q := &Barcode{Symbology: QRCode, Value: "x", Alt: "link"}
	r = q.Layout(ctx, Constraint{W: 300, H: 200})
	if !approx(r.W, (21+8)*2) || !approx(r.H, (21+8)*2) {
		t.Errorf("QR size %v x %v", r.W, r.H)
	}
	if r := (&Barcode{Symbology: QRCode, Value: "x", Alt: "a"}).Layout(ctx, Constraint{W: 20, H: 200}); r.Status != Complete || r.W > 20+1e-6 {
		t.Errorf("shrunk to fit: %v %v", r.Status, r.W)
	}
	if r := (&Barcode{Symbology: EAN13, Value: "1"}).Layout(newCtx(t, monoFonts(t)), Constraint{W: 300, H: 200}); r.Status != NoFit {
		t.Errorf("bad value laid out")
	}
}

func FuzzBarcode(f *testing.F) {
	f.Add(uint8(0), "HELLO", uint8(1))
	f.Add(uint8(2), "(01)09501101530003(17)140704", uint8(0))
	f.Add(uint8(1), "a12345\x01", uint8(0))
	f.Fuzz(func(t *testing.T, sym uint8, v string, lvl uint8) {
		s, err := EncodeBarcode(Symbology(sym%8), v, QRLevel(lvl%4))
		if err != nil {
			return
		}
		if len(s.Modules) == 0 || s.Width() == 0 {
			t.Fatal("empty symbol")
		}
		s2, _ := EncodeBarcode(Symbology(sym%8), v, QRLevel(lvl%4))
		if len(s2.Modules) != len(s.Modules) {
			t.Fatal("not deterministic")
		}
	})
}
