package onepdf

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"math"

	"recursiveai.org/go/onepdf/internal/deflate"
	"recursiveai.org/go/onepdf/internal/inflate"
	"recursiveai.org/go/onepdf/internal/predictor"
)

// CreatedImage is an image XObject a document or writer holds, ready to be
// drawn with ContentBuilder.DrawImage any number of times. It can only be used
// with the document or writer that made it.
type CreatedImage struct {
	owner    any
	ref      Ref
	width    int
	height   int
	hasAlpha bool
}

// Width is the image's width in pixels.
func (i *CreatedImage) Width() int { return i.width }

// Height is the image's height in pixels.
func (i *CreatedImage) Height() int { return i.height }

// HasAlpha reports whether the image carries transparency: a soft mask or a
// colour-key mask.
func (i *CreatedImage) HasAlpha() bool { return i.hasAlpha }

// Ref is the reference of the image XObject.
func (i *CreatedImage) Ref() Ref { return i.ref }

// ImageColor is the colour model of the samples AddRawImage takes.
type ImageColor int

// The colour models: 8-bit samples, interleaved, rows top to bottom.
const (
	ImageGray ImageColor = iota
	ImageRGB
	ImageCMYK
)

func (c ImageColor) components() int {
	switch c {
	case ImageGray:
		return 1
	case ImageRGB:
		return 3
	case ImageCMYK:
		return 4
	}
	return 0
}

func (c ImageColor) space() Name {
	switch c {
	case ImageGray:
		return "DeviceGray"
	case ImageRGB:
		return "DeviceRGB"
	}
	return "DeviceCMYK"
}

// imageSpec describes an image XObject before it is stored.
type imageSpec struct {
	width, height int
	space         Object // a Name, an Array, or a Ref the caller made
	bpc           int
	decode        []float64
	mask          *Array // colour-key mask
	filter        Name   // "", "FlateDecode" or "DCTDecode"
	parms         *Dict
	stored        []byte // the bytes as stored (already filtered)
	smask         *imageSpec
	iccProfile    []byte // compressed ICC profile, to make the colour space from
	iccComps      int
	baseICC       bool // an Indexed space whose base is the ICC space
}

// addImage stores the spec through the host and returns the image.
func addImage(h builderHost, s *imageSpec) (*CreatedImage, error) {
	d := NewDict()
	d.Set("Type", Name("XObject"))
	d.Set("Subtype", Name("Image"))
	d.Set("Width", Int(s.width))
	d.Set("Height", Int(s.height))
	space := s.space
	if s.iccProfile != nil {
		pd := NewDict()
		pd.Set("N", Int(s.iccComps))
		if s.iccComps == 1 {
			pd.Set("Alternate", Name("DeviceGray"))
		} else {
			pd.Set("Alternate", Name("DeviceRGB"))
		}
		pd.Set("Filter", Name("FlateDecode"))
		ps := NewStream(pd, s.iccProfile)
		pref, err := h.hostAddObject(ps)
		if err != nil {
			return nil, err
		}
		icc := NewArray(Name("ICCBased"), pref)
		if s.baseICC {
			arr := space.(*Array)
			arr.items[1] = icc
		} else {
			space = icc
		}
	}
	d.Set("ColorSpace", space)
	d.Set("BitsPerComponent", Int(s.bpc))
	if len(s.decode) > 0 {
		a := NewArray()
		for _, v := range s.decode {
			a.Append(numObject(v))
		}
		d.Set("Decode", a)
	}
	if s.mask != nil {
		d.Set("Mask", s.mask)
	}
	if s.filter != "" {
		d.Set("Filter", s.filter)
	}
	if s.parms != nil {
		d.Set("DecodeParms", s.parms)
	}
	alpha := s.mask != nil
	if s.smask != nil {
		sm, err := addImage(h, s.smask)
		if err != nil {
			return nil, err
		}
		d.Set("SMask", sm.ref)
		alpha = true
	}
	st := NewStream(d, s.stored)
	ref, err := h.hostAddObject(st)
	if err != nil {
		return nil, err
	}
	return &CreatedImage{owner: h.hostOwner(), ref: ref, width: s.width, height: s.height, hasAlpha: alpha}, nil
}

