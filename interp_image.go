package onepdf

import (
	"errors"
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
	if img != nil && in.hidden == 0 {
		in.dev.DrawImage(img, &in.gs.st)
	}
}

type imageKey struct {
	stm  *Stream
	name string
}

// buildImage is the sample path for an image stream. It is the one place the
// image decoders plug in.
func (in *interp) buildImage(s *stream, name string, stm *Stream) *device.Image {
	dict := stm.Dict()
	img := &device.Image{Name: name, Interpolate: dict.Bool("Interpolate", dict.Bool("I", false)), Dict: canonObject(dict)}
	raw, rerr := stm.Raw()
	img.Encoded, img.Unreadable = raw, rerr != nil
	w, h := dict.Int("Width", 0), dict.Int("Height", 0)
	if w <= 0 || h <= 0 || w > math.MaxInt32 || h > math.MaxInt32 {
		img.Kind = device.ImageNone
		return img
	}
	img.Width, img.Height = int(w), int(h)
	if limit := in.doc.limits.MaxImagePixels; limit > 0 && w*h > limit {
		img.Kind = device.ImageLimit
		return img
	}
	isMask := dict.Bool("ImageMask", false)
	data, rest, err := stm.DecodePartial()
	if len(rest) > 0 || errors.Is(err, ErrUnsupported) {
		return in.encodedImage(s, img, stm, rest)
	}
	if err != nil && len(data) == 0 {
		in.warn("image %q data could not be decoded: %v", name, err)
		img.Kind = device.ImageNone
		return img
	}
	if isMask {
		img.Kind = device.ImageStencil
		img.Coverage = stencilCoverage(data, int(w), int(h), imageDecode(dict) == 1)
		return img
	}
	cs := in.imageSpace(s, dict)
	if cs == nil {
		in.warn("image %q has no usable colour space", name)
		img.Kind = device.ImageNone
		return img
	}
	bpc := int(dict.Int("BitsPerComponent", 8))
	switch bpc {
	case 1, 2, 4, 8, 16:
	default:
		img.Kind = device.ImageNone
		return img
	}
	dec := imageDecodeArray(dict, cs, bpc)
	samples, ok := in.imageSamples(data, int(w), int(h), cs, bpc, dec)
	if !ok {
		img.Kind = device.ImageLimit
		return img
	}
	img.Kind = device.ImageDecoded
	img.Space = cs.final
	img.Samples = samples
	switch m := dict.Get("Mask").(type) {
	case *Array:
		img.Alpha = colorKeyAlpha(data, int(w), int(h), cs.n, bpc, numberList(m))
	case *Stream:
		img.Alpha = in.maskPlane(s, m, false)
	}
	if sm, ok := dict.Get("SMask").(*Stream); ok {
		img.Alpha = in.maskPlane(s, sm, true)
	}
	return img
}

func (in *interp) encodedImage(s *stream, img *device.Image, stm *Stream, rest []Filter) *device.Image {
	dict := stm.Dict()
	img.Kind = device.ImageEncoded
	enc := &device.Encoding{AdobeTransform: -1, BitsPerComponent: int(dict.Int("BitsPerComponent", 0)), SMaskInData: int(dict.Int("SMaskInData", 0))}
	if len(rest) > 0 {
		enc.Filter = string(rest[len(rest)-1].Name)
	} else if fs := stm.Filters(); len(fs) > 0 {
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
	switch enc.Filter {
	case "DCTDecode", "JPXDecode", "JBIG2Decode":
		in.warn("no decoder is registered for %s; the image is passed on encoded", enc.Filter)
	}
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

// imageDecode reports 1 when an image mask's /Decode is [1 0].
func imageDecode(dict *Dict) int {
	if d := numberList(dict.Array("Decode")); len(d) >= 2 && d[0] > d[1] {
		return 1
	}
	return 0
}

func stencilCoverage(data []byte, w, h int, invert bool) []byte {
	cov := make([]byte, w*h)
	row := (w + 7) / 8
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var bit byte
			if i := y*row + x>>3; i < len(data) {
				bit = data[i] >> uint(7-x&7) & 1
			}
			// Sample 0 paints with the default decode (8.9.6.2).
			if (bit == 0) != invert {
				cov[y*w+x] = 255
			}
		}
	}
	return cov
}

func imageDecodeArray(dict *Dict, cs *colorSpace, bpc int) []float64 {
	n := cs.n
	if d := numberList(dict.Array("Decode")); len(d) >= 2*n {
		return d[:2*n]
	}
	d := make([]float64, 2*n)
	for i := 0; i < n; i++ {
		d[2*i+1] = 1
		switch cs.kind {
		case csIndexed:
			d[1] = float64(uint32(1)<<uint(bpc) - 1)
		case csLab:
			switch i {
			case 0:
				d[1] = 100
			case 1:
				d[2], d[3] = cs.rng[0], cs.rng[1]
			case 2:
				d[4], d[5] = cs.rng[2], cs.rng[3]
			}
		case csICC:
			if len(cs.rng) >= 2*n {
				d[2*i], d[2*i+1] = cs.rng[2*i], cs.rng[2*i+1]
			}
		}
	}
	return d
}

type bitRow struct {
	data []byte
	bpc  int
}

func (b bitRow) at(row, idx int, rowBytes int) uint32 {
	base := row * rowBytes
	switch b.bpc {
	case 8:
		if i := base + idx; i < len(b.data) {
			return uint32(b.data[i])
		}
		return 0
	case 16:
		if i := base + 2*idx; i+1 < len(b.data) {
			return uint32(b.data[i])<<8 | uint32(b.data[i+1])
		}
		return 0
	}
	bit := idx * b.bpc
	i := base + bit>>3
	if i >= len(b.data) {
		return 0
	}
	shift := uint(8 - b.bpc - bit&7)
	return uint32(b.data[i]>>shift) & (1<<uint(b.bpc) - 1)
}

