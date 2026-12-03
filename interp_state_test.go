package onepdf

import (
	"recursiveai.org/go/onepdf/device"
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

// CIE-based spaces reach the device with their parameters, defaults filled in
// (ISO 32000-2 8.6.5.2 to 8.6.5.4).
func TestInterpretCIEParameters(t *testing.T) {
	var got [3]device.ColorSpace
	f := interpFile{
		content: "/L cs 50 20 30 sc 0 0 5 5 re f /CG cs 0.5 sc 0 0 5 5 re f /CR cs 1 0 0 sc 0 0 5 5 re f",
		resources: "/ColorSpace<</L[/Lab<</WhitePoint[0.9505 1 1.089]/Range[100 -50 -80 80]>>]" +
			"/CG[/CalGray<</WhitePoint[0.9505 1 1.089]/Gamma 2.2/BlackPoint[0.01 0.01 0.01]>>]" +
			"/CR[/CalRGB<</WhitePoint[0.9505 1 1.089]/Gamma[2.2 2.2 2.2]/Matrix[0.4124 0.2126 0.0193 0.3576 0.7152 0.1192 0.1805 0.0722 0.9505]>>]>>",
	}
	d, err := OpenBytes(f.bytes())
	if err != nil {
		t.Fatal(err)
	}
	p, _ := d.Page(0)
	n := 0
	if err := p.Interpret(&cieDevice{fn: func(s device.ColorSpace) {
		if n < 3 {
			got[n] = s
		}
		n++
	}}); err != nil {
		t.Fatal(err)
	}
	if n != 3 || got[0].CIE == nil || got[1].CIE == nil || got[2].CIE == nil {
		t.Fatalf("fills %d: %+v", n, got)
	}
	if c := got[0].CIE; got[0].Kind != device.Lab || c.WhitePoint != [3]float64{0.9505, 1, 1.089} || c.Range != [4]float64{-50, 100, -80, 80} {
		t.Errorf("Lab: %+v", *c)
	}
	if c := got[1].CIE; c.Gamma != [3]float64{2.2, 2.2, 2.2} || c.BlackPoint != [3]float64{0.01, 0.01, 0.01} {
		t.Errorf("CalGray: %+v", *c)
	}
	if c := got[2].CIE; c.Gamma[0] != 2.2 || c.Matrix[4] != 0.7152 || c.Matrix[8] != 0.9505 {
		t.Errorf("CalRGB: %+v", *c)
	}
}

type cieDevice struct {
	device.Base
	fn func(device.ColorSpace)
}

func (d *cieDevice) FillPath(_ *device.Path, _ device.FillRule, st *device.State) {
	d.fn(st.Fill.Space)
}

// Lab image samples arrive with the space's range.
func TestInterpretLabImageRange(t *testing.T) {
	f := interpFile{
		content:   "10 0 0 10 0 0 cm /I Do",
		resources: "/XObject<</I 5 0 R>>",
		objs:      []string{"stream:/Type/XObject/Subtype/Image/Width 1/Height 1/BitsPerComponent 8/ColorSpace[/Lab<</WhitePoint[0.9642 1 0.8249]/Range[-60 60 -70 70]>>]\nabc"},
	}
	d, err := OpenBytes(f.bytes())
	if err != nil {
		t.Fatal(err)
	}
	p, _ := d.Page(0)
	var sp device.ColorSpace
	if err := p.Interpret(&imgSpaceDevice{fn: func(s device.ColorSpace) { sp = s }}); err != nil {
		t.Fatal(err)
	}
	if sp.Kind != device.Lab || sp.CIE == nil || sp.CIE.Range != [4]float64{-60, 60, -70, 70} {
		t.Fatalf("image space %+v", sp)
	}
}

type imgSpaceDevice struct {
	device.Base
	fn func(device.ColorSpace)
}

func (d *imgSpaceDevice) DrawImage(img *device.Image, _ *device.State) { d.fn(img.Space) }
