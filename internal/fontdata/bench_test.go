package fontdata

import (
	"sync"
	"testing"
)

// First use of each embedded table: inflate and decode.
func BenchmarkFirstUsePredefinedCMaps(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		cmapOnce, cmapMap = sync.Once{}, nil
		if PredefinedCMap("UniJIS-UCS2-H") == nil {
			b.Fatal("missing")
		}
	}
}

func BenchmarkFirstUseCIDToUnicode(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		cuOnce, cuMap = sync.Once{}, nil
		if len(CIDToUnicode("Japan1")) == 0 {
			b.Fatal("missing")
		}
	}
}

func BenchmarkFirstUseGlyphList(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		aglOnce, agl, zapf = sync.Once{}, nil, nil
		if GlyphToUnicode("eacute") != "é" {
			b.Fatal("wrong")
		}
	}
}