// flateStored compresses plain data into the stored form of a Flate stream.
func flateStored(data []byte) []byte { return deflate.Zlib(data) }

// checkPixels refuses an image of more pixels than limit allows.
func checkPixels(w, h int, limit int64) error {
	if w < 1 || h < 1 {
		return argErr("an image needs a positive width and height")
	}
	if limit > 0 && int64(w)*int64(h) > limit {
		return limitErr("MaxImagePixels", limit)
	}
	return nil
}

// newRawImage builds an image from 8-bit samples and an optional alpha plane.
func newRawImage(w, h int, color ImageColor, samples, alpha []byte, limit int64) (*imageSpec, error) {
	if err := checkPixels(w, h, limit); err != nil {
		return nil, err
	}
	n := color.components()
	if n == 0 {
		return nil, argErr("unknown image colour model %d", int(color))
	}
	if int64(len(samples)) != int64(w)*int64(h)*int64(n) {
		return nil, argErr("%dx%d samples of %d components need %d bytes, got %d", w, h, n, w*h*n, len(samples))
	}
	if len(alpha) != 0 && len(alpha) != w*h {
		return nil, argErr("an alpha plane for %dx%d needs %d bytes, got %d", w, h, w*h, len(alpha))
	}
	s := &imageSpec{width: w, height: h, space: color.space(), bpc: 8, filter: "FlateDecode", stored: flateStored(samples)}
	if len(alpha) > 0 {
		s.smask = &imageSpec{width: w, height: h, space: Name("DeviceGray"), bpc: 8, filter: "FlateDecode", stored: flateStored(alpha)}
	}
	return s, nil
}

// ---- JPEG ----------------------------------------------------------------------------------------------

// newJPEGImage reads the header of a JPEG file and embeds the file as it is
// (ISO 32000-2 7.4.8). Baseline, extended-sequential and progressive Huffman
// files of 1, 3 or 4 components and 8 bits are taken; arithmetic coding,
// lossless and hierarchical files are not.
func newJPEGImage(data []byte, limit int64) (*imageSpec, error) {
	if len(data) < 4 || data[0] != 0xFF || data[1] != 0xD8 {
		return nil, formatErr(0, -1, "not a JPEG file: it does not start with an SOI marker")
	}
	pos := 2
	adobe := false
	for pos+4 <= len(data) {
		if data[pos] != 0xFF {
			return nil, formatErr(0, int64(pos), "JPEG: expected a marker")
		}
		m := data[pos+1]
		if m == 0xFF {
			pos++
			continue
		}
		if m == 0xD8 || m == 0x01 || (m >= 0xD0 && m <= 0xD7) {
			pos += 2
			continue
		}
		if m == 0xD9 || m == 0xDA {
			break
		}
		n := int(binary.BigEndian.Uint16(data[pos+2:]))
		if n < 2 || pos+2+n > len(data) {
			return nil, formatErr(0, int64(pos), "JPEG: a marker segment runs past the end of the file")
		}
		seg := data[pos+4 : pos+2+n]
		switch {
		case m == 0xEE && len(seg) >= 12 && string(seg[:5]) == "Adobe":
			adobe = true
		case m == 0xC0 || m == 0xC1 || m == 0xC2:
			if len(seg) < 6 {
				return nil, formatErr(0, int64(pos), "JPEG: a frame header is cut short")
			}
			prec := int(seg[0])
			h := int(binary.BigEndian.Uint16(seg[1:]))
			w := int(binary.BigEndian.Uint16(seg[3:]))
			comps := int(seg[5])
			if prec != 8 {
				return nil, unsupportedErr("JPEG with %d-bit samples", prec)
			}
			if w < 1 || h < 1 {
				return nil, formatErr(0, int64(pos), "JPEG: the frame has no size")
			}
			if comps != 1 && comps != 3 && comps != 4 {
				return nil, unsupportedErr("JPEG with %d components", comps)
			}
			if err := checkPixels(w, h, limit); err != nil {
				return nil, err
			}
			// The Adobe marker may follow the frame header; look ahead for it.
			if !adobe {
				adobe = jpegHasAdobe(data[pos+2+n:])
			}
			s := &imageSpec{width: w, height: h, bpc: 8, filter: "DCTDecode", stored: data}
			switch comps {
			case 1:
				s.space = Name("DeviceGray")
			case 3:
				s.space = Name("DeviceRGB")
			default:
				s.space = Name("DeviceCMYK")
				if adobe {
					// Adobe writes CMYK inverted (ISO 32000-2 8.9.5.2 / Adobe technote 5116).
					s.decode = []float64{1, 0, 1, 0, 1, 0, 1, 0}
				}
			}
			return s, nil
		case m == 0xC3 || (m >= 0xC5 && m <= 0xCF && m != 0xC8 && m != 0xCC):
			return nil, unsupportedErr("JPEG with arithmetic coding, lossless or hierarchical frames (marker 0x%02X)", m)
		}
		pos += 2 + n
	}
	return nil, formatErr(0, -1, "JPEG: no frame header found")
}

