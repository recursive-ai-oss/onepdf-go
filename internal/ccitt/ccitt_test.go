package ccitt

import (
	"bytes"
	"errors"
	"math/rand"
	"testing"
)

// bitWriter and the encoder below follow T.4 and T.6 independently of the decoder.
type bitWriter struct {
	buf   []byte
	nbits int
}

func (w *bitWriter) put(bits uint16, n int) {
	for i := n - 1; i >= 0; i-- {
		if w.nbits&7 == 0 {
			w.buf = append(w.buf, 0)
		}
		if bits>>uint(i)&1 == 1 {
			w.buf[len(w.buf)-1] |= 0x80 >> uint(w.nbits&7)
		}
		w.nbits++
	}
}

func (w *bitWriter) align() {
	for w.nbits&7 != 0 {
		w.put(0, 1)
	}
}

func (w *bitWriter) run(black bool, n int) {
	codes := whiteCodes[:]
	if black {
		codes = blackCodes[:]
	}
	find := func(run int) code {
		for _, c := range codes {
			if int(c.run) == run {
				return c
			}
		}
		panic("no code")
	}
	for n >= 2560 {
		w.put(find(2560).bits, int(find(2560).n))
		n -= 2560
	}
	if n >= 64 {
		c := find(n / 64 * 64)
		w.put(c.bits, int(c.n))
		n %= 64
	}
	c := find(n)
	w.put(c.bits, int(c.n))
}

func (w *bitWriter) row1D(row []bool) {
	black := false
	for x := 0; x < len(row); {
		y := x
		for y < len(row) && row[y] == black {
			y++
		}
		w.run(black, y-x)
		x, black = y, !black
	}
}

func (w *bitWriter) row2D(row, ref []bool) {
	n := len(row)
	a0, black := -1, false
	for a0 < n {
		start := a0
		if start < 0 {
			start = 0
		}
		a1 := n
		for x := start; x < n; x++ {
			if x == a0 {
				continue
			}
			if row[x] != black { // a1: the next pixel of the other colour
				a1 = x
				break
			}
		}
		if a0 < 0 && row[0] != black {
			a1 = 0
		}
		isChange := func(r []bool, x int) bool {
			prev := false
			if x > 0 {
				prev = r[x-1]
			}
			return r[x] != prev
		}
		b1 := n
		for x := a0 + 1; x < n; x++ {
			if isChange(ref, x) && ref[x] != black {
				b1 = x
				break
			}
		}
		b2 := n
		for x := b1 + 1; x < n && b1 < n; x++ {
			if ref[x] != ref[b1] {
				b2 = x
				break
			}
		}
		switch d := a1 - b1; {
		case b2 < a1:
			w.put(0b0001, 4)
			a0 = b2
		case d >= -3 && d <= 3:
			vc := map[int][2]uint16{0: {1, 1}, 1: {0b011, 3}, 2: {0b000011, 6}, 3: {0b0000011, 7}, -1: {0b010, 3}, -2: {0b000010, 6}, -3: {0b0000010, 7}}[d]
			w.put(vc[0], int(vc[1]))
			a0, black = a1, !black
		default:
			a2 := n
			for x := a1 + 1; x < n && a1 < n; x++ {
				if row[x] != row[a1] {
					a2 = x
					break
				}
			}
			w.put(0b001, 3)
			w.run(black, a1-start)
			w.run(!black, a2-a1)
			a0 = a2
		}
	}
}

type encOpts struct {
	k            int
	eol, align   bool
	noEndOfBlock bool
}

const eolCode = 1

