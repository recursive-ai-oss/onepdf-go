package filter

import "fmt"

// lzwDecode implements LZWDecode (7.4.4): variable-width codes of 9 to 12
// bits, most significant bit first, 256 clears the table and 257 ends the
// data. earlyChange (the /EarlyChange parameter, default 1) widens the codes
// one code early. Data cut off before the end code keeps what decoded; an
// unknown code stops the decode with ErrFormat.
func lzwDecode(data []byte, earlyChange int, lim Limits) ([]byte, error) {
	const (
		clearCode = 256
		eodCode   = 257
		maxCodes  = 4096
	)
	if earlyChange != 0 {
		earlyChange = 1
	}
	var prefix [maxCodes]uint16
	var suffix [maxCodes]byte
	var length [maxCodes]uint16
	for i := 0; i < 256; i++ {
		suffix[i] = byte(i)
		length[i] = 1
	}
	out := make([]byte, 0, len(data)*3)
	next := 258
	width := uint(9)
	prev := -1
	var acc uint32
	var nbits uint
	pos := 0
	for {
		for nbits < width {
			if pos >= len(data) {
				return out, nil
			}
			acc = acc<<8 | uint32(data[pos])
			pos++
			nbits += 8
		}
		code := int(acc>>(nbits-width)) & (1<<width - 1)
		nbits -= width
		switch {
		case code == clearCode:
			next, width, prev = 258, 9, -1
			continue
		case code == eodCode:
			return out, nil
		}
		var n int
		switch {
		case code < next && (code < 256 || code >= 258):
			n = int(length[code])
		case code == next && prev >= 0 && next < maxCodes:
			n = int(length[prev]) + 1
		default:
			return out, fmt.Errorf("%w: LZWDecode code %d with %d entries", ErrFormat, code, next)
		}
		if lim.MaxOutput > 0 && int64(len(out)+n) > lim.MaxOutput {
			return out, ErrLimit
		}
		if lim.MaxRatio > 0 && int64(len(out)) > lim.RatioFloor && int64(len(out)) > lim.MaxRatio*int64(pos) {
			return out, ErrLimit
		}
		start := len(out)
		out = append(out, make([]byte, n)...)
		// Write the string back to front: each entry is its prefix's string plus one byte.
		if code == next {
			out[start+n-1] = firstByte(prev, &prefix, &suffix, &length)
			fillString(out[start:start+n-1], prev, &prefix, &suffix, &length)
		} else {
			fillString(out[start:start+n], code, &prefix, &suffix, &length)
		}
		if prev >= 0 && next < maxCodes {
			prefix[next] = uint16(prev)
			suffix[next] = out[start]
			length[next] = length[prev] + 1
			next++
		}
		prev = code
		// The code width grows when the table is about to need it; earlyChange
		// makes that one entry sooner.
		switch {
		case next+earlyChange >= 2048:
			width = 12
		case next+earlyChange >= 1024:
			width = 11
		case next+earlyChange >= 512:
			width = 10
		default:
			width = 9
		}
	}
}

// fillString writes the string of code into dst, whose length is that string's length.
func fillString(dst []byte, code int, prefix *[4096]uint16, suffix *[4096]byte, length *[4096]uint16) {
	for i := len(dst) - 1; i >= 0; i-- {
		dst[i] = suffix[code]
		code = int(prefix[code])
	}
}

func firstByte(code int, prefix *[4096]uint16, suffix *[4096]byte, length *[4096]uint16) byte {
	for length[code] > 1 {
		code = int(prefix[code])
	}
	return suffix[code]
}
