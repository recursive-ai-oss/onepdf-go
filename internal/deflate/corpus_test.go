package deflate

import (
	"encoding/binary"
	"os"
	"testing"
)

// corpusStreams reads the files named by DEFLATE_CORPUS (a comma-free path to a file of
// length-prefixed streams) for the size and speed rows; the tests skip without it.
func corpusStreams(t testing.TB) [][]byte {
	path := os.Getenv("DEFLATE_CORPUS")
	if path == "" {
		t.Skip("DEFLATE_CORPUS not set")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out [][]byte
	for len(data) >= 4 {
		n := int(binary.LittleEndian.Uint32(data))
		data = data[4:]
		if n > len(data) {
			break
		}
		out = append(out, data[:n])
		data = data[n:]
	}
	return out
}

func BenchmarkCorpus(b *testing.B) {
	streams := corpusStreams(b)
	var in, outN int
	for _, s := range streams {
		in += len(s)
		outN += len(Zlib(s))
	}
	b.SetBytes(int64(in))
	b.ReportAllocs()
	for b.Loop() {
		for _, s := range streams {
			Zlib(s)
		}
	}
	b.ReportMetric(float64(outN), "out-bytes")
}