// jpegHasAdobe scans the segments after the frame header, up to the first scan, for an Adobe marker.
func jpegHasAdobe(rest []byte) bool {
	pos := 0
	for pos+4 <= len(rest) && rest[pos] == 0xFF {
		m := rest[pos+1]
		if m == 0xDA || m == 0xD9 {
			return false
		}
		n := int(binary.BigEndian.Uint16(rest[pos+2:]))
		if n < 2 || pos+2+n > len(rest) {
			return false
		}
		if m == 0xEE && n >= 14 && string(rest[pos+4:pos+9]) == "Adobe" {
			return true
		}
		pos += 2 + n
	}
	return false
}

// ---- PNG -----------------------------------------------------------------------------------------------

var pngSignature = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1A, '\n'}

type pngInfo struct {
	w, h       int
	depth      int
	ctype      int
	interlace  int
	palette    []byte // PLTE entries, 3 bytes each
	trns       []byte
	iccp       []byte // compressed profile
	iccpOK     bool
	idat       []byte
	idatChunks int
}

func (p *pngInfo) channels() int {
	switch p.ctype {
	case 0, 3:
		return 1
	case 2:
		return 3
	case 4:
		return 2
	}
	return 4
}

// newPNGImage reads a PNG file as far as a PDF image needs (see the package
// documentation for AddPNGImage). note reports a dropped ancillary chunk.
func newPNGImage(data []byte, limit, maxDecoded int64, note func(string)) (*imageSpec, error) {
	p, err := parsePNG(data, note)
	if err != nil {
		return nil, err
	}
	if err := checkPixels(p.w, p.h, limit); err != nil {
		return nil, err
	}
	ch := p.channels()
	bpp := ch * p.depth
	rb := (p.w*bpp + 7) / 8
	// The decoded size, from the header: every row has a filter byte; Adam7
	// adds a little for the seven passes.
	decoded := int64(p.h) * int64(rb+1)
	if p.interlace == 1 {
		decoded = int64(p.h)*int64(rb+1) + 7*int64(p.h)*2 + 64
	}
	if maxDecoded > 0 && decoded > maxDecoded {
		return nil, limitErr("MaxDecodedStream", maxDecoded)
	}
	s := &imageSpec{width: p.w, height: p.h, bpc: p.depth}

	// Colour space.
	switch p.ctype {
	case 0, 4:
		s.space = Name("DeviceGray")
	case 2, 6:
		s.space = Name("DeviceRGB")
	case 3:
		entries := 1 << p.depth
		if len(p.palette) == 0 {
			return nil, formatErr(0, -1, "PNG: a palette image has no PLTE chunk")
		}
		if len(p.palette)/3 > entries {
			return nil, formatErr(0, -1, "PNG: the palette has more entries than %d bits index", p.depth)
		}
		tab := make([]byte, entries*3)
		copy(tab, p.palette)
		s.space = NewArray(Name("Indexed"), Name("DeviceRGB"), Int(entries-1), String(tab))
	}
	if p.iccp != nil && p.iccpOK {
		want := 3
		if p.ctype == 0 || p.ctype == 4 {
			want = 1
		}
		s.iccProfile, s.iccComps = p.iccp, want
		s.baseICC = p.ctype == 3
	}

	passthrough := p.interlace == 0 && (p.ctype == 0 || p.ctype == 2 || p.ctype == 3)
	var rows []byte // unfiltered packed rows, when decoded
	if !passthrough || (p.ctype == 3 && len(p.trns) > 0) {
		rows, err = pngDecodeRows(p, maxDecoded)
		if err != nil {
			return nil, err
		}
	}

	switch p.ctype {
	case 0, 2:
		if len(p.trns) > 0 {
			if p.ctype == 0 && len(p.trns) >= 2 {
				v := int(binary.BigEndian.Uint16(p.trns))
				s.mask = NewArray(Int(v), Int(v))
			} else if p.ctype == 2 && len(p.trns) >= 6 {
				m := NewArray()
				for i := 0; i < 3; i++ {
					v := int(binary.BigEndian.Uint16(p.trns[2*i:]))
					m.Append(Int(v))
					m.Append(Int(v))
				}
				s.mask = m
			}
		}
	case 3:
		if len(p.trns) > 0 {
			lo, hi, run := paletteTransparentRun(p.trns, len(p.palette)/3)
			if run {
				if lo >= 0 {
					s.mask = NewArray(Int(lo), Int(hi))
				}
			} else {
				plane := make([]byte, p.w*p.h)
				for y := 0; y < p.h; y++ {
					row := rows[y*rb : (y+1)*rb]
					for x := 0; x < p.w; x++ {
						idx := pngSample(row, x, p.depth)
						a := byte(255)
						if idx < len(p.trns) {
							a = p.trns[idx]
						}
						plane[y*p.w+x] = a
					}
				}
				s.smask = &imageSpec{width: p.w, height: p.h, space: Name("DeviceGray"), bpc: 8, filter: "FlateDecode", stored: flateStored(plane)}
			}
		}
	}

	if passthrough {
		s.filter = "FlateDecode"
		s.stored = p.idat
		pr := NewDict()
		pr.Set("Predictor", Int(15))
		pr.Set("Colors", Int(ch))
		pr.Set("BitsPerComponent", Int(p.depth))
		pr.Set("Columns", Int(p.w))
		s.parms = pr
		return s, nil
	}

	// Decoded: the colour samples, and alpha split from them.
	switch p.ctype {
	case 4, 6:
		color, alpha := pngSplitAlpha(rows, p)
		s.stored = flateStored(color)
		s.filter = "FlateDecode"
		s.smask = &imageSpec{width: p.w, height: p.h, space: Name("DeviceGray"), bpc: p.depth, filter: "FlateDecode", stored: flateStored(alpha)}
	default:
		if rows == nil {
			var err error
			rows, err = pngDecodeRows(p, maxDecoded)
			if err != nil {
				return nil, err
			}
		}
		s.stored = flateStored(rows)
		s.filter = "FlateDecode"
	}
	return s, nil
}

