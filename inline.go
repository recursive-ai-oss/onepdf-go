package onepdf

// inlineKeys maps the abbreviated keys of an inline image dictionary
// (ISO 32000-2 Table 91) to the full image dictionary keys.
var inlineKeys = map[string]string{
	"BPC": "BitsPerComponent",
	"CS":  "ColorSpace",
	"D":   "Decode",
	"DP":  "DecodeParms",
	"F":   "Filter",
	"H":   "Height",
	"IM":  "ImageMask",
	"I":   "Interpolate",
	"W":   "Width",
}

// inlineSpaces maps the abbreviated colour space names of Table 92.
var inlineSpaces = map[Name]Name{
	"G":    "DeviceGray",
	"RGB":  "DeviceRGB",
	"CMYK": "DeviceCMYK",
	"I":    "Indexed",
}

// NewInlineImage makes a stream of the kind DecodeImage reads from the
// dictionary and data of an inline image (the BI ... ID ... EI of a content
// stream). dict may use the abbreviated keys (W, H, BPC, CS, F, DP, D, IM, I)
// and abbreviated colour space names (G, RGB, CMYK, I); the returned stream
// has the full names throughout. Filter abbreviations are expanded when the
// filters are read, in a /Filter written either way. When both /DP and
// /DecodeParms are present, /DecodeParms wins. data is the bytes between ID
// and EI, still filtered; finding where EI is belongs to the content-stream
// reader.
//
// The result belongs to no document, so its images are decoded with
// DefaultImageDecoders and a diagnostic has nowhere to go. Use
// Document.NewInlineImage to attach it to the document being read.
func NewInlineImage(dict *Dict, data []byte) *Stream {
	return newInline(nil, dict, data)
}

// NewInlineImage is NewInlineImage with the stream attached to d: its
// decoders, limits and diagnostics are the document's.
func (d *Document) NewInlineImage(dict *Dict, data []byte) *Stream {
	return newInline(d, dict, data)
}

func newInline(doc *Document, dict *Dict, data []byte) *Stream {
	out := NewDict()
	if dict != nil {
		for k, v := range dict.All() {
			full := k
			if f, ok := inlineKeys[k]; ok {
				if k == "DP" && dict.Has("DecodeParms") {
					continue
				}
				full = f
			}
			if full != k && dict.Has(full) {
				continue // the full name wins over its abbreviation
			}
			out.Set(full, v)
		}
	}
	if n, ok := out.Get("ColorSpace").(Name); ok {
		if full, ok := inlineSpaces[n]; ok {
			out.Set("ColorSpace", full)
		}
	} else if a, ok := out.Get("ColorSpace").(*Array); ok && a.Len() > 0 {
		if n, ok := a.Get(0).(Name); ok {
			if full, ok := inlineSpaces[n]; ok && n == "I" {
				items := []Object{full}
				for i := 1; i < a.Len(); i++ {
					items = append(items, a.Raw(i))
				}
				if base, ok := a.Get(1).(Name); ok {
					if fb, ok := inlineSpaces[base]; ok {
						items[1] = fb
					}
				}
				out.Set("ColorSpace", NewArray(items...))
			}
		}
	}
	out.Set("Length", Int(len(data)))
	s := NewStream(out, data)
	s.doc = doc
	return s
}
