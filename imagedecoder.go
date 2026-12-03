package onepdf

import (
	"errors"
	"fmt"
	"sync"

	"recursiveai.org/go/onepdf/internal/filter"
)

// ErrNotImageCodec is returned when a decoder is registered for a filter that
// is not one of the image codecs DCTDecode, JPXDecode and JBIG2Decode.
var ErrNotImageCodec = errors.New("onepdf: not an image codec filter")

// ImageRequest is what a decoder is asked to decode.
type ImageRequest struct {
	// Filter is the codec's full name: "DCTDecode", "JPXDecode" or "JBIG2Decode".
	Filter string
	// Data is the codec's input: the stream's bytes after any filters that
	// come before the codec in the /Filter array have been undone.
	Data []byte
	// Globals is the decoded /JBIG2Globals stream, or nil.
	Globals []byte
	// Width, Height and BitsPerComponent are the image dictionary's values
	// (0 when absent). The codestream is authoritative; these are hints.
	Width, Height, BitsPerComponent int
	// ColorTransform is the DCT filter's /ColorTransform parameter, or -1 when it is absent.
	ColorTransform int
	// MaxPixels is the most pixels the image may have (0 means no limit). A
	// decoder should refuse a larger image before allocating it.
	MaxPixels int64
}

// DecodedImage is what a decoder returns: raw samples, with no PDF semantics
// applied. onepdf applies /Decode, colour keys, masks and the Adobe CMYK
// handling itself, so a decoder must not.
type DecodedImage struct {
	// Width and Height are the pixel size.
	Width, Height int
	// Components counts the colour channels, not an alpha channel.
	Components int
	// BitsPerComponent is 1, 2, 4, 8 or 16.
	BitsPerComponent int
	// Samples are the channels interleaved per pixel, rows padded to a whole
	// number of bytes, most significant bit first, 16-bit samples big-endian.
	// DCT: the components as stored in the file after the YCbCr or YCCK
	// transform the file asks for (CMYK is not inverted). JPX: the channels
	// of the codestream. JBIG2: one bit per pixel with 1 for black, as JBIG2
	// itself has it; onepdf inverts it to the PDF convention.
	Samples []byte
	// HasAlpha says each pixel carries one more channel after the colour
	// channels: opacity, as a JPX codestream with an alpha channel has.
	HasAlpha bool
	// AdobeTransform is the transform flag of a DCT stream's Adobe APP14
	// marker (0, 1 or 2) when HasAdobe is set. It is reported, not applied.
	AdobeTransform int
	HasAdobe       bool
}

// ImageDecoder decodes one image codec's data into raw samples. An
// implementation must be safe for concurrent use and must treat Data as
// untrusted. A returned error leaves the image undecoded and noted as a
// diagnostic; a panic is recovered and treated the same way.
type ImageDecoder interface {
	DecodeImage(req *ImageRequest) (*DecodedImage, error)
}

// ImageDecoderFunc adapts a function to ImageDecoder.
type ImageDecoderFunc func(req *ImageRequest) (*DecodedImage, error)

// DecodeImage calls f.
func (f ImageDecoderFunc) DecodeImage(req *ImageRequest) (*DecodedImage, error) { return f(req) }

// ImageDecoders is a set of image decoders keyed by codec. The zero value is
// not ready; use NewImageDecoders. It is safe for concurrent use.
type ImageDecoders struct {
	mu sync.RWMutex
	m  map[string]ImageDecoder
}

// NewImageDecoders returns an empty set.
func NewImageDecoders() *ImageDecoders { return &ImageDecoders{m: map[string]ImageDecoder{}} }

// DefaultImageDecoders is the set a document uses when it is not opened with
// WithImageDecoders. It starts empty: onepdf ships no codec, so a program
// (or the package that provides the codecs) registers them.
var DefaultImageDecoders = NewImageDecoders()

// RegisterImageDecoder registers d for filter in DefaultImageDecoders,
// replacing any decoder already there. filter is DCTDecode, JPXDecode or
// JBIG2Decode (the abbreviation DCT is accepted); any other name returns
// ErrNotImageCodec. A nil d removes the registration.
func RegisterImageDecoder(filter string, d ImageDecoder) error {
	return DefaultImageDecoders.Register(filter, d)
}

// Register sets the decoder for filter, replacing any earlier one; a nil
// decoder removes it. A name that is not an image codec returns ErrNotImageCodec.
func (r *ImageDecoders) Register(name string, d ImageDecoder) error {
	name = filter.Canonical(name)
	if !filter.IsImageCodec(name) {
		return fmt.Errorf("%w: %q", ErrNotImageCodec, name)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if d == nil {
		delete(r.m, name)
		return nil
	}
	r.m[name] = d
	return nil
}

// Unregister removes the decoder for filter and reports whether there was one.
func (r *ImageDecoders) Unregister(name string) bool {
	name = filter.Canonical(name)
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.m[name]
	delete(r.m, name)
	return ok
}

// Lookup returns the decoder for filter.
func (r *ImageDecoders) Lookup(name string) (ImageDecoder, bool) {
	if r == nil {
		return nil, false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	d, ok := r.m[filter.Canonical(name)]
	return d, ok
}

// Has reports whether a decoder is registered for filter.
func (r *ImageDecoders) Has(name string) bool {
	_, ok := r.Lookup(name)
	return ok
}

// Clone returns an independent copy: later changes to either set do not
// reach the other.
func (r *ImageDecoders) Clone() *ImageDecoders {
	c := NewImageDecoders()
	r.mu.RLock()
	defer r.mu.RUnlock()
	for k, v := range r.m {
		c.m[k] = v
	}
	return c
}

// WithImageDecoders gives the document its own decoder set in place of
// DefaultImageDecoders, so that a program's choice does not depend on what
// else registered globally. The set is used by reference: registering in it
// later affects the document.
func WithImageDecoders(set *ImageDecoders) Option {
	return optionFunc(func(c *config) { c.decoders = set })
}

// decoders returns the set this stream's document uses.
func (s *Stream) decoders() *ImageDecoders {
	if s.doc != nil && s.doc.cfg.decoders != nil {
		return s.doc.cfg.decoders
	}
	return DefaultImageDecoders
}

// runDecoder calls d, turning a panic in foreign code into an error.
func runDecoder(d ImageDecoder, req *ImageRequest) (out *DecodedImage, err error) {
	defer func() {
		if r := recover(); r != nil {
			out, err = nil, fmt.Errorf("image decoder panicked: %v", r)
		}
	}()
	return d.DecodeImage(req)
}
