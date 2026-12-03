package displaylist_test

import (
	"math"
	"strings"
	"testing"

	"recursiveai.org/go/onepdf/device"
	"recursiveai.org/go/onepdf/device/displaylist"
)

// Every expected text below is written out by hand from the format
// description, not captured from the writer.

const header = "onepdf-display-list 6\n"

// gsLine is the gs record for the initial state with the given matrix,
// fill and stroke.
func gsLine(ctm, fill, stroke string) string {
	return "gs ctm=" + ctm + " fill=" + fill + " stroke=" + stroke +
		" lw=1 cap=0 join=0 miter=10 dash=[] phase=0 flat=1 ri=RelativeColorimetric fa=1 sa=1 bm=Normal sm=0 ais=0 op=000\n"
}

const ident = "[1 0 0 1 0 0]"

func rect(x, y, w, h float64) *device.Path {
	var p device.Path
	p.Rect(x, y, w, h)
	return &p
}

func fillWith(rec *displaylist.Recorder, p *device.Path, st *device.State) {
	rec.FillPath(p, device.NonZero, st)
}

func rgbState(r, g, b float64) device.State {
	st := device.NewState()
	st.Fill = device.RGBColor(r, g, b)
	return st
}

// threeFn maps the parameter t to rgb(t, 1-t, 0.5).
type threeFn struct{}

func (threeFn) Eval(in [2]float64, out []float64) {
	out[0], out[1], out[2] = in[0], 1-in[0], 0.5
}

// xyFn maps (x, y) to rgb(x/2, y/4, 0).
type xyFn struct{}

func (xyFn) Eval(in [2]float64, out []float64) {
	out[0], out[1], out[2] = in[0]/2, in[1]/4, 0
}

