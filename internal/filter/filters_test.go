package filter

import (
	"bytes"
	"errors"
	"math/rand"
	"testing"
)

func TestASCIIHex(t *testing.T) {
	got, err := Decode("ASCIIHexDecode", []byte("48 65\n6c6C 6f7>ignored"), nil, Limits{})
	if err != nil || string(got) != "Hellop" {
		t.Fatalf("got %q, %v", got, err)
	}
	if got, _ := Decode("AHx", []byte("7"), nil, Limits{}); !bytes.Equal(got, []byte{0x70}) {
		t.Fatalf("odd digit: %x", got)
	}
	got, err = Decode("ASCIIHexDecode", []byte("4142zz43"), nil, Limits{})
	if !errors.Is(err, ErrFormat) || string(got) != "AB" {
		t.Fatalf("bad character: %q, %v", got, err)
	}
}

func TestASCII85(t *testing.T) {
	// ISO 32000-2 7.4.3 style data: 'z', a full group, partial groups, white space.
	got, err := Decode("ASCII85Decode", []byte("87cUR\nD]j7BEbo80~>"), nil, Limits{})
	if err != nil || string(got) != "Hello world!" {
		t.Fatalf("got %q, %v", got, err)
	}
	got, _ = Decode("A85", []byte("z~>"), nil, Limits{})
	if !bytes.Equal(got, []byte{0, 0, 0, 0}) {
		t.Fatalf("z: %x", got)
	}
	got, err = Decode("ASCII85Decode", []byte("87cUR~>"), nil, Limits{})
	if err != nil || string(got) != "Hell" {
		t.Fatalf("group: %q, %v", got, err)
	}
	if _, err = Decode("ASCII85Decode", []byte("uuuuu~>"), nil, Limits{}); !errors.Is(err, ErrFormat) {
		t.Fatalf("overflow: %v", err)
	}
}

func TestRunLength(t *testing.T) {
	got, err := Decode("RunLengthDecode", []byte{2, 'a', 'b', 'c', 254, 'x', 128, 9, 9}, nil, Limits{})
	if err != nil || string(got) != "abcxxx" {
		t.Fatalf("got %q, %v", got, err)
	}
	got, err = Decode("RL", []byte{5, 'a', 'b'}, nil, Limits{})
	if !errors.Is(err, ErrFormat) || string(got) != "ab" {
		t.Fatalf("cut short: %q, %v", got, err)
	}
	// A repeat run of 128 bytes from two input bytes stops at the output limit.
	if _, err = Decode("RL", bytes.Repeat([]byte{129, 0}, 100), nil, Limits{MaxOutput: 1000}); !errors.Is(err, ErrLimit) {
		t.Fatalf("limit: %v", err)
	}
}

// lzwEncode is the encoder of ISO 32000-2 7.4.4 for tests.
func lzwEncode(data []byte, early int) []byte {
	var out []byte
	var acc uint32
	var nbits uint
	put := func(code, width int) {
		acc = acc<<uint(width) | uint32(code)
		nbits += uint(width)
		for nbits >= 8 {
			out = append(out, byte(acc>>(nbits-8)))
			nbits -= 8
		}
	}
	table := map[string]int{}
	next, width := 258, 9
	put(256, width)
	cur := ""
	for _, b := range data {
		nxt := cur + string([]byte{b})
		if len(nxt) == 1 {
			cur = nxt
			continue
		}
		if _, ok := table[nxt]; ok {
			cur = nxt
			continue
		}
		code := int(cur[0])
		if len(cur) > 1 {
			code = table[cur]
		}
		put(code, width)
		table[nxt] = next
		next++
		switch {
		case next+early > 2048:
			width = 12
		case next+early > 1024:
			width = 11
		case next+early > 512:
			width = 10
		}
		if next >= 4094 {
			put(256, width)
			table = map[string]int{}
			next, width = 258, 9
		}
		cur = string([]byte{b})
	}
	if cur != "" {
		code := int(cur[0])
		if len(cur) > 1 {
			code = table[cur]
		}
		put(code, width)
	}
	put(257, width)
	if nbits > 0 {
		out = append(out, byte(acc<<(8-nbits)))
	}
	return out
}

func TestLZWSpecExample(t *testing.T) {
	// ISO 32000-2 7.4.4.2 Example: 45 45 45 45 45 65 45 45 45 66.
	enc := []byte{0x80, 0x0B, 0x60, 0x50, 0x22, 0x0C, 0x0C, 0x85, 0x01}
	got, err := Decode("LZWDecode", enc, nil, Limits{})
	want := []byte{45, 45, 45, 45, 45, 65, 45, 45, 45, 66}
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("got %v, %v", got, err)
	}
}

