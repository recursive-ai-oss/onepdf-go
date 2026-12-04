package onepdf

import (
	"context"
	"errors"
	"fmt"
	"math"

	"recursiveai.org/go/onepdf/device"
	"recursiveai.org/go/onepdf/internal/filter"
)

// ImageKind says what an Image holds. It is the device package's type.
type ImageKind = device.ImageKind

// Image kinds.
const (
	// ImageDecoded: Samples hold 8-bit samples of Space with /Decode
	// applied (an Indexed image holds its indices).
	ImageDecoded = device.ImageDecoded
	// ImageStencil: an image mask; Coverage is 255 where the fill colour
	// paints and 0 where it does not.
	ImageStencil = device.ImageStencil
	// ImageEncoded: the image is left as the codec stored it, because no
	// decoder is registered or the caller asked for encoded data.
	ImageEncoded = device.ImageEncoded
	// ImageNone: the dictionary or data is unusable; nothing is painted.
	ImageNone = device.ImageNone
	// ImageLimit: the image is larger than Limits.MaxImagePixels allows.
	ImageLimit = device.ImageLimit
)

// ImagePlane is a one-channel 8-bit raster, rows top to bottom with no padding.
type ImagePlane struct {
	Width, Height int
	Pix           []byte
}

// Image is an image stream with every PDF image rule applied except the
// final colour conversion.
type Image struct {
	Kind          ImageKind
	Width, Height int
	// Space is the colour space of Samples.
	Space ImageSpace
	// Samples has Width*Height*Space.Components bytes for ImageDecoded.
	Samples []byte
	// Coverage has Width*Height bytes for ImageStencil.
	Coverage []byte
	// Alpha is the opacity from a soft mask, explicit mask, colour-key mask
	// or SMaskInData; it may be smaller or larger than the image. Nil for an
	// opaque image.
	Alpha *ImagePlane
	// Interpolate is the /Interpolate flag.
	Interpolate bool
	// Intent is the /Intent name, or "".
	Intent Name
	// BitsPerComponent is the depth the samples were stored at.
	BitsPerComponent int
	// AdobeTransform is the Adobe APP14 transform flag a DCT decoder
	// reported (0, 1 or 2), or -1. It is data only: the samples are as the
	// decoder gave them, and only /Decode inverts Adobe CMYK (ISO 32000-2 8.9.5.2).
	AdobeTransform int

	// Encoded is the stream's stored bytes for an ImageEncoded image; Filter
	// names the codec that was not applied and Globals holds the decoded
	// JBIG2Globals stream, if any.
	Encoded []byte
	Filter  Name
	Globals []byte
	// Semantics holds what the dictionary says about encoded samples, so a
	// device that decodes the codec itself can apply the PDF rules. Set for ImageEncoded.
	Semantics *ImageSemantics
}

// ImageSemantics are the dictionary entries that govern how raw samples
// become colours (ISO 32000-2 8.9.5).
type ImageSemantics struct {
	Decode         []float64
	ColorKey       []int
	Matte          []float64
	SMaskInData    int
	BitsPerComp    int
	AdobeTransform int // -1 when there is no APP14 marker or the data was not decoded
}

// ImageOptions tune DecodeImage. The zero value decodes everything it can.
type ImageOptions struct {
	// Space overrides the image's own /ColorSpace, for a caller that has
	// already resolved it (an inline image naming a page resource, say).
	Space *ImageSpace
	// Resources looks up a named colour space in the page's resources.
	Resources func(Name) Object
	// PreferEncoded leaves DCT and JPX images undecoded: the result is
	// ImageEncoded with the stored bytes and Semantics. Other images are unaffected.
	PreferEncoded bool
	// TargetWidth and TargetHeight, when positive, say how many pixels the
	// image will be drawn at. They go to the codec's decoder as a hint (see
	// ImageRequest), and a decoder that honours them returns a smaller image:
	// the result's Width and Height are then smaller than the dictionary's.
	// Zero, the default, means full size.
	TargetWidth, TargetHeight int
}

