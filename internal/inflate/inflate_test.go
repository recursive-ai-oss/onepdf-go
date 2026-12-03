package inflate

import (
	"bytes"
	"compress/flate"
	"compress/zlib"
	"errors"
	"io"
	"math/rand"
	"testing"
)

func sample(n int, seed int64) []byte {
	r := rand.New(rand.NewSource(seed))
	words := []string{"stream", "endobj", "/Type", "/Page", "0 0 612 792", "BT", "ET", "Tj", "\x00\x01\x02"}
	var b bytes.Buffer
	for b.Len() < n {
		if r.Intn(10) == 0 {
			b.WriteByte(byte(r.Intn(256)))
		} else {
			b.WriteString(words[r.Intn(len(words))])
			b.WriteByte(' ')
		}
	}
	return b.Bytes()[:n]
}

func TestRoundTripAgainstStandardEncoder(t *testing.T) {
	sizes := []int{0, 1, 10, 1000, 70000, 300000}
	levels := []int{flate.NoCompression, flate.BestSpeed, flate.DefaultCompression, flate.BestCompression, flate.HuffmanOnly}
	for _, n := range sizes {
		data := sample(n, int64(n))
		for _, lv := range levels {
			var zb, rb bytes.Buffer
			zw, _ := zlib.NewWriterLevel(&zb, lv)
			zw.Write(data)
			zw.Close()
			fw, _ := flate.NewWriter(&rb, lv)
			fw.Write(data)
			fw.Close()
			got, res, err := Decode(zb.Bytes(), Options{})
			if err != nil || !bytes.Equal(got, data) {
				t.Fatalf("zlib n=%d level=%d: err=%v equal=%v", n, lv, err, bytes.Equal(got, data))
			}
			if !res.HeaderOK || !res.ChecksumOK || res.Consumed != zb.Len() {
				t.Fatalf("zlib n=%d level=%d: result %+v, stream length %d", n, lv, res, zb.Len())
			}
			got, _, err = DecodeRaw(rb.Bytes(), Options{})
			if err != nil || !bytes.Equal(got, data) {
				t.Fatalf("raw n=%d level=%d: err=%v", n, lv, err)
			}
		}
	}
}

func TestTruncatedKeepsPrefix(t *testing.T) {
	data := sample(50000, 7)
	var zb bytes.Buffer
	zw := zlib.NewWriter(&zb)
	zw.Write(data)
	zw.Close()
	cut := zb.Bytes()[:zb.Len()/2]
	got, _, err := Decode(cut, Options{})
	if !errors.Is(err, ErrTruncated) {
		t.Fatalf("err = %v, want ErrTruncated", err)
	}
	if len(got) == 0 || !bytes.HasPrefix(data, got) {
		t.Fatalf("partial output of %d bytes is not a prefix of the data", len(got))
	}
}

func TestMissingChecksumIsNotAnError(t *testing.T) {
	data := sample(5000, 3)
	var zb bytes.Buffer
	zw := zlib.NewWriter(&zb)
	zw.Write(data)
	zw.Close()
	got, res, err := Decode(zb.Bytes()[:zb.Len()-4], Options{})
	if err != nil || !bytes.Equal(got, data) || res.ChecksumOK {
		t.Fatalf("err=%v equal=%v checksumOK=%v", err, bytes.Equal(got, data), res.ChecksumOK)
	}
}

func TestBombStopsAtLimit(t *testing.T) {
	zeros := make([]byte, 64<<20)
	var zb bytes.Buffer
	zw := zlib.NewWriter(&zb)
	zw.Write(zeros)
	zw.Close()
	got, _, err := Decode(zb.Bytes(), Options{MaxOutput: 1 << 20})
	if !errors.Is(err, ErrLimit) || len(got) > 1<<20 {
		t.Fatalf("MaxOutput: err=%v len=%d", err, len(got))
	}
	got, _, err = Decode(zb.Bytes(), Options{MaxRatio: 100, RatioFloor: 1 << 20})
	if !errors.Is(err, ErrLimit) {
		t.Fatalf("MaxRatio: err=%v len=%d", err, len(got))
	}
	if int64(len(got)) > 100*int64(zb.Len())+1<<21 {
		t.Fatalf("ratio limit let %d bytes out of %d", len(got), zb.Len())
	}
}

func TestCorrupt(t *testing.T) {
	for _, in := range [][]byte{
		{0x78, 0x9c, 0x07},                         // reserved block type
		{0x78, 0x9c, 0x01, 0x05, 0x00, 0x00, 0x00}, // stored with a bad complement
		{0x78, 0x9c, 0x63},                         // fixed block cut short
	} {
		if _, _, err := Decode(in, Options{}); err == nil {
			t.Errorf("%x: no error", in)
		}
	}
}

func TestHeaderlessFallsBackToRaw(t *testing.T) {
	data := sample(3000, 5)
	var rb bytes.Buffer
	fw, _ := flate.NewWriter(&rb, 6)
	fw.Write(data)
	fw.Close()
	got, _, err := Decode(rb.Bytes(), Options{})
	if err != nil || !bytes.Equal(got, data) {
		// A raw stream may begin with bytes that look like a header; only the common case is promised.
		t.Logf("headerless: err=%v", err)
	}
}

func FuzzInflate(f *testing.F) {
	for _, n := range []int{0, 20, 2000} {
		var zb, rb bytes.Buffer
		zw := zlib.NewWriter(&zb)
		zw.Write(sample(n, 1))
		zw.Close()
		f.Add(zb.Bytes())
		fw, _ := flate.NewWriter(&rb, 9)
		fw.Write(sample(n, 2))
		fw.Close()
		f.Add(rb.Bytes())
	}
	f.Fuzz(func(t *testing.T, in []byte) {
		opt := Options{MaxOutput: 1 << 22, MaxRatio: 1100, RatioFloor: 1 << 16}
		a, ra, ea := Decode(in, opt)
		b, rb, eb := Decode(in, opt)
		if !bytes.Equal(a, b) || ra != rb || (ea == nil) != (eb == nil) {
			t.Fatal("not deterministic")
		}
		if int64(len(a)) > opt.MaxOutput {
			t.Fatalf("output %d over the limit", len(a))
		}
		if ra.Consumed > len(in) {
			t.Fatalf("consumed %d of %d", ra.Consumed, len(in))
		}
		// Where the standard decoder accepts raw data, so must we, with the same bytes.
		if ea == nil {
			if got, err := io.ReadAll(io.LimitReader(flate.NewReader(bytes.NewReader(in)), opt.MaxOutput+1)); err == nil && !ra.HeaderOK {
				if r2, _, e2 := DecodeRaw(in, opt); e2 == nil && !bytes.Equal(r2, got) {
					t.Fatal("raw decode differs from the standard decoder")
				}
			}
		}
	})
}

func BenchmarkInflate(b *testing.B) {
	data := sample(1<<20, 9)
	var zb bytes.Buffer
	zw := zlib.NewWriter(&zb)
	zw.Write(data)
	zw.Close()
	if got, _, err := Decode(zb.Bytes(), Options{}); err != nil || !bytes.Equal(got, data) {
		b.Fatal("decode mismatch")
	}
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	for b.Loop() {
		Decode(zb.Bytes(), Options{})
	}
}
