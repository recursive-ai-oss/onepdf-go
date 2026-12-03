// Package inflate decompresses DEFLATE (RFC 1951) and zlib (RFC 1950) data.
//
// It is written for hostile input: output is bounded by a byte limit and an
// expansion-ratio limit checked while decoding, and a damaged or truncated
// stream returns the bytes decoded so far together with an error, because PDF
// readers keep what they can.
package inflate

import (
	"errors"
	"hash/adler32"
)

// Errors returned by Decode. A returned error never discards the output
// produced before the problem was found.
var (
	// ErrCorrupt means the data is not valid DEFLATE.
	ErrCorrupt = errors.New("inflate: corrupt data")
	// ErrTruncated means the input ended before the final block did.
	ErrTruncated = errors.New("inflate: truncated data")
	// ErrLimit means decoding stopped at the output or expansion-ratio limit.
	ErrLimit = errors.New("inflate: output limit exceeded")
	// ErrDictionary means a zlib header asks for a preset dictionary, which PDF does not use.
	ErrDictionary = errors.New("inflate: preset dictionary not supported")
)

// Options bound a decode. The zero value means no limit.
type Options struct {
	// MaxOutput is the most bytes to produce; 0 means no limit.
	MaxOutput int64
	// MaxRatio is the largest output-to-input ratio allowed once RatioFloor bytes are out; 0 means none.
	MaxRatio int64
	// RatioFloor is the output size below which MaxRatio is not applied.
	RatioFloor int64
	// Raw says the data is bare DEFLATE with no zlib header or checksum.
	Raw bool
}

// Result describes a finished decode.
type Result struct {
	// Consumed is the number of input bytes the DEFLATE data (and header) used.
	Consumed int
	// ChecksumOK is true when a zlib Adler-32 trailer was present and matched.
	ChecksumOK bool
	// HeaderOK is true when the data started with a valid zlib header (not Raw).
	HeaderOK bool
}

const (
	litPrimary  = 10
	distPrimary = 8
	linkFlag    = 0x10
)

type huff struct {
	tab   []uint32
	pbits uint
}

var (
	lenBase   = [29]uint16{3, 4, 5, 6, 7, 8, 9, 10, 11, 13, 15, 17, 19, 23, 27, 31, 35, 43, 51, 59, 67, 83, 99, 115, 131, 163, 195, 227, 258}
	lenExtra  = [29]uint8{0, 0, 0, 0, 0, 0, 0, 0, 1, 1, 1, 1, 2, 2, 2, 2, 3, 3, 3, 3, 4, 4, 4, 4, 5, 5, 5, 5, 0}
	distBase  = [30]uint16{1, 2, 3, 4, 5, 7, 9, 13, 17, 25, 33, 49, 65, 97, 129, 193, 257, 385, 513, 769, 1025, 1537, 2049, 3073, 4097, 6145, 8193, 12289, 16385, 24577}
	distExtra = [30]uint8{0, 0, 0, 0, 1, 1, 2, 2, 3, 3, 4, 4, 5, 5, 6, 6, 7, 7, 8, 8, 9, 9, 10, 10, 11, 11, 12, 12, 13, 13}
	clOrder   = [19]uint8{16, 17, 18, 0, 8, 7, 9, 6, 10, 5, 11, 4, 12, 3, 13, 2, 14, 1, 15}
)

func reverse(code uint32, n uint) uint32 {
	var r uint32
	for i := uint(0); i < n; i++ {
		r = r<<1 | code&1
		code >>= 1
	}
	return r
}

