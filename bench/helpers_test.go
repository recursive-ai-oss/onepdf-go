package bench

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"unicode"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
)

// inputDir holds the generated workloads (go run ./cmd/gen -out <dir>).
var inputDir = envOr("BENCH_INPUTS", "inputs")

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

var (
	inputMu    sync.Mutex
	inputCache = map[string][]byte{}
)

// input returns a generated workload, read once.
func input(tb testing.TB, name string) []byte {
	tb.Helper()
	inputMu.Lock()
	defer inputMu.Unlock()
	if d, ok := inputCache[name]; ok {
		return d
	}
	d, err := os.ReadFile(filepath.Join(inputDir, name))
	if err != nil {
		tb.Fatalf("missing input (run cmd/gen first): %v", err)
	}
	inputCache[name] = d
	return d
}

// par is the degree of parallelism of the parallel rows; the C# reference
// runs at the same degree.
func par() int {
	if v, err := strconv.Atoi(os.Getenv("BENCH_PAR")); err == nil && v > 0 {
		return v
	}
	return min(4, runtime.NumCPU())
}

// na records that a library cannot do the row, with the reason, and skips.
func na(b *testing.B, why string) {
	b.Helper()
	fmt.Printf("NA\t%s\t%s\n", b.Name(), why)
	b.Skip("n/a: " + why)
}

// squash removes every space, so two extractors that differ only in where
// they put line and word breaks compare equal.
func squash(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || r == 0xFEFF || r == 0xA0 {
			return -1
		}
		return r
	}, s)
}

func squashAll(parts []string) string { return squash(strings.Join(parts, " ")) }

// similar reports the share of want's characters that the longest common
// prefix-free multiset overlap of got covers, in [0, 1]. It is used where a
// competitor reorders text; equal squashed strings give 1.
func similar(want, got string) float64 {
	if want == got {
		return 1
	}
	if len(want) == 0 {
		return 0
	}
	var counts [256]int
	for i := 0; i < len(want); i++ {
		counts[want[i]]++
	}
	hit := 0
	for i := 0; i < len(got); i++ {
		if counts[got[i]] > 0 {
			counts[got[i]]--
			hit++
		}
	}
	return float64(hit) / float64(max(len(want), len(got)))
}

func pdfcpuConf() *model.Configuration {
	c := model.NewDefaultConfiguration()
	c.ValidationMode = model.ValidationRelaxed
	return c
}

func ctx() context.Context { return context.Background() }

func must(b *testing.B, err error) {
	b.Helper()
	if err != nil {
		b.Fatal(err)
	}
}

// discard counts what it is given so a writer is not optimised away.
type discard struct{ n int64 }

func (d *discard) Write(p []byte) (int, error) { d.n += int64(len(p)); return len(p), nil }

func rd(data []byte) *bytes.Reader { return bytes.NewReader(data) }
