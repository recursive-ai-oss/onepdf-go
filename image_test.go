package onepdf

import (
	"bytes"
	"errors"
	"fmt"
	"testing"
)

func imgDict(w, h, bpc int, cs Object, extra map[string]Object) *Dict {
	d := NewDict()
	d.Set("Width", Int(w))
	d.Set("Height", Int(h))
	if bpc > 0 {
		d.Set("BitsPerComponent", Int(bpc))
	}
	if cs != nil {
		d.Set("ColorSpace", cs)
	}
	for k, v := range extra {
		d.Set(k, v)
	}
	return d
}

func nums(v ...float64) *Array {
	a := NewArray()
	for _, f := range v {
		if f == float64(int(f)) {
			a.Append(Int(int(f)))
		} else {
			a.Append(Real(f))
		}
	}
	return a
}

func mustImage(t *testing.T, s *Stream, opt ImageOptions) *Image {
	t.Helper()
	img, err := s.DecodeImage(opt)
	if err != nil {
		t.Fatal(err)
	}
	return img
}

func TestImageDepths(t *testing.T) {
	cases := []struct {
		bpc  int
		data []byte
		want []byte
	}{
		{1, []byte{0b10100000}, []byte{255, 0, 255}},
		{2, []byte{0b00011011}, []byte{0, 85, 170}},
		{4, []byte{0x0F, 0x70}, []byte{0, 255, 119}},
		{8, []byte{0, 128, 255}, []byte{0, 128, 255}},
		{16, []byte{0, 0, 0x80, 0x00, 0xFF, 0xFF}, []byte{0, 128, 255}},
	}
	for _, c := range cases {
		img := mustImage(t, NewStream(imgDict(3, 1, c.bpc, Name("DeviceGray"), nil), c.data), ImageOptions{})
		if img.Kind != ImageDecoded || !bytes.Equal(img.Samples, c.want) {
			t.Errorf("%d bpc: kind %d samples %v, want %v", c.bpc, img.Kind, img.Samples, c.want)
		}
	}
}

func TestImageDecodeArray(t *testing.T) {
	d := imgDict(2, 1, 8, Name("DeviceGray"), map[string]Object{"Decode": nums(1, 0)})
	img := mustImage(t, NewStream(d, []byte{0, 255}), ImageOptions{})
	if !bytes.Equal(img.Samples, []byte{255, 0}) {
		t.Fatalf("inverted: %v", img.Samples)
	}
	// Indexed: the decode array maps the 4-bit sample onto an index.
	cs := NewArray(Name("Indexed"), Name("DeviceRGB"), Int(3), String("\x00\x00\x00\xff\x00\x00\x00\xff\x00\x00\x00\xff"))
	d = imgDict(2, 1, 4, cs, nil)
	img = mustImage(t, NewStream(d, []byte{0x13}), ImageOptions{})
	if img.Space.Family != "Indexed" || img.Space.Base.Family != "DeviceRGB" || !bytes.Equal(img.Samples, []byte{1, 3}) {
		t.Fatalf("indexed: %+v %v", img.Space.Family, img.Samples)
	}
	// Lab uses its own range: raw 0..255 maps across L 0..100 and a, b -128..127 (here -100..100).
	lab := NewArray(Name("Lab"), NewDict())
	img = mustImage(t, NewStream(imgDict(1, 1, 8, lab, nil), []byte{255, 0, 128}), ImageOptions{})
	if img.Space.Family != "Lab" || !bytes.Equal(img.Samples, []byte{255, 0, 128}) {
		t.Fatalf("lab: %v", img.Samples)
	}
}

func TestStencil(t *testing.T) {
	d := imgDict(8, 1, 0, nil, map[string]Object{"ImageMask": Bool(true)})
	img := mustImage(t, NewStream(d, []byte{0b01010101}), ImageOptions{})
	if img.Kind != ImageStencil || !bytes.Equal(img.Coverage, []byte{255, 0, 255, 0, 255, 0, 255, 0}) {
		t.Fatalf("default decode: %v", img.Coverage)
	}
	d.Set("Decode", nums(1, 0))
	img = mustImage(t, NewStream(d, []byte{0b01010101}), ImageOptions{})
	if !bytes.Equal(img.Coverage, []byte{0, 255, 0, 255, 0, 255, 0, 255}) {
		t.Fatalf("inverted decode: %v", img.Coverage)
	}
}

