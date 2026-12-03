// Package predictor undoes the PNG and TIFF predictors that Flate and LZW
// streams may apply before compression (ISO 32000-2 7.4.4.4).
package predictor

import "errors"

// ErrParams means the predictor parameters cannot describe any image row.
var ErrParams = errors.New("predictor: invalid parameters")

// Params are the /Predictor, /Colors, /BitsPerComponent and /Columns entries
// of a filter's decode parameters, with the standard's defaults applied by the
// caller (Predictor 1, Colors 1, BitsPerComponent 8, Columns 1).
type Params struct {
	Predictor int
	Colors    int
	BPC       int
	Columns   int
}

// Default returns the parameters a missing /DecodeParms stands for.
func Default() Params { return Params{Predictor: 1, Colors: 1, BPC: 8, Columns: 1} }

// maxRow bounds the width of one row. Real rows are far smaller; the bound
// keeps arithmetic on hostile parameters free of overflow.
const maxRow = 1 << 28

func (p Params) rowBytes() (int, error) {
	if p.Colors < 1 || p.Colors > 256 || p.Columns < 1 || p.Columns > maxRow {
		return 0, ErrParams
	}
	switch p.BPC {
	case 1, 2, 4, 8, 16:
	default:
		return 0, ErrParams
	}
	bits := int64(p.Colors) * int64(p.BPC) * int64(p.Columns)
	if bits > maxRow*8 {
		return 0, ErrParams
	}
	return int((bits + 7) / 8), nil
}

// Decode undoes the predictor in data. PNG predictors (10 to 15) work in
// place and return a shorter slice of the same backing array; the TIFF
// predictor (2) rewrites data in place. Predictor 1 returns data unchanged.
// A last row cut short is decoded as far as it goes. The caller owns data.
func Decode(data []byte, p Params) ([]byte, error) {
	switch {
	case p.Predictor <= 1:
		return data, nil
	case p.Predictor == 2:
		return decodeTIFF(data, p)
	case p.Predictor >= 10 && p.Predictor <= 15:
		return decodePNG(data, p)
	}
	return nil, ErrParams
}

func decodePNG(data []byte, p Params) ([]byte, error) {
	rb, err := p.rowBytes()
	if err != nil {
		return nil, err
	}
	// bpp is the distance in bytes to the pixel on the left (PNG: at least 1).
	bpp := (p.Colors*p.BPC + 7) / 8
	stride := rb + 1
	rows := len(data) / stride
	if len(data)%stride > 1 {
		rows++ // a partial last row
	}
	out := 0
	prev := -1 // start of the previous decoded row in data, or -1 for none
	for r := 0; r < rows; r++ {
		in := r * stride
		tag := data[in]
		n := rb
		if in+1+n > len(data) {
			n = len(data) - in - 1
		}
		src := data[in+1 : in+1+n]
		dst := data[out : out+n]
		// dst lies at or before src, and each byte is read before it is written.
		if tag > 4 {
			tag = 0 // an unknown tag leaves the row as it is
		}
		var up []byte
		if prev >= 0 {
			up = data[prev : prev+rb]
		}
		switch tag {
		case 0:
			copy(dst, src)
		case 1:
			for i := 0; i < n; i++ {
				v := src[i]
				if i >= bpp {
					v += dst[i-bpp]
				}
				dst[i] = v
			}
		case 2:
			for i := 0; i < n; i++ {
				v := src[i]
				if up != nil && i < len(up) {
					v += up[i]
				}
				dst[i] = v
			}
		case 3:
			for i := 0; i < n; i++ {
				var l, u int
				if i >= bpp {
					l = int(dst[i-bpp])
				}
				if up != nil && i < len(up) {
					u = int(up[i])
				}
				dst[i] = src[i] + byte((l+u)/2)
			}
		case 4:
			for i := 0; i < n; i++ {
				var l, u, ul int
				if i >= bpp {
					l = int(dst[i-bpp])
					if up != nil {
						ul = int(up[i-bpp])
					}
				}
				if up != nil && i < len(up) {
					u = int(up[i])
				}
				dst[i] = src[i] + paeth(l, u, ul)
			}
		}
		prev = out
		out += n
	}
	return data[:out], nil
}

func paeth(a, b, c int) byte {
	p := a + b - c
	pa, pb, pc := abs(p-a), abs(p-b), abs(p-c)
	if pa <= pb && pa <= pc {
		return byte(a)
	}
	if pb <= pc {
		return byte(b)
	}
	return byte(c)
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

func decodeTIFF(data []byte, p Params) ([]byte, error) {
	rb, err := p.rowBytes()
	if err != nil {
		return nil, err
	}
	for off := 0; off < len(data); off += rb {
		end := off + rb
		if end > len(data) {
			end = len(data)
		}
		row := data[off:end]
		switch p.BPC {
		case 8:
			for i := p.Colors; i < len(row); i++ {
				row[i] += row[i-p.Colors]
			}
		case 16:
			step := p.Colors * 2
			for i := step; i+1 < len(row); i += 2 {
				v := (uint16(row[i])<<8 | uint16(row[i+1])) + (uint16(row[i-step])<<8 | uint16(row[i-step+1]))
				row[i], row[i+1] = byte(v>>8), byte(v)
			}
		default:
			// 1, 2 and 4 bits: components are packed most significant first.
			bpc := uint(p.BPC)
			mask := byte(1<<bpc - 1)
			n := p.Colors * p.Columns
			if limit := len(row) * 8 / p.BPC; n > limit {
				n = limit
			}
			for c := p.Colors; c < n; c++ {
				a := getBits(row, c, bpc)
				b := getBits(row, c-p.Colors, bpc)
				putBits(row, c, bpc, (a+b)&mask)
			}
		}
	}
	return data, nil
}

func getBits(row []byte, idx int, bpc uint) byte {
	bit := uint(idx) * bpc
	return (row[bit/8] >> (8 - bpc - bit%8)) & (1<<bpc - 1)
}

func putBits(row []byte, idx int, bpc uint, v byte) {
	bit := uint(idx) * bpc
	shift := 8 - bpc - bit%8
	m := byte(1<<bpc-1) << shift
	row[bit/8] = row[bit/8]&^m | v<<shift
}