// DecodeImage turns an image XObject, or an inline image made by
// NewInlineImage, into finished samples and an opacity plane: bit depths 1,
// 2, 4, 8 and 16, /Decode, /ImageMask, colour-key masks, /Mask streams,
// /SMask with /Matte, and /SMaskInData. DCT, JPX and JBIG2 data goes through
// the document's decoders (see WithImageDecoders); without one the result is
// ImageEncoded and the document gets a diagnostic.
//
// A damaged or short stream gives an image padded with zero samples (white
// for CCITT data) and a diagnostic, not an error. A dictionary that cannot
// describe an image gives Kind ImageNone. The error is non-nil only for
// problems in reading the stream itself (a limit, unreadable bytes).
func (s *Stream) DecodeImage(opt ImageOptions) (*Image, error) {
	return s.decodeImage(context.Background(), opt, false)
}

// DecodeImageContext is DecodeImage that stops when ctx is done: the filters
// before the codec are checked as in DecodeContext, the codec's decoder gets
// ctx when it implements ContextImageDecoder, and soft and explicit masks are
// decoded under the same context. A cancelled decode returns ctx.Err() and no
// image; it is not recorded as a damaged image.
func (s *Stream) DecodeImageContext(ctx context.Context, opt ImageOptions) (*Image, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	return s.decodeImage(ctx, opt, false)
}

func (s *Stream) note(sev DiagSeverity, format string, args ...any) {
	if s.doc != nil {
		s.doc.note(sev, s.ref.Number, -1, format, args...)
	}
}

func (s *Stream) pixelLimit() int64 {
	if s.doc != nil {
		return bound(s.doc.limits.MaxImagePixels)
	}
	return 1 << 28
}

// maxImageBytes bounds the finished buffers of one image.
const maxImageBytes = 1 << 31

