package onepdf

import (
	"math"

	"recursiveai.org/go/onepdf/device"
	"recursiveai.org/go/onepdf/internal/lex"
)

// This file turns image streams into finished device images: 8-bit samples
// in a final colour space with /Decode, colour-key masks, /Mask and /SMask
// applied (ISO 32000-2 8.9). Codecs that need a decoder (DCT, JPEG 2000,
// JBIG2, CCITT) are handed to the device encoded until one is registered.

// drawImage paints an image XObject.
func (in *interp) drawImage(s *stream, name string, stm *Stream) {
	key := imageKey{stm, name}
	img, ok := in.images[key]
	if !ok {
		img = in.buildImage(s, name, stm)
		if in.images == nil {
			in.images = map[imageKey]*device.Image{}
		}
		in.images[key] = img
	}
	if img != nil && in.hidden == 0 && in.spendCall() {
		in.dev.DrawImage(img, &in.gs.st)
	}
}

type imageKey struct {
	stm  *Stream
	name string
}

// buildImage turns an image stream into a finished device image. Stream.DecodeImage
// applies every PDF image rule (depths, /Decode, masks, soft masks, codecs
// through the decoder registry); what is left is the colour conversion to the
// final space (ISO 32000-2 8.6): Indexed lookup, tint transforms, ICC, Lab.
func (in *interp) buildImage(s *stream, name string, stm *Stream) *device.Image {
	dict := stm.Dict()
	img := &device.Image{Name: name, Interpolate: dict.BoolOr("Interpolate", dict.BoolOr("I", false)), Dict: canonObject(dict)}
	if name == "" {
		// An inline image's dictionary is what the file wrote; the length
		// entry is added by the stream wrapper.
		bare := NewDict()
		for k, v := range dict.All() {
			if k != "Length" {
				bare.set(k, v)
			}
		}
		img.Dict = canonObject(bare)
	}
	raw, rerr := stm.Raw()
	img.Encoded, img.Unreadable = raw, rerr != nil
	w, h := dict.IntOr("Width", 0), dict.IntOr("Height", 0)
	img.Width, img.Height = int(clampInt32(w)), int(clampInt32(h))
	opts := ImageOptions{Resources: func(n Name) Object {
		if s.res == nil {
			return nil
		}
		return s.res.Dict("ColorSpace").Get(string(n))
	}}
	if p, ok := in.dev.(device.EncodedPreferrer); ok {
		opts.PreferEncoded = p.PreferEncoded()
	}
	dimg, err := stm.DecodeImageContext(in.ctx, opts)
	if err != nil || dimg == nil {
		if err != nil {
			in.warn("image %q could not be read: %v", name, err)
		}
		img.Kind = device.ImageNone
		return img
	}
	if dimg.Kind == ImageDecoded || dimg.Kind == ImageStencil {
		img.Width, img.Height = dimg.Width, dimg.Height
	}
	switch dimg.Kind {
	case ImageNone:
		img.Kind = device.ImageNone
		return img
	case ImageLimit:
		img.Kind = device.ImageLimit
		return img
	case ImageEncoded:
		img = in.encodedImage(s, img, stm)
		if dimg.Alpha != nil {
			img.Alpha = &device.Plane{Width: dimg.Alpha.Width, Height: dimg.Alpha.Height, Pix: dimg.Alpha.Pix}
		}
		return img
	case ImageStencil:
		img.Kind = device.ImageStencil
		img.Coverage = dimg.Coverage
		return img
	}
	cs := in.decodedSpace(s, dimg.Space)
	if cs == nil {
		in.warn("image %q has no usable colour space", name)
		img.Kind = device.ImageNone
		return img
	}
	samples, ok := in.finalSamples(dimg, cs)
	if !ok {
		img.Kind = device.ImageLimit
		return img
	}
	img.Kind = device.ImageDecoded
	img.Space = cs.final
	img.Samples = samples
	if dimg.Alpha != nil {
		img.Alpha = &device.Plane{Width: dimg.Alpha.Width, Height: dimg.Alpha.Height, Pix: dimg.Alpha.Pix}
	}
	return img
}

func (in *interp) encodedImage(s *stream, img *device.Image, stm *Stream) *device.Image {
	dict := stm.Dict()
	img.Kind = device.ImageEncoded
	enc := &device.Encoding{AdobeTransform: -1, BitsPerComponent: int(dict.IntOr("BitsPerComponent", 0)), SMaskInData: int(dict.IntOr("SMaskInData", 0))}
	if fs := stm.Filters(); len(fs) > 0 {
		enc.Filter = string(fs[len(fs)-1].Name)
	}
	if cs := in.imageSpace(s, dict); cs != nil {
		enc.Space, enc.Components = cs.final, cs.n
	}
	if d := numberList(dict.Array("Decode")); d != nil {
		enc.Decode = d
	}
	if m := numberList(dict.Array("Mask")); m != nil {
		for _, v := range m {
			enc.ColorKey = append(enc.ColorKey, int(v))
		}
	}
	img.Encoding = enc
	return img
}