func TestColorKeyMask(t *testing.T) {
	d := imgDict(3, 1, 8, Name("DeviceRGB"), map[string]Object{"Mask": nums(250, 255, 0, 5, 0, 5)})
	img := mustImage(t, NewStream(d, []byte{255, 0, 0, 0, 255, 0, 251, 3, 5}), ImageOptions{})
	if img.Alpha == nil || !bytes.Equal(img.Alpha.Pix, []byte{0, 255, 0}) {
		t.Fatalf("alpha %+v", img.Alpha)
	}
}

func TestSoftMaskAndMatte(t *testing.T) {
	// /Matte belongs to the soft-mask dictionary (ISO 32000-2 Table 146).
	sm := NewStream(imgDict(2, 1, 8, Name("DeviceGray"), map[string]Object{"Matte": nums(0)}), []byte{255, 128})
	d := imgDict(2, 1, 8, Name("DeviceGray"), map[string]Object{"SMask": sm})
	img := mustImage(t, NewStream(d, []byte{200, 64}), ImageOptions{})
	// Premultiplied against a black matte: c = c' / alpha.
	if img.Alpha == nil || !bytes.Equal(img.Alpha.Pix, []byte{255, 128}) || !bytes.Equal(img.Samples, []byte{200, 128}) {
		t.Fatalf("alpha %+v samples %v", img.Alpha, img.Samples)
	}
	// A soft mask of another size is kept at its size, and Matte is skipped.
	sm = NewStream(imgDict(1, 1, 8, Name("DeviceGray"), map[string]Object{"Matte": nums(0)}), []byte{10})
	d = imgDict(2, 1, 8, Name("DeviceGray"), map[string]Object{"SMask": sm})
	img = mustImage(t, NewStream(d, []byte{200, 64}), ImageOptions{})
	if img.Alpha.Width != 1 || !bytes.Equal(img.Samples, []byte{200, 64}) {
		t.Fatalf("size mismatch: %+v %v", img.Alpha, img.Samples)
	}
}

func TestExplicitMask(t *testing.T) {
	m := NewStream(imgDict(8, 1, 0, nil, map[string]Object{"ImageMask": Bool(true)}), []byte{0b11110000})
	d := imgDict(2, 1, 8, Name("DeviceGray"), map[string]Object{"Mask": m})
	img := mustImage(t, NewStream(d, []byte{1, 2}), ImageOptions{})
	// Sample 1 in a mask is masked out; 0 paints (default /Decode).
	if img.Alpha == nil || img.Alpha.Width != 8 || !bytes.Equal(img.Alpha.Pix, []byte{0, 0, 0, 0, 255, 255, 255, 255}) {
		t.Fatalf("alpha %+v", img.Alpha)
	}
}

func TestShortDataIsPadded(t *testing.T) {
	img := mustImage(t, NewStream(imgDict(2, 2, 8, Name("DeviceGray"), nil), []byte{9, 9, 9}), ImageOptions{})
	if !bytes.Equal(img.Samples, []byte{9, 9, 9, 0}) {
		t.Fatalf("%v", img.Samples)
	}
}

func TestBadDictionaries(t *testing.T) {
	for name, d := range map[string]*Dict{
		"no size":      imgDict(0, 0, 8, Name("DeviceGray"), nil),
		"odd depth":    imgDict(1, 1, 3, Name("DeviceGray"), nil),
		"no space":     imgDict(1, 1, 8, nil, nil),
		"unknown":      imgDict(1, 1, 8, Name("Nope"), nil),
		"pattern":      imgDict(1, 1, 8, Name("Pattern"), nil),
		"empty hival":  imgDict(1, 1, 8, NewArray(Name("Indexed"), Name("DeviceGray")), nil),
		"devicen none": imgDict(1, 1, 8, NewArray(Name("DeviceN"), NewArray()), nil),
	} {
		img := mustImage(t, NewStream(d, []byte{1, 2, 3}), ImageOptions{})
		if img.Kind != ImageNone {
			t.Errorf("%s: kind %d", name, img.Kind)
		}
	}
}

