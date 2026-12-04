package layout

import (
	"errors"
	"math"
	"recursiveai.org/go/onepdf/device"
	"strings"
	"testing"
)

func drawSVG(t *testing.T, src string, r Frame) (*recorder, *SVGImage) {
	t.Helper()
	img, err := ParseSVG([]byte(src), nil)
	if err != nil {
		t.Fatal(err)
	}
	rec := &recorder{}
	if err := img.Draw(rec, r); err != nil {
		t.Fatal(err)
	}
	return rec, img
}

func TestSVGShapesAndStyle(t *testing.T) {
	src := `<svg xmlns="http://www.w3.org/2000/svg" width="100" height="50" viewBox="0 0 10 5">
  <g fill="#f00" stroke="blue" stroke-width="0.5" transform="translate(1 1)">
    <rect x="0" y="0" width="4" height="2"/>
    <circle cx="6" cy="1" r="1" fill="none" style="stroke:green;stroke-dasharray:1 1"/>
  </g>
</svg>`
	rec, img := drawSVG(t, src, Frame{X: 10, Y: 20, W: 100, H: 50})
	if img.Width != 75 || img.Height != 37.5 {
		t.Fatalf("size %v x %v", img.Width, img.Height)
	}
	// The rectangle is filled, then stroked: two paths.
	if len(rec.paths) != 3 {
		t.Fatalf("%d paths drawn", len(rec.paths))
	}
	p := rec.paths[0]
	// viewBox scale 10, plus translate (1,1) scaled and the placement.
	if p.Points[0] != (device.Point{X: 20, Y: 30}) || p.Points[2] != (device.Point{X: 60, Y: 50}) {
		t.Errorf("rect points %v", p.Points)
	}
	if f := rec.styles[0].Fill; f == nil || *f != (Color{255, 0, 0}) {
		t.Errorf("fill %v", rec.styles[0].Fill)
	}
	if s := rec.styles[1]; s.Stroke == nil || *s.Stroke != (Color{0, 0, 255}) || math.Abs(s.Width-5) > 1e-9 {
		t.Errorf("stroke %+v", s)
	}
	if s := rec.styles[2]; s.Stroke == nil || *s.Stroke != (Color{0, 128, 0}) || len(s.Dash) != 2 || s.Dash[0] != 10 || s.Fill != nil {
		t.Errorf("circle %+v", s)
	}
}

func TestSVGPathData(t *testing.T) {
	// Compact numbers, implicit repeats, relative commands and close.
	src := `<svg xmlns="http://www.w3.org/2000/svg" width="20" height="20"><path d="M1-2.5.5 3l2 2h1v-1z m5 5 1 1" fill="black"/></svg>`
	rec, _ := drawSVG(t, src, Frame{W: 20, H: 20})
	p := rec.paths[0]
	want := []device.Point{{X: 1, Y: -2.5}, {X: 0.5, Y: 3}, {X: 2.5, Y: 5}, {X: 3.5, Y: 5}, {X: 3.5, Y: 4}, {X: 6, Y: 2.5}, {X: 7, Y: 3.5}}
	if len(p.Points) != len(want) {
		t.Fatalf("points %v", p.Points)
	}
	for i := range want {
		if math.Abs(p.Points[i].X-want[i].X) > 1e-9 || math.Abs(p.Points[i].Y-want[i].Y) > 1e-9 {
			t.Errorf("point %d is %v, want %v", i, p.Points[i], want[i])
		}
	}
	// An arc ends exactly at its end point and stays on the ellipse.
	src = `<svg xmlns="http://www.w3.org/2000/svg" width="20" height="20"><path d="M0 0A5 5 0 0 1 10 0"/></svg>`
	rec, _ = drawSVG(t, src, Frame{W: 20, H: 20})
	p = rec.paths[0]
	if last := p.Points[len(p.Points)-1]; math.Abs(last.X-10) > 1e-9 || math.Abs(last.Y) > 1e-9 {
		t.Errorf("arc ends at %v", last)
	}
	for i := 3; i < len(p.Points); i += 3 { // curve end points lie on the circle of radius 5 about (5,0)
		if d := math.Hypot(p.Points[i].X-5, p.Points[i].Y); math.Abs(d-5) > 1e-9 {
			t.Errorf("arc point %v is %v from the centre", p.Points[i], d)
		}
	}
	// A semicircle sweeping clockwise on screen passes above y=0.
	mid := p.Points[3]
	if mid.Y >= 0 {
		t.Errorf("sweep direction: mid %v", mid)
	}
	// A syntax error ends the path at the last good segment.
	rec, _ = drawSVG(t, `<svg xmlns="http://www.w3.org/2000/svg" width="9" height="9"><path d="M0 0L5 5L x"/></svg>`, Frame{W: 9, H: 9})
	if len(rec.paths[0].Points) != 2 {
		t.Errorf("error recovery: %v", rec.paths[0].Points)
	}
}

