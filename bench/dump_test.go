package bench

import (
	"os"
	"testing"
)

// TestDumpLayout writes the layout outputs to the directory named by BENCH_DUMP, for
// inspecting content streams and for feeding the deflate benchmark.
func TestDumpLayout(t *testing.T) {
	dir := os.Getenv("BENCH_DUMP")
	if dir == "" {
		t.Skip("BENCH_DUMP not set")
	}
	for _, d := range layoutDocs() {
		f, err := os.Create(dir + "/" + d.name + ".pdf")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := renderOnepdf(d, f); err != nil {
			t.Fatal(err)
		}
		f.Close()
	}
}