func TestPixelLimit(t *testing.T) {
	// A file that declares a huge image must not allocate for it.
	d := imgDict(1<<20, 1<<20, 8, Name("DeviceGray"), nil)
	img := mustImage(t, NewStream(d, nil), ImageOptions{})
	if img.Kind != ImageLimit {
		t.Fatalf("kind %d", img.Kind)
	}
}

func rgbDecoder(w, h int, samples []byte) ImageDecoder {
	return ImageDecoderFunc(func(req *ImageRequest) (*DecodedImage, error) {
		return &DecodedImage{Width: w, Height: h, Components: 3, BitsPerComponent: 8, Samples: samples, HasAdobe: true, AdobeTransform: 1}, nil
	})
}

func TestImageDecoders(t *testing.T) {
	set := NewImageDecoders()
	if err := set.Register("FlateDecode", rgbDecoder(1, 1, nil)); !errors.Is(err, ErrNotImageCodec) {
		t.Fatalf("flate: %v", err)
	}
	if set.Has("DCTDecode") {
		t.Fatal("empty set has a decoder")
	}
	set.Register("DCT", rgbDecoder(2, 1, []byte{1, 2, 3, 4, 5, 6}))
	clone := set.Clone()
	if !set.Unregister("DCTDecode") || set.Unregister("DCTDecode") || !clone.Has("DCTDecode") {
		t.Fatal("Unregister or Clone")
	}
	set.Register("DCTDecode", rgbDecoder(2, 1, []byte{1, 2, 3, 4, 5, 6}))

	doc, err := OpenBytes(minimalPDF(), WithImageDecoders(set))
	if err != nil {
		t.Fatal(err)
	}
	d := imgDict(2, 1, 8, Name("DeviceRGB"), map[string]Object{"Filter": Name("DCTDecode")})
	s := doc.NewInlineImage(d, []byte("jpeg"))
	img := mustImage(t, s, ImageOptions{})
	if img.Kind != ImageDecoded || !bytes.Equal(img.Samples, []byte{1, 2, 3, 4, 5, 6}) || img.AdobeTransform != 1 {
		t.Fatalf("decoded: %+v", img)
	}
	// Encoded data wanted: the codec is left alone.
	img = mustImage(t, s, ImageOptions{PreferEncoded: true})
	if img.Kind != ImageEncoded || string(img.Encoded) != "jpeg" || img.Filter != "DCTDecode" {
		t.Fatalf("prefer encoded: %+v", img)
	}
	// No decoder: encoded bytes and a diagnostic.
	d2 := imgDict(2, 1, 8, Name("DeviceRGB"), map[string]Object{"Filter": Name("JPXDecode")})
	img = mustImage(t, doc.NewInlineImage(d2, []byte("jp2")), ImageOptions{})
	if img.Kind != ImageEncoded || img.Filter != "JPXDecode" {
		t.Fatalf("no decoder: %+v", img)
	}
	found := false
	for _, dg := range doc.Diagnostics() {
		found = found || bytes.Contains([]byte(dg.Message), []byte("no image decoder"))
	}
	if !found {
		t.Fatalf("no diagnostic: %v", doc.Diagnostics())
	}
}

