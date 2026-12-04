package deflate

import (
	"bytes"
	"compress/zlib"
	"io"
	"math/rand"
	"strconv"
	"testing"
)

// ZlibFast must give a valid, deterministic stream that reads back to the input, and stay close
// to Zlib's size on repetitive text.
func TestZlibFastRoundTrip(t *testing.T) {
	rng := rand.New(rand.NewSource(3))
	random := make([]byte, 100000)
	rng.Read(random)
	var page bytes.Buffer
	for i := 0; i < 3000; i++ {
		page.WriteString("/P <</MCID ")
		page.WriteString(strconv.Itoa(i))
		page.WriteString(" >> BDC\nBT\n1 0 0 1 ")
		page.WriteString(strconv.FormatFloat(30+rng.Float64()*500, 'f', 2, 64))
		page.WriteString(" ")
		page.WriteString(strconv.FormatFloat(30+rng.Float64()*780, 'f', 4, 64))
		page.WriteString(" Tm\n[<00140013> -0.305 <00")
		page.WriteString(strconv.Itoa(10 + rng.Intn(80)))
		page.WriteString("> ] TJ\nET\nEMC\n")
	}
	cases := map[string][]byte{
		"empty": nil, "one": {7}, "zeros": make([]byte, 100000), "random": random,
		"page": page.Bytes(), "abab": bytes.Repeat([]byte("ab"), 40000),
		"mixed": append(append([]byte{}, page.Bytes()[:50000]...), random[:50000]...),
	}
	for name, in := range cases {
		out := ZlibFast(in)
		r, err := zlib.NewReader(bytes.NewReader(out))
		if err != nil {
			t.Fatalf("%s: header: %v", name, err)
		}
		got, err := io.ReadAll(r)
		if err != nil || !bytes.Equal(got, in) {
			t.Fatalf("%s: round trip differs: %v", name, err)
		}
		if !bytes.Equal(out, ZlibFast(in)) {
			t.Fatalf("%s: output is not deterministic", name)
		}
		if ref := len(Zlib(in)); name == "page" && len(out) > ref+ref/10+16 {
			t.Errorf("%s: %d bytes against %d for Zlib", name, len(out), ref)
		}
	}
}
