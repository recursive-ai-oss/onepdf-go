package onepdf

import (
	"strings"
	"testing"
)

// ExtGState /FL and /RI reach the state; an unknown intent keeps its name
// while reading as RelativeColorimetric.
func TestInterpretFlatnessAndIntent(t *testing.T) {
	f := interpFile{
		content:   "/G gs 10 10 20 20 re f /H gs 10 10 20 20 re f 5 i /Perceptual ri 10 10 20 20 re f",
		resources: "/ExtGState<</G<</FL 0.25/RI/NoSuchIntent>>/H<</RI/Saturation>>>>",
	}
	gs := linesOf(f.text(t), "gs")
	if len(gs) != 3 {
		t.Fatalf("got %d gs lines: %v", len(gs), gs)
	}
	for i, want := range []string{"flat=0.25 ri=NoSuchIntent ", "flat=0.25 ri=Saturation ", "flat=5 ri=Perceptual "} {
		if !strings.Contains(gs[i], want) {
			t.Errorf("gs %d = %s, want %q", i, gs[i], want)
		}
	}
}

// An ICCBased space whose profile is damaged stands in as its /Alternate when
// that has the same size (ISO 32000-2 Table 66).
func TestInterpretICCAlternate(t *testing.T) {
	f := interpFile{
		content:   "/X cs 50 20 30 sc 10 10 20 20 re f",
		resources: "/ColorSpace<</X[/ICCBased 5 0 R]>>",
		objs:      []string{"stream:/N 3/Alternate[/Lab<</WhitePoint[0.9642 1 0.8249]>>]\nnot a profile"},
	}
	fills := linesOf(f.text(t), "gs")
	if len(fills) == 0 || !strings.Contains(fills[0], "fill=lab(50 20 30)") {
		t.Fatalf("gs: %v", fills)
	}
}
