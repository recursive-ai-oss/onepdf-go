// Package filter decodes PDF stream filters (ISO 32000-2 7.4).
//
// Each filter is one function from stored bytes to decoded bytes, driven by
// the filter's name and decode parameters; the document layer chains them.
// Every filter joins the same Decode switch. The image codecs (DCT, JPX,
// JBIG2) are not here: the document layer hands them to registered decoders.
package filter

import (
	"errors"
	"fmt"

	"recursiveai.org/go/onepdf/internal/ccitt"
	"recursiveai.org/go/onepdf/internal/inflate"
	"recursiveai.org/go/onepdf/internal/predictor"
)

// Errors a filter reports. The document layer maps them to its own categories.
var (
	// ErrFormat means the stored data is damaged for this filter.
	ErrFormat = errors.New("filter: damaged data")
	// ErrLimit means a size or expansion limit stopped the decode.
	ErrLimit = errors.New("filter: limit exceeded")
	// ErrUnsupported means the filter is not one this package decodes.
	ErrUnsupported = errors.New("filter: unsupported filter")
)

// Limits bound one filter's output.
type Limits struct {
	// MaxOutput is the largest decoded size in bytes; 0 means no limit.
	MaxOutput int64
	// MaxRatio is the largest expansion ratio, applied once RatioFloor bytes are out; 0 means none.
	MaxRatio   int64
	RatioFloor int64
}

// Params holds a filter's decode parameters as integers (booleans are 0 and 1).
type Params map[string]int64

// Int returns the named parameter, or def when it is absent.
func (p Params) Int(key string, def int64) int64 {
	if v, ok := p[key]; ok {
		return v
	}
	return def
}

// Canonical returns the full name of a filter given by its abbreviation
// (ISO 32000-2 Table 6 and 8.9.7, Table 91 for inline images), or name itself.
func Canonical(name string) string {
	switch name {
	case "AHx":
		return "ASCIIHexDecode"
	case "A85":
		return "ASCII85Decode"
	case "LZW":
		return "LZWDecode"
	case "Fl":
		return "FlateDecode"
	case "RL":
		return "RunLengthDecode"
	case "CCF":
		return "CCITTFaxDecode"
	case "DCT":
		return "DCTDecode"
	}
	return name
}

// IsImageCodec reports whether name is an image codec that the document layer
// leaves to a registered decoder: the chain stops before it.
func IsImageCodec(name string) bool {
	switch name {
	case "DCTDecode", "JPXDecode", "JBIG2Decode":
		return true
	}
	return false
}

// Decode applies one filter to data. data may be modified or returned as the
// result. On a damaged stream the bytes decoded so far are returned with an
// error wrapping ErrFormat; on a limit, with ErrLimit.
func Decode(name string, data []byte, p Params, lim Limits) ([]byte, error) {
	switch Canonical(name) {
	case "FlateDecode":
		return flateDecode(data, p, lim)
	case "LZWDecode":
		out, err := lzwDecode(data, int(p.Int("EarlyChange", 1)), lim)
		return finishPredicted(out, err, p)
	case "ASCIIHexDecode":
		return finish(asciiHexDecode(data, lim))
	case "ASCII85Decode":
		return finish(ascii85Decode(data, lim))
	case "RunLengthDecode":
		return finish(runLengthDecode(data, lim))
	case "CCITTFaxDecode":
		return ccittDecode(data, p, lim)
	case "Crypt":
		// The stream's bytes were decrypted when they were read, by the
		// handler the /Crypt filter names (7.4.10); nothing is left to do.
		return data, nil
	}
	return nil, fmt.Errorf("%w: %s", ErrUnsupported, name)
}

// finish maps a codec's own errors to this package's.
func finish(out []byte, err error) ([]byte, error) {
	switch {
	case err == nil:
		return out, nil
	case errors.Is(err, ErrLimit), errors.Is(err, ErrFormat):
		return out, err
	}
	return out, fmt.Errorf("%w: %v", ErrFormat, err)
}

// finishPredicted is finish for a codec followed by a predictor: a predictor
// still applies to the part decoded before damage.
func finishPredicted(out []byte, err error, p Params) ([]byte, error) {
	if err != nil {
		if !errors.Is(err, ErrLimit) {
			if pred, perr := applyPredictor(out, p); perr == nil {
				out = pred
			}
		}
		return finish(out, err)
	}
	return applyPredictor(out, p)
}

func ccittDecode(data []byte, p Params, lim Limits) ([]byte, error) {
	out, err := ccitt.Decode(data, ccitt.Params{
		K:                      int(clampInt(p.Int("K", 0))),
		Columns:                int(clampInt(p.Int("Columns", 1728))),
		Rows:                   int(clampInt(p.Int("Rows", 0))),
		EndOfLine:              p.Int("EndOfLine", 0) != 0,
		EncodedByteAlign:       p.Int("EncodedByteAlign", 0) != 0,
		BlackIs1:               p.Int("BlackIs1", 0) != 0,
		NoEndOfBlock:           p.Int("EndOfBlock", 1) == 0,
		DamagedRowsBeforeError: int(clampInt(p.Int("DamagedRowsBeforeError", 0))),
	}, lim.MaxOutput)
	switch {
	case err == nil:
		return out, nil
	case errors.Is(err, ccitt.ErrLimit):
		return out, fmt.Errorf("%w: %v", ErrLimit, err)
	}
	return out, fmt.Errorf("%w: %v", ErrFormat, err)
}

// clampInt keeps a parameter in int32 range so conversions and products stay safe.
func clampInt(v int64) int64 {
	if v > 1<<31-1 {
		return 1<<31 - 1
	}
	if v < -(1 << 31) {
		return -(1 << 31)
	}
	return v
}

func flateDecode(data []byte, p Params, lim Limits) ([]byte, error) {
	out, _, err := inflate.Decode(data, inflate.Options{MaxOutput: lim.MaxOutput, MaxRatio: lim.MaxRatio, RatioFloor: lim.RatioFloor})
	if err != nil {
		if errors.Is(err, inflate.ErrLimit) {
			return out, fmt.Errorf("%w: %v", ErrLimit, err)
		}
		// Keep what decoded; a predictor still applies to the part we have.
		if pred, perr := applyPredictor(out, p); perr == nil {
			out = pred
		}
		return out, fmt.Errorf("%w: %v", ErrFormat, err)
	}
	return applyPredictor(out, p)
}

func applyPredictor(data []byte, p Params) ([]byte, error) {
	pred := p.Int("Predictor", 1)
	if pred <= 1 {
		return data, nil
	}
	if pred > 15 {
		return data, fmt.Errorf("%w: predictor %d", ErrFormat, pred)
	}
	cols := p.Int("Columns", 1)
	colors := p.Int("Colors", 1)
	bpc := p.Int("BitsPerComponent", 8)
	if cols < 0 || cols > 1<<30 || colors < 0 || colors > 1<<30 || bpc < 0 || bpc > 1<<30 {
		return data, fmt.Errorf("%w: predictor parameters", ErrFormat)
	}
	out, err := predictor.Decode(data, predictor.Params{Predictor: int(pred), Colors: int(colors), BPC: int(bpc), Columns: int(cols)})
	if err != nil {
		return data, fmt.Errorf("%w: %v", ErrFormat, err)
	}
	return out, nil
}
