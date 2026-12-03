package onepdf

import (
	"math"

	"recursiveai.org/go/onepdf/device"
)

// deviceCS returns the space g/rg/k and the device-space names select,
// honouring a /DefaultGray, /DefaultRGB or /DefaultCMYK resource (ISO 32000-2
// 8.6.5.6).
func (in *interp) deviceCS(s *stream, dev *colorSpace) *colorSpace {
	var key string
	switch dev.kind {
	case csGray:
		key = "DefaultGray"
	case csRGB:
		key = "DefaultRGB"
	default:
		key = "DefaultCMYK"
	}
	if s.res == nil {
		return dev
	}
	cd := s.res.Dict("ColorSpace")
	if cd == nil || !cd.Has(key) {
		return dev
	}
	if cs := in.namedColorSpace(s.res, key, 1); cs != nil && cs.n == dev.n && cs.kind != csPattern && cs.kind != csIndexed {
		return cs
	}
	return dev
}

func (in *interp) deviceColor(s *stream, op string) {
	if s.uncolored {
		return
	}
	var dev *colorSpace
	switch op {
	case "g", "G":
		dev = csDeviceGray
	case "rg", "RG":
		dev = csDeviceRGB
	default:
		dev = csDeviceCMYK
	}
	v, ok := s.nums(dev.n)
	if !ok {
		return
	}
	cs := in.deviceCS(s, dev)
	col, ok := cs.color(v)
	if !ok {
		return
	}
	if op[0] >= 'a' {
		in.gs.fillCS, in.gs.st.Fill = cs, col
	} else {
		in.gs.strokeCS, in.gs.st.Stroke = cs, col
	}
}

func (in *interp) setColorSpace(s *stream, fill bool) {
	if s.uncolored {
		return
	}
	name, ok := s.name(len(s.ops) - 1)
	if !ok {
		return
	}
	var cs *colorSpace
	switch name {
	case "DeviceGray", "G":
		cs = in.deviceCS(s, csDeviceGray)
	case "DeviceRGB", "RGB":
		cs = in.deviceCS(s, csDeviceRGB)
	case "DeviceCMYK", "CMYK":
		cs = in.deviceCS(s, csDeviceCMYK)
	default:
		cs = in.parseColorSpace(Name(name), s.res, 0)
	}
	if cs == nil {
		in.warn("colour space %q not found", name)
		return
	}
	if fill {
		in.gs.fillCS, in.gs.st.Fill = cs, cs.initial()
	} else {
		in.gs.strokeCS, in.gs.st.Stroke = cs, cs.initial()
	}
}

func (in *interp) setColor(s *stream, fill bool) {
	if s.uncolored {
		return
	}
	cs := in.gs.strokeCS
	if fill {
		cs = in.gs.fillCS
	}
	var col device.Color
	if cs.kind == csPattern {
		if len(s.ops) == 0 || s.ops[len(s.ops)-1].kind != opName {
			return
		}
		pat := in.pattern(s, s.ops[len(s.ops)-1].s)
		if pat == nil {
			return
		}
		var tint *device.Color
		if cs.base != nil {
			var nv []float64
			for _, o := range s.ops[:len(s.ops)-1] {
				if o.kind == opNum {
					nv = append(nv, o.f)
				}
			}
			if len(nv) >= cs.base.n {
				if c, ok := cs.base.color(nv[len(nv)-cs.base.n:]); ok {
					tint = &c
				}
			}
		}
		col = device.PatternColor(pat, tint)
	} else {
		if len(s.ops) < cs.n {
			return
		}
		var nv [8]float64
		for i, o := range s.ops[len(s.ops)-cs.n:] {
			if o.kind != opNum || math.IsNaN(o.f) || math.IsInf(o.f, 0) {
				return
			}
			nv[i] = o.f
		}
		c, ok := cs.color(nv[:cs.n])
		if !ok {
			return
		}
		col = c
	}
	if fill {
		in.gs.st.Fill = col
	} else {
		in.gs.st.Stroke = col
	}
}

