// Package der reads and writes the ASN.1 encodings that signatures use: DER,
// and the BER forms real files contain (indefinite lengths, constructed
// strings). Reading is bounded: lengths are checked against the data before
// anything is sliced, nesting never exceeds MaxDepth, and no function
// recurses on the input's depth.
package der

import (
	"errors"
	"fmt"
	"math/big"
	"strconv"
	"strings"
	"time"
)

// MaxDepth is the deepest nesting of constructed elements the reader follows.
const MaxDepth = 32

// Universal tags used by the signature formats.
const (
	TagBoolean         = 1
	TagInteger         = 2
	TagBitString       = 3
	TagOctetString     = 4
	TagNull            = 5
	TagOID             = 6
	TagEnumerated      = 10
	TagUTF8String      = 12
	TagSequence        = 16
	TagSet             = 17
	TagPrintableString = 19
	TagUTCTime         = 23
	TagGeneralizedTime = 24
)

// Classes of a tag.
const (
	ClassUniversal   = 0
	ClassApplication = 1
	ClassContext     = 2
	ClassPrivate     = 3
)

// Errors returned by the reader.
var (
	ErrTruncated = errors.New("der: truncated element")
	ErrSyntax    = errors.New("der: malformed element")
	ErrDepth     = errors.New("der: nesting too deep")
	ErrTooMany   = errors.New("der: too many elements")
)

// Elem is one decoded TLV. Its slices alias the input.
type Elem struct {
	Class       int
	Tag         int
	Constructed bool
	// Indefinite is true when the element used the BER indefinite length.
	Indefinite bool
	// Full is the element's complete encoding: identifier, length, content and, for an indefinite length, the end-of-contents octets.
	Full []byte
	// Content is the value octets (without end-of-contents octets).
	Content []byte
}

// Is reports whether the element has the given class and tag.
func (e Elem) Is(class, tag int) bool { return e.Class == class && e.Tag == tag }

// IsUniversal reports whether the element has the universal class and the tag.
func (e Elem) IsUniversal(tag int) bool { return e.Class == ClassUniversal && e.Tag == tag }

// Parse reads one element from the front of b and returns it with the rest of b.
func Parse(b []byte) (Elem, []byte, error) {
	return parseAt(b, 0)
}

func parseAt(b []byte, depth int) (Elem, []byte, error) {
	var e Elem
	if len(b) < 2 {
		return e, b, ErrTruncated
	}
	id := b[0]
	e.Class = int(id >> 6)
	e.Constructed = id&0x20 != 0
	e.Tag = int(id & 0x1f)
	pos := 1
	if e.Tag == 0x1f {
		e.Tag = 0
		for {
			if pos >= len(b) {
				return e, b, ErrTruncated
			}
			c := b[pos]
			pos++
			if e.Tag > 1<<20 {
				return e, b, ErrSyntax
			}
			e.Tag = e.Tag<<7 | int(c&0x7f)
			if c&0x80 == 0 {
				break
			}
		}
	}
	if pos >= len(b) {
		return e, b, ErrTruncated
	}
	l := b[pos]
	pos++
	switch {
	case l < 0x80:
		n := int(l)
		if n > len(b)-pos {
			return e, b, ErrTruncated
		}
		e.Content = b[pos : pos+n : pos+n]
		e.Full = b[: pos+n : pos+n]
		return e, b[pos+n:], nil
	case l == 0x80:
		if !e.Constructed {
			return e, b, ErrSyntax
		}
		end, err := indefiniteEnd(b[pos:], depth)
		if err != nil {
			return e, b, err
		}
		// end is the length of the content including the end-of-contents octets.
		e.Indefinite = true
		e.Content = b[pos : pos+end-2 : pos+end-2]
		e.Full = b[: pos+end : pos+end]
		return e, b[pos+end:], nil
	default:
		k := int(l & 0x7f)
		if k > 4 || k > len(b)-pos {
			if k > 4 {
				return e, b, ErrSyntax
			}
			return e, b, ErrTruncated
		}
		n := 0
		for i := 0; i < k; i++ {
			n = n<<8 | int(b[pos+i])
		}
		pos += k
		if n < 0 || n > len(b)-pos {
			return e, b, ErrTruncated
		}
		e.Content = b[pos : pos+n : pos+n]
		e.Full = b[: pos+n : pos+n]
		return e, b[pos+n:], nil
	}
}