func encode(rows [][]bool, o encOpts) []byte {
	w := &bitWriter{}
	ref := make([]bool, len(rows[0]))
	for i, row := range rows {
		oneD := o.k == 0 || (o.k > 0 && i%o.k == 0)
		switch {
		case o.k < 0:
			if o.align {
				w.align()
			}
		case o.k > 0 || o.eol:
			if o.align && o.k == 0 {
				for (w.nbits+12)&7 != 0 {
					w.put(0, 1)
				}
			} else if o.align {
				w.align()
			}
			w.put(eolCode, 12)
			if o.k > 0 {
				if oneD {
					w.put(1, 1)
				} else {
					w.put(0, 1)
				}
			}
		case o.align:
			w.align()
		}
		if o.k < 0 || !oneD {
			w.row2D(row, ref)
		} else {
			w.row1D(row)
		}
		ref = row
	}
	if !o.noEndOfBlock {
		if o.k < 0 {
			if o.align {
				w.align()
			}
			w.put(eolCode, 12)
			w.put(eolCode, 12)
		} else {
			for i := 0; i < 6; i++ {
				if o.align && o.k == 0 {
					for (w.nbits+12)&7 != 0 {
						w.put(0, 1)
					}
				}
				w.put(eolCode, 12)
				if o.k > 0 {
					w.put(1, 1)
				}
			}
		}
	}
	return w.buf
}

func randomImage(r *rand.Rand, w, h int) [][]bool {
	rows := make([][]bool, h)
	cur := make([]bool, w)
	for y := range rows {
		next := append([]bool(nil), cur...)
		for e := r.Intn(6); e > 0; e-- {
			a := r.Intn(w)
			n := 1 + r.Intn(40)
			v := r.Intn(2) == 0
			for x := a; x < a+n && x < w; x++ {
				next[x] = v
			}
		}
		if r.Intn(10) == 0 {
			for x := range next {
				next[x] = r.Intn(3) == 0
			}
		}
		rows[y], cur = next, next
	}
	return rows
}

func pack(rows [][]bool, blackIs1 bool) []byte {
	var out []byte
	for _, row := range rows {
		b := make([]byte, (len(row)+7)/8)
		for i := range b {
			if !blackIs1 {
				b[i] = 0xFF
			}
		}
		for x, v := range row {
			if v {
				b[x>>3] ^= 0x80 >> uint(x&7)
			}
		}
		out = append(out, b...)
	}
	return out
}

func TestRoundTrip(t *testing.T) {
	r := rand.New(rand.NewSource(3))
	for _, cols := range []int{8, 63, 64, 100, 1728, 2600, 5200} {
		rows := randomImage(r, cols, 12)
		want := pack(rows, false)
		for _, o := range []encOpts{
			{k: -1}, {k: -1, align: true}, {k: -1, noEndOfBlock: true},
			{k: 0}, {k: 0, eol: true}, {k: 0, align: true}, {k: 0, eol: true, align: true}, {k: 0, noEndOfBlock: true},
			{k: 4}, {k: 2, align: true}, {k: 4, noEndOfBlock: true},
		} {
			data := encode(rows, o)
			p := Params{K: o.k, Columns: cols, EndOfLine: o.eol, EncodedByteAlign: o.align, NoEndOfBlock: o.noEndOfBlock}
			if o.noEndOfBlock {
				p.Rows = len(rows)
			}
			got, err := Decode(data, p, 0)
			if err != nil || !bytes.Equal(got, want) {
				t.Fatalf("cols %d opts %+v: err %v, %d bytes, want %d (equal %v)", cols, o, err, len(got), len(want), bytes.Equal(got, want))
			}
			// BlackIs1 inverts the output and nothing else.
			p.BlackIs1 = true
			got, err = Decode(data, p, 0)
			if err != nil || !bytes.Equal(got, pack(rows, true)) {
				t.Fatalf("cols %d opts %+v BlackIs1: %v", cols, o, err)
			}
		}
	}
}

func TestRowsLimitsOutput(t *testing.T) {
	rows := randomImage(rand.New(rand.NewSource(1)), 64, 10)
	data := encode(rows, encOpts{k: -1})
	got, err := Decode(data, Params{K: -1, Columns: 64, Rows: 4}, 0)
	if err != nil || !bytes.Equal(got, pack(rows[:4], false)) {
		t.Fatalf("rows: %v %d", err, len(got))
	}
}

