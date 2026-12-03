package onepdf_test

import (
	"context"
	"fmt"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/device"
)

// A document's colour spaces can be resolved and converted without
// interpreting a page.
func ExampleDocument_ResolveColorSpace() {
	doc, _ := onepdf.OpenBytes(examplePDF())
	palette := onepdf.NewArray(onepdf.Name("Indexed"), onepdf.Name("DeviceRGB"), onepdf.Int(1),
		onepdf.String("\x00\x00\x00\xff\x00\x00"))
	cs, err := doc.ResolveColorSpace(palette, nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	c, _ := cs.Color(1)
	fmt.Println(cs.Family(), cs.Components(), c.Space.Kind == device.RGB, c.Comps[:3])
	// Output: Indexed 1 true [1 0 0]
}

// A decoder reports the colour space its codestream declares, and is told the
// size the image will be drawn at.
func ExampleJPXImageSpace() {
	sp, ok := onepdf.JPXImageSpace(1, 16, nil, 3) // enumerated colour space 16: sRGB
	fmt.Println(sp.Family, ok)

	set := onepdf.NewImageDecoders()
	set.Register("JPXDecode", onepdf.ImageDecoderFunc(func(req *onepdf.ImageRequest) (*onepdf.DecodedImage, error) {
		fmt.Println("target", req.TargetWidth, req.TargetHeight)
		return &onepdf.DecodedImage{Width: 1, Height: 1, Components: 3, BitsPerComponent: 8,
			Samples: []byte{1, 2, 3}, Space: &sp}, nil
	}))
	doc, _ := onepdf.OpenBytes(examplePDF(), onepdf.WithImageDecoders(set), onepdf.WithEditing())
	dict := onepdf.NewDict()
	dict.Set("Width", onepdf.Int(64))
	dict.Set("Height", onepdf.Int(64))
	dict.Set("Filter", onepdf.Name("JPXDecode"))
	// A stream added to the document is decoded with the document's decoders.
	ref, _ := doc.AddObject(onepdf.NewStream(dict, []byte("jp2")))
	obj, _ := doc.Object(ref.Number)
	img, _ := obj.(*onepdf.Stream).DecodeImageContext(context.Background(),
		onepdf.ImageOptions{TargetWidth: 8, TargetHeight: 8})
	fmt.Println(img.Space.Family, img.Width, img.Height)
	// Output:
	// DeviceRGB true
	// target 8 8
	// DeviceRGB 1 1
}
