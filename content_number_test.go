package onepdf

import (
	"math"
	"math/rand"
	"strconv"
	"testing"
)

// slowContentNumber is the reference: strconv's correctly rounded four decimals.
func slowContentNumber(v float64) string {
	s := strconv.FormatFloat(v, 'f', 4, 64)
	end := len(s)
	for end > 0 && s[end-1] == '0' {
		end--
	}
	if end > 0 && s[end-1] == '.' {
		end--
	}
	s = s[:end]
	if s == "-0" {
		return "0"
	}
	return s
}

func TestContentNumberMatchesStrconv(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	check := func(v float64) {
		t.Helper()
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return
		}
		if got, want := string(contentNumber(nil, v)), slowContentNumber(v); got != want {
			t.Fatalf("%v: got %q, want %q", v, got, want)
		}
	}
	for _, v := range []float64{0, math.Copysign(0, -1), 1, -1, 0.5, 0.00005, -0.00005, 0.00015, 0.00004999, 99999.99995, 1e5, 1e6, 123456789.12345, -0.00001, 595.28, 841.89} {
		check(v)
	}
	for i := 0; i < 400000; i++ {
		switch i % 4 {
		case 0:
			check(rng.Float64()*2000 - 1000)
		case 1:
			check(float64(rng.Intn(2000000)-1000000) / 10000) // exact decimals, often ties
		case 2:
			check((float64(rng.Intn(2000000)-1000000) + 0.5) / 10000) // exact ties
		default:
			check(math.Float64frombits(rng.Uint64()) / 1e280)
		}
	}
}

func BenchmarkContentNumber(b *testing.B) {
	b.ReportAllocs()
	buf := make([]byte, 0, 32)
	for b.Loop() {
		buf = contentNumber(buf[:0], 595.2837)
	}
}