// build fills h from code lengths. Over-subscribed sets are an error;
// incomplete sets are allowed (a block may use a single distance code), and
// the unused slots stay zero so that decoding them reports corruption.
func (h *huff) build(lens []uint8, pbits uint) error {
	var count [16]int
	for _, l := range lens {
		count[l]++
	}
	count[0] = 0
	left := 1
	for l := 1; l <= 15; l++ {
		left <<= 1
		left -= count[l]
		if left < 0 {
			return ErrCorrupt
		}
	}
	var next [16]uint32
	code := uint32(0)
	for l := 1; l <= 15; l++ {
		code = (code + uint32(count[l-1])) << 1
		next[l] = code
	}
	h.pbits = pbits
	psize := 1 << pbits
	if cap(h.tab) < psize {
		h.tab = make([]uint32, psize, psize+256)
	}
	h.tab = h.tab[:psize]
	for i := range h.tab {
		h.tab[i] = 0
	}
	mask := uint32(psize - 1)
	// Pass 1: how wide must each overflow sub-table be?
	var subBits [1 << litPrimary]uint8
	nx := next
	for _, l := range lens {
		if l == 0 {
			continue
		}
		c := nx[l]
		nx[l]++
		if uint(l) > pbits {
			p := reverse(c, uint(l)) & mask
			if w := uint8(uint(l) - pbits); w > subBits[p] {
				subBits[p] = w
			}
		}
	}
	for p := 0; p < psize; p++ {
		if w := subBits[p]; w > 0 {
			base := len(h.tab)
			h.tab = append(h.tab, make([]uint32, 1<<w)...)
			h.tab[p] = uint32(base)<<8 | linkFlag | uint32(w)
		}
	}
	// Pass 2: fill.
	nx = next
	for sym, l := range lens {
		if l == 0 {
			continue
		}
		c := nx[l]
		nx[l]++
		rev := reverse(c, uint(l))
		if uint(l) <= pbits {
			e := uint32(sym)<<8 | uint32(l)
			for i := rev; i < uint32(psize); i += 1 << l {
				h.tab[i] = e
			}
		} else {
			link := h.tab[rev&mask]
			base := link >> 8
			w := link & 0xF
			e := uint32(sym)<<8 | uint32(uint(l)-pbits)
			for i := rev >> pbits; i < 1<<w; i += 1 << (uint(l) - pbits) {
				h.tab[base+i] = e
			}
		}
	}
	return nil
}

var fixedLit, fixedDist huff

func init() {
	var l [288]uint8
	for i := range l {
		switch {
		case i < 144:
			l[i] = 8
		case i < 256:
			l[i] = 9
		case i < 280:
			l[i] = 7
		default:
			l[i] = 8
		}
	}
	// The fixed tables are valid by construction.
	_ = fixedLit.build(l[:], litPrimary)
	var d [30]uint8
	for i := range d {
		d[i] = 5
	}
	_ = fixedDist.build(d[:], distPrimary)
}

type decoder struct {
	src  []byte
	pos  int
	bb   uint64
	nb   uint
	over int // zero bytes supplied past the end of src
	out  []byte
	opt  Options
	lit  *huff
	dist *huff
	dl   huff // storage for dynamic tables, reused across blocks
	dd   huff
}

func (d *decoder) refill() {
	for d.nb <= 56 {
		if d.pos < len(d.src) {
			d.bb |= uint64(d.src[d.pos]) << d.nb
			d.pos++
		} else {
			d.over++
		}
		d.nb += 8
	}
}

// truncated reports whether bits were consumed that the input never held.
func (d *decoder) truncated() bool {
	return d.over*8 > int(d.nb)
}

func (d *decoder) bits(n uint) uint32 {
	if d.nb < n {
		d.refill()
	}
	v := uint32(d.bb & (1<<n - 1))
	d.bb >>= n
	d.nb -= n
	return v
}

func (d *decoder) limitOK(extra int) bool {
	n := int64(len(d.out)) + int64(extra)
	if d.opt.MaxOutput > 0 && n > d.opt.MaxOutput {
		return false
	}
	if d.opt.MaxRatio > 0 && n > d.opt.RatioFloor {
		in := int64(d.pos) - int64(d.nb/8)
		if in < 1 {
			in = 1
		}
		if n > in*d.opt.MaxRatio {
			return false
		}
	}
	return true
}

