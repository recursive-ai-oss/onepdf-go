package layout

import (
	"errors"
	"fmt"
	"math"
	"recursiveai.org/go/onepdf/tag"

	"recursiveai.org/go/onepdf"
)

// ErrImage is wrapped by the errors of [NewImage]: bytes that are not a JPEG or
// PNG picture, or a picture of an unusable size.
var ErrImage = errors.New("layout: unusable image")

// maxImagePixels bounds the size a picture header may claim.
const maxImagePixels = 1 << 28

// ImageSize reads the pixel size of a JPEG or PNG file from its header
// without decoding it. Anything else, a truncated header and a size of zero
// pixels in either direction is an error wrapping [ErrImage].
func ImageSize(data []byte) (w, h int, err error) {
	switch {
	case len(data) >= 24 && string(data[:8]) == "\x89PNG\r\n\x1a\n" && string(data[12:16]) == "IHDR":
		w = int(be32(data[16:]))
		h = int(be32(data[20:]))
	case len(data) >= 4 && data[0] == 0xFF && data[1] == 0xD8:
		w, h, err = jpegSize(data)
		if err != nil {
			return 0, 0, err
		}
	default:
		return 0, 0, fmt.Errorf("%w: neither a JPEG nor a PNG file", ErrImage)
	}
	if w <= 0 || h <= 0 || w > maxImagePixels || h > maxImagePixels || w*h > maxImagePixels {
		return 0, 0, fmt.Errorf("%w: size %d x %d", ErrImage, w, h)
	}
	return w, h, nil
}

func be32(b []byte) uint32 {
	return uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
}

// jpegSize walks the marker segments up to the first start-of-frame.
func jpegSize(d []byte) (int, int, error) {
	i := 2
	for i+4 <= len(d) {
		if d[i] != 0xFF {
			i++
			continue
		}
		m := d[i+1]
		switch {
		case m == 0xFF:
			i++
			continue
		case m == 0xD8 || m == 0x01 || m >= 0xD0 && m <= 0xD7:
			i += 2
			continue
		case m == 0xD9 || m == 0xDA:
			return 0, 0, fmt.Errorf("%w: JPEG without a frame header", ErrImage)
		}
		n := int(d[i+2])<<8 | int(d[i+3])
		if n < 2 {
			return 0, 0, fmt.Errorf("%w: bad JPEG segment length", ErrImage)
		}
		// SOF0-SOF15 except DHT (C4), JPG (C8) and DAC (CC).
		if m >= 0xC0 && m <= 0xCF && m != 0xC4 && m != 0xC8 && m != 0xCC {
			if i+9 > len(d) {
				break
			}
			return int(d[i+7])<<8 | int(d[i+8]), int(d[i+5])<<8 | int(d[i+6]), nil
		}
		i += 2 + n
	}
	return 0, 0, fmt.Errorf("%w: truncated JPEG", ErrImage)
}

// NewImage makes an [Image] element from a picture: the bytes of a JPEG or
// PNG file, a [*onepdf.CreatedImage] or a [RasterImage]. Its natural size
// is the pixel size at dpi dots per inch (72 when dpi is not positive), the
// default fit is [FitWidth] and the pixels are never decoded here. Bytes that
// are not a picture, or a picture without pixels, are an error wrapping
// [ErrImage].
func NewImage(source any, dpi float64) (*Image, error) {
	var w, h int
	switch s := source.(type) {
	case []byte:
		var err error
		if w, h, err = ImageSize(s); err != nil {
			return nil, err
		}
	case *onepdf.CreatedImage:
		if s == nil {
			return nil, fmt.Errorf("%w: nil picture", ErrImage)
		}
		w, h = s.Width(), s.Height()
	case RasterImage:
		w, h = s.Width, s.Height
	default:
		return nil, fmt.Errorf("%w: source of type %T", ErrImage, source)
	}
	if w <= 0 || h <= 0 {
		return nil, fmt.Errorf("%w: size %d x %d", ErrImage, w, h)
	}
	if !(dpi > 0) {
		dpi = 72
	}
	return &Image{Source: source, Width: float64(w) * 72 / dpi, Height: float64(h) * 72 / dpi}, nil
}

// ImageFit says how an [Image] fills its box.
type ImageFit uint8

// Image fits. The zero value is FitWidth.
const (
	// FitWidth scales the image to the width offered and takes the height
	// that gives.
	FitWidth ImageFit = iota
	// FitHeight scales to the height offered (or the natural height when
	// none is offered), and to the width offered when that is narrower.
	FitHeight
	// Contain scales to the largest size that fits both ways, keeping the
	// proportions, and places it in the box by Align and VAlign.
	Contain
	// Cover fills the box keeping the proportions and clips what overflows.
	Cover
	// Stretch fills the box ignoring the proportions.
	Stretch
)

