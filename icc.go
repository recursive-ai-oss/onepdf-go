package onepdf

import (
	"encoding/binary"
	"math"
	"sync"

	"recursiveai.org/go/onepdf/internal/deflate"
)

// ICC profiles for PDF/A output intents (ISO 19005-2 6.2.3). The profiles are generated from published
// parameters, never copied from a vendor: sRGB from the Rec. 709 primaries and D65 white point of
// IEC 61966-2-1, adapted to the D50 connection space with the Bradford matrix, with the sRGB transfer curve
// sampled at 1024 points; CMYK from a plain subtractive model through that sRGB. Both are ICC.1:2001-12
// (version 2.1) profiles with a fixed creation date, so the bytes never change.

// iccHeader is what the checks need from the first 128 bytes of a profile (ICC.1 7.2).
type iccHeader struct {
	Size    int
	Major   int
	Class   string // "mntr", "prtr", "scnr", "spac", ...
	Space   string // "RGB ", "CMYK", "GRAY", "Lab "
	PCS     string
	Channel int // components of Space, 0 when not a known colour space
}

// parseICCHeader reads a profile header. ok is false when the data is shorter than the 128-byte header
// or lacks the "acsp" signature at offset 36.
func parseICCHeader(b []byte) (h iccHeader, ok bool) {
	if len(b) < 128 || string(b[36:40]) != "acsp" {
		return h, false
	}
	h.Size = int(binary.BigEndian.Uint32(b[0:4]))
	h.Major = int(b[8])
	h.Class = string(b[12:16])
	h.Space = string(b[16:20])
	h.PCS = string(b[20:24])
	switch h.Space {
	case "GRAY":
		h.Channel = 1
	case "RGB ", "Lab ", "XYZ ", "YCbr", "Luv ", "Yxy ", "HSV ", "HLS ", "CMY ", "3CLR":
		h.Channel = 3
	case "CMYK", "4CLR":
		h.Channel = 4
	}
	return h, true
}

type iccTag struct {
	sig  string
	data []byte
}

func iccU32(v uint32) []byte { return binary.BigEndian.AppendUint32(nil, v) }

// iccS15 encodes a number as s15Fixed16.
func iccS15(v float64) []byte {
	return iccU32(uint32(int32(math.Round(v * 65536))))
}

func iccXYZ(x, y, z float64) []byte {
	b := []byte("XYZ \x00\x00\x00\x00")
	b = append(b, iccS15(x)...)
	b = append(b, iccS15(y)...)
	return append(b, iccS15(z)...)
}

// iccText is a textType tag (ICC.1 6.5.18).
func iccText(s string) []byte {
	return append(append([]byte("text\x00\x00\x00\x00"), s...), 0)
}

// iccDesc is a textDescriptionType tag (ICC.1:2001 6.5.17): ASCII, an empty Unicode part, an empty ScriptCode part.
func iccDesc(s string) []byte {
	b := []byte("desc\x00\x00\x00\x00")
	b = append(b, iccU32(uint32(len(s)+1))...)
	b = append(b, s...)
	b = append(b, 0)
	b = append(b, 0, 0, 0, 0, 0, 0, 0, 0) // Unicode language code and count
	b = append(b, 0, 0, 0)                // ScriptCode code and count
	b = append(b, make([]byte, 67)...)
	return b
}

// iccBuild assembles a profile: header, tag table and tag data, each tag on a 4-byte boundary.
// Tags with the same data share it (sRGB's three curves).
func iccBuild(class, space, pcs string, tags []iccTag) []byte {
	off := 128 + 4 + 12*len(tags)
	var table, body []byte
	seen := map[string]int{}
	table = append(table, iccU32(uint32(len(tags)))...)
	for _, t := range tags {
		o, shared := seen[string(t.data)]
		if !shared {
			o = off + len(body)
			seen[string(t.data)] = o
			body = append(body, t.data...)
			for len(body)%4 != 0 {
				body = append(body, 0)
			}
		}
		table = append(table, t.sig...)
		table = append(table, iccU32(uint32(o))...)
		table = append(table, iccU32(uint32(len(t.data)))...)
	}
	h := make([]byte, 128)
	binary.BigEndian.PutUint32(h[0:], uint32(off+len(body)))
	h[8], h[9] = 2, 0x10 // version 2.1.0
	copy(h[12:], class)
	copy(h[16:], space)
	copy(h[20:], pcs)
	// Creation date 2000-01-01 00:00:00 (fixed).
	binary.BigEndian.PutUint16(h[24:], 2000)
	binary.BigEndian.PutUint16(h[26:], 1)
	binary.BigEndian.PutUint16(h[28:], 1)
	copy(h[36:], "acsp")
	copy(h[40:], "APPL")
	copy(h[64:], iccU32(0)) // perceptual rendering intent
	// The PCS illuminant is D50 (ICC.1 7.2.16).
	copy(h[68:], iccS15(0.9642))
	copy(h[72:], iccS15(1.0))
	copy(h[76:], iccS15(0.8249))
	out := append(h, table...)
	return append(out, body...)
}

// iccSRGBProfile returns the generated sRGB profile (class mntr, RGB, PCS XYZ). It is built once and shared:
// callers must not change it.
func iccSRGBProfile() []byte {
	iccSRGBOnce.Do(func() { iccSRGB = buildICCSRGBProfile() })
	return iccSRGB
}

var (
	iccSRGBOnce sync.Once
	iccSRGB     []byte
	iccCMYKOnce sync.Once
	iccCMYK     []byte
	iccZlib     sync.Map // first byte of a shared generated profile -> its zlib form
)

