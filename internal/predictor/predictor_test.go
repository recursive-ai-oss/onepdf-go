package predictor

import (
	"bytes"
	"math/rand"
	"testing"
)

// pngEncode is a reference encoder written from the PNG filter definitions, used to check Decode.
func pngEncode(raw []byte, p Params, tags []byte) []byte {
	rb, _ := p.rowBytes()
	bpp := (p.Colors*p.BPC + 7) / 8
	var out []byte
	rows := len(raw) / rb
	for r := 0; r < rows; r++ {
		row := raw[r*rb : (r+1)*rb]
		var up []byte
		if r > 0 {
			up = raw[(r-1)*rb : r*rb]
		}
		tag := tags[r%len(tags)]
		out = append(out, tag)
		for i := range row {
			var a, b, c int
			if i >= bpp {
				a = int(row[i-bpp])
				if up != nil {
					c = int(up[i-bpp])
				}
			}
			if up != nil {
				b = int(up[i])
			}
			var pred int
			switch tag {
			case 1:
				pred = a
			case 2:
				pred = b
			case 3:
				pred = (a + b) / 2
			case 4:
				pred = int(paeth(a, b, c))
			}
			out = append(out, row[i]-byte(pred))
		}
	}
	return out
}

func TestPNGRoundTrip(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	for _, p := range []Params{
		{15, 1, 8, 7}, {15, 3, 8, 11}, {15, 4, 8, 5}, {15, 1, 1, 33}, {15, 3, 16, 4}, {12, 1, 8, 1}, {10, 1, 4, 9},
	} {
		rb, _ := p.rowBytes()
		raw := make([]byte, rb*9)
		r.Read(raw)
		enc := pngEncode(raw, p, []byte{0, 1, 2, 3, 4, 4, 3, 2, 1})
		got, err := Decode(append([]byte(nil), enc...), p)
		if err != nil || !bytes.Equal(got, raw) {
			t.Fatalf("%+v: err=%v equal=%v", p, err, bytes.Equal(got, raw))
		}
	}
}

func TestTIFF(t *testing.T) {
	// Eight-bit RGB: each component adds the one three bytes before it.
	got, err := Decode([]byte{1, 2, 3, 1, 1, 1, 1, 1, 1}, Params{2, 3, 8, 3})
	want := []byte{1, 2, 3, 2, 3, 4, 3, 4, 5}
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("8-bit: %v %v", got, err)
	}
	// One bit per pixel: running exclusive-or of the bits.
	got, _ = Decode([]byte{0b10110000}, Params{2, 1, 1, 8})
	if got[0] != 0b11011111 {
		t.Fatalf("1-bit: %08b", got[0])
	}
	got, _ = Decode([]byte{0x00, 0x01, 0x00, 0xFF}, Params{2, 1, 16, 2})
	if !bytes.Equal(got, []byte{0, 1, 1, 0}) {
		t.Fatalf("16-bit: %v", got)
	}
}

func TestPartialAndBadParams(t *testing.T) {
	got, err := Decode([]byte{2, 1, 2, 3, 2, 1}, Params{12, 1, 8, 3})
	if err != nil || !bytes.Equal(got, []byte{1, 2, 3, 2}) {
		t.Fatalf("partial row: %v %v", got, err)
	}
	for _, p := range []Params{{12, 0, 8, 1}, {12, 1, 3, 1}, {12, 1, 8, 0}, {12, 1 << 20, 16, 1 << 27}, {7, 1, 8, 1}} {
		if _, err := Decode([]byte{0, 0}, p); err == nil {
			t.Errorf("%+v: no error", p)
		}
	}
}

func FuzzDecode(f *testing.F) {
	f.Add([]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12}, uint8(15), uint8(3), uint8(8), uint16(2))
	f.Add([]byte{1, 2, 3, 4, 5, 6}, uint8(2), uint8(1), uint8(4), uint16(5))
	f.Fuzz(func(t *testing.T, data []byte, pred, colors, bpc uint8, cols uint16) {
		p := Params{int(pred) % 20, int(colors), int(bpc), int(cols)}
		a, ea := Decode(append([]byte(nil), data...), p)
		b, eb := Decode(append([]byte(nil), data...), p)
		if !bytes.Equal(a, b) || (ea == nil) != (eb == nil) {
			t.Fatal("not deterministic")
		}
		if ea == nil && len(a) > len(data) {
			t.Fatalf("output %d longer than input %d", len(a), len(data))
		}
	})
}
