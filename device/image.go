package device

// ImageKind says what an [Image] carries.
type ImageKind uint8

// Image kinds, matching the finished forms of the text format.
const (
	// ImageDecoded: Samples hold 8-bit colour samples in Space, with every
	// PDF image rule (/Decode, colour-key masks, /SMask, indexed lookup,
	// Adobe CMYK handling) already applied. Alpha, if set, is the opacity.
	ImageDecoded ImageKind = iota
	// ImageStencil: an image mask. Coverage holds one byte per pixel, 255
	// where the current fill colour paints and 0 where it does not.
	ImageStencil
	// ImageEncoded: no decoder was registered for the codec (or the device
	// asked for encoded data, see [EncodedPreferrer]). Encoded holds the
	// stream bytes and Encoding holds the semantics a device needs to
	// decode them.
	ImageEncoded
	// ImageNone: the dictionary is unusable; nothing is painted.
	ImageNone
	// ImageLimit: the image exceeds a configured limit; nothing is painted.
	ImageLimit
)

// Plane is a single-channel 8-bit raster, rows top to bottom with no
// padding.
type Plane struct {
	Width, Height int
	Pix           []byte
}

// Encoding carries what the PDF dictionary says about encoded sample data, so
// a device that decodes JPEG or JPEG 2000 itself can apply the PDF rules.
type Encoding struct {
	// Filter is the codec name without the slash ("DCTDecode", "JPXDecode",
	// "JBIG2Decode", "CCITTFaxDecode").
	Filter string
	// Components and BitsPerComponent are the dictionary's values (0 when
	// the codec defines them).
	Components, BitsPerComponent int
	// Space is the dictionary's colour space, when it names one.
	Space ColorSpace
	// Decode is the /Decode array, nil if absent.
	Decode []float64
	// ColorKey is the /Mask array of a colour-key mask, nil if absent.
	ColorKey []int
	// AdobeTransform is the Adobe APP14 transform flag of a DCT stream, or
	// -1 when there is no APP14 marker.
	AdobeTransform int
	// SMaskInData is the /SMaskInData value of a JPX image.
	SMaskInData int
}

// Digests carries the fingerprints of buffers a text snapshot keeps instead
// of the buffers. A list parsed from text has digests and no pixels; the
// text writer prefers a digest to hashing the buffer.
type Digests struct {
	// Encoded is the hash of the encoded stream and EncodedLen its length.
	Encoded    uint64
	EncodedLen int
	// Samples is the hash of the decoded samples (or of the stencil coverage
	// plane) and Alpha the hash of the opacity plane.
	Samples, Alpha uint64
}

// Image is an image drawn into the unit square of the CTM. In user space
// the unit square's bottom-left corner is the image's lower-left, so a
// device samples row 0 at y = 1 (the top).
//
// Buffers are shared and immutable once handed to a device, and may be kept.
type Image struct {
	// Name is the resource name without the slash; "" for an inline image.
	Name string
	Kind ImageKind
	// Width and Height are the pixel size of the finished image (for
	// ImageEncoded, the dictionary's size).
	Width, Height int
	// Space is the colour space of Samples.
	Space ColorSpace
	// Samples has Width*Height*Space.NumComps() bytes for ImageDecoded.
	Samples []byte
	// Alpha is an optional opacity plane (soft mask, colour-key mask or
	// SMaskInData), which may have a different size from the image.
	Alpha *Plane
	// Coverage has Width*Height bytes for ImageStencil.
	Coverage []byte
	// Interpolate is the /Interpolate flag.
	Interpolate bool

	// Encoded is the stream's encoded bytes, always available when the
	// stream could be read. Unreadable is true when it could not.
	Encoded    []byte
	Unreadable bool
	Encoding   *Encoding
	// Dict is the image dictionary in the canonical object form of the text
	// format.
	Dict    string
	Digests *Digests
}