func TestDamageKeepsEarlierRows(t *testing.T) {
	rows := randomImage(rand.New(rand.NewSource(2)), 64, 10)
	data := encode(rows, encOpts{k: -1})
	// 0000001111 (the uncompressed-mode extension) in place of the rest.
	w := &bitWriter{}
	ref := make([]bool, 64)
	for _, row := range rows[:3] {
		w.row2D(row, ref)
		ref = row
	}
	w.put(0b0000001111, 10)
	got, err := Decode(w.buf, Params{K: -1, Columns: 64}, 0)
	if !errors.Is(err, ErrFormat) || !bytes.Equal(got, pack(rows[:3], false)) {
		t.Fatalf("got %d bytes, %v", len(got), err)
	}
	_ = data
}

func TestDamagedRowSkippedInGroup3(t *testing.T) {
	rows := randomImage(rand.New(rand.NewSource(5)), 64, 6)
	w := &bitWriter{}
	for i, row := range rows {
		w.put(eolCode, 12)
		if i == 2 {
			w.put(0b0000000010, 10) // not a valid code
			w.put(0b11, 2)
			continue
		}
		w.row1D(row)
	}
	w.put(eolCode, 12)
	w.put(eolCode, 12)
	got, err := Decode(w.buf, Params{Columns: 64, EndOfLine: true, DamagedRowsBeforeError: 1}, 0)
	if err != nil || len(got) != 6*8 {
		t.Fatalf("tolerated: %d bytes, %v", len(got), err)
	}
	if !bytes.Equal(got[:16], pack(rows[:2], false)) || !bytes.Equal(got[24:], pack(rows[3:], false)) {
		t.Fatal("rows around the damaged one changed")
	}
	got, err = Decode(w.buf, Params{Columns: 64, EndOfLine: true}, 0)
	if !errors.Is(err, ErrFormat) || len(got) != 16 {
		t.Fatalf("not tolerated: %d bytes, %v", len(got), err)
	}
}

func TestOutputLimit(t *testing.T) {
	// One bit per row of 1<<20 columns: a small input that would expand hugely.
	data := bytes.Repeat([]byte{0xFF}, 1000)
	_, err := Decode(data, Params{K: -1, Columns: 1 << 20}, 4<<20)
	if !errors.Is(err, ErrLimit) {
		t.Fatalf("got %v", err)
	}
	if _, err = Decode(nil, Params{K: -1, Columns: 1 << 30}, 0); !errors.Is(err, ErrFormat) {
		t.Fatalf("huge columns: %v", err)
	}
}

func FuzzDecode(f *testing.F) {
	rows := randomImage(rand.New(rand.NewSource(9)), 100, 8)
	for i, o := range []encOpts{{k: -1}, {k: 0}, {k: 0, eol: true}, {k: 3}, {k: -1, align: true}} {
		f.Add(uint8(i), encode(rows, o))
	}
	f.Fuzz(func(t *testing.T, opts uint8, data []byte) {
		ks := []int{-1, 0, 0, 3, -1, 1, 2, -2}
		p := Params{K: ks[opts&7], Columns: 64 + int(opts>>3&3)*37, EndOfLine: opts&0x20 != 0, EncodedByteAlign: opts&0x40 != 0,
			NoEndOfBlock: opts&0x80 != 0, DamagedRowsBeforeError: int(opts>>5) & 3}
		a, errA := Decode(data, p, 1<<20)
		b, errB := Decode(data, p, 1<<20)
		if !bytes.Equal(a, b) || (errA == nil) != (errB == nil) {
			t.Fatal("not deterministic")
		}
		if len(a) > 1<<20 {
			t.Fatalf("output %d beyond the limit", len(a))
		}
	})
}

func BenchmarkDecodeG4(b *testing.B) {
	rows := randomImage(rand.New(rand.NewSource(1)), 2480, 3508)
	data := encode(rows, encOpts{k: -1})
	want := pack(rows, false)
	got, err := Decode(data, Params{K: -1, Columns: 2480}, 0)
	if err != nil || !bytes.Equal(got, want) {
		b.Fatal("round trip failed before timing")
	}
	b.SetBytes(int64(len(want)))
	b.ReportAllocs()
	for b.Loop() {
		Decode(data, Params{K: -1, Columns: 2480}, 0)
	}
}
