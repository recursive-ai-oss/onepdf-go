// Package filter decodes PDF stream filters (ISO 32000-2 7.4).
//
// Each filter is one function from stored bytes to decoded bytes, driven by
// the filter's name and decode parameters; the document layer chains them.
// FlateDecode and its predictors live here today; the other filters join the
// same Decode switch.
package filter

import (
	"errors"
	"fmt"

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
	}
	return nil, fmt.Errorf("%w: %s", ErrUnsupported, name)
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