func TestTextRecords(t *testing.T) {
	tests := []struct {
		name  string
		build func(rec *displaylist.Recorder)
		want  string
	}{
		{"paths and state", func(rec *displaylist.Recorder) {
			st := rgbState(1, 0, 0)
			fillWith(rec, rect(0, 0, 10, 10), &st)
			rec.FillPath(rect(20, 0, 10, 10), device.EvenOdd, &st) // same state: no gs
			st2 := st
			st2.Stroke = device.CMYKColor(0, 1, 1, 0)
			st2.LineWidth, st2.Cap, st2.Join = 2.5, device.RoundCap, device.BevelJoin
			st2.Dash, st2.DashPhase = []float64{3, 2}, 1
			var line device.Path
			line.Move(0, 0)
			line.Line(5, 5)
			rec.StrokePath(&line, &st2)
			st3 := st2
			st3.Fill = device.GrayColor(0.5)
			st3.FillAlpha, st3.StrokeAlpha, st3.Blend = 0.5, 0.25, device.BlendMultiply
			st3.AlphaIsShape, st3.FillOverprint, st3.OverprintMode = true, true, 1
			st3.TextKnockout = false
			st3.Intent = device.Saturation
			var curve device.Path
			curve.Move(0, 0)
			curve.Cubic(1, 2, 3, 4, 5, 6)
			curve.Close()
			rec.FillStrokePath(&curve, device.NonZero, &st3)
		}, gsLine(ident, "rgb(1 0 0)", "gray(0)") +
			"fill nonzero M 0 0 L 10 0 L 10 10 L 0 10 Z\n" +
			"fill evenodd M 20 0 L 30 0 L 30 10 L 20 10 Z\n" +
			"gs ctm=[1 0 0 1 0 0] fill=rgb(1 0 0) stroke=cmyk(0 1 1 0) lw=2.5 cap=1 join=2 miter=10 dash=[3 2] phase=1 flat=1 ri=RelativeColorimetric fa=1 sa=1 bm=Normal sm=0 ais=0 op=000\n" +
			"stroke M 0 0 L 5 5\n" +
			"gs ctm=[1 0 0 1 0 0] fill=gray(0.5) stroke=cmyk(0 1 1 0) lw=2.5 cap=1 join=2 miter=10 dash=[3 2] phase=1 flat=1 ri=Saturation fa=0.5 sa=0.25 bm=Multiply sm=0 ais=1 op=101 tk=0\n" +
			"fillstroke nonzero M 0 0 C 1 2 3 4 5 6 Z\n"},

		{"clip brackets", func(rec *displaylist.Recorder) {
			st := device.NewState()
			rec.Clip(rect(0, 0, 50, 50), device.NonZero, &st)
			rec.Clip(rect(5, 5, 5, 5), device.EvenOdd, &st)
			fillWith(rec, rect(0, 0, 1, 1), &st)
			rec.PopClip()
			rec.PopClip()
			rec.ClipText(nil, &st)
			rec.PopClip()
		}, gsLine(ident, "gray(0)", "gray(0)") +
			"clip nonzero M 0 0 L 50 0 L 50 50 L 0 50 Z\n" +
			"  clip evenodd M 5 5 L 10 5 L 10 10 L 5 10 Z\n" +
			"    fill nonzero M 0 0 L 1 0 L 1 1 L 0 1 Z\n" +
			"  pop-clip\n" +
			"pop-clip\n" +
			"text-clip\n" +
			"pop-clip\n"},

		{"text", func(rec *displaylist.Recorder) {
			st := device.NewState()
			font := &device.Font{Name: "F 1"}
			run := &device.GlyphRun{
				Font: font, Size: 10, HScale: 1, Matrix: device.Matrix{A: 1, D: 1, E: 10, F: 180},
				AdvX: 12.34567, Codes: []byte{0x41, 0x42},
				Glyphs: []device.Glyph{
					{Code: 0x41, GID: 1, HasGID: true, Unicode: "A", Width: 0.6},
					{Code: 0x42, X: 6, Width: 0.7, Unicode: "\u00e9"},
				},
			}
			rec.ShowText(run, &st)
			vert := &device.GlyphRun{
				Font: &device.Font{Name: "F2"}, Size: 20, Mode: device.TextFillStroke, CharSpacing: 2, WordSpacing: 10,
				HScale: 0.5, Rise: -1.5, Matrix: device.Matrix{A: 1, D: 1, E: 100, F: 180}, Vertical: true, AdvY: -16,
				Codes: []byte{0, 1}, Glyphs: []device.Glyph{{Code: 1, GID: 1, HasGID: true, Unicode: "A", X: -6.1, Y: -16, Width: 0.61, VX: 0.305, VY: 0.8, W1: -0.9}},
			}
			rec.ShowText(vert, &st)
		}, gsLine(ident, "gray(0)", "gray(0)") +
			"text font=/F#201 size=10 mode=0 tc=0 tw=0 th=1 rise=0 tm=[1 0 0 1 10 180] vert=0 adv=12.3457 0 codes=4142 glyphs=[65@0,0,0.6:g1:u41 66@6,0,0.7:uc3a9]\n" +
			"text font=/F2 size=20 mode=2 tc=2 tw=10 th=0.5 rise=-1.5 tm=[1 0 0 1 100 180] vert=1 adv=0 -16 codes=0001 glyphs=[1@-6.1,-16,0.61:g1:u41:v0.305,0.8,-0.9]\n"},

		{"images", func(rec *displaylist.Recorder) {
			st := device.NewState()
			rec.DrawImage(&device.Image{
				Name: "Im1", Kind: device.ImageDecoded, Width: 2, Height: 2, Space: device.ColorSpace{Kind: device.Gray},
				Samples: []byte{10, 20, 30, 40}, Encoded: []byte{1, 2, 3}, Dict: "<</Subtype /Image>>",
			}, &st)
			rec.DrawImage(&device.Image{
				Kind: device.ImageDecoded, Width: 2, Height: 2, Space: device.ColorSpace{Kind: device.Gray},
				Samples: []byte{10, 20, 30, 40}, Alpha: &device.Plane{Width: 2, Height: 2, Pix: []byte{255, 128, 0, 255}},
				Unreadable: true,
			}, &st)
			rec.DrawImage(&device.Image{Kind: device.ImageStencil, Width: 2, Height: 1, Coverage: []byte{255, 0}}, &st)
			rec.DrawImage(&device.Image{Name: "E", Kind: device.ImageEncoded, Width: 8, Height: 2, Dict: "<</Filter /JBIG2Decode>>"}, &st)
			rec.DrawImage(&device.Image{Name: "N", Kind: device.ImageNone}, &st)
			rec.DrawImage(&device.Image{Name: "L", Kind: device.ImageLimit}, &st)
			prof := device.NewICCProfile(3, []byte("profile-bytes"))
			rec.DrawImage(&device.Image{Name: "P", Kind: device.ImageDecoded, Width: 1, Height: 1,
				Space: device.ColorSpace{Kind: device.ICC, Profile: prof}, Samples: []byte{10, 20, 30, 40}}, &st)
		}, gsLine(ident, "gray(0)", "gray(0)") +
			"image /Im1 bytes=3 fnv=d0aa6218672cf5ab data=decoded:2x2:gray:dfd466d299e427e5 dict=<</Subtype /Image>>\n" +
			"image inline bytes=-1 fnv=cbf29ce484222325 data=decoded:2x2:gray:dfd466d299e427e5:alpha=2x2:be1f5b6705cd0753 dict=null\n" +
			"image inline bytes=0 fnv=cbf29ce484222325 data=stencil:2x1:0a99a607b6f60bea dict=null\n" +
			"image /E bytes=0 fnv=cbf29ce484222325 data=encoded:8x2 dict=<</Filter /JBIG2Decode>>\n" +
			"image /N bytes=0 fnv=cbf29ce484222325 data=none dict=null\n" +
			"image /L bytes=0 fnv=cbf29ce484222325 data=limit dict=null\n" +
			"image /P bytes=0 fnv=cbf29ce484222325 data=decoded:1x1:icc3:dfd466d299e427e5 dict=null\n"},

		{"unknown rendering intent", func(rec *displaylist.Recorder) {
			st := device.NewState()
			st.IntentName = "No Such"
			fillWith(rec, rect(0, 0, 10, 10), &st)
		}, strings.Replace(gsLine(ident, "gray(0)", "gray(0)"), "ri=RelativeColorimetric", "ri=No#20Such", 1) +
			"fill nonzero M 0 0 L 10 0 L 10 10 L 0 10 Z\n"},

		{"shadings", func(rec *displaylist.Recorder) {
			st := device.NewState()
			rgb := device.ColorSpace{Kind: device.RGB}
			rec.PaintShading(&device.Shading{Type: device.FunctionShading, Space: rgb, Function: xyFn{},
				BBox: &device.Rect{X1: 90, Y1: 90}, Domain: [4]float64{0, 2, 0, 4}, Matrix: device.Matrix{A: 1, D: 1, E: 20, F: 20}}, &st)
			rec.PaintShading(&device.Shading{Type: device.AxialShading, Space: rgb, Function: threeFn{},
				Coords: [6]float64{0, 0, 100, 0}, Domain: [4]float64{0, 1}, Extend: [2]bool{true, true}}, &st)
			rec.PaintShading(&device.Shading{Type: device.RadialShading, Space: rgb, Function: threeFn{}, AntiAlias: true,
				Background: []float64{1, 0.5, 0.5}, Coords: [6]float64{50, 50, 5, 60, 50, 25}, Domain: [4]float64{0, 1},
				Extend: [2]bool{false, true}}, &st)
			rec.PaintShading(&device.Shading{Type: device.FreeFormMesh, Space: rgb, Mesh: &device.Mesh{
				Vertices:  make([]device.MeshVertex, 3),
				Triangles: []uint32{0, 1, 2}}}, &st)
			rec.PaintShading(&device.Shading{Type: device.CoonsPatchMesh, Space: rgb, Function: threeFn{}, Mesh: &device.Mesh{
				Vertices: make([]device.MeshVertex, 162), Triangles: make([]uint32, 3*256), Patches: 2, Div: 8, Truncated: true}}, &st)
		}, gsLine(ident, "gray(0)", "gray(0)") +
			"shading type=1 cs=rgb fn=1 bbox=0 0 90 90 bg=none aa=0 domain=(0 2 0 4) matrix=[1 0 0 1 20 20] at-centre=(0.5 0.5 0)\n" +
			"shading type=2 cs=rgb fn=1 bbox=none bg=none aa=0 coords=(0 0 100 0) domain=(0 1) extend=11 at-start=(0 1 0.5) at-mid=(0.5 0.5 0.5) at-end=(1 0 0.5)\n" +
			"shading type=3 cs=rgb fn=1 bbox=none bg=(1 0.5 0.5) aa=1 coords=(50 50 5 60 50 25) domain=(0 1) extend=01 at-start=(0 1 0.5) at-mid=(0.5 0.5 0.5) at-end=(1 0 0.5)\n" +
			"shading type=4 cs=rgb fn=0 bbox=none bg=none aa=0 vertices=3 triangles=1\n" +
			"shading type=6 cs=rgb fn=1 bbox=none bg=none aa=0 vertices=162 triangles=256 patches=2 div=8 truncated\n"},

		{"patterns", func(rec *displaylist.Recorder) {
			cellRec := displaylist.NewRecorder()
			cs := device.NewState()
			cs.Fill = device.RGBColor(0, 0, 1)
			fillWith(cellRec, rect(0, 0, 5, 5), &cs)
			p1 := &device.Pattern{Name: "P1", Kind: device.TilingPattern, PaintType: 1, TilingType: 1,
				BBox: device.Rect{X1: 10, Y1: 10}, XStep: 10, YStep: 10, Matrix: device.Matrix{A: 1, D: -1, F: 200},
				Cell: cellRec.List()}
			p2 := &device.Pattern{Name: "P2", Kind: device.TilingPattern, PaintType: 2, TilingType: 3,
				BBox: device.Rect{X0: -2, Y0: -2, X1: 8, Y1: 8}, XStep: 12, YStep: 14, Matrix: device.Identity,
				Cell: displaylist.NewRecorder().List()}
			p3 := &device.Pattern{Name: "S P", Kind: device.ShadingPattern, Matrix: device.Matrix{A: 1, D: -1, E: 20, F: 200},
				Shading: &device.Shading{Type: device.AxialShading, Space: device.ColorSpace{Kind: device.RGB}, Function: threeFn{},
					Coords: [6]float64{0, 0, 100, 0}, Domain: [4]float64{0, 1}}}
			st := device.NewState()
			st.CTM = device.Matrix{A: 1, D: -1, F: 200}
			st.Fill = device.PatternColor(p1, nil)
			fillWith(rec, rect(10, 10, 80, 40), &st)
			tint := device.RGBColor(0, 0.5, 0)
			st.Fill = device.PatternColor(p2, &tint)
			st.Stroke = device.PatternColor(p1, nil)
			fillWith(rec, rect(100, 10, 80, 40), &st)
			st.Fill = device.PatternColor(p3, nil)
			fillWith(rec, rect(0, 0, 1, 1), &st)
		}, "pattern-def #1 /P1 tiling paint=1 tile=1 bbox=0 0 10 10 step=10 10 matrix=[1 0 0 -1 0 200]\n" +
			"  gs ctm=[1 0 0 1 0 0] fill=rgb(0 0 1) stroke=gray(0) lw=1 cap=0 join=0 miter=10 dash=[] phase=0 flat=1 ri=RelativeColorimetric fa=1 sa=1 bm=Normal sm=0 ais=0 op=000\n" +
			"  fill nonzero M 0 0 L 5 0 L 5 5 L 0 5 Z\n" +
			"end-pattern-def\n" +
			"gs ctm=[1 0 0 -1 0 200] fill=pattern(#1 /P1) stroke=gray(0) lw=1 cap=0 join=0 miter=10 dash=[] phase=0 flat=1 ri=RelativeColorimetric fa=1 sa=1 bm=Normal sm=0 ais=0 op=000\n" +
			"fill nonzero M 10 10 L 90 10 L 90 50 L 10 50 Z\n" +
			"pattern-def #2 /P2 tiling paint=2 tile=3 bbox=-2 -2 8 8 step=12 14 matrix=[1 0 0 1 0 0]\n" +
			"end-pattern-def\n" +
			"gs ctm=[1 0 0 -1 0 200] fill=pattern(#2 /P2 rgb 0 0.5 0) stroke=pattern(#1 /P1) lw=1 cap=0 join=0 miter=10 dash=[] phase=0 flat=1 ri=RelativeColorimetric fa=1 sa=1 bm=Normal sm=0 ais=0 op=000\n" +
			"fill nonzero M 100 10 L 180 10 L 180 50 L 100 50 Z\n" +
			"pattern-def #3 /S#20P shading matrix=[1 0 0 -1 20 200]\n" +
			"  shading type=2 cs=rgb fn=1 bbox=none bg=none aa=0 coords=(0 0 100 0) domain=(0 1) extend=00 at-start=(0 1 0.5) at-mid=(0.5 0.5 0.5) at-end=(1 0 0.5)\n" +
			"end-pattern-def\n" +
			"gs ctm=[1 0 0 -1 0 200] fill=pattern(#3 /S#20P) stroke=pattern(#1 /P1) lw=1 cap=0 join=0 miter=10 dash=[] phase=0 flat=1 ri=RelativeColorimetric fa=1 sa=1 bm=Normal sm=0 ais=0 op=000\n" +
			"fill nonzero M 0 0 L 1 0 L 1 1 L 0 1 Z\n"},

		{"groups, soft masks, marked content, annotations, Type 3 glyphs", func(rec *displaylist.Recorder) {
			st := device.NewState()
			grp := &device.Group{BBox: device.Rect{X1: 100, Y1: 100}, Isolated: true, ColorSpace: "/DeviceRGB"}
			rec.BeginGroup(grp, &st)
			fillWith(rec, rect(0, 0, 60, 60), &st)
			rec.EndGroup()
			rec.BeginGroup(&device.Group{BBox: device.Rect{X0: 100, Y0: 100, X1: 150, Y1: 150}, Knockout: true}, &st)
			rec.EndGroup()

			maskRec := displaylist.NewRecorder()
			ms := device.NewState()
			ms.Fill = device.GrayColor(1)
			fillWith(maskRec, rect(0, 0, 50, 100), &ms)
			var table [256]byte
			for i := range table {
				table[i] = byte(255 - i)
			}
			mask := &device.SoftMask{Type: device.AlphaMask, BBox: device.Rect{X1: 100, Y1: 100}, Backdrop: []float64{0.25},
				Transfer: "<</FunctionType 2>>", Table: &table, Content: maskRec.List()}
			sm := st
			sm.SoftMask = mask
			fillWith(rec, rect(0, 0, 100, 100), &sm)

			rec.BeginMarkedContent(&device.MarkedContent{Tag: "Artifact"})
			rec.BeginMarkedContent(&device.MarkedContent{Tag: "OC", Props: "<</Type /OCG>>"})
			rec.EndMarkedContent()
			rec.EndMarkedContent()

			rec.BeginAnnotation(&device.Annotation{Subtype: "Stamp", Rect: device.Rect{X0: 10, Y0: 10, X1: 110, Y1: 60}, Flags: 4})
			fillWith(rec, rect(0, 0, 1, 1), &st)
			rec.EndAnnotation()
			rec.BeginAnnotation(&device.Annotation{Subtype: "Caret", Rect: device.Rect{X1: 5, Y1: 5}, Flags: 4, Generated: true})
			rec.EndAnnotation()

			f := &device.Font{Name: "F1", Type3: true}
			rec.BeginType3Glyph(&device.Type3Glyph{Font: f, Code: 65, Name: "sq", Advance: 0.6}, &st)
			fillWith(rec, rect(0, 0, 500, 700), &st)
			rec.EndType3Glyph()
			rec.BeginType3Glyph(&device.Type3Glyph{Font: f, Code: 66, Advance: 0.7, Unicode: "B"}, &st)
			rec.EndType3Glyph()
		}, gsLine(ident, "gray(0)", "gray(0)") +
			"begin-group bbox=0 0 100 100 isolated=1 knockout=0 cs=/DeviceRGB\n" +
			"  " + gsLine(ident, "gray(0)", "gray(0)") +
			"  fill nonzero M 0 0 L 60 0 L 60 60 L 0 60 Z\n" +
			"end-group\n" +
			gsLine(ident, "gray(0)", "gray(0)") +
			"begin-group bbox=100 100 150 150 isolated=0 knockout=1 cs=null\n" +
			"end-group\n" +
			"begin-softmask id=1 type=alpha bbox=0 0 100 100 bc=[0.25] tr=<</FunctionType 2>> trtable=" + hexRamp() + "\n" +
			"  " + gsLine(ident, "gray(1)", "gray(0)") +
			"  fill nonzero M 0 0 L 50 0 L 50 100 L 0 100 Z\n" +
			"end-softmask\n" +
			strings.Replace(gsLine(ident, "gray(0)", "gray(0)"), "sm=0", "sm=1", 1) +
			"fill nonzero M 0 0 L 100 0 L 100 100 L 0 100 Z\n" +
			"begin-mc /Artifact props=null\n" +
			"  begin-mc /OC props=<</Type /OCG>>\n" +
			"  end-mc\n" +
			"end-mc\n" +
			"begin-annot /Stamp rect=10 10 110 60 flags=4\n" +
			"  " + gsLine(ident, "gray(0)", "gray(0)") +
			"  fill nonzero M 0 0 L 1 0 L 1 1 L 0 1 Z\n" +
			"end-annot\n" +
			"begin-annot /Caret rect=0 0 5 5 flags=4 generated=1\n" +
			"end-annot\n" +
			gsLine(ident, "gray(0)", "gray(0)") +
			"begin-glyph font=/F1 code=65 name=/sq adv=0.6\n" +
			"  " + gsLine(ident, "gray(0)", "gray(0)") +
			"  fill nonzero M 0 0 L 500 0 L 500 700 L 0 700 Z\n" +
			"end-glyph\n" +
			gsLine(ident, "gray(0)", "gray(0)") +
			"begin-glyph font=/F1 code=66 name=none adv=0.7 u=42\n" +
			"end-glyph\n"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := displaylist.NewRecorder()
			tc.build(rec)
			l := rec.List()
			want := header + tc.want
			if got := l.Text(); got != want {
				t.Fatalf("text mismatch\n got:\n%s\nwant:\n%s", got, want)
			}
			// The text reads back to a list that writes the same text.
			l2, err := displaylist.ParseText([]byte(want))
			if err != nil {
				t.Fatalf("ParseText: %v", err)
			}
			if got := l2.Text(); got != want {
				t.Fatalf("round trip changed the text\n got:\n%s\nwant:\n%s", got, want)
			}
		})
	}
}

