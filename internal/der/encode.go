package der

import (
	"math/big"
	"strconv"
	"strings"
	"time"
)

// The encoders below build DER. They are used by tests and by code that
// writes CMS structures; each returns a fresh slice.

// Encode returns an element with the given class, tag and content. A
// constructed element has bit 6 of the identifier set.
func Encode(class, tag int, constructed bool, content []byte) []byte {
	var id []byte
	first := byte(class << 6)
	if constructed {
		first |= 0x20
	}
	if tag < 0x1f {
		id = []byte{first | byte(tag)}
	} else {
		id = []byte{first | 0x1f}
		var tmp []byte
		for t := tag; ; t >>= 7 {
			tmp = append([]byte{byte(t & 0x7f)}, tmp...)
			if t < 0x80 {
				break
			}
		}
		for i := 0; i < len(tmp)-1; i++ {
			tmp[i] |= 0x80
		}
		id = append(id, tmp...)
	}
	out := append(id, lengthBytes(len(content))...)
	return append(out, content...)
}

func lengthBytes(n int) []byte {
	if n < 0x80 {
		return []byte{byte(n)}
	}
	var tmp []byte
	for v := n; v > 0; v >>= 8 {
		tmp = append([]byte{byte(v)}, tmp...)
	}
	return append([]byte{0x80 | byte(len(tmp))}, tmp...)
}

func concat(parts [][]byte) []byte {
	n := 0
	for _, p := range parts {
		n += len(p)
	}
	out := make([]byte, 0, n)
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

// NewSequence encodes a SEQUENCE of already-encoded parts.
func NewSequence(parts ...[]byte) []byte {
	return Encode(ClassUniversal, TagSequence, true, concat(parts))
}

// NewSet encodes a SET of already-encoded parts, in the order given. A DER
// SET OF must be sorted by the caller.
func NewSet(parts ...[]byte) []byte {
	return Encode(ClassUniversal, TagSet, true, concat(parts))
}

// NewOctetString encodes an OCTET STRING.
func NewOctetString(b []byte) []byte { return Encode(ClassUniversal, TagOctetString, false, b) }

// NewNull encodes NULL.
func NewNull() []byte { return []byte{0x05, 0x00} }

// NewInt encodes an INTEGER.
func NewInt(v int64) []byte { return NewBigInt(big.NewInt(v)) }

// NewBigInt encodes an INTEGER.
func NewBigInt(v *big.Int) []byte {
	var content []byte
	if v.Sign() >= 0 {
		content = v.Bytes()
		if len(content) == 0 || content[0]&0x80 != 0 {
			content = append([]byte{0}, content...)
		}
	} else {
		// Two's complement of a negative number: smallest length that holds it.
		n := (v.BitLen() + 8) / 8
		mod := new(big.Int).Lsh(big.NewInt(1), uint(8*n))
		t := new(big.Int).Add(mod, v)
		content = t.FillBytes(make([]byte, n))
	}
	return Encode(ClassUniversal, TagInteger, false, content)
}

// NewOID encodes an OBJECT IDENTIFIER from its dotted form. It panics on a malformed OID: callers pass constants.
func NewOID(dotted string) []byte {
	parts := strings.Split(dotted, ".")
	if len(parts) < 2 {
		panic("der: bad OID " + dotted)
	}
	nums := make([]uint64, len(parts))
	for i, p := range parts {
		v, err := strconv.ParseUint(p, 10, 63)
		if err != nil {
			panic("der: bad OID " + dotted)
		}
		nums[i] = v
	}
	content := appendBase128(nil, nums[0]*40+nums[1])
	for _, v := range nums[2:] {
		content = appendBase128(content, v)
	}
	return Encode(ClassUniversal, TagOID, false, content)
}

func appendBase128(b []byte, v uint64) []byte {
	var tmp [10]byte
	i := len(tmp)
	i--
	tmp[i] = byte(v & 0x7f)
	for v >>= 7; v > 0; v >>= 7 {
		i--
		tmp[i] = byte(v&0x7f) | 0x80
	}
	return append(b, tmp[i:]...)
}

// NewContext encodes a context-specific element, constructed or primitive.
func NewContext(tag int, constructed bool, content []byte) []byte {
	return Encode(ClassContext, tag, constructed, content)
}

// NewUTCTime encodes t as a UTCTime (years 1950 to 2049) or, outside that, a GeneralizedTime, as RFC 5280 4.1.2.5 says.
func NewUTCTime(t time.Time) []byte {
	t = t.UTC()
	if y := t.Year(); y >= 1950 && y < 2050 {
		return Encode(ClassUniversal, TagUTCTime, false, []byte(t.Format("060102150405Z")))
	}
	return Encode(ClassUniversal, TagGeneralizedTime, false, []byte(t.Format("20060102150405Z")))
}