func (s *Stream) decodeImage(ctx context.Context, opt ImageOptions, asMask bool) (*Image, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	d := s.dict
	img := &Image{AdobeTransform: -1, Interpolate: d.BoolOr("Interpolate", d.BoolOr("I", false))}
	if n, ok := d.Name("Intent"); ok {
		img.Intent = n
	}
	w, h := int(clampInt32(d.IntOr("Width", 0))), int(clampInt32(d.IntOr("Height", 0)))
	img.Width, img.Height = w, h
	none := func(format string, args ...any) (*Image, error) {
		s.note(DiagWarning, "image unusable: "+format, args...)
		img.Kind = ImageNone
		return img, nil
	}
	isMask := d.BoolOr("ImageMask", false)
	filters := s.Filters()
	codec := Name("")
	for _, f := range filters {
		if filter.IsImageCodec(string(f.Name)) {
			codec = f.Name
			break
		}
	}
	if codec == "" && (w < 1 || h < 1) {
		return none("size %dx%d", w, h)
	}
	if limit := s.pixelLimit(); limit > 0 && int64(w)*int64(h) > limit {
		img.Kind = ImageLimit
		return img, nil
	}
	bpc := int(clampInt32(d.IntOr("BitsPerComponent", 0)))
	if isMask {
		bpc = 1
	}

	// The colour space.
	var sp ImageSpace
	haveSpace := false
	switch {
	case isMask:
		sp, haveSpace = deviceSpace("DeviceGray", 1), true
	case opt.Space != nil:
		sp, haveSpace = *opt.Space, true
	default:
		if cs := d.Get("ColorSpace"); cs != nil {
			sp, haveSpace = resolveSpace(cs, opt.Resources, 0)
			if !haveSpace && codec == "" {
				return none("colour space")
			}
		} else if codec == "" {
			return none("no colour space")
		}
	}

	var raw []byte      // packed samples at bpc bits
	var comps int       // colour components in raw
	var alphaInRaw bool // raw carries an opacity channel after the colour channels
	padByte := byte(0)
	if codec != "" {
		data, rest, err := s.decodePartial(ctx, 0)
		if err != nil && !errors.Is(err, ErrFormat) {
			return nil, err // a limit, unreadable bytes or a cancelled context
		}
		if err != nil {
			s.note(DiagWarning, "image data damaged: %v", err)
		}
		if len(rest) == 0 || rest[0].Name != codec {
			return none("filter chain")
		}
		encoded := func(why string) (*Image, error) {
			stored, err := s.Raw()
			if err != nil {
				return nil, err
			}
			img.Kind, img.Encoded, img.Filter = ImageEncoded, stored, codec
			img.BitsPerComponent = bpc
			if haveSpace {
				img.Space = sp
			}
			img.Globals = s.globals(rest[0])
			img.Semantics = s.semantics(bpc)
			if !asMask {
				// Masks that are not codec data themselves travel as finished
				// planes beside the encoded samples.
				if sm := d.Stream("SMask"); sm != nil {
					if mi, err := sm.decodeImage(ctx, ImageOptions{}, true); err == nil && mi.Kind == ImageDecoded && mi.Space.Components == 1 {
						img.Alpha = &ImagePlane{Width: mi.Width, Height: mi.Height, Pix: mi.Samples}
					}
				} else if mm := d.Stream("Mask"); mm != nil {
					if mi, err := mm.decodeImage(ctx, ImageOptions{}, true); err == nil && mi.Kind == ImageStencil {
						img.Alpha = &ImagePlane{Width: mi.Width, Height: mi.Height, Pix: mi.Coverage}
					}
				}
			}
			if why != "" {
				s.note(DiagWarning, "%s", why)
			}
			return img, nil
		}
		if opt.PreferEncoded && !asMask && codec != "JBIG2Decode" {
			return encoded("")
		}
		dec, ok := s.decoders().Lookup(string(codec))
		if !ok {
			return encoded(fmt.Sprintf("no image decoder registered for %s", codec))
		}
		req := &ImageRequest{Filter: string(codec), Data: data, Globals: s.globals(rest[0]),
			Width: w, Height: h, BitsPerComponent: bpc, ColorTransform: -1, MaxPixels: s.pixelLimit(),
			TargetWidth: max(opt.TargetWidth, 0), TargetHeight: max(opt.TargetHeight, 0)}
		if p := rest[0].Params; p != nil {
			if v, ok := p.Get("ColorTransform").(Int); ok {
				req.ColorTransform = int(v)
			}
		}
		out, err := runDecoder(ctx, dec, req)
		if cerr := ctx.Err(); cerr != nil {
			return nil, cerr
		}
		if err != nil {
			return encoded(fmt.Sprintf("%s decoder failed: %v", codec, err))
		}
		if bad := checkDecoded(out, s.pixelLimit()); bad != "" {
			return encoded(fmt.Sprintf("%s decoder returned unusable data: %s", codec, bad))
		}
		w, h, bpc, comps, raw = out.Width, out.Height, out.BitsPerComponent, out.Components, out.Samples
		alphaInRaw = out.HasAlpha
		img.Width, img.Height = w, h
		if out.HasAdobe {
			img.AdobeTransform = out.AdobeTransform
		}
		if codec == "JBIG2Decode" {
			// JBIG2 stores 1 for black; PDF samples have 0 for black (ISO 32000-2 7.4.7).
			raw = invertBits(raw)
		}
		if isMask {
			comps = 1
		}
		// ISO 32000-2 8.9.5.3: the codestream's own colour space is used only
		// when the dictionary has no /ColorSpace.
		if !haveSpace && out.Space != nil && out.Space.Components == comps && !isMask {
			sp, haveSpace = *out.Space, true
		}
		if !haveSpace || sp.Components != comps {
			if haveSpace {
				s.note(DiagWarning, "image colour space has %d components, decoder gave %d", sp.Components, comps)
			}
			dsp, ok := DeviceImageSpace(comps)
			if !ok && !isMask {
				return none("decoder gave %d components", comps)
			}
			if !haveSpace || sp.Indexed() || comps != sp.Components {
				sp = dsp
			}
			haveSpace = true
		}
	} else {
		data, _, err := s.DecodePartial()
		if err != nil && !errors.Is(err, ErrFormat) {
			return nil, err // a limit, unreadable bytes or a cancelled context
		}
		if err != nil {
			s.note(DiagWarning, "image data damaged: %v", err)
		}
		raw = data
		comps = sp.Components
		if isMask {
			comps = 1
		}
		if n := len(filters); n > 0 && filters[n-1].Name == "CCITTFaxDecode" {
			if p := filters[n-1].Params; p == nil || !p.BoolOr("BlackIs1", false) {
				padByte = 0xFF
			}
		}
		if !isMask && !validBPC(bpc) {
			return none("bits per component %d", bpc)
		}
		if comps < 1 {
			return none("no components")
		}
	}
	if !validBPC(bpc) {
		return none("bits per component %d", bpc)
	}
	img.BitsPerComponent = bpc
	if !isMask {
		img.Space = sp
	}
	chans := comps
	if alphaInRaw {
		chans++
	}
	if int64(w)*int64(h)*int64(chans)*2 > maxImageBytes {
		img.Kind = ImageLimit
		return img, nil
	}
	stride := (w*chans*bpc + 7) / 8
	need := stride * h
	if len(raw) < need {
		s.note(DiagWarning, "image data short: %d bytes, %d needed", len(raw), need)
		padded := make([]byte, need)
		copy(padded, raw)
		if padByte != 0 {
			for i := len(raw); i < need; i++ {
				padded[i] = padByte
			}
		}
		raw = padded
	}

	// /Decode.
	var decode []float64
	if a := d.Array("Decode"); a != nil {
		want := 2 * comps
		if a.Len() >= want {
			decode = make([]float64, want)
			okDecode := true
			for i := range decode {
				decode[i] = a.Real(i, math.NaN())
				if !finite(decode[i]) {
					okDecode = false
				}
			}
			if !okDecode {
				decode = nil
			}
		}
		if decode == nil {
			s.note(DiagWarning, "image /Decode array unusable; default used")
		}
	}

	if isMask {
		inv := decode != nil && decode[0] > decode[1]
		img.Kind = ImageStencil
		img.Coverage = stencilCoverage(raw, w, h, stride, inv)
		return img, nil
	}

	if decode == nil {
		decode = defaultDecode(sp, bpc)
		if len(decode) != 2*comps { // a space with fewer range entries than components
			decode = defaultDecode(deviceSpace("", comps), bpc)
		}
	}
	rng := sp.Range
	if len(rng) != 2*comps || sp.Indexed() {
		rng = deviceSpace("", comps).Range
	}

	// Colour-key mask.
	var alpha *ImagePlane
	if !asMask && !alphaInRaw {
		if mk := d.Array("Mask"); mk != nil && mk.Len() >= 2*comps && d.Get("SMask") == nil {
			key := make([]int, 2*comps)
			for i := range key {
				key[i] = int(clampInt32(mk.Int(i, 0)))
			}
			alpha = colorKeyAlpha(raw, w, h, stride, comps, bpc, key)
			img.Alpha = alpha
		}
	}
	img.Samples = scaleSamples(raw, w, h, stride, comps, chans, bpc, decode, rng, sp.Indexed(), sp.HiVal)

	if alphaInRaw {
		plane := &ImagePlane{Width: w, Height: h, Pix: extractChannel(raw, w, h, stride, chans, comps, bpc)}
		smd := int(d.IntOr("SMaskInData", 0))
		switch smd {
		case 1, 2:
			img.Alpha = plane
			if smd == 2 {
				unpremultiply(img.Samples, plane.Pix, comps, nil, nil)
			}
		}
	}
	if asMask {
		return img, nil
	}

	// Soft mask and explicit mask streams.
	if sm := d.Stream("SMask"); sm != nil {
		mi, err := sm.decodeImage(ctx, ImageOptions{}, true)
		if err != nil {
			return nil, err
		}
		if mi.Kind == ImageDecoded && mi.Space.Components == 1 {
			img.Alpha = &ImagePlane{Width: mi.Width, Height: mi.Height, Pix: mi.Samples}
			// /Matte is an entry of the soft-mask dictionary (ISO 32000-2 Table 146).
			if m := sm.dict.Array("Matte"); m != nil && m.Len() >= comps && !sp.Indexed() {
				if mi.Width == w && mi.Height == h {
					matte := make([]float64, comps)
					for i := range matte {
						matte[i] = m.Real(i, 0)
					}
					unpremultiply(img.Samples, mi.Samples, comps, matte, rng)
				} else {
					s.note(DiagWarning, "image /Matte ignored: mask size differs from the image")
				}
			}
		} else if mi.Kind == ImageEncoded {
			s.note(DiagWarning, "soft mask not decoded; image drawn opaque")
		}
	} else if mm := d.Stream("Mask"); mm != nil {
		mi, err := mm.decodeImage(ctx, ImageOptions{}, true)
		if err != nil {
			return nil, err
		}
		if mi.Kind == ImageStencil {
			img.Alpha = &ImagePlane{Width: mi.Width, Height: mi.Height, Pix: mi.Coverage}
		}
	}
	img.Kind = ImageDecoded
	return img, nil
}

