package onepdf

import (
	"math"

	"recursiveai.org/go/onepdf/device"
	"recursiveai.org/go/onepdf/device/displaylist"
)

// doXObject runs the Do operator.
func (in *interp) doXObject(s *stream, name string) {
	xd := s.res.Dict("XObject")
	if xd == nil {
		in.warn("no XObject resources for %q", name)
		return
	}
	stm, ok := xd.Get(name).(*Stream)
	if !ok {
		in.warn("XObject %q not found", name)
		return
	}
	dict := stm.Dict()
	if in.hidden > 0 {
		return
	}
	if dict.Has("OC") && !in.ocVisible(dict.Raw("OC")) {
		return
	}
	sub, _ := dict.Name("Subtype")
	switch {
	case sub == "Image":
		in.drawImage(s, name, stm)
	case sub == "Form" || (sub == "" && dict.Has("BBox")):
		in.drawForm(s, stm)
	case sub == "PS":
	default:
		in.warn("XObject %q has unsupported subtype %q", name, string(sub))
	}
}

func rectOfArray(a *Array) (device.Rect, bool) {
	if a == nil || a.Len() < 4 {
		return device.Rect{}, false
	}
	x0, y0, x1, y1 := a.Real(0, math.NaN()), a.Real(1, math.NaN()), a.Real(2, math.NaN()), a.Real(3, math.NaN())
	r := device.Rect{X0: math.Min(x0, x1), Y0: math.Min(y0, y1), X1: math.Max(x0, x1), Y1: math.Max(y0, y1)}
	return r, r.IsFinite()
}

func matrixOf(a *Array) device.Matrix {
	if a == nil || a.Len() < 6 {
		return device.Identity
	}
	m := device.Matrix{A: a.Real(0, 1), B: a.Real(1, 0), C: a.Real(2, 0), D: a.Real(3, 1), E: a.Real(4, 0), F: a.Real(5, 0)}
	if !m.IsFinite() {
		return device.Identity
	}
	return m
}

// formEnter checks the recursion limits for a form-like stream and marks it
// active; the caller calls formLeave when done.
func (in *interp) formEnter(stm *Stream) bool {
	if in.depth >= in.maxRec {
		in.warn("form XObject nesting is deeper than %d", in.maxRec)
		if in.obs != nil {
			in.obs.problem("form XObjects are nested too deeply")
		}
		return false
	}
	if in.active[stm] {
		in.warn("form XObject uses itself")
		if in.obs != nil {
			in.obs.problem("a form XObject uses itself")
		}
		return false
	}
	in.active[stm] = true
	in.depth++
	return true
}

func (in *interp) formLeave(stm *Stream) {
	in.depth--
	delete(in.active, stm)
}

// drawForm paints a Form XObject (ISO 32000-2 8.10): the state is saved, the
// form matrix concatenated, the content clipped to the form's box, and a
// transparency group reported when it can change the result (11.6.6).
func (in *interp) drawForm(s *stream, stm *Stream) {
	dict := stm.Dict()
	data, err := stm.Decode()
	if err != nil && (len(data) == 0 || in.obs != nil) {
		in.warn("form XObject could not be decoded: %v", err)
		if in.obs != nil {
			in.obs.problem("a form XObject could not be decoded")
		}
		return
	}
	if !in.formEnter(stm) {
		return
	}
	defer in.formLeave(stm)
	// A form reaches the device as a note, a clip and maybe a group; counting
	// it keeps forms that draw forms from running away.
	if !in.spendCall() {
		return
	}
	matrix := matrixOf(dict.Array("Matrix"))
	bbox, hasBox := rectOfArray(dict.Array("BBox"))

	in.noteState()
	saved := in.gs
	savedBase := in.base
	clipMark := in.clipDepth
	group := dict.Dict("Group")
	report := false
	if group != nil {
		if t, _ := group.Name("S"); t == "Transparency" {
			st := &in.gs.st
			iso, ko := group.BoolOr("I", false), group.BoolOr("K", false)
			report = iso || ko || st.FillAlpha != 1 || st.Blend != device.BlendNormal || st.SoftMask != nil
			if report {
				g := &device.Group{Isolated: iso, Knockout: ko}
				if hasBox {
					g.BBox = bbox.Transform(matrix)
				}
				if cs := group.Raw("CS"); cs != nil {
					g.ColorSpace = canonObject(cs)
				}
				in.dev.BeginGroup(g, st)
				st.FillAlpha, st.StrokeAlpha, st.Blend, st.SoftMask = 1, 1, device.BlendNormal, nil
			}
		}
	}
	in.gs.st.CTM = matrix.Mul(in.gs.st.CTM)
	in.base = in.gs.st.CTM
	if hasBox {
		var p device.Path
		p.Rect(bbox.X0, bbox.Y0, bbox.Width(), bbox.Height())
		in.dev.Clip(&p, device.NonZero, &in.gs.st)
		in.clipDepth++
	}
	res := dict.Dict("Resources")
	if res == nil {
		res = s.res
	}
	in.src = streamSrc{kind: srcForm, stm: stm, group: group != nil}
	in.runStream(data, res, s.uncolored)
	in.popClips(clipMark)
	if report {
		in.dev.EndGroup()
	}
	in.gs = saved
	in.base = savedBase
}