// extGState applies the named /ExtGState resource (ISO 32000-2 8.4.5,
// Table 57). Keys apply in a fixed order, so the result never depends on how
// the dictionary happens to be stored.
func (in *interp) extGState(s *stream, name string) {
	eg := s.res.Dict("ExtGState")
	if eg == nil {
		in.warn("no ExtGState resources for %q", name)
		return
	}
	d := eg.Dict(name)
	if d == nil {
		in.warn("ExtGState %q not found", name)
		return
	}
	st := &in.gs.st
	num := func(key string) (float64, bool) {
		switch v := d.Get(key).(type) {
		case Int:
			return float64(v), true
		case Real:
			f := float64(v)
			return f, !math.IsNaN(f) && !math.IsInf(f, 0)
		}
		return 0, false
	}
	if v, ok := num("LW"); ok {
		st.LineWidth = math.Abs(v)
	}
	if v, ok := num("LC"); ok && v >= 0 && v <= 2 {
		st.Cap = device.LineCap(v)
	}
	if v, ok := num("LJ"); ok && v >= 0 && v <= 2 {
		st.Join = device.LineJoin(v)
	}
	if v, ok := num("ML"); ok {
		st.MiterLimit = v
	}
	if a := d.Array("D"); a != nil && a.Len() >= 2 {
		if arr, ok := a.Get(0).(*Array); ok {
			in.setDash(arr, a.Real(1, 0))
		}
	}
	if n, ok := d.Name("RI"); ok {
		in.setIntent(string(n))
	}
	if v, ok := num("FL"); ok {
		st.Flatness = v
	}
	if d.Has("OP") {
		v := d.BoolOr("OP", false)
		st.StrokeOverprint = v
		if !d.Has("op") {
			st.FillOverprint = v
		}
	}
	if d.Has("op") {
		st.FillOverprint = d.BoolOr("op", false)
	}
	if v, ok := num("OPM"); ok {
		st.OverprintMode = int(v)
	}
	if a := d.Array("Font"); a != nil && a.Len() >= 2 {
		if fd, ok := a.Get(0).(*Dict); ok {
			if fe := in.fontFor(fd, ""); fe != nil {
				in.gs.font = fe
				in.gs.size = a.Real(1, 0)
			}
		}
	}
	if v := d.Get("BM"); v != nil {
		switch b := v.(type) {
		case Name:
			if m, ok := device.ParseBlendMode(string(b)); ok {
				st.Blend = m
			}
		case *Array:
			for i := 0; i < b.Len(); i++ {
				if n, ok := b.Name(i); ok {
					if m, ok := device.ParseBlendMode(string(n)); ok {
						st.Blend = m
						break
					}
				}
			}
		}
	}
	if d.Has("SMask") {
		switch m := d.Get("SMask").(type) {
		case Name:
			st.SoftMask = nil
		case *Dict:
			st.SoftMask = in.softMask(s, m)
		}
	}
	if v, ok := num("CA"); ok {
		st.StrokeAlpha = clampF(v, 0, 1)
	}
	if v, ok := num("ca"); ok {
		st.FillAlpha = clampF(v, 0, 1)
	}
	if d.Has("AIS") {
		st.AlphaIsShape = d.BoolOr("AIS", false)
	}
	if d.Has("TK") {
		st.TextKnockout = d.BoolOr("TK", true)
	}
}

// setIntent sets the rendering intent. An unknown name reads as
// RelativeColorimetric (ISO 32000-2 8.6.5.8) and is kept by name so a device
// can see what the file wrote.
func (in *interp) setIntent(name string) {
	st := &in.gs.st
	v, ok := device.ParseRenderingIntent(name)
	st.Intent = v
	st.IntentName = ""
	if !ok {
		st.IntentName = name
	}
}