func TestLZWRoundTrip(t *testing.T) {
	r := rand.New(rand.NewSource(7))
	for _, size := range []int{0, 1, 300, 5000, 60000} {
		data := make([]byte, size)
		for i := range data {
			if r.Intn(4) == 0 {
				data[i] = byte(r.Intn(256))
			} else {
				data[i] = byte('a' + r.Intn(3))
			}
		}
		for _, early := range []int{0, 1} {
			enc := lzwEncode(data, early)
			got, err := Decode("LZWDecode", enc, Params{"EarlyChange": int64(early)}, Limits{})
			if err != nil || !bytes.Equal(got, data) {
				t.Fatalf("size %d early %d: err %v, equal %v (%d vs %d bytes)", size, early, err, bytes.Equal(got, data), len(got), len(data))
			}
		}
	}
}

func TestLZWBadCode(t *testing.T) {
	// A clear code, then code 300, which is not in the table.
	var acc uint32 = 256<<9 | 300
	enc := []byte{byte(acc >> 10), byte(acc >> 2), byte(acc << 6)}
	if _, err := Decode("LZW", enc, nil, Limits{}); !errors.Is(err, ErrFormat) {
		t.Fatalf("got %v", err)
	}
}

func TestLZWLimit(t *testing.T) {
	data := bytes.Repeat([]byte{'a'}, 200000)
	enc := lzwEncode(data, 1)
	if _, err := Decode("LZW", enc, nil, Limits{MaxOutput: 1000}); !errors.Is(err, ErrLimit) {
		t.Fatalf("got %v", err)
	}
}

func TestCryptPassesThrough(t *testing.T) {
	got, err := Decode("Crypt", []byte("abc"), nil, Limits{})
	if err != nil || string(got) != "abc" {
		t.Fatalf("%q %v", got, err)
	}
}

func FuzzDecode(f *testing.F) {
	f.Add(uint8(0), []byte("48 65 6c>"))
	f.Add(uint8(1), []byte("87cUR\nD]j7BEbo80~>"))
	f.Add(uint8(2), []byte{2, 'a', 'b', 'c', 254, 'x', 128})
	f.Add(uint8(3), []byte{0x80, 0x0B, 0x60, 0x50, 0x22, 0x0C, 0x0C, 0x85, 0x01})
	f.Add(uint8(4), []byte{0x26, 0xA0, 0x00, 0x10, 0x01})
	names := []string{"ASCIIHexDecode", "ASCII85Decode", "RunLengthDecode", "LZWDecode", "CCITTFaxDecode"}
	f.Fuzz(func(t *testing.T, which uint8, data []byte) {
		name := names[int(which)%len(names)]
		p := Params{"Columns": 64, "K": int64(int8(which)) / 4, "EndOfLine": int64(which>>3) & 1, "EncodedByteAlign": int64(which>>4) & 1, "EarlyChange": int64(which>>5) & 1}
		lim := Limits{MaxOutput: 1 << 20, MaxRatio: 1100, RatioFloor: 1 << 16}
		a, errA := Decode(name, data, p, lim)
		b, errB := Decode(name, data, p, lim)
		if !bytes.Equal(a, b) || (errA == nil) != (errB == nil) {
			t.Fatal("not deterministic")
		}
		if len(a) > 1<<20 {
			t.Fatalf("output %d bytes beyond the limit", len(a))
		}
	})
}

func BenchmarkLZW(b *testing.B) {
	data := bytes.Repeat([]byte("stream endobj /Type /Page 0 0 612 792 BT ET "), 20000)
	enc := lzwEncode(data, 1)
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	for b.Loop() {
		if _, err := Decode("LZWDecode", enc, nil, Limits{}); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkASCII85(b *testing.B) {
	data := bytes.Repeat([]byte("87cURD]j7BEbo80"), 50000)
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	for b.Loop() {
		if _, err := Decode("ASCII85Decode", data, nil, Limits{}); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkRunLength(b *testing.B) {
	data := bytes.Repeat([]byte{4, 'a', 'b', 'c', 'd', 'e', 200, 'x'}, 100000)
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	for b.Loop() {
		if _, err := Decode("RunLengthDecode", data, nil, Limits{}); err != nil {
			b.Fatal(err)
		}
	}
}
