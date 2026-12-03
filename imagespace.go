package onepdf

import "math"

// ImageSpace describes the colour space of an image's samples: how many
// components a pixel has and what range they cover. Converting samples to a
// final colour (Indexed lookup, Separation and DeviceN tint transforms, ICC,
// Lab) is the caller's job; the space object is kept for that.
type ImageSpace struct {
	// Family is the colour space family: DeviceGray, DeviceRGB, DeviceCMYK,
	// CalGray, CalRGB, Lab, ICCBased, Indexed, Separation or DeviceN.
	Family Name
	// Components is the number of samples per pixel.
	Components int
	// Range holds a min and max per component: the span the finished 8-bit
	// samples stand for. [0 1] for most spaces; Lab and ICC /Range differ.
	// Unused for Indexed.
	Range []float64
	// HiVal is the largest index of an Indexed space.
	HiVal int
	// Base is the base space of an Indexed space.
	Base *ImageSpace
	// Object is the colour space object as the file wrote it (a name or an
	// array), for a caller that builds its own colour conversion.
	Object Object
}

// Indexed reports whether the samples are palette indices.
func (s ImageSpace) Indexed() bool { return s.Family == "Indexed" }

func deviceSpace(family Name, comps int) ImageSpace {
	r := make([]float64, 0, 2*comps)
	for i := 0; i < comps; i++ {
		r = append(r, 0, 1)
	}
	return ImageSpace{Family: family, Components: comps, Range: r}
}

// DeviceImageSpace returns the DeviceGray, DeviceRGB or DeviceCMYK space with
// n = 1, 3 or 4 components, and false for any other n.
func DeviceImageSpace(n int) (ImageSpace, bool) {
	switch n {
	case 1:
		return deviceSpace("DeviceGray", 1), true
	case 3:
		return deviceSpace("DeviceRGB", 3), true
	case 4:
		return deviceSpace("DeviceCMYK", 4), true
	}
	return ImageSpace{}, false
}

// maxDeviceNComponents bounds a DeviceN space so a hostile name list cannot
// make a pixel arbitrarily wide.
const maxDeviceNComponents = 32

// ResolveImageSpace reads a /ColorSpace value (a name or an array, with
// abbreviations G, RGB, CMYK and I accepted as inline images write them).
// resource, when not nil, looks a name up in the page's ColorSpace resources;
// it is asked for any name that is not a device space. ok is false when the
// value does not describe a space an image can use (Pattern, an unknown name,
// a malformed array).
func ResolveImageSpace(obj Object, resource func(Name) Object) (sp ImageSpace, ok bool) {
	return resolveSpace(obj, resource, 0)
}

func resolveSpace(obj Object, resource func(Name) Object, depth int) (ImageSpace, bool) {
	if depth > 4 {
		return ImageSpace{}, false
	}
	switch v := obj.(type) {
	case Name:
		var sp ImageSpace
		switch v {
		case "DeviceGray", "G", "CalGray":
			sp, _ = DeviceImageSpace(1)
		case "DeviceRGB", "RGB", "CalRGB":
			sp, _ = DeviceImageSpace(3)
		case "DeviceCMYK", "CMYK":
			sp, _ = DeviceImageSpace(4)
		default:
			if resource != nil && v != "Pattern" {
				if r := resource(v); r != nil {
					if _, isName := r.(Name); !isName || r.(Name) != v {
						return resolveSpace(r, resource, depth+1)
					}
				}
			}
			return ImageSpace{}, false
		}
		sp.Object = v
		return sp, true
	case *Array:
		fam, isName := v.Get(0).(Name)
		if !isName {
			return ImageSpace{}, false
		}
		switch fam {
		case "DeviceGray", "G", "DeviceRGB", "RGB", "DeviceCMYK", "CMYK":
			return resolveSpace(fam, resource, depth+1)
		case "CalGray":
			sp, _ := DeviceImageSpace(1)
			sp.Family, sp.Object = "CalGray", v
			return sp, true
		case "CalRGB":
			sp, _ := DeviceImageSpace(3)
			sp.Family, sp.Object = "CalRGB", v
			return sp, true
		case "Lab":
			rng := []float64{-100, 100, -100, 100}
			if d, ok := v.Get(1).(*Dict); ok {
				if a := d.Array("Range"); a != nil && a.Len() >= 4 {
					for i := 0; i < 4; i++ {
						rng[i] = a.Real(i, rng[i])
					}
				}
			}
			return ImageSpace{Family: "Lab", Components: 3, Range: append([]float64{0, 100}, rng...), Object: v}, true
		case "ICCBased":
			st, isStream := v.Get(1).(*Stream)
			if !isStream {
				return ImageSpace{}, false
			}
			n := int(st.dict.IntOr("N", 0))
			if n != 1 && n != 3 && n != 4 {
				return ImageSpace{}, false
			}
			sp := deviceSpace("ICCBased", n)
			if a := st.dict.Array("Range"); a != nil && a.Len() >= 2*n {
				for i := 0; i < 2*n; i++ {
					sp.Range[i] = a.Real(i, sp.Range[i])
				}
			}
			sp.Object = v
			return sp, true
		case "Indexed", "I":
			base, ok := resolveSpace(v.Get(1), resource, depth+1)
			if !ok || base.Indexed() {
				return ImageSpace{}, false
			}
			hi := v.Int(2, -1)
			if hi < 0 || hi > 255 {
				if hi < 0 {
					return ImageSpace{}, false
				}
				hi = 255
			}
			return ImageSpace{Family: "Indexed", Components: 1, HiVal: int(hi), Base: &base, Object: v}, true
		case "Separation":
			sp := deviceSpace("Separation", 1)
			sp.Object = v
			return sp, true
		case "DeviceN":
			names, isArr := v.Get(1).(*Array)
			if !isArr || names.Len() < 1 || names.Len() > maxDeviceNComponents {
				return ImageSpace{}, false
			}
			sp := deviceSpace("DeviceN", names.Len())
			sp.Object = v
			return sp, true
		}
	}
	return ImageSpace{}, false
}

// defaultDecode returns the /Decode array an image gets when it has none.
func defaultDecode(sp ImageSpace, bpc int) []float64 {
	if sp.Indexed() {
		return []float64{0, float64(int(1)<<uint(bpc) - 1)}
	}
	return append([]float64(nil), sp.Range...)
}

func finite(f float64) bool { return !math.IsNaN(f) && !math.IsInf(f, 0) }