func TestDecoderFailures(t *testing.T) {
	set := NewImageDecoders()
	set.Register("DCTDecode", ImageDecoderFunc(func(*ImageRequest) (*DecodedImage, error) { panic("boom") }))
	set.Register("JPXDecode", ImageDecoderFunc(func(*ImageRequest) (*DecodedImage, error) {
		return &DecodedImage{Width: 2, Height: 2, Components: 3, BitsPerComponent: 8, Samples: []byte{1}}, nil
	}))
	set.Register("JBIG2Decode", ImageDecoderFunc(func(*ImageRequest) (*DecodedImage, error) { return nil, fmt.Errorf("bad") }))
	doc, _ := OpenBytes(minimalPDF(), WithImageDecoders(set))
	for _, f := range []string{"DCTDecode", "JPXDecode", "JBIG2Decode"} {
		d := imgDict(2, 2, 8, Name("DeviceRGB"), map[string]Object{"Filter": Name(f)})
		img := mustImage(t, doc.NewInlineImage(d, []byte("x")), ImageOptions{})
		if img.Kind != ImageEncoded {
			t.Errorf("%s: kind %d", f, img.Kind)
		}
	}
}

func TestJBIG2PolarityGlobalsAndAlphaChannel(t *testing.T) {
	var gotGlobals []byte
	set := NewImageDecoders()
	set.Register("JBIG2Decode", ImageDecoderFunc(func(req *ImageRequest) (*DecodedImage, error) {
		gotGlobals = req.Globals
		return &DecodedImage{Width: 8, Height: 1, Components: 1, BitsPerComponent: 1, Samples: []byte{0b10100101}}, nil
	}))
	set.Register("JPXDecode", ImageDecoderFunc(func(req *ImageRequest) (*DecodedImage, error) {
		return &DecodedImage{Width: 2, Height: 1, Components: 3, BitsPerComponent: 8, HasAlpha: true,
			Samples: []byte{255, 0, 0, 128, 0, 255, 0, 255}}, nil
	}))
	doc, _ := OpenBytes(minimalPDF(), WithImageDecoders(set))
	globals := NewStream(NewDict(), []byte("GLOBALS"))
	parms := NewDict()
	parms.Set("JBIG2Globals", globals)
	d := imgDict(8, 1, 1, Name("DeviceGray"), map[string]Object{"Filter": Name("JBIG2Decode"), "DecodeParms": parms})
	img := mustImage(t, doc.NewInlineImage(d, []byte("j")), ImageOptions{})
	if !bytes.Equal(img.Samples, []byte{0, 255, 0, 255, 255, 0, 255, 0}) || string(gotGlobals) != "GLOBALS" {
		t.Fatalf("jbig2: %v %q", img.Samples, gotGlobals)
	}
	for smd, wantAlpha := range map[int]bool{0: false, 1: true, 2: true} {
		d = imgDict(2, 1, 8, Name("DeviceRGB"), map[string]Object{"Filter": Name("JPXDecode"), "SMaskInData": Int(smd)})
		img = mustImage(t, doc.NewInlineImage(d, []byte("j")), ImageOptions{})
		if (img.Alpha != nil) != wantAlpha || len(img.Samples) != 6 {
			t.Fatalf("SMaskInData %d: %+v", smd, img)
		}
		if smd == 2 && img.Samples[0] != 255 && img.Samples[3] != 0 {
			t.Fatalf("premultiplied colour not restored: %v", img.Samples)
		}
	}
}

func TestInlineImageAbbreviations(t *testing.T) {
	d := NewDict()
	d.Set("W", Int(4))
	d.Set("H", Int(1))
	d.Set("BPC", Int(8))
	d.Set("CS", Name("G"))
	d.Set("F", NewArray(Name("AHx")))
	d.Set("IM", Bool(false))
	d.Set("I", Bool(true))
	dp := NewDict()
	dp.Set("Columns", Int(4))
	d.Set("DP", dp)
	s := NewInlineImage(d, []byte("00 7f ff 10>"))
	img := mustImage(t, s, ImageOptions{})
	if !bytes.Equal(img.Samples, []byte{0, 0x7f, 0xff, 0x10}) || !img.Interpolate || img.Space.Family != "DeviceGray" {
		t.Fatalf("%+v", img)
	}
	if f := s.Filters(); len(f) != 1 || f[0].Name != "ASCIIHexDecode" || f[0].Params == nil {
		t.Fatalf("filters %+v", f)
	}
	// DecodeParms wins over DP; an indexed space's base is expanded.
	d.Set("DecodeParms", NewDict())
	if f := NewInlineImage(d, nil).Filters(); f[0].Params.Len() != 0 {
		t.Fatal("DP won over DecodeParms")
	}
	d2 := NewDict()
	d2.Set("CS", NewArray(Name("I"), Name("RGB"), Int(1), String("\x00\x00\x00\xff\xff\xff")))
	cs := NewInlineImage(d2, nil).Dict().Get("ColorSpace").(*Array)
	if cs.Get(0) != Name("Indexed") || cs.Get(1) != Name("DeviceRGB") {
		t.Fatalf("indexed: %v", cs)
	}
}