func hexRamp() string {
	const digits = "0123456789abcdef"
	var b strings.Builder
	for i := 255; i >= 0; i-- {
		b.WriteByte(digits[i>>4])
		b.WriteByte(digits[i&15])
	}
	return b.String()
}

func TestPageRecord(t *testing.T) {
	rec := displaylist.NewRecorder()
	rec.BeginPage(&device.Page{Box: device.Rect{X0: 10, Y0: 20, X1: 210, Y1: 120}, BoxName: device.CropBox, Rotate: 90,
		UserUnit: 1, Scale: 1, Width: 100, Height: 200, Base: device.Matrix{B: 1, C: 1, E: -20, F: -10}})
	st := device.NewState()
	fillWith(rec, rect(0, 0, 1, 1), &st)
	rec.EndPage()
	want := header +
		"page box=10 20 210 120 name=CropBox rotate=90 unit=1 scale=1 size=100 200 base=[0 1 1 0 -20 -10]\n" +
		"  " + gsLine(ident, "gray(0)", "gray(0)") +
		"  fill nonzero M 0 0 L 1 0 L 1 1 L 0 1 Z\n" +
		"end-page\n"
	if got := rec.List().Text(); got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestMeshDigest(t *testing.T) {
	m := &device.Mesh{Vertices: []device.MeshVertex{
		{X: 0, Y: 0, V: [4]float64{1, 0, 0, 0}}, {X: 10, Y: 0, V: [4]float64{0, 1, 0, 0}}, {X: 0, Y: 10.5, V: [4]float64{0, 0, 1, 0}}},
		Triangles: []uint32{0, 1, 2}}
	rec := displaylist.NewRecorder()
	st := device.NewState()
	rec.PaintShading(&device.Shading{Type: device.FreeFormMesh, Space: device.ColorSpace{Kind: device.RGB}, Mesh: m}, &st)
	var sb strings.Builder
	tw := displaylist.NewTextWriter(&sb)
	tw.MeshDigest = true
	rec.List().Replay(tw, nil)
	if err := tw.Flush(); err != nil {
		t.Fatal(err)
	}
	want := "shading type=4 cs=rgb fn=0 bbox=none bg=none aa=0 vertices=3 triangles=1 fnv=556ca3cfc526d2ea\n"
	if !strings.HasSuffix(sb.String(), want) {
		t.Fatalf("got %q, want suffix %q", sb.String(), want)
	}
}

func TestNumbers(t *testing.T) {
	// Each case is a one-record page; the number shows in the size field.
	cases := []struct {
		x    float64
		want string
	}{
		{0, "0"}, {12, "12"}, {-0.5, "-0.5"}, {3.14159, "3.1416"}, {-0.00001, "0"},
		{0.03125, "0.0312"}, // 312.5 scaled: tie to even
		{0.09375, "0.0938"}, // 937.5 scaled: tie to even
		{1e14, "huge"}, {-1e14, "-huge"}, {12345678901.5, "12345678901.5"},
		{2.5e-5, "0"}, {1234.5, "1234.5"}, {100, "100"},
		{math.NaN(), "nan"}, {math.Inf(1), "inf"}, {math.Inf(-1), "-inf"}, {math.Copysign(0, -1), "0"},
	}
	for _, c := range cases {
		rec := displaylist.NewRecorder()
		rec.BeginPage(&device.Page{Width: c.x, Base: device.Identity})
		line := strings.Split(rec.List().Text(), "\n")[1]
		want := "size=" + c.want + " 0 "
		if !strings.Contains(line, want) {
			t.Errorf("%v printed as %q, want %q in it", c.x, line, want)
		}
	}
}