// noteState tells the device the state in force at a form entry.
func (in *interp) noteState() { device.NoteState(in.dev, &in.gs.st) }

// withRecorder runs fn with the device swapped for a fresh recorder and returns
// what it recorded.
func (in *interp) withRecorder(fn func()) *displaylist.List {
	rec := displaylist.NewRecorder()
	saveDev, saveHidden := in.dev, in.hidden
	in.dev, in.hidden = rec, 0
	fn()
	in.dev, in.hidden = saveDev, saveHidden
	return rec.List()
}

// softMask builds the soft mask a /SMask dictionary describes (ISO 32000-2
// 11.6.5.2). Its content is recorded now, from the state in force, in the
// output space.
func (in *interp) softMask(s *stream, d *Dict) *device.SoftMask {
	stm := d.Stream("G")
	if stm == nil {
		in.warn("soft mask has no /G group")
		return nil
	}
	gd := stm.Dict()
	m := &device.SoftMask{Type: device.LuminosityMask}
	if t, _ := d.Name("S"); t == "Alpha" {
		m.Type = device.AlphaMask
	}
	matrix := matrixOf(gd.Array("Matrix"))
	if bb, ok := rectOfArray(gd.Array("BBox")); ok {
		m.BBox = bb.Transform(matrix)
	}
	if bc := d.Array("BC"); bc != nil {
		m.Backdrop = numberList(bc)
		if grp := gd.Dict("Group"); grp != nil {
			if cs := grp.Get("CS"); cs != nil {
				if space := in.parseColorSpace(grp.Raw("CS"), s.res, 0); space != nil && space.kind != csPattern && space.n == len(m.Backdrop) {
					if c, ok := space.color(m.Backdrop); ok {
						m.BackdropColor = &c
					}
				}
			}
		} else if len(m.Backdrop) == 1 {
			c, _ := csDeviceGray.color(m.Backdrop)
			m.BackdropColor = &c
		}
	}
	if tr := d.Get("TR"); tr != nil {
		if n, ok := tr.(Name); !ok || n != "Identity" {
			m.Transfer = canonObject(tr)
			if fn := in.doc.parseFunction(d.Raw("TR"), 0); fn != nil && fn.numIn() == 1 && fn.numOut() >= 1 && !in.skipOverBudget(fn, "transfer function") {
				var tab [256]byte
				var out [funcMaxOut]float64
				for i := range tab {
					var inp [8]float64
					inp[0] = float64(i) / 255
					fn.eval(&inp, &out)
					tab[i] = byte(clampF(math.Floor(float64(out[0]*255)+0.5), 0, 255))
				}
				m.Table = &tab
			}
		}
	}
	if !in.formEnter(stm) {
		return nil
	}
	defer in.formLeave(stm)
	data, err := stm.Decode()
	if err != nil && len(data) == 0 {
		return nil
	}
	saved := in.gs
	savedBase := in.base
	st := &in.gs.st
	st.FillAlpha, st.StrokeAlpha, st.Blend, st.SoftMask = 1, 1, device.BlendNormal, nil
	list := in.withRecorder(func() {
		clipMark := in.clipDepth
		in.gs.st.CTM = matrix.Mul(in.gs.st.CTM)
		in.base = in.gs.st.CTM
		if bb, ok := rectOfArray(gd.Array("BBox")); ok {
			var p device.Path
			p.Rect(bb.X0, bb.Y0, bb.Width(), bb.Height())
			in.dev.Clip(&p, device.NonZero, &in.gs.st)
			in.clipDepth++
		}
		res := gd.Dict("Resources")
		if res == nil {
			res = s.res
		}
		in.src = streamSrc{kind: srcMask, stm: stm}
		in.runStream(data, res, false)
		in.popClips(clipMark)
	})
	in.gs = saved
	in.base = savedBase
	m.Content = list
	return m
}