// paletteTransparentRun looks at the alpha values of a palette. run is true
// when they can be a colour-key mask: every value is 0 or 255 and the zeros
// are consecutive from entry lo to hi (lo is -1 when nothing is transparent).
func paletteTransparentRun(trns []byte, entries int) (lo, hi int, run bool) {
	lo, hi = -1, -1
	for i, a := range trns {
		if i >= entries {
			break
		}
		switch a {
		case 255:
		case 0:
			if lo < 0 {
				lo, hi = i, i
			} else if hi == i-1 {
				hi = i
			} else {
				return 0, 0, false
			}
		default:
			return 0, 0, false
		}
	}
	return lo, hi, true
}

// pngSample reads sample x of a packed row with the given depth (1, 2, 4 or 8).
func pngSample(row []byte, x, depth int) int {
	if depth >= 8 {
		return int(row[x*(depth/8)])
	}
	per := 8 / depth
	b := row[x/per]
	shift := uint(8 - depth*(x%per+1))
	return int(b>>shift) & (1<<uint(depth) - 1)
}

// pngSplitAlpha separates the colour channels from the alpha channel of rows
// with an alpha channel (colour types 4 and 6), for depth 8 or 16.
func pngSplitAlpha(rows []byte, p *pngInfo) (color, alpha []byte) {
	ch := p.channels()
	bytes := p.depth / 8
	cc := ch - 1
	color = make([]byte, 0, p.w*p.h*cc*bytes)
	alpha = make([]byte, 0, p.w*p.h*bytes)
	px := ch * bytes
	for i := 0; i+px <= len(rows); i += px {
		color = append(color, rows[i:i+cc*bytes]...)
		alpha = append(alpha, rows[i+cc*bytes:i+px]...)
	}
	return color, alpha
}

