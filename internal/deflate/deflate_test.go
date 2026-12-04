package deflate

import (
	"bytes"
	"compress/zlib"
	"io"
	"math/rand"
	"testing"
)

func roundTrip(t *testing.T, name string, in []byte) []byte {
	t.Helper()
	out := Zlib(in)
	r, err := zlib.NewReader(bytes.NewReader(out))
	if err != nil {
		t.Fatalf("%s: header: %v", name, err)
	}
	got, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("%s: inflate: %v", name, err)
	}
	if !bytes.Equal(got, in) {
		t.Fatalf("%s: round trip differs (%d bytes in, %d out)", name, len(in), len(got))
	}
	if !bytes.Equal(out, Zlib(in)) {
		t.Fatalf("%s: output is not deterministic", name)
	}
	return out
}

func TestRoundTrip(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	random := make([]byte, 200000)
	rng.Read(random)
	text := bytes.Repeat([]byte("the quick brown fox jumps over the lazy dog. "), 5000)
	skew := make([]byte, 300000)
	for i := range skew {
		skew[i] = byte(rng.ExpFloat64() * 6)
	}
	cases := map[string][]byte{
		"empty": nil, "one": {7}, "two": {1, 2}, "zeros": make([]byte, 100000),
		"random": random, "text": text, "skew": skew,
		"mixed": append(append([]byte{}, text[:70000]...), random[:70000]...),
		"abab":  bytes.Repeat([]byte("ab"), 40000),
	}
	for name, in := range cases {
		out := roundTrip(t, name, in)
		if name == "text" || name == "zeros" {
			if len(out) > len(in)/20 {
				t.Errorf("%s: %d bytes in, %d out: poor ratio", name, len(in), len(out))
			}
		}
		if name == "random" && len(out) > len(in)+len(in)/100+16 {
			t.Errorf("random data grew from %d to %d", len(in), len(out))
		}
	}
}

func FuzzZlib(f *testing.F) {
	f.Add([]byte("hello hello hello"))
	f.Add(bytes.Repeat([]byte{0, 1, 2, 3}, 300))
	f.Fuzz(func(t *testing.T, in []byte) { roundTrip(t, "fuzz", in) })
}

// A stream compressed in chunks must inflate to the input, for sizes around the chunk edges.
func TestZlibChunked(t *testing.T) {
	r := rand.New(rand.NewSource(3))
	for _, n := range []int{0, 1, 8191, 8192, 16384, 16385, 40000, 100000} {
		src := make([]byte, n)
		for i := range src {
			src[i] = byte(r.Intn(6)) * 7
		}
		out := ZlibChunked(src, 8192)
		zr, err := zlib.NewReader(bytes.NewReader(out))
		if err != nil {
			t.Fatalf("%d bytes: %v", n, err)
		}
		got, err := io.ReadAll(zr)
		if err != nil || !bytes.Equal(got, src) {
			t.Fatalf("%d bytes: round trip failed (%v)", n, err)
		}
		if again := ZlibChunked(src, 8192); !bytes.Equal(again, out) {
			t.Fatalf("%d bytes: output differs between runs", n)
		}
	}
}

// ZlibLiterals output inflates to its input for any size, around the chunk boundaries too, and
// is the same bytes every time.
func TestZlibLiteralsRoundTrip(t *testing.T) {
	rng := rand.New(rand.NewSource(3))
	for _, n := range []int{0, 1, 4095, 4096, 8191, 8192, 8193, 40000, 100000} {
		in := make([]byte, n)
		for i := range in {
			in[i] = byte(rng.ExpFloat64() * 5)
		}
		out := ZlibLiterals(in, 8192)
		r, err := zlib.NewReader(bytes.NewReader(out))
		if err != nil {
			t.Fatalf("%d bytes: header: %v", n, err)
		}
		got, err := io.ReadAll(r)
		if err != nil || !bytes.Equal(got, in) {
			t.Fatalf("%d bytes: round trip failed (%v)", n, err)
		}
		if !bytes.Equal(out, ZlibLiterals(in, 8192)) {
			t.Fatalf("%d bytes: output is not deterministic", n)
		}
	}
}

func FuzzZlibLiterals(f *testing.F) {
	f.Add([]byte("hello hello hello"))
	f.Add(bytes.Repeat([]byte{0, 1, 2, 3}, 3000))
	f.Fuzz(func(t *testing.T, in []byte) {
		r, err := zlib.NewReader(bytes.NewReader(ZlibLiterals(in, 4096)))
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(r)
		if err != nil || !bytes.Equal(got, in) {
			t.Fatalf("round trip failed (%v)", err)
		}
	})
}

func TestDistCodeTable(t *testing.T) {
	for d := 1; d <= windowSize; d++ {
		if got, want := distCode(d), searchDist(d); got != want {
			t.Fatalf("distCode(%d) = %d, want %d", d, got, want)
		}
	}
}