func (d *decoder) symbol(h *huff) (int, bool) {
	if d.nb < 32 {
		d.refill()
	}
	e := h.tab[uint32(d.bb)&(1<<h.pbits-1)]
	n := uint(e & 0xF)
	if e&linkFlag != 0 {
		e2 := h.tab[e>>8+uint32(d.bb>>h.pbits)&(1<<n-1)]
		m := uint(e2 & 0xF)
		if m == 0 {
			return 0, false
		}
		d.bb >>= h.pbits + m
		d.nb -= h.pbits + m
		return int(e2 >> 8), true
	}
	if n == 0 {
		return 0, false
	}
	d.bb >>= n
	d.nb -= n
	return int(e >> 8), true
}

func (d *decoder) block() error {
	for {
		sym, ok := d.symbol(d.lit)
		if !ok {
			return d.fail()
		}
		if sym < 256 {
			if len(d.out)&0xFFF == 0 && !d.limitOK(1) {
				return ErrLimit
			}
			d.out = append(d.out, byte(sym))
			continue
		}
		if sym == 256 {
			if d.truncated() {
				return ErrTruncated
			}
			return nil
		}
		sym -= 257
		if sym >= 29 {
			return ErrCorrupt
		}
		length := int(lenBase[sym]) + int(d.bits(uint(lenExtra[sym])))
		ds, ok := d.symbol(d.dist)
		if !ok {
			return d.fail()
		}
		if ds >= 30 {
			return ErrCorrupt
		}
		dist := int(distBase[ds]) + int(d.bits(uint(distExtra[ds])))
		if d.truncated() {
			return ErrTruncated
		}
		if dist > len(d.out) {
			return ErrCorrupt
		}
		if !d.limitOK(length) {
			return ErrLimit
		}
		n := len(d.out)
		if cap(d.out)-n < length {
			d.grow(length)
		}
		d.out = d.out[:n+length]
		o := d.out
		if dist >= length {
			copy(o[n:n+length], o[n-dist:])
		} else {
			// Overlapping copy: the pattern repeats.
			for i := 0; i < length; i++ {
				o[n+i] = o[n+i-dist]
			}
		}
	}
}

// fail picks the error for an undecodable symbol: running out of input is
// truncation, anything else is corruption.
func (d *decoder) fail() error {
	if d.truncated() {
		return ErrTruncated
	}
	return ErrCorrupt
}

func (d *decoder) grow(n int) {
	// Double while small; past 16 MiB grow by a quarter, so a large stream
	// does not need old and new buffers of nearly twice its size at once.
	c := cap(d.out)*2 + n
	if cap(d.out) > 16<<20 {
		c = cap(d.out) + cap(d.out)/4 + n
	}
	if c < 4096 {
		c = 4096
	}
	nb := make([]byte, len(d.out), c)
	copy(nb, d.out)
	d.out = nb
}

func (d *decoder) stored() error {
	// Discard the bits up to the next byte boundary, then return whole bytes
	// held in the bit buffer to the input.
	d.bb >>= d.nb & 7
	d.nb -= d.nb & 7
	var hdr [4]byte
	for i := range hdr {
		hdr[i] = byte(d.bits(8))
	}
	if d.truncated() {
		return ErrTruncated
	}
	n := int(hdr[0]) | int(hdr[1])<<8
	nn := int(hdr[2]) | int(hdr[3])<<8
	if n != ^nn&0xFFFF {
		return ErrCorrupt
	}
	// Whole bytes still in the bit buffer come first; the buffer may end in
	// zero bytes supplied past the end of the input, which are not data.
	real := int(d.nb/8) - d.over
	for n > 0 && real > 0 {
		if !d.limitOK(1) {
			return ErrLimit
		}
		d.out = append(d.out, byte(d.bits(8)))
		n--
		real--
	}
	if n == 0 {
		return nil
	}
	if d.nb > 0 {
		return ErrTruncated
	}
	take := len(d.src) - d.pos
	if take > n {
		take = n
	}
	if !d.limitOK(take) {
		return ErrLimit
	}
	d.out = append(d.out, d.src[d.pos:d.pos+take]...)
	d.pos += take
	if take < n {
		return ErrTruncated
	}
	return nil
}