func validBPC(b int) bool { return b == 1 || b == 2 || b == 4 || b == 8 || b == 16 }

// globals returns the decoded /JBIG2Globals stream of a filter's parameters.
func (s *Stream) globals(f Filter) []byte {
	if f.Params == nil {
		return nil
	}
	gs := f.Params.Stream("JBIG2Globals")
	if gs == nil {
		return nil
	}
	b, err := gs.Decode()
	if err != nil && len(b) == 0 {
		return nil
	}
	return b
}

func (s *Stream) semantics(bpc int) *ImageSemantics {
	d := s.dict
	sem := &ImageSemantics{BitsPerComp: bpc, AdobeTransform: -1, SMaskInData: int(d.IntOr("SMaskInData", 0))}
	if a := d.Array("Decode"); a != nil {
		for i := 0; i < a.Len(); i++ {
			sem.Decode = append(sem.Decode, a.Real(i, 0))
		}
	}
	if a := d.Array("Mask"); a != nil {
		for i := 0; i < a.Len(); i++ {
			sem.ColorKey = append(sem.ColorKey, int(clampInt32(a.Int(i, 0))))
		}
	}
	if a := d.Array("Matte"); a != nil {
		for i := 0; i < a.Len(); i++ {
			sem.Matte = append(sem.Matte, a.Real(i, 0))
		}
	}
	return sem
}