func (in *interp) imageSpace(s *stream, dict *Dict) *colorSpace {
	o := dict.Raw("ColorSpace")
	if o == nil {
		return nil
	}
	cs := in.parseColorSpace(o, s.res, 0)
	if cs == nil || cs.kind == csPattern || cs.n == 0 || cs.n > 8 {
		return nil
	}
	return cs
}

// decodedSpace finds the interpreter's colour space for the space DecodeImage
// reported: the file's own object when there is one, else the device space
// of its family (a decoder that changed the component count).
func (in *interp) decodedSpace(s *stream, sp ImageSpace) *colorSpace {
	var cs *colorSpace
	if sp.Object != nil {
		cs = in.parseColorSpace(sp.Object, s.res, 0)
	}
	if cs == nil {
		switch sp.Family {
		case "DeviceGray":
			cs = csDeviceGray
		case "DeviceRGB":
			cs = csDeviceRGB
		case "DeviceCMYK":
			cs = csDeviceCMYK
		}
	}
	if cs == nil || cs.kind == csPattern || cs.n != sp.Components {
		return nil
	}
	return cs
}

// finalSamples converts DecodeImage's 8-bit samples, which stand for the
// space's range, to 8-bit components of the final space.
func (in *interp) finalSamples(img *Image, cs *colorSpace) ([]byte, bool) {
	n := cs.n
	fn := cs.final.NumComps()
	if fn == 0 {
		fn = n
	}
	w, h := img.Width, img.Height
	if limit := in.doc.limits.MaxDecodedStream; limit > 0 && int64(w)*int64(h)*int64(fn) > limit {
		return nil, false
	}
	if len(img.Samples) < w*h*n {
		return nil, false
	}
	switch cs.kind {
	case csGray, csRGB, csCMYK, csCalGray, csCalRGB:
		// The default range is 0..1, and the final space is the device space.
		if fn == n {
			return img.Samples[:w*h*n], true
		}
	}
	lo, span := [8]float64{}, [8]float64{}
	for i := 0; i < n; i++ {
		l, hi := 0.0, 1.0
		if len(img.Space.Range) >= 2*i+2 {
			l, hi = img.Space.Range[2*i], img.Space.Range[2*i+1]
		}
		lo[i], span[i] = l, hi-l
	}
	out := make([]byte, w*h*fn)
	if cs.kind == csIndexed {
		palette := make([][4]byte, 256)
		for i := range palette {
			palette[i] = in.finalBytes(cs, []float64{float64(i)})
		}
		for i := 0; i < w*h; i++ {
			p := palette[img.Samples[i]]
			copy(out[i*fn:i*fn+fn], p[:fn])
		}
		return out, true
	}
	var comps [8]float64
	var last [8]byte
	var lastOut [4]byte
	have := false
	for i := 0; i < w*h; i++ {
		px := img.Samples[i*n : i*n+n]
		if !have || string(px) != string(last[:n]) {
			for c := 0; c < n; c++ {
				comps[c] = lo[c] + float64(float64(px[c])*span[c])/255
			}
			lastOut = in.finalBytes(cs, comps[:n])
			copy(last[:], px)
			have = true
		}
		copy(out[i*fn:i*fn+fn], lastOut[:fn])
	}
	return out, true
}

// finalBytes converts colour operands to the 8-bit components of the final space.
func (in *interp) finalBytes(cs *colorSpace, comps []float64) [4]byte {
	var fin [4]float64
	cs.toFinal(comps, &fin)
	var out [4]byte
	for i := 0; i < 4; i++ {
		v := fin[i]
		if cs.final.Kind == device.Lab {
			switch i {
			case 0:
				v = v / 100
			case 1:
				lo, hi := labRange(cs, 0)
				v = (v - lo) / (hi - lo)
			case 2:
				lo, hi := labRange(cs, 1)
				v = (v - lo) / (hi - lo)
			}
		}
		out[i] = byte(clampF(math.Floor(float64(v*255)+0.5), 0, 255))
	}
	return out
}

func labRange(cs *colorSpace, axis int) (float64, float64) {
	b := cs
	for b != nil && b.kind != csLab {
		b = b.base
	}
	if b == nil || b.rng[2*axis+1] == b.rng[2*axis] {
		return -128, 127
	}
	return b.rng[2*axis], b.rng[2*axis+1]
}

// ---- inline images (ISO 32000-2 8.9.7) ----

var interpInlineKeys = map[string]string{
	"BPC": "BitsPerComponent", "CS": "ColorSpace", "D": "Decode", "DP": "DecodeParms", "F": "Filter",
	"H": "Height", "IM": "ImageMask", "I": "Interpolate", "W": "Width", "L": "Length",
}

var inlineValues = map[string]string{
	"G": "DeviceGray", "RGB": "DeviceRGB", "CMYK": "DeviceCMYK", "I": "Indexed",
	"AHx": "ASCIIHexDecode", "A85": "ASCII85Decode", "LZW": "LZWDecode", "Fl": "FlateDecode",
	"RL": "RunLengthDecode", "CCF": "CCITTFaxDecode", "DCT": "DCTDecode",
}