// iccProfileStream returns a new stream holding a shared generated profile (iccSRGBProfile or iccCMYKProfile)
// with /N set and Flate applied. The compressed form is made once, since the profile never changes and
// compressing it is a large part of converting a small file.
func iccProfileStream(profile []byte, n int) *Stream {
	ps := NewStream(NewDict(), nil)
	ps.dict.set("N", Int(n))
	var z []byte
	if v, ok := iccZlib.Load(&profile[0]); ok {
		z = v.([]byte)
	} else {
		z = deflate.Zlib(append([]byte(nil), profile...))
		iccZlib.Store(&profile[0], z)
	}
	ps.dict.set("Filter", Name("FlateDecode"))
	ps.setStored(append([]byte(nil), z...))
	return ps
}

func buildICCSRGBProfile() []byte {
	const n = 1024
	curve := make([]byte, 0, 12+2*n)
	curve = append(curve, "curv\x00\x00\x00\x00"...)
	curve = append(curve, iccU32(n)...)
	for i := 0; i < n; i++ {
		v := float64(i) / (n - 1)
		var l float64
		if v <= 0.04045 {
			l = v / 12.92
		} else {
			l = math.Pow((v+0.055)/1.055, 2.4)
		}
		curve = binary.BigEndian.AppendUint16(curve, uint16(math.Round(l*65535)))
	}
	return iccBuild("mntr", "RGB ", "XYZ ", []iccTag{
		{"cprt", iccText("No copyright, use freely")},
		{"desc", iccDesc("sRGB IEC61966-2.1 (generated)")},
		{"wtpt", iccXYZ(0.9642, 1.0, 0.8249)},
		{"rXYZ", iccXYZ(0.4360747, 0.2225045, 0.0139322)},
		{"gXYZ", iccXYZ(0.3850649, 0.7168786, 0.0971045)},
		{"bXYZ", iccXYZ(0.1430804, 0.0606169, 0.7141733)},
		{"rTRC", curve},
		{"gTRC", curve},
		{"bTRC", curve},
	})
}

// iccCMYKProfile returns the generated CMYK profile (class prtr, CMYK, PCS Lab) with an A2B0 table of
// 2 grid points per channel built from a plain subtractive model.
func iccCMYKProfile() []byte {
	iccCMYKOnce.Do(func() { iccCMYK = buildICCCMYKProfile() })
	return iccCMYK
}

func buildICCCMYKProfile() []byte {
	lut := []byte("mft2\x00\x00\x00\x00")
	lut = append(lut, 4, 3, 2, 0) // inputs, outputs, grid points, pad
	for _, v := range []float64{1, 0, 0, 0, 1, 0, 0, 0, 1} {
		lut = append(lut, iccS15(v)...)
	}
	lut = binary.BigEndian.AppendUint16(lut, 2) // input table entries
	lut = binary.BigEndian.AppendUint16(lut, 2) // output table entries
	for ch := 0; ch < 4; ch++ {
		lut = binary.BigEndian.AppendUint16(lut, 0)
		lut = binary.BigEndian.AppendUint16(lut, 0xffff)
	}
	for c := 0; c < 2; c++ {
		for m := 0; m < 2; m++ {
			for y := 0; y < 2; y++ {
				for k := 0; k < 2; k++ {
					r := float64(1-c) * float64(1-k)
					g := float64(1-m) * float64(1-k)
					b := float64(1-y) * float64(1-k)
					L, a, bb := iccLabOfSRGB(r, g, b)
					// Lab 16-bit encoding of ICC.1:2001 (legacy): L 0..100 -> 0..0xFF00, a/b -128..127 -> 0..0xFF00 with 128 at 0x8000.
					lut = binary.BigEndian.AppendUint16(lut, uint16(math.Round(L/100*0xff00)))
					lut = binary.BigEndian.AppendUint16(lut, uint16(math.Round((a+128)/255*0xff00)))
					lut = binary.BigEndian.AppendUint16(lut, uint16(math.Round((bb+128)/255*0xff00)))
				}
			}
		}
	}
	for ch := 0; ch < 3; ch++ {
		lut = binary.BigEndian.AppendUint16(lut, 0)
		lut = binary.BigEndian.AppendUint16(lut, 0xffff)
	}
	return iccBuild("prtr", "CMYK", "Lab ", []iccTag{
		{"A2B0", lut},
		{"cprt", iccText("No copyright, use freely")},
		{"desc", iccDesc("CMYK intent (generated)")},
		{"wtpt", iccXYZ(0.9642, 1.0, 0.8249)},
	})
}

// iccLabOfSRGB converts an sRGB colour to CIE Lab under D50.
func iccLabOfSRGB(r, g, b float64) (L, a, bb float64) {
	lin := func(v float64) float64 {
		if v <= 0.04045 {
			return v / 12.92
		}
		return math.Pow((v+0.055)/1.055, 2.4)
	}
	r, g, b = lin(r), lin(g), lin(b)
	x := float64(0.4360747*r) + float64(0.3850649*g) + float64(0.1430804*b)
	y := float64(0.2225045*r) + float64(0.7168786*g) + float64(0.0606169*b)
	z := float64(0.0139322*r) + float64(0.0971045*g) + float64(0.7141733*b)
	f := func(t float64) float64 {
		if t > 216.0/24389 {
			return math.Cbrt(t)
		}
		return (float64(24389.0/27*t) + 16) / 116
	}
	fx, fy, fz := f(x/0.9642), f(y), f(z/0.8249)
	return float64(116*fy) - 16, float64(500 * (fx - fy)), float64(200 * (fy - fz))
}