// checkDecoded validates a decoder's answer and returns a reason when it is unusable.
func checkDecoded(o *DecodedImage, maxPixels int64) string {
	switch {
	case o == nil:
		return "nil result"
	case o.Width < 1 || o.Height < 1:
		return "empty image"
	case maxPixels > 0 && int64(o.Width)*int64(o.Height) > maxPixels:
		return "image exceeds the pixel limit"
	case o.Components < 1 || o.Components > maxDeviceNComponents:
		return "component count"
	case !validBPC(o.BitsPerComponent):
		return "bits per component"
	}
	chans := o.Components
	if o.HasAlpha {
		chans++
	}
	if int64(o.Width)*int64(o.Height)*int64(chans)*2 > maxImageBytes {
		return "image too large"
	}
	if need := ((o.Width*chans*o.BitsPerComponent + 7) / 8) * o.Height; len(o.Samples) < need {
		return fmt.Sprintf("%d sample bytes, %d needed", len(o.Samples), need)
	}
	return ""
}

func invertBits(b []byte) []byte {
	out := make([]byte, len(b))
	for i, v := range b {
		out[i] = ^v
	}
	return out
}

// stencilCoverage makes the 255/0 coverage plane of an image mask. Sample 0
// paints under the default /Decode [0 1], and 1 under [1 0] (8.9.6.2).
func stencilCoverage(raw []byte, w, h, stride int, inverted bool) []byte {
	out := make([]byte, w*h)
	paintBit := byte(0)
	if inverted {
		paintBit = 1
	}
	for y := 0; y < h; y++ {
		row := raw[y*stride:]
		o := out[y*w : (y+1)*w]
		for x := range o {
			if (row[x>>3]>>(7-uint(x&7)))&1 == paintBit {
				o[x] = 255
			}
		}
	}
	return out
}

// sampleAt reads sample number i (counted in samples from the row start) at depth bpc.
func sampleAt(row []byte, i, bpc int) int {
	switch bpc {
	case 8:
		return int(row[i])
	case 16:
		return int(row[2*i])<<8 | int(row[2*i+1])
	}
	bit := i * bpc
	return int(row[bit>>3]>>uint(8-bpc-bit&7)) & (1<<uint(bpc) - 1)
}