func TestSVGGradientUseAndAspect(t *testing.T) {
	src := `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" viewBox="0 0 10 10" width="10" height="10">
<defs><linearGradient id="g"><stop offset="0" stop-color="red"/><stop offset="100%" style="stop-color:#0000ff"/></linearGradient>
<rect id="r" width="4" height="4" fill="url(#g)"/></defs>
<use xlink:href="#r" x="1" y="1"/><use href="#r" x="5" y="5"/><use href="#missing"/></svg>`
	rec, _ := drawSVG(t, src, Frame{X: 0, Y: 0, W: 20, H: 10})
	// meet: the 10x10 box is centred in 20x10, so x is offset by 5.
	if len(rec.rects) != 2 {
		t.Fatalf("%d gradient fills", len(rec.rects))
	}
	if r := rec.rects[0]; math.Abs(r.X-6) > 1e-9 || math.Abs(r.Y-1) > 1e-9 || math.Abs(r.W-4) > 1e-9 {
		t.Errorf("gradient box %v", r)
	}
}

func TestSVGLimitsAndHostileInput(t *testing.T) {
	for name, c := range map[string]struct {
		src string
		lim SVGLimits
	}{
		"bytes":    {`<svg xmlns="http://www.w3.org/2000/svg"/>`, SVGLimits{MaxBytes: 10}},
		"elements": {`<svg><g/><g/><g/></svg>`, SVGLimits{MaxElements: 3}},
		"depth":    {strings.Repeat("<g>", 20) + strings.Repeat("</g>", 20), SVGLimits{MaxDepth: 5}},
	} {
		_, err := ParseSVG([]byte(c.src), &c.lim)
		if !errors.Is(err, ErrLimit) || !errors.Is(err, ErrSVG) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := ParseSVG([]byte(`<html/>`), nil); !errors.Is(err, ErrSVG) {
		t.Errorf("not svg: %v", err)
	}
	if _, err := ParseSVG([]byte(`<svg><g></svg>`), nil); !errors.Is(err, ErrSVG) {
		t.Errorf("broken xml: %v", err)
	}
	// Self-referencing use elements stop at the nesting limit.
	if _, err := ParseSVG([]byte(`<svg width="5" height="5"><g id="a"><use href="#a"/><rect width="1" height="1"/></g></svg>`), nil); !errors.Is(err, ErrLimit) {
		t.Errorf("cyclic use: %v", err)
	}
	// A path with too many segments is cut by the limit.
	if _, err := ParseSVG([]byte(`<svg width="5" height="5"><path d="`+strings.Repeat("L1 1", 5000)+`"/></svg>`), &SVGLimits{MaxPathSegments: 100}); !errors.Is(err, ErrLimit) {
		t.Errorf("long path: %v", err)
	}
}

func TestSVGElement(t *testing.T) {
	img, err := ParseSVG([]byte(`<svg viewBox="0 0 40 20"><rect width="40" height="20"/></svg>`), nil)
	if err != nil || img.Width != 30 || img.Height != 15 {
		t.Fatalf("%v %v x %v", err, img.Width, img.Height)
	}
	ctx := newCtx(t, monoFonts(t))
	r := (&SVG{Image: img, Alt: "box"}).Layout(ctx, Constraint{W: 20, H: 100})
	if r.Status != Complete || !approx(r.W, 20) || !approx(r.H, 10) {
		t.Errorf("scaled to the width: %v %v x %v", r.Status, r.W, r.H)
	}
	r = (&SVG{Image: img, Width: 80, Alt: "box"}).Layout(ctx, Constraint{W: 200, H: 100})
	if !approx(r.W, 80) || !approx(r.H, 40) {
		t.Errorf("width given: %v x %v", r.W, r.H)
	}
	rec := &recorder{}
	r.Node.Draw(rec, &DrawState{}, 0, 0)
	if len(rec.paths) != 1 || rec.bal != 0 {
		t.Errorf("drawn %d paths, balance %d", len(rec.paths), rec.bal)
	}
	if r := (&SVG{}).Layout(newCtx(t, monoFonts(t)), Constraint{W: 20, H: 20}); r.Status != NoFit {
		t.Error("nil image laid out")
	}
}

func FuzzSVG(f *testing.F) {
	f.Add(`<svg width="10" height="10"><path d="M0 0 A5 5 0 1 1 9 9 C1 2 3 4 5 6 Z" fill="url(#g)"/><linearGradient id="g"><stop/></linearGradient></svg>`)
	f.Add(`<svg viewBox="0 0 1 1"><use href="#a" id="a"/><g transform="rotate(30 1 1) scale(2)"><circle r="1"/></g></svg>`)
	f.Fuzz(func(t *testing.T, src string) {
		lim := SVGLimits{MaxBytes: 1 << 16, MaxPathSegments: 5000, MaxDrawn: 2000}
		img, err := ParseSVG([]byte(src), &lim)
		if err != nil {
			return
		}
		rec := &recorder{}
		_ = img.Draw(rec, Frame{W: 100, H: 100})
		if rec.bal != 0 {
			t.Fatal("unbalanced canvas state")
		}
		for _, p := range rec.paths {
			for _, pt := range p.Points {
				if math.IsNaN(pt.X) || math.IsNaN(pt.Y) {
					t.Fatal("NaN in path")
				}
			}
		}
	})
}
