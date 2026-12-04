package onepdf

import (
	"fmt"
	"strings"
	"testing"
)

// benchPages returns a file of n page leaves under one /Pages node, the shape
// of most generated documents.
func benchPages(n int) []byte {
	var kids strings.Builder
	bodies := []string{"<</Type/Catalog/Pages 2 0 R>>", ""}
	for i := 0; i < n; i++ {
		fmt.Fprintf(&kids, "%d 0 R ", i+3)
		bodies = append(bodies, "<</Type/Page/Parent 2 0 R/MediaBox[0 0 612 792]/Resources<</Font<</F1 1 0 R>>>>>>")
	}
	bodies[1] = fmt.Sprintf("<</Type/Pages/Kids [%s]/Count %d>>", kids.String(), n)
	return pcBuild(bodies)
}

// BenchmarkOpenCount times opening a file and asking for its page count.
func BenchmarkOpenCount(b *testing.B) {
	for _, n := range []int{1, 1000} {
		data := benchPages(n)
		b.Run(fmt.Sprintf("pages%d", n), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				d, err := OpenBytes(data)
				if err != nil || d.PageCount() != n {
					b.Fatal(err)
				}
			}
		})
	}
}