// indefiniteEnd returns the length of the content of an indefinite-length
// element starting at b, counting its end-of-contents octets. It walks the
// children with an explicit stack of open indefinite elements.
func indefiniteEnd(b []byte, depth int) (int, error) {
	pos := 0
	open := 1 // indefinite elements opened and not yet closed, the one we are inside included
	for open > 0 {
		if pos+2 > len(b) {
			return 0, ErrTruncated
		}
		if b[pos] == 0 && b[pos+1] == 0 {
			pos += 2
			open--
			continue
		}
		// Read the header of the next child without descending into definite ones.
		id := b[pos]
		constructed := id&0x20 != 0
		p := pos + 1
		if id&0x1f == 0x1f {
			for {
				if p >= len(b) {
					return 0, ErrTruncated
				}
				c := b[p]
				p++
				if c&0x80 == 0 {
					break
				}
			}
		}
		if p >= len(b) {
			return 0, ErrTruncated
		}
		l := b[p]
		p++
		switch {
		case l == 0x80:
			if !constructed {
				return 0, ErrSyntax
			}
			open++
			if open+depth > MaxDepth {
				return 0, ErrDepth
			}
			pos = p
		case l < 0x80:
			if int(l) > len(b)-p {
				return 0, ErrTruncated
			}
			pos = p + int(l)
		default:
			k := int(l & 0x7f)
			if k > 4 {
				return 0, ErrSyntax
			}
			if k > len(b)-p {
				return 0, ErrTruncated
			}
			n := 0
			for i := 0; i < k; i++ {
				n = n<<8 | int(b[p+i])
			}
			p += k
			if n < 0 || n > len(b)-p {
				return 0, ErrTruncated
			}
			pos = p + n
		}
	}
	return pos, nil
}

// Children returns the elements inside a constructed element's content. It
// refuses more than max children.
func Children(e Elem, max int) ([]Elem, error) {
	if !e.Constructed {
		return nil, ErrSyntax
	}
	return Sequence(e.Content, max)
}

// Sequence splits b into consecutive elements.
func Sequence(b []byte, max int) ([]Elem, error) {
	var out []Elem
	for len(b) > 0 {
		if len(out) >= max {
			return nil, ErrTooMany
		}
		c, rest, err := Parse(b)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
		b = rest
	}
	return out, nil
}

// OctetString returns the bytes of an OCTET STRING, joining the pieces of a
// constructed (BER) one. It refuses more than max bytes.
func OctetString(e Elem, max int) ([]byte, error) {
	if !e.IsUniversal(TagOctetString) {
		return nil, ErrSyntax
	}
	if !e.Constructed {
		if len(e.Content) > max {
			return nil, ErrTooMany
		}
		return e.Content, nil
	}
	var out []byte
	// Pieces are themselves octet strings, possibly constructed: walk with an explicit stack.
	stack := [][]byte{e.Content}
	for len(stack) > 0 {
		top := stack[len(stack)-1]
		if len(top) == 0 {
			stack = stack[:len(stack)-1]
			continue
		}
		c, rest, err := Parse(top)
		if err != nil {
			return nil, err
		}
		stack[len(stack)-1] = rest
		if !c.IsUniversal(TagOctetString) {
			return nil, ErrSyntax
		}
		if c.Constructed {
			if len(stack) >= MaxDepth {
				return nil, ErrDepth
			}
			stack = append(stack, c.Content)
			continue
		}
		if len(out)+len(c.Content) > max {
			return nil, ErrTooMany
		}
		out = append(out, c.Content...)
	}
	return out, nil
}

