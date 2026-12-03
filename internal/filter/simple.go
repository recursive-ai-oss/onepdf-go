package filter

import "fmt"

func isSpace(b byte) bool {
	// ISO 32000-2 7.2.3 white-space characters: NUL, HT, LF, FF, CR, SP.
	return b == 0 || b == 9 || b == 10 || b == 12 || b == 13 || b == 32
}

func hexVal(b byte) int {
	switch {
	case b >= '0' && b <= '9':
		return int(b - '0')
	case b >= 'a' && b <= 'f':
		return int(b-'a') + 10
	case b >= 'A' && b <= 'F':
		return int(b-'A') + 10
	}
	return -1
}

// asciiHexDecode implements ASCIIHexDecode (7.4.2): hex digits and white
// space up to '>', an odd digit count padded with a 0. Data after '>' is
// ignored; a missing '>' is tolerated. Any other character is damage.
func asciiHexDecode(data []byte, lim Limits) ([]byte, error) {
	out := make([]byte, 0, len(data)/2+1)
	hi := -1
	for _, b := range data {
		if isSpace(b) {
			continue
		}
		if b == '>' {
			break
		}
		v := hexVal(b)
		if v < 0 {
			return out, fmt.Errorf("%w: ASCIIHexDecode character %#x", ErrFormat, b)
		}
		if hi < 0 {
			hi = v
			continue
		}
		out = append(out, byte(hi<<4|v))
		hi = -1
	}
	if hi >= 0 {
		out = append(out, byte(hi<<4))
	}
	if lim.MaxOutput > 0 && int64(len(out)) > lim.MaxOutput {
		return out[:lim.MaxOutput], ErrLimit
	}
	return out, nil
}

// ascii85Decode implements ASCII85Decode (7.4.3): groups of five characters
// '!'..'u' make four bytes, 'z' stands for four zero bytes, "~>" ends the
// data (a missing end marker is tolerated) and a final group of 2 to 4
// characters makes one byte fewer than it has characters.
func ascii85Decode(data []byte, lim Limits) ([]byte, error) {
	out := make([]byte, 0, len(data)/5*4+4)
	var group [5]byte
	n := 0
	flush := func() error {
		// A partial group is padded with 'u' (84) before conversion.
		for i := n; i < 5; i++ {
			group[i] = 84
		}
		v := uint64(0)
		for _, c := range group {
			v = v*85 + uint64(c)
		}
		if v > 0xFFFFFFFF {
			return fmt.Errorf("%w: ASCII85Decode group overflows 32 bits", ErrFormat)
		}
		b := [4]byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)}
		if n == 5 {
			out = append(out, b[:]...)
		} else {
			out = append(out, b[:n-1]...)
		}
		return nil
	}
	for i := 0; i < len(data); i++ {
		c := data[i]
		switch {
		case isSpace(c):
			continue
		case c == '~':
			// "~>" ends the data; a lone '~' is treated the same way.
			goto done
		case c == 'z' && n == 0:
			out = append(out, 0, 0, 0, 0)
		case c >= '!' && c <= 'u':
			group[n] = c - '!'
			n++
			if n == 5 {
				if err := flush(); err != nil {
					return out, err
				}
				n = 0
			}
		default:
			return out, fmt.Errorf("%w: ASCII85Decode character %#x", ErrFormat, c)
		}
		if lim.MaxOutput > 0 && int64(len(out)) > lim.MaxOutput {
			return out[:lim.MaxOutput], ErrLimit
		}
	}
done:
	if n == 1 {
		return out, fmt.Errorf("%w: ASCII85Decode final group of one character", ErrFormat)
	}
	if n > 1 {
		if err := flush(); err != nil {
			return out, err
		}
	}
	if lim.MaxOutput > 0 && int64(len(out)) > lim.MaxOutput {
		return out[:lim.MaxOutput], ErrLimit
	}
	return out, nil
}

// runLengthDecode implements RunLengthDecode (7.4.5): a length byte 0..127
// copies the next length+1 bytes, 129..255 repeats the next byte 257-length
// times, 128 ends the data. A run cut short keeps the bytes that are there.
func runLengthDecode(data []byte, lim Limits) ([]byte, error) {
	out := make([]byte, 0, len(data)*2)
	for i := 0; i < len(data); {
		n := int(data[i])
		i++
		if n == 128 {
			break
		}
		var add int
		if n < 128 {
			add = n + 1
		} else {
			add = 257 - n
		}
		if lim.MaxOutput > 0 && int64(len(out)+add) > lim.MaxOutput {
			return out, ErrLimit
		}
		if n < 128 {
			end := i + add
			if end > len(data) {
				out = append(out, data[i:]...)
				return out, fmt.Errorf("%w: RunLengthDecode literal run cut short", ErrFormat)
			}
			out = append(out, data[i:end]...)
			i = end
		} else {
			if i >= len(data) {
				return out, fmt.Errorf("%w: RunLengthDecode repeat run has no byte", ErrFormat)
			}
			b := data[i]
			i++
			for k := 0; k < add; k++ {
				out = append(out, b)
			}
		}
		if lim.MaxRatio > 0 && int64(len(out)) > lim.RatioFloor && int64(len(out)) > lim.MaxRatio*int64(i) {
			return out, ErrLimit
		}
	}
	return out, nil
}
