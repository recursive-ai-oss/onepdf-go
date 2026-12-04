package textlayout

import (
	"math/rand"
	"reflect"
	"slices"
	"testing"
)

// The quick test for pages without duplicates must never say "none" when the
// exact search would drop a glyph.
func TestDuplicatePossibleIsConservative(t *testing.T) {
	r := rand.New(rand.NewSource(7))
	texts := []string{"a", "b", "c", "ab", ""}
	var sc Scratch
	dups := 0
	for round := 0; round < 400; round++ {
		n := 2 + r.Intn(60)
		gs := make([]Glyph, n)
		size := 8 + float64(r.Intn(5))
		for i := range gs {
			// Positions on a coarse grid with small jitter, so that some pairs
			// land within a tenth of an em and most do not.
			x := float64(r.Intn(12))*size*0.5 + r.Float64()*size*0.15*float64(r.Intn(2))
			y := float64(r.Intn(4))*size*0.5 + r.Float64()*size*0.15*float64(r.Intn(2))
			gs[i] = Glyph{Text: texts[r.Intn(len(texts))], M: [6]float64{size, 0, 0, size, x, y}, Advance: 0.5, MCID: -1, FontID: -1}
		}
		exact := collapseDuplicatesExact(slices.Clone(gs), &sc)
		if len(exact) < n {
			dups++
			if !duplicatePossible(gs, &sc) {
				t.Fatalf("round %d: %d glyphs dropped but the quick test said none", round, n-len(exact))
			}
		}
	}
	if dups < 20 {
		t.Fatalf("only %d of 400 rounds had duplicates; the test does not exercise the search", dups)
	}
}

func TestFakeBoldIsCollapsed(t *testing.T) {
	gs := run("Bold", 20, 300, 10)
	// A tenth of an em to the right: the same glyphs again.
	gs = append(gs, run("Bold", 20.4, 300, 10)...)
	p := analyze(gs, defaults())
	if len(p.Glyphs) != 4 {
		t.Fatalf("%d glyphs kept, want 4", len(p.Glyphs))
	}
}

func TestBucketSortMatchesSort(t *testing.T) {
	type rec struct {
		k float64
		i int
	}
	cmp := func(a, b rec) int {
		switch {
		case a.k < b.k:
			return -1
		case a.k > b.k:
			return 1
		}
		return a.i - b.i
	}
	r := rand.New(rand.NewSource(3))
	var sc Scratch
	for _, shape := range []string{"uniform", "piled", "outlier", "same", "descending"} {
		for _, n := range []int{0, 1, 47, 48, 500, 3000} {
			s := make([]rec, n)
			for i := range s {
				switch shape {
				case "uniform":
					s[i] = rec{r.Float64() * 600, i}
				case "piled":
					s[i] = rec{float64(r.Intn(5)), i}
				case "outlier":
					s[i] = rec{r.Float64(), i}
					if i == n/2 {
						s[i].k = 1e12
					}
				case "same":
					s[i] = rec{1, i}
				default:
					s[i] = rec{float64(n - i), i}
				}
			}
			want := slices.Clone(s)
			slices.SortFunc(want, cmp)
			got := slices.Clone(s)
			bucketSort(&sc, got, make([]rec, n), func(e *rec) float64 { return e.k }, cmp)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("%s n=%d: order differs", shape, n)
			}
		}
	}
}

// The left-to-right line builder must give what the general one gives.
func TestOrderLineLTRMatchesGeneral(t *testing.T) {
	r := rand.New(rand.NewSource(11))
	alphabet := []string{"a", "bc", "", "é", "日本", "x", "Ω"}
	for round := 0; round < 300; round++ {
		var vl visLine
		for i, n := 0, 1+r.Intn(8); i < n; i++ {
			w := visWord{text: alphabet[r.Intn(len(alphabet))], bounds: [4]float64{float64(i), 0, float64(i) + 1, 1}, visible: r.Intn(2) == 0, newCell: r.Intn(3) == 0}
			w.gl = []int{i}
			vl.words = append(vl.words, w)
		}
		fast := orderLineLTR(&vl, nil)
		slow := orderLine(&vl, false, true, nil, nil) // the general path (no controls are present)
		if !reflect.DeepEqual(fast, slow) {
			t.Fatalf("round %d: %+v differs from %+v", round, fast, slow)
		}
	}
}

// Two glyphs of the same text whose origins are within a tenth of the size on
// both axes are found wherever they sit relative to the grid cells, including
// across cell borders and at negative positions.
func TestDuplicatePossibleAcrossCellBorders(t *testing.T) {
	r := rand.New(rand.NewSource(11))
	var sc Scratch
	for round := 0; round < 20000; round++ {
		size := 1 + r.Float64()*40
		near := 0.1 * size
		x := (r.Float64() - 0.5) * 2000
		y := (r.Float64() - 0.5) * 2000
		dx := (r.Float64()*2 - 1) * near * 0.999
		dy := (r.Float64()*2 - 1) * near * 0.999
		gs := []Glyph{
			{Text: "a", M: [6]float64{size, 0, 0, size, x, y}},
			{Text: "a", M: [6]float64{size, 0, 0, size, x + dx, y + dy}},
		}
		if r.Intn(2) == 0 {
			gs[0], gs[1] = gs[1], gs[0]
		}
		if !duplicatePossible(gs, &sc) {
			t.Fatalf("round %d: size %g at (%g, %g) offset (%g, %g) not found", round, size, x, y, dx, dy)
		}
	}
}