// imageSamples converts raw samples to 8-bit samples in the space's final
// colour space.
func (in *interp) imageSamples(data []byte, w, h int, cs *colorSpace, bpc int, dec []float64) ([]byte, bool) {
	n := cs.n
	fn := cs.final.NumComps()
	if fn == 0 {
		fn = n
	}
	rowBytes := (w*n*bpc + 7) / 8
	if limit := in.doc.limits.MaxDecodedStream; limit > 0 && (int64(w)*int64(h)*int64(fn) > limit || int64(rowBytes)*int64(h) > limit) {
		return nil, false
	}
	out := make([]byte, w*h*fn)
	br := bitRow{data, bpc}
	maxRaw := float64(uint32(1)<<uint(bpc) - 1)
	identity := true
	for i := 0; i < n; i++ {
		lo, hi := 0.0, 1.0
		if cs.kind == csICC && len(cs.rng) >= 2*n {
			lo, hi = cs.rng[2*i], cs.rng[2*i+1]
		}
		if dec[2*i] != lo || dec[2*i+1] != hi {
			identity = false
		}
	}
	switch cs.kind {
	case csGray, csRGB, csCMYK, csCalGray, csCalRGB, csICC:
		if identity && bpc == 8 && len(data) >= rowBytes*h {
			copy(out, data[:w*h*n])
			return out, true
		}
	}
	// Indexed images look their palette up once per index.
	var palette [][4]byte
	if cs.kind == csIndexed && bpc <= 8 {
		palette = make([][4]byte, 1<<uint(bpc))
		for i := range palette {
			palette[i] = in.finalBytes(cs, []float64{dec[0] + float64(float64(i)*(dec[1]-dec[0]))/maxRaw})
		}
	}
	var comps [8]float64
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			o := (y*w + x) * fn
			if palette != nil {
				p := palette[br.at(y, x, rowBytes)]
				copy(out[o:o+fn], p[:fn])
				continue
			}
			for i := 0; i < n; i++ {
				raw := float64(br.at(y, x*n+i, rowBytes))
				comps[i] = dec[2*i] + float64(raw*(dec[2*i+1]-dec[2*i]))/maxRaw
			}
			p := in.finalBytes(cs, comps[:n])
			copy(out[o:o+fn], p[:fn])
		}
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

// colorKeyAlpha builds the opacity plane of a colour-key mask (8.9.6.4):
// a pixel whose every raw sample lies in its range is transparent.
func colorKeyAlpha(data []byte, w, h, n, bpc int, key []float64) *device.Plane {
	if len(key) < 2*n {
		return nil
	}
	rowBytes := (w*n*bpc + 7) / 8
	br := bitRow{data, bpc}
	pix := make([]byte, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			masked := true
			for i := 0; i < n; i++ {
				v := float64(br.at(y, x*n+i, rowBytes))
				if v < key[2*i] || v > key[2*i+1] {
					masked = false
					break
				}
			}
			if !masked {
				pix[y*w+x] = 255
			}
		}
	}
	return &device.Plane{Width: w, Height: h, Pix: pix}
}

// maskPlane reads an explicit mask (/Mask stencil) or a soft mask (/SMask
// gray image) into an opacity plane.
func (in *interp) maskPlane(s *stream, m *Stream, soft bool) *device.Plane {
	d := m.Dict()
	w, h := d.Int("Width", 0), d.Int("Height", 0)
	if w <= 0 || h <= 0 || w > math.MaxInt32 || h > math.MaxInt32 {
		return nil
	}
	if limit := in.doc.limits.MaxImagePixels; limit > 0 && w*h > limit {
		return nil
	}
	data, rest, err := m.DecodePartial()
	if len(rest) > 0 || (err != nil && len(data) == 0) {
		return nil
	}
	if !soft {
		return &device.Plane{Width: int(w), Height: int(h), Pix: stencilCoverage(data, int(w), int(h), imageDecode(d) == 1)}
	}
	bpc := int(d.Int("BitsPerComponent", 8))
	switch bpc {
	case 1, 2, 4, 8, 16:
	default:
		return nil
	}
	dec := imageDecodeArray(d, csDeviceGray, bpc)
	px, ok := in.imageSamples(data, int(w), int(h), csDeviceGray, bpc, dec)
	if !ok {
		return nil
	}
	return &device.Plane{Width: int(w), Height: int(h), Pix: px}
}

// ---- inline images (ISO 32000-2 8.9.7) ----

var inlineKeys = map[string]string{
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
				out.Append(expandInline(v.Raw(i), key, depth+1))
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
		if full, ok := inlineKeys[key]; ok {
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
			dict.Set(key, expandInline(val, key, 0))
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
	stm := NewStream(dict, data)
	img := in.buildImage(s, "", stm)
	if img != nil && in.hidden == 0 {
		in.dev.DrawImage(img, &in.gs.st)
	}
}

// inlineLength is the byte size of an unfiltered inline image's data.
func (in *interp) inlineLength(s *stream, dict *Dict) (int, bool) {
	w, h := dict.Int("Width", 0), dict.Int("Height", 0)
	if w <= 0 || h <= 0 || w > 1<<24 || h > 1<<24 {
		return 0, false
	}
	bpc, n := int64(1), int64(1)
	if !dict.Bool("ImageMask", false) {
		bpc = dict.Int("BitsPerComponent", 8)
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
