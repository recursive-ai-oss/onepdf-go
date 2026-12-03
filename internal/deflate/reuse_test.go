package deflate

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math/rand"
	"sync"
	"testing"
)

// contentLike builds a page-content-shaped stream: operators and decimal
// operands with repeated structure, deterministic in seed.
func contentLike(seed int64, size int) []byte {
	rng := rand.New(rand.NewSource(seed))
	var b bytes.Buffer
	for b.Len() < size {
		switch rng.Intn(4) {
		case 0:
			fmt.Fprintf(&b, "BT /F%d %d Tf %d %d Td (Line %d of text) Tj ET\n", rng.Intn(4), 8+rng.Intn(8), rng.Intn(600), rng.Intn(800), rng.Intn(1000))
		case 1:
			fmt.Fprintf(&b, "%d %d m %d %d l S\n", rng.Intn(600), rng.Intn(800), rng.Intn(600), rng.Intn(800))
		case 2:
			fmt.Fprintf(&b, "%.3f %.3f %.3f rg %d %d %d %d re f\n", rng.Float64(), rng.Float64(), rng.Float64(), rng.Intn(500), rng.Intn(700), rng.Intn(100), rng.Intn(100))
		default:
			b.WriteString("q 1 0 0 1 0 0 cm Q\n")
		}
	}
	return b.Bytes()[:size]
}

// reuseInputs spans empty, tiny, window-straddling, multi-block and
// incompressible inputs. They are compressed in this order through one
// pooled state, so each run also checks that an earlier stream's table
// entries never leak into the next.
func reuseInputs() [][]byte {
	rng := rand.New(rand.NewSource(7))
	random := make([]byte, 90000)
	rng.Read(random)
	text := bytes.Repeat([]byte("the quick brown fox jumps over the lazy dog. "), 4000)
	var in [][]byte
	in = append(in, nil, []byte{7}, []byte("abcabcabc"))
	for i, n := range []int{300, 10000, 32767, 32768, 32769, 65536, 70000, 200000} {
		in = append(in, contentLike(int64(i), n))
	}
	in = append(in, text, random, text[:50000], make([]byte, 100000), contentLike(99, 10000), nil, []byte("abcabcabc"))
	return in
}

// reuseGolden holds SHA-256 sums of the compressed bytes, produced by the
// encoder before its state was pooled; output must not change.
var reuseGolden = []string{
	"aca503def43dc086a5aaa5c3d6f86bcbbc2aa6a80007ddea4a81bce2b376fceb",
	"7bab40b0545897ad40082f5d8c07a3a080ce6be33accaf94daf7ba2036ca2a49",
	"586070d84da7dcaa7efb2e53f166df1077664077d80b7867f5deb0e53923a7ed",
	"628259114a9634881628ff5be5b68e328e370ba5d8733bdd0c73342723a03d3b",
	"31778c234cafcbdad2692a2708d5c0371bc9e32a2f2b39e7c20df384b197bf68",
	"66f805d22b01bdc8009af0199e8afe1663e6fcc9a5332c671f0a26e6b4142fc1",
	"e8d9560fae6cb88cf431390dc3b0d1e01abe5d8a03ebbb2a31dfed4179a637b1",
	"4eb8deeed40f751d8258c9efe4217ff12a19f67a8de998e00cacdd3f3d64c9c1",
	"f0c110804b15b585833dd51510ccbb2807c190ca20cf4ab87639bda9894f288e",
	"5f9ad4bfaf0f76ffe3aca088b2fbc4a6feafa134c19752fc6fe8e342ab06ce53",
	"ff41025ecdf3d82c4f4f78bc40c46c7fd2f9c2c6ce50fe31bf1a3e6afc9e5e1c",
	"0d4f84279b4bcae4ca5e89d88d5ffd86377227650896fea88fd2ab6146e77dfb",
	"799fe8d067106666bab2911717777c57a9b194d894b379a1f0dbcdcf34937a7c",
	"b5e6077e6d5b307b7ae87c0d39b1014913ccc6a48888d66d66b0f6d4a3806630",
	"2803abc0a957142da018e8ee3522d06a8e08c43ba48200ef3268aa3a9a0d0204",
	"8ba6a9fe9de88e3ac8ee405c302f2be8d49bbaf56c9b674fe5b510bb054cf3e3",
	"aca503def43dc086a5aaa5c3d6f86bcbbc2aa6a80007ddea4a81bce2b376fceb",
	"586070d84da7dcaa7efb2e53f166df1077664077d80b7867f5deb0e53923a7ed",
}

func TestReuseOutputUnchanged(t *testing.T) {
	in := reuseInputs()
	if len(reuseGolden) == 0 {
		for _, b := range in {
			s := sha256.Sum256(Zlib(b))
			fmt.Printf("\t%q,\n", hex.EncodeToString(s[:]))
		}
		t.Skip("no golden sums")
	}
	if len(in) != len(reuseGolden) {
		t.Fatalf("%d inputs, %d sums", len(in), len(reuseGolden))
	}
	for i, b := range in {
		s := sha256.Sum256(Zlib(b))
		if got := hex.EncodeToString(s[:]); got != reuseGolden[i] {
			t.Errorf("input %d (%d bytes): output changed", i, len(b))
		}
	}
}

func TestConcurrentUse(t *testing.T) {
	in := reuseInputs()
	want := make([][]byte, len(in))
	for i, b := range in {
		want[i] = Zlib(b)
	}
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for r := 0; r < 3; r++ {
				for i, b := range in {
					if !bytes.Equal(Zlib(b), want[i]) {
						t.Errorf("input %d differs under concurrent use", i)
						return
					}
				}
			}
		}()
	}
	wg.Wait()
}

// A small stream must not allocate the hash table, the chain table or a
// growing token buffer each time: once the pool is warm only the result and
// a handful of per-block code tables remain.
func TestSmallStreamAllocs(t *testing.T) {
	src := contentLike(1, 10000)
	Zlib(src)
	n := testing.AllocsPerRun(20, func() { Zlib(src) })
	t.Logf("%.0f allocations per stream, output %d bytes", n, len(Zlib(src)))
	if n > 60 {
		t.Errorf("%.0f allocations per 10 KB stream, want at most 60", n)
	}
}

func BenchmarkZlibContentStreams(b *testing.B) {
	srcs := make([][]byte, 300)
	for i := range srcs {
		srcs[i] = contentLike(int64(i), 10000)
	}
	b.ReportAllocs()
	for b.Loop() {
		for _, s := range srcs {
			Zlib(s)
		}
	}
}