// pattern returns the pattern the named resource describes, building it on
// first use (once per pattern and base transform).
func (in *interp) pattern(s *stream, name string) *device.Pattern {
	pd := s.res.Dict("Pattern")
	if pd == nil {
		in.warn("no Pattern resources for %q", name)
		return nil
	}
	var dict *Dict
	var stm *Stream
	switch v := pd.Get(name).(type) {
	case *Stream:
		stm, dict = v, v.Dict()
	case *Dict:
		dict = v
	default:
		in.warn("pattern %q not found", name)
		return nil
	}
	key := patKey{dict, in.base}
	if p, ok := in.patterns[key]; ok {
		return p
	}
	matrix := matrixOf(dict.Array("Matrix")).Mul(in.base)
	pat := &device.Pattern{Name: name, Matrix: matrix}
	switch dict.IntOr("PatternType", 0) {
	case 1:
		if stm == nil {
			return nil
		}
		bbox, ok := rectOfArray(dict.Array("BBox"))
		if !ok {
			in.warn("tiling pattern %q has no usable /BBox", name)
			return nil
		}
		pat.Kind = device.TilingPattern
		pat.PaintType = int(dict.IntOr("PaintType", 1))
		pat.TilingType = int(dict.IntOr("TilingType", 1))
		pat.BBox = bbox
		pat.XStep, pat.YStep = dict.RealOr("XStep", bbox.Width()), dict.RealOr("YStep", bbox.Height())
		if pat.XStep == 0 {
			pat.XStep = bbox.Width()
		}
		if pat.YStep == 0 {
			pat.YStep = bbox.Height()
		}
		data, err := stm.Decode()
		if err != nil && len(data) == 0 {
			return nil
		}
		if !in.formEnter(stm) {
			return nil
		}
		in.patterns[key] = nil // a cell that refers to itself finds nothing
		cellRes := dict.Dict("Resources")
		if cellRes == nil {
			cellRes = s.res
		}
		saved, savedStack, savedBase, savedClip := in.gs, in.stack, in.base, in.clipDepth
		in.stack = nil
		list := in.withRecorder(func() {
			in.initialState(device.Identity)
			var p device.Path
			p.Rect(bbox.X0, bbox.Y0, bbox.Width(), bbox.Height())
			in.dev.Clip(&p, device.NonZero, &in.gs.st)
			in.clipDepth++
			in.src = streamSrc{kind: srcPattern, stm: stm}
			in.runStream(data, cellRes, pat.PaintType == 2)
			in.popClips(0)
		})
		in.gs, in.stack, in.base, in.clipDepth = saved, savedStack, savedBase, savedClip
		in.formLeave(stm)
		pat.Cell = list
	case 2:
		sh := in.shading(dict.Get("Shading"), s.res)
		if sh == nil {
			return nil
		}
		pat.Kind = device.ShadingPattern
		pat.Shading = sh
	default:
		in.warn("pattern %q has an unknown /PatternType", name)
		return nil
	}
	in.patterns[key] = pat
	return pat
}
