package onepdf

import (
	"context"
	"errors"
)

// Image redaction: the samples under an area are blanked in the image's
// stored sample domain and the image is stored again as Flate, so nothing of
// the original encoding (or of a codec's hidden data) survives.

// redImage is a blanked image waiting to be written.
type redImage struct {
	dict  *Dict
	data  []byte
	smask *redImage
	mask  *redImage
}

// redSamples are the packed samples of an image as stored: rows padded to whole bytes.
type redSamples struct {
	w, h, bpc, comps int
	data             []byte
	stencil          bool
}

func (s *redSamples) stride() int { return (s.w*s.comps*s.bpc + 7) / 8 }

// redReadSamples undoes the stream's filters (through the decoder set for an
// image codec). whole is true when the image cannot be read back as samples,
// so that the only safe change is to remove it.
func redReadSamples(stm *Stream, res *Dict, dec *ImageDecoders) (s *redSamples, whole bool) {
	d := stm.Dict()
	w, h := int(clampInt32(d.IntOr("Width", 0))), int(clampInt32(d.IntOr("Height", 0)))
	stencil := d.BoolOr("ImageMask", false)
	bpc := int(clampInt32(d.IntOr("BitsPerComponent", 0)))
	if stencil {
		bpc = 1
	}
	data, rest, err := stm.DecodePartial()
	if err != nil && !errors.Is(err, ErrFormat) {
		return nil, true
	}
	comps := 0
	if !stencil {
		if cs := d.Get("ColorSpace"); cs != nil {
			sp, ok := ResolveImageSpace(cs, func(n Name) Object {
				if res == nil {
					return nil
				}
				return res.Dict("ColorSpace").Get(string(n))
			})
			if ok {
				comps = sp.Components
			}
		}
	} else {
		comps = 1
	}
	if len(rest) > 0 {
		if len(rest) != 1 {
			return nil, true
		}
		if dec == nil {
			dec = stm.decoders()
		}
		codec, ok := dec.Lookup(string(rest[0].Name))
		if !ok {
			return nil, true
		}
		req := &ImageRequest{Filter: string(rest[0].Name), Data: data, Globals: stm.globals(rest[0]),
			Width: w, Height: h, BitsPerComponent: bpc, ColorTransform: -1, MaxPixels: stm.pixelLimit()}
		if p := rest[0].Params; p != nil {
			if v, ok := p.Get("ColorTransform").(Int); ok {
				req.ColorTransform = int(v)
			}
		}
		out, derr := runDecoder(context.Background(), codec, req)
		if derr != nil || checkDecoded(out, stm.pixelLimit()) != "" || out.HasAlpha {
			return nil, true
		}
		samples := out.Samples
		if rest[0].Name == "JBIG2Decode" {
			samples = invertBits(samples)
		}
		if stencil && out.Components != 1 || (!stencil && comps != 0 && comps != out.Components) {
			return nil, true
		}
		s = &redSamples{w: out.Width, h: out.Height, bpc: out.BitsPerComponent, comps: out.Components, data: samples, stencil: stencil}
	} else {
		if w < 1 || h < 1 || !validBPC(bpc) || comps < 1 {
			return nil, true
		}
		s = &redSamples{w: w, h: h, bpc: bpc, comps: comps, data: data, stencil: stencil}
	}
	if int64(s.w)*int64(s.h)*int64(s.comps)*2 > maxImageBytes {
		return nil, true
	}
	need := s.stride() * s.h
	if len(s.data) < need {
		// Short data reads as zeros past its end, as the interpreter pads it.
		padded := make([]byte, need)
		copy(padded, s.data)
		s.data = padded
	} else {
		s.data = append([]byte(nil), s.data[:need]...)
	}
	return s, false
}

// redSetBits writes n bits starting at bit position pos of row, each set to one or zero.
func redSetBits(row []byte, pos, n int, one bool) {
	for i := 0; i < n; i++ {
		p := pos + i
		if p>>3 >= len(row) {
			return
		}
		if one {
			row[p>>3] |= 0x80 >> uint(p&7)
		} else {
			row[p>>3] &^= 0x80 >> uint(p&7)
		}
	}
}