// Image is a layout element that places a picture of a known pixel size; it is
// not [device.Image], a decoded image a content stream drew. The engine never decodes:
// Source is handed to [Canvas.Image] as is. Width and Height are the
// picture's natural size in points (pixels at the DPI the caller chose; see
// [NewImage]). In tagged output an image with Alt is a "Figure"; without Alt
// (and not Decorative) a diagnostic is recorded; Decorative makes it an
// artifact.
type Image struct {
	Source        any
	Width, Height float64
	Fit           ImageFit
	Alt           string
	Decorative    bool
	// Align places a picture narrower than the room offered. VAlign places
	// a Contain picture shorter than the box. With Align left at HNone, a
	// Contain picture is centred both ways and VAlign is ignored.
	Align  HAlign
	VAlign VAlign
}

// MinMax implements [MinMaxer].
func (im *Image) MinMax(*Context) (float64, float64) { return 0, im.Width }

// Layout implements [Element].
func (im *Image) Layout(ctx *Context, c Constraint) Result {
	if !(im.Width > 0 && im.Height > 0 && im.Width < 1e7 && im.Height < 1e7) {
		ctx.Fail(fmt.Errorf("%w: image size %g x %g", ErrInvalid, im.Width, im.Height))
		return Result{Status: NoFit}
	}
	w, h := fitPicture(im.Fit, im.Width, im.Height, c)
	if finite(c.H) && h > c.H+fitEps {
		if c.AtTop {
			ctx.Overflow(c, w, h)
		}
		return Result{Status: NoFit}
	}
	if !im.Decorative && im.Alt == "" {
		ctx.Note("image has no AltText (alternate text): give it one or mark it Decorative")
	}
	node := &Node{W: w, H: h, Name: "Image"}
	src := im.Source
	fit := im.Fit
	iw, ih := im.Width, im.Height
	node.Paint = func(cv Canvas, d *DrawState, x, y float64) {
		if fit == Cover {
			// Draw at the cover size, clipped to the box.
			sc := math.Max(w/iw, h/ih)
			dw, dh := float64(iw*sc), float64(ih*sc)
			cv.Save()
			cv.ClipRect(Frame{X: x, Y: y, W: w, H: h})
			cv.Image(src, Frame{X: x + float64((w-dw)/2), Y: y + float64((h-dh)/2), W: dw, H: dh})
			cv.Restore()
			return
		}
		cv.Image(src, Frame{X: x, Y: y, W: w, H: h})
	}
	switch {
	case im.Decorative:
		node = &Node{W: w, H: h, Artifact: true, Children: []*Node{node}, Name: "Image"}
	default:
		if tag := ctx.newTag(tag.Figure); tag != nil {
			tag.Alt = im.Alt
			node.Tag = tag
		}
	}
	px, py, outW, outH := placePicture(im.Fit, im.Align, im.VAlign, ctx.Direction() == RTL, c, w, h)
	node.X, node.Y = px, py
	return Result{Status: Complete, W: outW, H: outH, Node: node}
}

// fitPicture sizes a picture of natural size nw x nh in the room c offers.
func fitPicture(fit ImageFit, nw, nh float64, c Constraint) (w, h float64) {
	aspect := nw / nh
	switch fit {
	case FitHeight:
		h = nh
		if finite(c.H) {
			h = c.H
		}
		w = float64(h * aspect)
		if finite(c.W) && w > c.W {
			w = c.W
			h = w / aspect
		}
	case Contain, Cover, Stretch:
		bw, bh := c.W, c.H
		if !finite(bw) {
			bw = nw
		}
		if !finite(bh) {
			bh = bw / aspect
			if fit == Stretch {
				bh = nh
			}
		}
		if fit == Contain {
			if bw/bh > aspect {
				h, w = bh, float64(bh*aspect)
			} else {
				w, h = bw, bw/aspect
			}
		} else {
			w, h = bw, bh
		}
	default:
		w = c.W
		if !finite(w) {
			w = nw
		}
		h = w / aspect
	}
	return w, h
}

// placePicture positions a picture of size w x h in the room c offers and
// returns its offset and the box it takes. A Contain picture with no Align
// is centred both ways; otherwise VAlign applies to a Contain picture
// shorter than the room.
func placePicture(fit ImageFit, ha HAlign, va VAlign, rtl bool, c Constraint, w, h float64) (x, y, outW, outH float64) {
	if fit == Contain && ha == HNone {
		ha, va = HCenter, VMiddle
	}
	x = alignOffset(ha, rtl, c.W, w)
	outH = h
	if fit == Contain && finite(c.H) && c.H > h {
		switch va {
		case VMiddle:
			y = (c.H - h) / 2
			outH = c.H
		case VBottom:
			y = c.H - h
			outH = c.H
		}
	}
	outW = w
	if finite(c.W) {
		outW = c.W
		if ha == HNone && fit == FitHeight {
			outW = w
		}
	}
	return x, y, outW, outH
}
