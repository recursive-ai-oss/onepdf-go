package layout

import (
	"math/rand"
	"testing"
)

// The direct MinMax of a plain line must equal the paragraph pipeline's to the last bit, since
// column widths follow from it.
func TestSimpleMinMaxMatchesPipeline(t *testing.T) {
	f := NewFonts()
	if _, err := f.Add(fontData(t, "kit-serif.ttf"), FontSpec{Family: "Serif", Weight: 400}); err != nil {
		t.Fatal(err)
	}
	f.Default = "Serif"
	const alphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789   ..AVTo"
	r := rand.New(rand.NewSource(11))
	taken := 0
	const cases = 1500
	for n := 0; n < cases; n++ {
		b := make([]byte, 1+r.Intn(60))
		for i := range b {
			b[i] = alphabet[r.Intn(len(alphabet))]
		}
		blk := &TextBlock{Paragraph: NewParagraph(string(b))}
		blk.Paragraph.Style.Size = 5 + r.Float64()*20
		minmax := func(off bool) (float64, float64, bool) {
			disableSimpleMinMax = off
			defer func() { disableSimpleMinMax = false }()
			ctx := newCtx(t, f)
			ok := false
			if !off {
				_, _, ok = blk.simpleMinMax(ctx)
			}
			mn, mx := blk.MinMax(ctx)
			return mn, mx, ok
		}
		gmn, gmx, ok := minmax(false)
		wmn, wmx, _ := minmax(true)
		if ok {
			taken++
		}
		if gmn != wmn || gmx != wmx {
			t.Fatalf("case %d %q: got %v %v, pipeline %v %v", n, b, gmn, gmx, wmn, wmx)
		}
	}
	if taken < cases/10 {
		t.Fatalf("the direct path took only %d of %d cases", taken, cases)
	}
}