// blank blanks every pixel cell reports, to the unpainted value of a stencil (one: the value
// that is unpainted) or to zero, and returns how many pixels changed.
func (s *redSamples) blank(c redCells, one bool) int {
	n := 0
	stride := s.stride()
	bits := s.comps * s.bpc
	for y := max(0, c.y0); y < min(s.h, c.y1); y++ {
		row := s.data[y*stride : (y+1)*stride]
		for x := max(0, c.x0); x < min(s.w, c.x1); x++ {
			if c.fn(x, y) {
				redSetBits(row, x*bits, bits, one)
				n++
			}
		}
	}
	return n
}

// redUnpaintedOne says whether the stored bit 1 is the unpainted value of a stencil: with the default
// /Decode [0 1] a sample of 0 paints, so 1 does not; with [1 0] it is the other way round.
func redUnpaintedOne(d *Dict) bool {
	if a := d.Array("Decode"); a != nil && a.Len() >= 2 {
		return a.Real(0, 0) <= a.Real(1, 1)
	}
	return true
}

// redBlankImage blanks the pixels of stm that cells selects. It returns the new image, or whole when
// the image can only be removed, or nil when no pixel was selected.
func redBlankImage(doc *Document, stm *Stream, res *Dict, dec *ImageDecoders, cells func(w, h int) redCells) (*redImage, bool, error) {
	d := stm.Dict()
	s, whole := redReadSamples(stm, res, dec)
	if whole {
		return nil, true, nil
	}
	stencil := d.BoolOr("ImageMask", false)
	one := false
	if stencil {
		one = redUnpaintedOne(d)
	}
	if s.blank(cells(s.w, s.h), one) == 0 {
		return nil, false, nil
	}
	out := redImageDict(d, s)
	img := &redImage{dict: out, data: s.data}
	// The soft mask and an explicit mask follow the same pixels.
	if sm := d.Stream("SMask"); sm != nil {
		ss, whole := redReadSamples(sm, res, dec)
		if whole {
			return nil, true, nil
		}
		high := false
		if a := sm.Dict().Array("Decode"); a != nil && a.Len() >= 2 && a.Real(0, 0) > a.Real(1, 1) {
			high = true
		}
		ss.blank(cells(ss.w, ss.h), high)
		img.smask = &redImage{dict: redImageDict(sm.Dict(), ss), data: ss.data}
		out.Delete("SMask")
	}
	if mk := d.Stream("Mask"); mk != nil {
		ms, whole := redReadSamples(mk, res, dec)
		if whole {
			return nil, true, nil
		}
		ms.blank(cells(ms.w, ms.h), redUnpaintedOne(mk.Dict()))
		img.mask = &redImage{dict: redImageDict(mk.Dict(), ms), data: ms.data}
		out.Delete("Mask")
	}
	return img, false, nil
}

// redImageDict copies an image dictionary for samples that are now plain, unfiltered bytes that will be
// compressed again.
func redImageDict(d *Dict, s *redSamples) *Dict {
	nd := NewDict()
	for _, k := range d.Keys() {
		switch k {
		case "Length", "Filter", "DecodeParms", "DP", "F", "SMaskInData":
			continue
		}
		nd.set(k, redCopyRaw(d.Raw(k)))
	}
	nd.set("Width", Int(s.w))
	nd.set("Height", Int(s.h))
	if !s.stencil {
		nd.set("BitsPerComponent", Int(s.bpc))
		if !nd.Has("ColorSpace") {
			switch s.comps {
			case 1:
				nd.set("ColorSpace", Name("DeviceGray"))
			case 3:
				nd.set("ColorSpace", Name("DeviceRGB"))
			case 4:
				nd.set("ColorSpace", Name("DeviceCMYK"))
			}
		}
	}
	return nd
}

// store writes the image (and its masks) into doc and returns the reference of the image.
func (img *redImage) store(doc *Document) (Ref, error) {
	nd := img.dict
	if img.smask != nil {
		r, err := img.smask.store(doc)
		if err != nil {
			return Ref{}, err
		}
		nd.set("SMask", r)
	}
	if img.mask != nil {
		r, err := img.mask.store(doc)
		if err != nil {
			return Ref{}, err
		}
		nd.set("Mask", r)
	}
	st := NewStream(nd, nil)
	if err := st.SetData(img.data, true); err != nil {
		return Ref{}, err
	}
	return doc.AddObject(st)
}