// expandInline replaces the abbreviations an inline image dictionary uses by
// the names an image XObject has, without following any reference.
func expandInline(o Object, key string, depth int) Object {
	switch v := o.(type) {
	case Name:
		if key == "ColorSpace" || key == "Filter" || depth > 0 {
			if full, ok := inlineValues[string(v)]; ok {
				return Name(full)
			}
		}
	case *Array:
		out := NewArray()
		for i := 0; i < v.Len() && i < 1<<16; i++ {
			if depth < 4 {
				out.push(expandInline(v.Raw(i), key, depth+1))
			}
		}
		return out
	}
	return o
}

// inlineImage handles BI ... ID data EI.
func (in *interp) inlineImage(s *stream, p *parser) {
	lx := &p.lx
	dict := NewDict()
	for {
		tok := lx.Next()
		if tok.Kind == lex.EOF {
			return
		}
		if tok.Kind == lex.Keyword && string(tok.Bytes) == "ID" {
			break
		}
		if tok.Kind != lex.Name {
			continue
		}
		key := string(tok.Bytes)
		if full, ok := interpInlineKeys[key]; ok {
			key = full
		}
		vt := lx.Next()
		var val Object
		switch vt.Kind {
		case lex.Int:
			val = Int(vt.Int)
		case lex.Real:
			val = Real(vt.Real)
		case lex.Name:
			val = Name(string(vt.Bytes))
		case lex.String:
			val = String(string(vt.Bytes))
		case lex.Keyword:
			switch string(vt.Bytes) {
			case "true":
				val = Bool(true)
			case "false":
				val = Bool(false)
			case "ID":
				goto data
			}
		case lex.ArrayOpen, lex.DictOpen:
			lx.SetPos(vt.Start)
			obj, _, err := p.next()
			if err != nil {
				return
			}
			val = obj
		case lex.EOF:
			return
		}
		if val != nil {
			dict.set(key, expandInline(val, key, 0))
		}
	}
data:
	buf := lx.Buf()
	pos := lx.Pos()
	// One white-space byte separates ID from the data (CR LF counts as one).
	if pos < len(buf) && lex.IsSpace(buf[pos]) {
		if buf[pos] == '\r' && pos+1 < len(buf) && buf[pos+1] == '\n' {
			pos++
		}
		pos++
	}
	start := pos
	end := -1
	filtered := dict.Has("Filter")
	if !filtered {
		if need, ok := in.inlineLength(s, dict); ok && start+need <= len(buf) {
			end = start + need
		}
	}
	after := 0
	if end >= 0 {
		// Unfiltered: the length is exact; look for EI after it.
		q := end
		for q < len(buf) && lex.IsSpace(buf[q]) {
			q++
		}
		if q+1 < len(buf) && buf[q] == 'E' && buf[q+1] == 'I' {
			after = q + 2
		} else if k := findEI(buf, end); k >= 0 {
			after = k + 2
		} else {
			after = len(buf)
		}
	} else {
		k := findEI(buf, start)
		if k < 0 {
			end, after = len(buf), len(buf)
		} else {
			end, after = k, k+2
			for end > start && lex.IsSpace(buf[end-1]) {
				end--
			}
			// Keep the white space that belongs to the data when the filter is binary-safe.
		}
	}
	lx.SetPos(after)
	data := append([]byte(nil), buf[start:end]...)
	stm := newInline(in.doc, dict, data)
	img := in.buildImage(s, "", stm)
	if img != nil && in.hidden == 0 && in.spendCall() {
		in.dev.DrawImage(img, &in.gs.st)
	}
}

// inlineLength is the byte size of an unfiltered inline image's data.
func (in *interp) inlineLength(s *stream, dict *Dict) (int, bool) {
	w, h := dict.IntOr("Width", 0), dict.IntOr("Height", 0)
	if w <= 0 || h <= 0 || w > 1<<24 || h > 1<<24 {
		return 0, false
	}
	bpc, n := int64(1), int64(1)
	if !dict.BoolOr("ImageMask", false) {
		bpc = dict.IntOr("BitsPerComponent", 8)
		cs := in.imageSpace(s, dict)
		if cs == nil {
			return 0, false
		}
		n = int64(cs.n)
	}
	size := (w*n*bpc + 7) / 8 * h
	if size > 1<<30 {
		return 0, false
	}
	return int(size), true
}

// findEI finds the EI that ends inline image data: white space, "EI", then
// white space or the end, followed by plausible content-stream text.
func findEI(buf []byte, from int) int {
	for i := from; i+1 < len(buf); i++ {
		if buf[i] != 'E' || buf[i+1] != 'I' {
			continue
		}
		if i > from && !lex.IsSpace(buf[i-1]) {
			continue
		}
		if i+2 < len(buf) && !lex.IsSpace(buf[i+2]) && !lex.IsDelim(buf[i+2]) {
			continue
		}
		ok := true
		for j := i + 2; j < len(buf) && j < i+12; j++ {
			if c := buf[j]; c > 127 || (c < 32 && !lex.IsSpace(c)) {
				ok = false
				break
			}
		}
		if ok {
			return i
		}
	}
	return -1
}