// pngDecodeRows inflates the image data and undoes the row filters, giving
// packed rows top to bottom, without filter bytes. Adam7 images are laid out
// in full.
func pngDecodeRows(p *pngInfo, maxDecoded int64) ([]byte, error) {
	ch := p.channels()
	bpp := ch * p.depth
	rb := (p.w*bpp + 7) / 8
	want := int64(p.h) * int64(rb+1)
	if p.interlace == 1 {
		want += 7*int64(p.h)*2 + 64
	}
	max := want
	if maxDecoded > 0 && max > maxDecoded {
		max = maxDecoded
	}
	raw, _, err := inflate.Decode(p.idat, inflate.Options{MaxOutput: max})
	if err != nil && len(raw) == 0 {
		return nil, formatErr(0, -1, "PNG: the image data is damaged: %v", err)
	}
	if p.interlace == 0 {
		if int64(len(raw)) < int64(p.h)*int64(rb+1) {
			return nil, formatErr(0, -1, "PNG: the image data is shorter than the image")
		}
		out, perr := predictor.Decode(raw[:p.h*(rb+1)], predictor.Params{Predictor: 15, Colors: ch, BPC: p.depth, Columns: p.w})
		if perr != nil || len(out) != p.h*rb {
			return nil, formatErr(0, -1, "PNG: the row filters are damaged")
		}
		return out, nil
	}
	out := make([]byte, p.h*rb)
	passes := [7][4]int{{0, 0, 8, 8}, {4, 0, 8, 8}, {0, 4, 4, 8}, {2, 0, 4, 4}, {0, 2, 2, 4}, {1, 0, 2, 2}, {0, 1, 1, 2}}
	off := 0
	for _, ps := range passes {
		xs, ys, dx, dy := ps[0], ps[1], ps[2], ps[3]
		pw := (p.w - xs + dx - 1) / dx
		ph := (p.h - ys + dy - 1) / dy
		if pw <= 0 || ph <= 0 {
			continue
		}
		prb := (pw*bpp + 7) / 8
		n := ph * (prb + 1)
		if off+n > len(raw) {
			return nil, formatErr(0, -1, "PNG: the interlaced image data is shorter than the image")
		}
		sub, perr := predictor.Decode(raw[off:off+n], predictor.Params{Predictor: 15, Colors: ch, BPC: p.depth, Columns: pw})
		if perr != nil || len(sub) != ph*prb {
			return nil, formatErr(0, -1, "PNG: the row filters are damaged")
		}
		off += n
		for j := 0; j < ph; j++ {
			srow := sub[j*prb : (j+1)*prb]
			drow := out[(ys+j*dy)*rb : (ys+j*dy+1)*rb]
			for i := 0; i < pw; i++ {
				x := xs + i*dx
				pngCopyPixel(drow, x, srow, i, bpp)
			}
		}
	}
	return out, nil
}

// pngCopyPixel copies pixel si of src row to pixel di of dst row, bpp bits each.
func pngCopyPixel(dst []byte, di int, src []byte, si, bpp int) {
	if bpp >= 8 {
		n := bpp / 8
		copy(dst[di*n:di*n+n], src[si*n:si*n+n])
		return
	}
	per := 8 / bpp
	mask := byte(1<<uint(bpp) - 1)
	v := (src[si/per] >> uint(8-bpp*(si%per+1))) & mask
	shift := uint(8 - bpp*(di%per+1))
	dst[di/per] = dst[di/per]&^(mask<<shift) | v<<shift
}