// colorKeyAlpha makes the opacity plane of a colour-key mask: 0 where every
// component's raw sample lies inside its range (8.9.6.4), 255 elsewhere.
func colorKeyAlpha(raw []byte, w, h, stride, comps, bpc int, key []int) *ImagePlane {
	out := make([]byte, w*h)
	for y := 0; y < h; y++ {
		row := raw[y*stride:]
		for x := 0; x < w; x++ {
			masked := true
			for c := 0; c < comps; c++ {
				v := sampleAt(row, x*comps+c, bpc)
				if v < key[2*c] || v > key[2*c+1] {
					masked = false
					break
				}
			}
			if !masked {
				out[y*w+x] = 255
			}
		}
	}
	return &ImagePlane{Width: w, Height: h, Pix: out}
}

// extractChannel returns channel ch of a packed multi-channel raster as 8-bit values.
func extractChannel(raw []byte, w, h, stride, chans, ch, bpc int) []byte {
	out := make([]byte, w*h)
	max := 1<<uint(bpc) - 1
	for y := 0; y < h; y++ {
		row := raw[y*stride:]
		for x := 0; x < w; x++ {
			out[y*w+x] = byte((sampleAt(row, x*chans+ch, bpc)*255 + max/2) / max)
		}
	}
	return out
}

// scaleSamples converts raw samples to 8 bits, applying /Decode. A component
// value v = dmin + s*(dmax-dmin)/max is mapped onto 0..255 across the space's
// range (rng); an Indexed image keeps the rounded index.
func scaleSamples(raw []byte, w, h, stride, comps, chans, bpc int, decode, rng []float64, indexed bool, hival int) []byte {
	out := make([]byte, w*h*comps)
	max := 1<<uint(bpc) - 1
	// One lookup per component for depths up to 8 bits.
	conv := func(c, s int) byte {
		v := float64(decode[2*c]) + float64(s)*float64(decode[2*c+1]-decode[2*c])/float64(max)
		if indexed {
			i := int(math.Floor(v + 0.5))
			if i < 0 {
				i = 0
			}
			if i > hival {
				i = hival
			}
			return byte(i)
		}
		span := rng[2*c+1] - rng[2*c]
		if span == 0 {
			return 0
		}
		n := float64((v - rng[2*c]) / span * 255) // no fused multiply-add
		switch {
		case !(n > 0):
			return 0
		case n >= 255:
			return 255
		}
		return byte(math.Floor(n + 0.5))
	}
	if bpc <= 8 {
		lut := make([][]byte, comps)
		for c := range lut {
			lut[c] = make([]byte, max+1)
			for s := 0; s <= max; s++ {
				lut[c][s] = conv(c, s)
			}
		}
		for y := 0; y < h; y++ {
			row := raw[y*stride:]
			o := out[y*w*comps:]
			for x := 0; x < w; x++ {
				for c := 0; c < comps; c++ {
					o[x*comps+c] = lut[c][sampleAt(row, x*chans+c, bpc)]
				}
			}
		}
		return out
	}
	for y := 0; y < h; y++ {
		row := raw[y*stride:]
		o := out[y*w*comps:]
		for x := 0; x < w; x++ {
			for c := 0; c < comps; c++ {
				o[x*comps+c] = conv(c, sampleAt(row, x*chans+c, bpc))
			}
		}
	}
	return out
}

// unpremultiply undoes premultiplied colour: c = m + (c' - m)/alpha. alpha
// has one value per pixel. matte (in the space's units; nil for zero) and
// rng place it on the same 0..255 scale as the samples (11.6.5.3, SMaskInData 2).
func unpremultiply(samples, alpha []byte, comps int, matte, rng []float64) {
	for i, a := range alpha {
		for c := 0; c < comps; c++ {
			m := 0.0
			if matte != nil && len(rng) >= 2*c+2 && rng[2*c+1] != rng[2*c] {
				m = (matte[c] - rng[2*c]) / (rng[2*c+1] - rng[2*c])
			}
			cn := float64(samples[i*comps+c]) / 255
			af := float64(a) / 255
			var v float64
			if a == 0 {
				v = m
			} else {
				v = m + (cn-m)/af
			}
			v *= 255
			switch {
			case !(v > 0):
				v = 0
			case v > 255:
				v = 255
			}
			samples[i*comps+c] = byte(math.Floor(v + 0.5))
		}
	}
}