// Int returns the value of an INTEGER or ENUMERATED that fits an int64.
func Int(e Elem) (int64, error) {
	if (!e.IsUniversal(TagInteger) && !e.IsUniversal(TagEnumerated)) || len(e.Content) == 0 || len(e.Content) > 8 {
		return 0, ErrSyntax
	}
	var v int64
	if e.Content[0]&0x80 != 0 {
		v = -1
	}
	for _, c := range e.Content {
		v = v<<8 | int64(c)
	}
	return v, nil
}

// BigInt returns the value of an INTEGER.
func BigInt(e Elem) (*big.Int, error) {
	if !e.IsUniversal(TagInteger) || len(e.Content) == 0 {
		return nil, ErrSyntax
	}
	v := new(big.Int).SetBytes(e.Content)
	if e.Content[0]&0x80 != 0 {
		v.Sub(v, new(big.Int).Lsh(big.NewInt(1), uint(8*len(e.Content))))
	}
	return v, nil
}

// OID returns an OBJECT IDENTIFIER in dotted form.
func OID(e Elem) (string, error) {
	if !e.IsUniversal(TagOID) || len(e.Content) == 0 || len(e.Content) > 64 {
		return "", ErrSyntax
	}
	var sb strings.Builder
	var v uint64
	first := true
	for i, c := range e.Content {
		if v > 1<<56 {
			return "", ErrSyntax
		}
		v = v<<7 | uint64(c&0x7f)
		if c&0x80 != 0 {
			if i == len(e.Content)-1 {
				return "", ErrSyntax
			}
			continue
		}
		if first {
			first = false
			a := v / 40
			if a > 2 {
				a = 2
			}
			sb.WriteString(strconv.FormatUint(a, 10))
			sb.WriteByte('.')
			sb.WriteString(strconv.FormatUint(v-a*40, 10))
		} else {
			sb.WriteByte('.')
			sb.WriteString(strconv.FormatUint(v, 10))
		}
		v = 0
	}
	return sb.String(), nil
}

// Time returns the value of a UTCTime or GeneralizedTime in UTC.
func Time(e Elem) (time.Time, error) {
	s := string(e.Content)
	var layouts []string
	switch {
	case e.IsUniversal(TagUTCTime):
		layouts = []string{"060102150405Z", "0601021504Z", "060102150405Z0700", "0601021504Z0700"}
	case e.IsUniversal(TagGeneralizedTime):
		layouts = []string{"20060102150405Z", "20060102150405.999999999Z", "200601021504Z", "20060102150405Z0700"}
	default:
		return time.Time{}, ErrSyntax
	}
	for _, l := range layouts {
		if t, err := time.Parse(l, s); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("%w: time %q", ErrSyntax, s)
}

// Attribute is one entry of a SET OF Attribute (RFC 5652 5.3).
type Attribute struct {
	OID    string
	Values []Elem
}

// Attributes reads a SET OF Attribute from the content of the set, with at most max attributes.
func Attributes(content []byte, max int) ([]Attribute, error) {
	items, err := Sequence(content, max)
	if err != nil {
		return nil, err
	}
	out := make([]Attribute, 0, len(items))
	for _, it := range items {
		if !it.IsUniversal(TagSequence) {
			return nil, ErrSyntax
		}
		kids, err := Children(it, 2)
		if err != nil || len(kids) != 2 || !kids[1].IsUniversal(TagSet) {
			return nil, ErrSyntax
		}
		oid, err := OID(kids[0])
		if err != nil {
			return nil, err
		}
		vals, err := Children(kids[1], 64)
		if err != nil {
			return nil, err
		}
		out = append(out, Attribute{OID: oid, Values: vals})
	}
	return out, nil
}
