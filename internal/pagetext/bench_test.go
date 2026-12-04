package pagetext

import (
	"context"
	"fmt"
	"testing"

	"recursiveai.org/go/onepdf/device"
)

// BenchmarkExtract times whole-document extraction of 100 text-heavy pages
// through the extraction device, with a stand-in page source.
func BenchmarkExtract(b *testing.B) {
	f := &device.Font{Name: "F1", BaseFont: "Helvetica"}
	src := &fakeSource{pages: make([][]string, 100)}
	src.run = func(ctx context.Context, i int, dev device.Device) error {
		dev.BeginPage(&device.Page{Width: 612, Height: 792})
		for col := 0; col < 2; col++ {
			for l := 0; l < 55; l++ {
				dev.ShowText(fakeRun(f, fmt.Sprintf("line %02d of the running text that fills the column", l), 40+float64(col)*280, 750-float64(l)*13, 10), fakeState(792))
			}
		}
		dev.EndPage()
		return nil
	}
	for _, par := range []int{1, 4} {
		b.Run(fmt.Sprintf("parallel=%d", par), func(b *testing.B) {
			x := newTestExtractor(src, func(c *Config) { c.Parallelism = par }, nil)
			b.ReportAllocs()
			for b.Loop() {
				out, err := x.All(context.Background())
				if err != nil || len(out) != 100 {
					b.Fatal(err)
				}
			}
		})
	}
}