func (d *decoder) dynamic() error {
	hlit := int(d.bits(5)) + 257
	hdist := int(d.bits(5)) + 1
	hclen := int(d.bits(4)) + 4
	if hlit > 286 || hdist > 30 {
		return ErrCorrupt
	}
	var cl [19]uint8
	for i := 0; i < hclen; i++ {
		cl[clOrder[i]] = uint8(d.bits(3))
	}
	if d.truncated() {
		return ErrTruncated
	}
	var ch huff
	if err := ch.build(cl[:], 7); err != nil {
		return err
	}
	var lens [286 + 30]uint8
	n := 0
	total := hlit + hdist
	for n < total {
		sym, ok := d.symbol(&ch)
		if !ok {
			return d.fail()
		}
		switch {
		case sym < 16:
			lens[n] = uint8(sym)
			n++
		default:
			var rep int
			var val uint8
			switch sym {
			case 16:
				if n == 0 {
					return ErrCorrupt
				}
				val = lens[n-1]
				rep = 3 + int(d.bits(2))
			case 17:
				rep = 3 + int(d.bits(3))
			default:
				rep = 11 + int(d.bits(7))
			}
			if n+rep > total {
				return ErrCorrupt
			}
			for ; rep > 0; rep-- {
				lens[n] = val
				n++
			}
		}
		if d.truncated() {
			return ErrTruncated
		}
	}
	if lens[256] == 0 {
		return ErrCorrupt
	}
	if err := d.dl.build(lens[:hlit], litPrimary); err != nil {
		return err
	}
	return d.dd.build(lens[hlit:total], distPrimary)
}

// DecodeRaw decompresses bare DEFLATE data. See Decode for the error contract.
func DecodeRaw(src []byte, opt Options) ([]byte, int, error) {
	opt.Raw = true
	out, r, err := Decode(src, opt)
	return out, r.Consumed, err
}

// Decode decompresses a zlib stream, or bare DEFLATE when opt.Raw is set. A
// zlib header that does not check out is treated as the start of bare DEFLATE
// data, because some writers omit it. The Adler-32 trailer is verified when
// there is room for it, but a missing or wrong one is not an error: see
// Result.ChecksumOK.
//
// On error the bytes decoded so far are returned with the error.
func Decode(src []byte, opt Options) ([]byte, Result, error) {
	var res Result
	start := 0
	if !opt.Raw && len(src) >= 2 {
		cmf, flg := src[0], src[1]
		// RFC 1950 2.2: CM is 8, CINFO at most 7, and the header is a multiple of 31.
		if cmf&0x0F == 8 && cmf>>4 <= 7 && (uint(cmf)<<8|uint(flg))%31 == 0 {
			if flg&0x20 != 0 {
				return nil, res, ErrDictionary
			}
			start = 2
			res.HeaderOK = true
		}
	}
	d := &decoder{src: src, pos: start, opt: opt}
	est := len(src) * 3
	if opt.MaxOutput > 0 && int64(est) > opt.MaxOutput {
		est = int(opt.MaxOutput)
	}
	if est > 1<<26 {
		est = 1 << 26
	}
	d.out = make([]byte, 0, est)
	var err error
	for err == nil {
		hdr := d.bits(3)
		if d.truncated() {
			err = ErrTruncated
			break
		}
		final := hdr&1 == 1
		switch hdr >> 1 {
		case 0:
			err = d.stored()
		case 1:
			d.lit, d.dist = &fixedLit, &fixedDist
			err = d.block()
		case 2:
			// Dynamic tables go into the decoder's own storage, never the shared fixed tables.
			d.lit, d.dist = &d.dl, &d.dd
			if err = d.dynamic(); err == nil {
				err = d.block()
			}
		default:
			err = ErrCorrupt
		}
		if err == nil && final {
			break
		}
	}
	// Whole bytes still in the bit buffer were never used.
	rem := int(d.nb) - d.over*8
	if rem < 0 {
		rem = 0
	}
	used := d.pos - rem/8
	res.Consumed = used
	if err == nil && res.HeaderOK && len(src)-used >= 4 {
		sum := uint32(src[used])<<24 | uint32(src[used+1])<<16 | uint32(src[used+2])<<8 | uint32(src[used+3])
		res.ChecksumOK = sum == adler32.Checksum(d.out)
		res.Consumed = used + 4
	}
	return d.out, res, err
}