func TestCCITTImagePadsWhite(t *testing.T) {
	// Group 4 data that ends after two rows of a four-row image: the rest is white.
	parms := NewDict()
	parms.Set("K", Int(-1))
	parms.Set("Columns", Int(8))
	d := imgDict(8, 4, 1, Name("DeviceGray"), map[string]Object{"Filter": Name("CCITTFaxDecode"), "DecodeParms": parms})
	img := mustImage(t, NewStream(d, []byte{0x80, 0x08, 0x00, 0x80}), ImageOptions{}) // V0 V0 EOFB
	if img.Kind != ImageDecoded || len(img.Samples) != 32 {
		t.Fatalf("%+v", img)
	}
	for _, v := range img.Samples[16:] {
		if v != 255 {
			t.Fatalf("padding is not white: %v", img.Samples)
		}
	}
}

func FuzzDecodeImage(f *testing.F) {
	f.Add([]byte{1, 2, 3, 4}, uint8(8), uint8(1), uint8(0))
	f.Fuzz(func(t *testing.T, data []byte, bpc, comps, flags uint8) {
		spaces := []Object{Name("DeviceGray"), Name("DeviceRGB"), Name("DeviceCMYK"),
			NewArray(Name("Indexed"), Name("DeviceRGB"), Int(7), String("0123456789abcdefghijklmn"))}
		extra := map[string]Object{}
		if flags&1 != 0 {
			extra["Decode"] = nums(1, 0, 0.5, 2)
		}
		if flags&2 != 0 {
			extra["Mask"] = nums(0, 100, 0, 100, 0, 100, 0, 100)
		}
		if flags&4 != 0 {
			extra["ImageMask"] = Bool(true)
		}
		if flags&8 != 0 {
			extra["SMask"] = NewStream(imgDict(3, 3, 8, Name("DeviceGray"), nil), data)
			extra["Matte"] = nums(1, 0.5, 0, 1)
		}
		d := imgDict(1+int(flags>>4), 1+int(flags>>5&3), int(bpc%17), spaces[int(comps)%len(spaces)], extra)
		a, _ := NewStream(d, data).DecodeImage(ImageOptions{})
		b, _ := NewStream(d, data).DecodeImage(ImageOptions{})
		if a.Kind != b.Kind || !bytes.Equal(a.Samples, b.Samples) || !bytes.Equal(a.Coverage, b.Coverage) {
			t.Fatal("not deterministic")
		}
		if a.Kind == ImageDecoded && len(a.Samples) != a.Width*a.Height*a.Space.Components {
			t.Fatalf("sample count %d for %dx%dx%d", len(a.Samples), a.Width, a.Height, a.Space.Components)
		}
	})
}

func BenchmarkDecodeImageRGB8(b *testing.B) {
	data := make([]byte, 1000*1000*3)
	for i := range data {
		data[i] = byte(i * 7)
	}
	s := NewStream(imgDict(1000, 1000, 8, Name("DeviceRGB"), nil), data)
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	for b.Loop() {
		if _, err := s.DecodeImage(ImageOptions{}); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkDecodeImageGray1(b *testing.B) {
	data := make([]byte, 125*2000)
	for i := range data {
		data[i] = byte(i * 13)
	}
	s := NewStream(imgDict(1000, 2000, 1, Name("DeviceGray"), nil), data)
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	for b.Loop() {
		if _, err := s.DecodeImage(ImageOptions{}); err != nil {
			b.Fatal(err)
		}
	}
}
