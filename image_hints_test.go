package onepdf

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"recursiveai.org/go/onepdf/device"
)

// testICC returns a profile header that passes the library's check for an
// n-component space, with the given data colour space signature.
func testICC(sig string) []byte {
	b := make([]byte, 160)
	copy(b[16:], sig)
	copy(b[36:], "acsp")
	return b
}

// plainDecoder is written against the original ImageDecoder interface only.
type plainDecoder struct{ calls *int }

func (p plainDecoder) DecodeImage(req *ImageRequest) (*DecodedImage, error) {
	*p.calls++
	return &DecodedImage{Width: 1, Height: 1, Components: 3, BitsPerComponent: 8, Samples: []byte{9, 8, 7}}, nil
}

// ctxDecoder also takes a context and records what it was given.
type ctxDecoder struct {
	req *ImageRequest
	ctx context.Context
	out *DecodedImage
}

func (c *ctxDecoder) DecodeImage(req *ImageRequest) (*DecodedImage, error) {
	return c.DecodeImageContext(context.Background(), req)
}

func (c *ctxDecoder) DecodeImageContext(ctx context.Context, req *ImageRequest) (*DecodedImage, error) {
	c.req, c.ctx = req, ctx
	return c.out, nil
}

func decoderDoc(t *testing.T, filter string, d ImageDecoder) *Document {
	t.Helper()
	set := NewImageDecoders()
	if err := set.Register(filter, d); err != nil {
		t.Fatal(err)
	}
	doc, err := OpenBytes(minimalPDF(), WithImageDecoders(set))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func TestDecoderContextAndTarget(t *testing.T) {
	type key struct{}
	cd := &ctxDecoder{out: &DecodedImage{Width: 2, Height: 1, Components: 3, BitsPerComponent: 8, Samples: []byte{1, 2, 3, 4, 5, 6}}}
	doc := decoderDoc(t, "DCTDecode", cd)
	d := imgDict(8, 4, 8, Name("DeviceRGB"), map[string]Object{"Filter": Name("DCTDecode")})
	s := doc.NewInlineImage(d, []byte("jpeg"))
	ctx := context.WithValue(context.Background(), key{}, 1)
	img, err := s.DecodeImageContext(ctx, ImageOptions{TargetWidth: 2, TargetHeight: 1})
	if err != nil {
		t.Fatal(err)
	}
	if cd.ctx != ctx {
		t.Error("the decoder did not get the caller's context")
	}
	if cd.req.TargetWidth != 2 || cd.req.TargetHeight != 1 {
		t.Errorf("target hint: %dx%d", cd.req.TargetWidth, cd.req.TargetHeight)
	}
	// A reduced decode: the image has the decoder's size, not the dictionary's.
	if img.Kind != ImageDecoded || img.Width != 2 || img.Height != 1 || !bytes.Equal(img.Samples, []byte{1, 2, 3, 4, 5, 6}) {
		t.Errorf("reduced image: %+v", img)
	}
	// Without a hint the request says so.
	if _, err := s.DecodeImage(ImageOptions{}); err != nil || cd.req.TargetWidth != 0 || cd.req.TargetHeight != 0 {
		t.Errorf("no hint: %v %+v", err, cd.req)
	}
}

func TestDecoderCancelled(t *testing.T) {
	calls := 0
	doc := decoderDoc(t, "DCTDecode", plainDecoder{&calls})
	d := imgDict(1, 1, 8, Name("DeviceRGB"), map[string]Object{"Filter": Name("DCTDecode")})
	s := doc.NewInlineImage(d, []byte("jpeg"))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.DecodeImageContext(ctx, ImageOptions{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
	if calls != 0 {
		t.Fatal("a cancelled decode still called the decoder")
	}
	// The old-style decoder still works through the old and the new entry points.
	for _, f := range []func() (*Image, error){
		func() (*Image, error) { return s.DecodeImage(ImageOptions{}) },
		func() (*Image, error) { return s.DecodeImageContext(context.Background(), ImageOptions{}) },
	} {
		img, err := f()
		if err != nil || img.Kind != ImageDecoded || !bytes.Equal(img.Samples, []byte{9, 8, 7}) {
			t.Fatalf("plain decoder: %v %+v", err, img)
		}
	}
	if calls != 2 {
		t.Fatalf("calls %d", calls)
	}
}

func TestStreamDecodeContext(t *testing.T) {
	d := NewDict()
	d.Set("Filter", NewArray(Name("ASCIIHexDecode")))
	s := NewStream(d, []byte("48656C6C6F>"))
	got, err := s.DecodeContext(context.Background())
	if err != nil || string(got) != "Hello" {
		t.Fatalf("live: %q %v", got, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.DecodeContext(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
	if _, _, err := s.DecodePartialContext(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("partial: %v", err)
	}
	// The plain forms are unchanged.
	if got, err := s.Decode(); err != nil || string(got) != "Hello" {
		t.Fatalf("Decode: %q %v", got, err)
	}
}

func TestDecoderColorSpace(t *testing.T) {
	icc := testICC("RGB ")
	sp, ok := JPXImageSpace(2, 0, icc, 3)
	if !ok || sp.Family != "ICCBased" || sp.Components != 3 {
		t.Fatalf("icc box: %+v %v", sp, ok)
	}
	if _, ok := JPXImageSpace(2, 0, icc, 1); ok {
		t.Error("an RGB profile was accepted for one channel")
	}
	if _, ok := JPXImageSpace(2, 0, []byte("short"), 3); ok {
		t.Error("a bad profile was accepted")
	}
	for _, c := range []struct {
		enum uint32
		n    int
		want Name
	}{{16, 3, "DeviceRGB"}, {17, 1, "DeviceGray"}, {12, 4, "DeviceCMYK"}} {
		got, ok := JPXImageSpace(1, c.enum, nil, c.n)
		if !ok || got.Family != c.want {
			t.Errorf("enum %d: %+v %v", c.enum, got, ok)
		}
	}
	if _, ok := JPXImageSpace(1, 18, nil, 3); ok {
		t.Error("sYCC reported as a space")
	}
	if _, ok := JPXImageSpace(1, 16, nil, 1); ok {
		t.Error("sRGB accepted for one channel")
	}

	// No /ColorSpace in the dictionary: the codestream's space is used.
	dec := ImageDecoderFunc(func(*ImageRequest) (*DecodedImage, error) {
		return &DecodedImage{Width: 1, Height: 1, Components: 3, BitsPerComponent: 8, Samples: []byte{10, 20, 30}, Space: &sp}, nil
	})
	doc := decoderDoc(t, "JPXDecode", dec)
	s := doc.NewInlineImage(imgDict(1, 1, 0, nil, map[string]Object{"Filter": Name("JPXDecode")}), []byte("jp2"))
	img := mustImage(t, s, ImageOptions{})
	if img.Kind != ImageDecoded || img.Space.Family != "ICCBased" || !bytes.Equal(img.Samples, []byte{10, 20, 30}) {
		t.Fatalf("codestream space: %+v", img)
	}
	// A /ColorSpace in the dictionary wins.
	s = doc.NewInlineImage(imgDict(1, 1, 0, Name("DeviceRGB"), map[string]Object{"Filter": Name("JPXDecode")}), []byte("jp2"))
	if img := mustImage(t, s, ImageOptions{}); img.Space.Family != "DeviceRGB" {
		t.Fatalf("dictionary space: %+v", img.Space)
	}
	// A space with the wrong channel count is ignored.
	one, _ := DeviceImageSpace(1)
	bad := ImageDecoderFunc(func(*ImageRequest) (*DecodedImage, error) {
		return &DecodedImage{Width: 1, Height: 1, Components: 3, BitsPerComponent: 8, Samples: []byte{1, 2, 3}, Space: &one}, nil
	})
	doc = decoderDoc(t, "JPXDecode", bad)
	s = doc.NewInlineImage(imgDict(1, 1, 0, nil, map[string]Object{"Filter": Name("JPXDecode")}), []byte("jp2"))
	if img := mustImage(t, s, ImageOptions{}); img.Kind != ImageDecoded || img.Space.Family != "DeviceRGB" {
		t.Fatalf("mismatched space: %+v", img)
	}
}

// The interpreter hands the ICC-based colours of such an image to the device.
func TestDecoderColorSpaceReachesDevice(t *testing.T) {
	icc := testICC("RGB ")
	sp, _ := JPXImageSpace(2, 0, icc, 3)
	set := NewImageDecoders()
	set.Register("JPXDecode", ImageDecoderFunc(func(*ImageRequest) (*DecodedImage, error) {
		return &DecodedImage{Width: 1, Height: 1, Components: 3, BitsPerComponent: 8, Samples: []byte{10, 20, 30}, Space: &sp}, nil
	}))
	f := interpFile{content: "q 10 0 0 10 0 0 cm /Im Do Q", resources: "/XObject<</Im 5 0 R>>",
		objs: []string{"stream:/Type/XObject/Subtype/Image/Width 1/Height 1/Filter/JPXDecode\njp2"}}
	doc, err := OpenBytes(f.bytes(), WithImageDecoders(set))
	if err != nil {
		t.Fatal(err)
	}
	p, _ := doc.Page(0)
	rec := &imageHintRecorder{}
	if err := p.Interpret(rec); err != nil {
		t.Fatal(err)
	}
	if len(rec.imgs) != 1 || rec.imgs[0].Kind != device.ImageDecoded || rec.imgs[0].Space.Kind != device.ICC {
		t.Fatalf("device image: %+v", rec.imgs)
	}
}

type imageHintRecorder struct {
	device.Base
	imgs []*device.Image
}

func (r *imageHintRecorder) DrawImage(img *device.Image, _ *device.State) {
	r.imgs = append(r.imgs, img)
}