// parsePNG reads the chunks. A bad CRC in IHDR, PLTE or IDAT is damage; in an
// ancillary chunk the chunk is dropped with a note.
func parsePNG(data []byte, note func(string)) (*pngInfo, error) {
	if len(data) < 8 || !bytes.Equal(data[:8], pngSignature) {
		return nil, formatErr(0, 0, "not a PNG file: the signature is missing")
	}
	p := &pngInfo{}
	pos := 8
	seenIHDR, seenIEND := false, false
	for pos+12 <= len(data) && !seenIEND {
		n := int64(binary.BigEndian.Uint32(data[pos:]))
		if n > math.MaxInt32 || int64(pos)+12+n > int64(len(data)) {
			return nil, formatErr(0, int64(pos), "PNG: a chunk runs past the end of the file")
		}
		typ := string(data[pos+4 : pos+8])
		body := data[pos+8 : pos+8+int(n)]
		crc := binary.BigEndian.Uint32(data[pos+8+int(n):])
		good := crc32.ChecksumIEEE(data[pos+4:pos+8+int(n)]) == crc
		pos += 12 + int(n)
		switch typ {
		case "IHDR", "PLTE", "IDAT":
			if !good {
				return nil, formatErr(0, int64(pos), "PNG: the %s chunk fails its CRC check", typ)
			}
		}
		switch typ {
		case "IHDR":
			if seenIHDR || len(body) != 13 {
				return nil, formatErr(0, int64(pos), "PNG: a bad IHDR chunk")
			}
			seenIHDR = true
			w, h := binary.BigEndian.Uint32(body), binary.BigEndian.Uint32(body[4:])
			if w == 0 || h == 0 || w > math.MaxInt32 || h > math.MaxInt32 {
				return nil, formatErr(0, int64(pos), "PNG: the image has no usable size")
			}
			p.w, p.h, p.depth, p.ctype, p.interlace = int(w), int(h), int(body[8]), int(body[9]), int(body[12])
			if body[10] != 0 || body[11] != 0 || p.interlace > 1 {
				return nil, formatErr(0, int64(pos), "PNG: unknown compression, filter or interlace method")
			}
			if !pngDepthOK(p.ctype, p.depth) {
				return nil, formatErr(0, int64(pos), "PNG: colour type %d cannot have %d bits per sample", p.ctype, p.depth)
			}
		case "PLTE":
			if !seenIHDR || len(body)%3 != 0 || len(body) == 0 || len(body) > 768 {
				return nil, formatErr(0, int64(pos), "PNG: a bad PLTE chunk")
			}
			p.palette = body
		case "tRNS":
			if !good {
				note("PNG: the tRNS chunk fails its CRC check and is ignored")
				continue
			}
			p.trns = body
		case "iCCP":
			if !good {
				note("PNG: the iCCP chunk fails its CRC check and is ignored")
				continue
			}
			p.iccp, p.iccpOK = pngProfile(body, p.ctype, note)
		case "IDAT":
			if !seenIHDR {
				return nil, formatErr(0, int64(pos), "PNG: image data before the header")
			}
			p.idat = append(p.idat, body...)
			p.idatChunks++
		case "IEND":
			seenIEND = true
		}
	}
	if !seenIHDR || len(p.idat) == 0 {
		return nil, formatErr(0, -1, "PNG: the file has no image data")
	}
	return p, nil
}

func pngDepthOK(ctype, depth int) bool {
	switch ctype {
	case 0:
		return depth == 1 || depth == 2 || depth == 4 || depth == 8 || depth == 16
	case 2, 4, 6:
		return depth == 8 || depth == 16
	case 3:
		return depth == 1 || depth == 2 || depth == 4 || depth == 8
	}
	return false
}

// pngProfile checks an iCCP chunk: a keyword, a null, a method byte and a
// zlib-compressed ICC profile whose colour space matches the image.
func pngProfile(body []byte, ctype int, note func(string)) ([]byte, bool) {
	i := bytes.IndexByte(body, 0)
	if i < 1 || i+2 > len(body) || body[i+1] != 0 {
		note("PNG: the iCCP chunk is damaged and is ignored")
		return nil, false
	}
	comp := body[i+2:]
	head, _, err := inflate.Decode(comp, inflate.Options{MaxOutput: 128})
	if len(head) < 24 {
		_ = err
		note("PNG: the iCCP profile is damaged and is ignored")
		return nil, false
	}
	space := string(head[16:20])
	want := "RGB "
	if ctype == 0 || ctype == 4 {
		want = "GRAY"
	}
	if space != want {
		note("PNG: the iCCP profile does not match the image's colour type and is ignored")
		return nil, false
	}
	return append([]byte(nil), comp...), true
}
