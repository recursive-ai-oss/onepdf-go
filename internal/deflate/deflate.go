// Package deflate compresses data as DEFLATE (RFC 1951) inside the zlib
// wrapper (RFC 1950) that PDF's FlateDecode filter expects.
//
// The encoder is deterministic: the same input always gives the same bytes. It
// finds matches with a hash chain of bounded depth and lazy matching, then
// picks per block the smallest of stored, fixed-code and dynamic-code forms.
package deflate

import (
	"encoding/binary"
	"hash/adler32"
	"math/bits"
	"sort"
	"sync"
)

// params are the match search's limits.
type params struct {
	chain  int // hash-chain candidates examined per position
	good   int // a match this long ends the search
	lazy   int // below this length, the next position is searched for a longer match
	insert int // a match longer than this adds only its first position to the hash chains
}

var (
	// defaultParams are the limits of Zlib: a close-to-best result for any data.
	defaultParams = params{chain: 48, good: 128, lazy: 128, insert: 1 << 30}
	// fastParams trade some size for speed. On the page content the writer compresses they run
	// two to four times faster: the same size on tables, up to a sixth larger on running text.
	fastParams = params{chain: 8, good: 32, lazy: 8, insert: 16}
)

const (
	windowSize   = 1 << 15
	minMatch     = 3
	maxMatch     = 258
	hashBits     = 15
	maxBlockToks = 1 << 15
)

var (
	lengthBase  [29]uint16
	lengthExtra = [29]uint8{0, 0, 0, 0, 0, 0, 0, 0, 1, 1, 1, 1, 2, 2, 2, 2, 3, 3, 3, 3, 4, 4, 4, 4, 5, 5, 5, 5, 0}
	distBase    [30]uint16
	distExtra   = [30]uint8{0, 0, 0, 0, 1, 1, 2, 2, 3, 3, 4, 4, 5, 5, 6, 6, 7, 7, 8, 8, 9, 9, 10, 10, 11, 11, 12, 12, 13, 13}
	// lengthCode maps a match length minus 3 to its length code index.
	lengthCode [maxMatch - minMatch + 1]uint8
	// codeOrder is the order in which code-length code lengths are sent (RFC 1951 3.2.7).
	codeOrder = [19]uint8{16, 17, 18, 0, 8, 7, 9, 6, 10, 5, 11, 4, 12, 3, 13, 2, 14, 1, 15}

	distLow  [256]uint8
	distHigh [256]uint8

	fixedLit  [288]uint8
	fixedDist [30]uint8
)

func init() {
	n := uint16(3)
	for i := 0; i < 29; i++ {
		lengthBase[i] = n
		n += 1 << lengthExtra[i]
	}
	lengthBase[28] = 258
	for l := 3; l <= maxMatch; l++ {
		c := 28
		for c > 0 && int(lengthBase[c]) > l {
			c--
		}
		if l == 258 {
			c = 28
		} else if c == 28 {
			c = 27
		}
		lengthCode[l-minMatch] = uint8(c)
	}
	d := uint16(1)
	for i := 0; i < 30; i++ {
		distBase[i] = d
		d += 1 << distExtra[i]
	}
	for i := 0; i < 256; i++ {
		distLow[i] = uint8(searchDist(i + 1))
		distHigh[i] = uint8(searchDist(i<<7 + 1))
	}
	for i := range fixedLit {
		switch {
		case i < 144:
			fixedLit[i] = 8
		case i < 256:
			fixedLit[i] = 9
		case i < 280:
			fixedLit[i] = 7
		default:
			fixedLit[i] = 8
		}
	}
	for i := range fixedDist {
		fixedDist[i] = 5
	}
}

// searchDist finds a distance's code by binary search over distBase; it builds the tables.
func searchDist(dist int) int {
	lo, hi := 0, 29
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if int(distBase[mid]) <= dist {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return lo
}

// distCode is the distance code for a distance of 1 to 32768. Distances up to 256 index a
// table directly; longer ones index it by dist>>7, where each code's range starts on a
// multiple of 128 (RFC 1951 3.2.5).
func distCode(dist int) int {
	if dist <= 256 {
		return int(distLow[dist-1])
	}
	return int(distHigh[(dist-1)>>7])
}

// token is a literal (match bit clear, value in the low byte) or a match
// (bit 31 set, length in bits 16..24, distance in the low 16 bits).
type token uint32

const matchBit = 1 << 31

type bitWriter struct {
	out  []byte
	acc  uint64
	nacc uint
}

func (w *bitWriter) bits(v uint32, n uint) {
	w.acc |= uint64(v) << w.nacc
	w.nacc += n
	for w.nacc >= 8 {
		w.out = append(w.out, byte(w.acc))
		w.acc >>= 8
		w.nacc -= 8
	}
}

func (w *bitWriter) flush() {
	if w.nacc > 0 {
		w.out = append(w.out, byte(w.acc))
		w.acc, w.nacc = 0, 0
	}
}

// state is the encoder's reusable working memory. The hash table is never
// cleared between streams: positions are stored offset by base, which grows
// past every earlier stream, so an old entry reads as empty.
type state struct {
	head [1 << hashBits]int32
	// prev is a ring over the window: slot i&(windowSize-1) chains position i
	// to the previous position with the same hash.
	prev [windowSize]int32
	base int32
	toks []token
	out  []byte
}

var statePool = sync.Pool{New: func() any { return new(state) }}

// Zlib returns src compressed as a zlib stream. The result for empty input is a valid empty stream.
// It is safe for concurrent use; encoder memory is pooled between calls.
func Zlib(src []byte) []byte { return zlibWith(src, defaultParams) }

// ZlibFast is Zlib with a shorter search for repeats: two to four times faster on repetitive
// text such as page content, and up to a sixth larger on running text. It is safe for
// concurrent use and deterministic.
func ZlibFast(src []byte) []byte { return zlibWith(src, fastParams) }

func zlibWith(src []byte, pr params) []byte {
	st := statePool.Get().(*state)
	w := &bitWriter{out: st.out[:0]}
	w.out = append(w.out, 0x78, 0x9c)
	e := &encoder{w: w, src: src, st: st, toks: st.toks[:0], pr: pr}
	e.run()
	w.flush()
	sum := adler32.Checksum(src)
	w.out = append(w.out, byte(sum>>24), byte(sum>>16), byte(sum>>8), byte(sum))
	res := append([]byte(nil), w.out...)
	// Keep the working buffers unless a huge input made them too big to hold on to.
	if cap(w.out) <= 1<<20 {
		st.out = w.out[:0]
	} else {
		st.out = nil
	}
	if cap(e.toks) <= 1<<17 {
		st.toks = e.toks[:0]
	} else {
		st.toks = nil
	}
	statePool.Put(st)
	return res
}

type encoder struct {
	w    *bitWriter
	src  []byte
	toks []token
	st   *state
	// start is where the current block's input begins.
	start int
	// open leaves the last block unfinished, for a chunk that is followed by others.
	open bool
	// pr limits the match search; the zero value is not usable.
	pr params
	// literals codes every byte as itself, with no search for matches.
	literals bool
}

func hash3(b []byte) uint32 {
	return ((uint32(b[0])<<16 | uint32(b[1])<<8 | uint32(b[2])) * 0x9E3779B1) >> (32 - hashBits)
}

// matchLen is how many bytes from src[c:] and src[i:] agree, up to limit; it
// compares eight bytes at a time.
func matchLen(src []byte, c, i, limit int) int {
	l := 0
	for l+8 <= limit {
		x := binary.LittleEndian.Uint64(src[c+l:]) ^ binary.LittleEndian.Uint64(src[i+l:])
		if x != 0 {
			return l + bits.TrailingZeros64(x)>>3
		}
		l += 8
	}
	for l < limit && src[c+l] == src[i+l] {
		l++
	}
	return l
}

func (e *encoder) run() {
	src := e.src
	n := len(src)
	if n == 0 {
		e.flushBlock(0, !e.open)
		return
	}
	st := e.st
	head, prev := &st.head, &st.prev
	pr := e.pr
	// Entries are base+position+1; anything at or below base is from an
	// earlier stream (or empty).
	if int64(st.base)+int64(n)+1 > 1<<31-1 {
		*head = [1 << hashBits]int32{}
		st.base = 0
	}
	base := st.base
	st.base += int32(n) + 1
	insert := func(i int) {
		if i+minMatch <= n {
			h := hash3(src[i:])
			prev[i&(windowSize-1)] = head[h]
			head[h] = base + int32(i) + 1
		}
	}
	find := func(i int) (length, dist int) {
		if i+minMatch > n {
			return 0, 0
		}
		limit := n - i
		if limit > maxMatch {
			limit = maxMatch
		}
		cand := head[hash3(src[i:])]
		best := minMatch - 1
		for chain := 0; cand > base && chain < pr.chain; chain++ {
			c := int(cand - base - 1)
			d := i - c
			if d > windowSize {
				break
			}
			if src[c+best] == src[i+best] {
				l := matchLen(src, c, i, limit)
				if l > best {
					best, dist = l, d
					if l >= pr.good || l == limit {
						break
					}
				}
			}
			cand = prev[c&(windowSize-1)]
		}
		if best < minMatch {
			return 0, 0
		}
		return best, dist
	}
	i := 0
	e.start = 0
	if e.literals {
		for i < n {
			e.toks = append(e.toks, token(src[i]))
			i++
			if len(e.toks) >= maxBlockToks && i < n {
				e.flushBlock(i, false)
			}
		}
		e.flushBlock(n, !e.open)
		return
	}
	for i < n {
		l, d := find(i)
		if l >= minMatch {
			// Lazy matching: a longer match one byte on beats this one.
			insert(i)
			if l < pr.lazy && i+1 < n {
				l2, d2 := find(i + 1)
				if l2 > l {
					e.toks = append(e.toks, token(src[i]))
					i++
					insert(i)
					l, d = l2, d2
				}
			}
			e.toks = append(e.toks, matchBit|token(l)<<16|token(d))
			if l <= pr.insert {
				for k := 1; k < l; k++ {
					insert(i + k)
				}
			}
			i += l
		} else {
			insert(i)
			e.toks = append(e.toks, token(src[i]))
			i++
		}
		if len(e.toks) >= maxBlockToks && i < n {
			e.flushBlock(i, false)
		}
	}
	e.flushBlock(n, !e.open)
}

// flushBlock writes the buffered tokens, which cover src[e.start:end], as one block.
func (e *encoder) flushBlock(end int, final bool) {
	var litFreq [286]int
	var distFreq [30]int
	for _, t := range e.toks {
		if t&matchBit == 0 {
			litFreq[t&0xff]++
			continue
		}
		l := int(t>>16) & 0x1ff
		litFreq[257+int(lengthCode[l-minMatch])]++
		distFreq[distCode(int(t&0xffff))]++
	}
	litFreq[256] = 1
	litLens := huffLengths(litFreq[:], 15)
	distLens := huffLengths(distFreq[:], 15)
	// A block with no matches still needs one distance code length of 1 or 0 entries; zeros are legal.
	hlit, hdist := 286, 30
	for hlit > 257 && litLens[hlit-1] == 0 {
		hlit--
	}
	for hdist > 1 && distLens[hdist-1] == 0 {
		hdist--
	}
	seq := rleLengths(append(append([]uint8(nil), litLens[:hlit]...), distLens[:hdist]...))
	var clFreq [19]int
	for _, s := range seq {
		clFreq[s.sym]++
	}
	clLens := huffLengths(clFreq[:], 7)
	hclen := 19
	for hclen > 4 && clLens[codeOrder[hclen-1]] == 0 {
		hclen--
	}
	dynBits := 14 + 3*hclen
	for _, s := range seq {
		dynBits += int(clLens[s.sym]) + int(s.extraBits)
	}
	dynBits += e.bodyBits(litLens, distLens, litFreq[:], distFreq[:])
	fixBits := e.bodyBits(fixedLit[:], fixedDist[:], litFreq[:], distFreq[:])
	rawLen := end - e.start
	storedBits := ((rawLen+65534)/65535)*40 + rawLen*8
	if rawLen == 0 {
		storedBits = 1 << 30
	}
	w := e.w
	fin := uint32(0)
	if final {
		fin = 1
	}
	switch {
	case storedBits <= dynBits+3 && storedBits <= fixBits+3 && rawLen > 0:
		pos := e.start
		for {
			chunk := end - pos
			if chunk > 65535 {
				chunk = 65535
			}
			last := pos+chunk == end
			f := uint32(0)
			if final && last {
				f = 1
			}
			w.bits(f, 1)
			w.bits(0, 2)
			w.flush()
			w.out = append(w.out, byte(chunk), byte(chunk>>8), byte(^chunk), byte(^chunk>>8))
			w.out = append(w.out, e.src[pos:pos+chunk]...)
			pos += chunk
			if last {
				break
			}
		}
	case fixBits <= dynBits:
		w.bits(fin, 1)
		w.bits(1, 2)
		e.writeBody(codesFor(fixedLit[:]), codesFor(fixedDist[:]))
	default:
		w.bits(fin, 1)
		w.bits(2, 2)
		w.bits(uint32(hlit-257), 5)
		w.bits(uint32(hdist-1), 5)
		w.bits(uint32(hclen-4), 4)
		for i := 0; i < hclen; i++ {
			w.bits(uint32(clLens[codeOrder[i]]), 3)
		}
		clCodes := codesFor(clLens)
		for _, s := range seq {
			w.bits(uint32(clCodes[s.sym].bits), uint(clCodes[s.sym].n))
			if s.extraBits > 0 {
				w.bits(uint32(s.extra), uint(s.extraBits))
			}
		}
		e.writeBody(codesFor(litLens), codesFor(distLens))
	}
	e.toks = e.toks[:0]
	e.start = end
}

func (e *encoder) bodyBits(litLens, distLens []uint8, litFreq, distFreq []int) int {
	bits := 0
	for s, f := range litFreq {
		if f == 0 {
			continue
		}
		bits += f * int(litLens[s])
		if s >= 257 {
			bits += f * int(lengthExtra[s-257])
		}
	}
	for s, f := range distFreq {
		if f != 0 {
			bits += f * (int(distLens[s]) + int(distExtra[s]))
		}
	}
	return bits
}

func (e *encoder) writeBody(lit, dist []code) {
	w := e.w
	for _, t := range e.toks {
		if t&matchBit == 0 {
			c := lit[t&0xff]
			w.bits(uint32(c.bits), uint(c.n))
			continue
		}
		l := int(t>>16) & 0x1ff
		lc := int(lengthCode[l-minMatch])
		c := lit[257+lc]
		w.bits(uint32(c.bits), uint(c.n))
		if x := lengthExtra[lc]; x > 0 {
			w.bits(uint32(l-int(lengthBase[lc])), uint(x))
		}
		d := int(t & 0xffff)
		dc := distCode(d)
		c = dist[dc]
		w.bits(uint32(c.bits), uint(c.n))
		if x := distExtra[dc]; x > 0 {
			w.bits(uint32(d-int(distBase[dc])), uint(x))
		}
	}
	c := lit[256]
	w.bits(uint32(c.bits), uint(c.n))
}

type lenSym struct {
	sym       uint8
	extra     uint8
	extraBits uint8
}

// rleLengths run-length codes a sequence of code lengths (RFC 1951 3.2.7).
func rleLengths(lens []uint8) []lenSym {
	var out []lenSym
	for i := 0; i < len(lens); {
		v := lens[i]
		j := i
		for j < len(lens) && lens[j] == v {
			j++
		}
		run := j - i
		i = j
		if v == 0 {
			for run >= 11 {
				c := run
				if c > 138 {
					c = 138
				}
				out = append(out, lenSym{18, uint8(c - 11), 7})
				run -= c
			}
			if run >= 3 {
				out = append(out, lenSym{17, uint8(run - 3), 3})
				run = 0
			}
			for ; run > 0; run-- {
				out = append(out, lenSym{0, 0, 0})
			}
			continue
		}
		out = append(out, lenSym{v, 0, 0})
		run--
		for run >= 3 {
			c := run
			if c > 6 {
				c = 6
			}
			out = append(out, lenSym{16, uint8(c - 3), 2})
			run -= c
		}
		for ; run > 0; run-- {
			out = append(out, lenSym{v, 0, 0})
		}
	}
	return out
}

// huffLengths returns code lengths no longer than limit for the given
// frequencies. Symbols with frequency 0 get length 0. When the optimal tree is
// too deep the frequencies are flattened and the tree rebuilt, which is
// deterministic and always ends.
func huffLengths(freq []int, limit int) []uint8 {
	f := append([]int(nil), freq...)
	for {
		lens, depth := buildLengths(f)
		if depth <= limit {
			return lens
		}
		for i, v := range f {
			if v > 0 {
				f[i] = (v + 1) / 2
			}
		}
	}
}

func buildLengths(freq []int) ([]uint8, int) {
	lens := make([]uint8, len(freq))
	type node struct {
		w           int32 // block frequencies are far below 1<<31
		left, right int32 // child indexes, or -1 for a leaf
		sym         int32
	}
	used := 0
	for _, f := range freq {
		if f > 0 {
			used++
		}
	}
	// A tree over used leaves has 2*used-1 nodes: size everything up front.
	nodes := make([]node, 0, 2*used)
	live := make([]int, 0, used)
	for s, f := range freq {
		if f > 0 {
			nodes = append(nodes, node{int32(f), -1, -1, int32(s)})
			live = append(live, len(nodes)-1)
		}
	}
	switch len(live) {
	case 0:
		return lens, 0
	case 1:
		lens[nodes[live[0]].sym] = 1
		return lens, 1
	}
	less := func(a, b int) bool {
		if nodes[a].w != nodes[b].w {
			return nodes[a].w < nodes[b].w
		}
		return a < b
	}
	sort.Slice(live, func(i, j int) bool { return less(live[i], live[j]) })
	// Two-queue Huffman: leaves sorted, merged nodes arrive in order.
	merged := make([]int, 0, used)
	pop := func() int {
		if len(live) > 0 && (len(merged) == 0 || less(live[0], merged[0])) {
			x := live[0]
			live = live[1:]
			return x
		}
		x := merged[0]
		merged = merged[1:]
		return x
	}
	for len(live)+len(merged) > 1 {
		a, b := pop(), pop()
		nodes = append(nodes, node{nodes[a].w + nodes[b].w, int32(a), int32(b), -1})
		merged = append(merged, len(nodes)-1)
	}
	root := merged[0]
	// Depths by explicit stack.
	type item struct {
		n int32
		d int
	}
	// The stack never holds more than one pending sibling per level.
	stack := make([]item, 1, used+1)
	stack[0] = item{int32(root), 0}
	maxDepth := 0
	for len(stack) > 0 {
		it := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		nd := nodes[it.n]
		if nd.left < 0 {
			lens[nd.sym] = uint8(it.d)
			if it.d > maxDepth {
				maxDepth = it.d
			}
			continue
		}
		stack = append(stack, item{nd.left, it.d + 1}, item{nd.right, it.d + 1})
	}
	return lens, maxDepth
}

// code is a Huffman code ready to write: bits are already reversed for the LSB-first bit order.
type code struct {
	bits uint16
	n    uint8
}

// codesFor assigns canonical codes (RFC 1951 3.2.2) to the lengths.
func codesFor(lens []uint8) []code {
	var count [17]int
	for _, l := range lens {
		count[l]++
	}
	count[0] = 0
	var next [17]int
	c := 0
	for l := 1; l <= 16; l++ {
		c = (c + count[l-1]) << 1
		next[l] = c
	}
	out := make([]code, len(lens))
	for s, l := range lens {
		if l == 0 {
			continue
		}
		v := next[l]
		next[l]++
		r := 0
		for i := 0; i < int(l); i++ {
			r = r<<1 | v&1
			v >>= 1
		}
		out[s] = code{uint16(r), l}
	}
	return out
}

// ZlibChunked is Zlib for a large input compressed in independent pieces of chunk bytes, each
// on its own goroutine: a piece does not see the data before it, so the result is a little
// larger than Zlib's, and the same bytes for the same input and chunk whatever the number of
// processors. Input of two chunks or fewer is compressed by Zlib.
func ZlibChunked(src []byte, chunk int) []byte { return zlibChunked(src, chunk, false) }

// ZlibLiterals is ZlibChunked with no search for repeats: only the entropy coding is done.
// It is several times faster, and smaller than a search that finds only short matches, for
// tables of small records that differ in a byte or two, such as cross-reference rows.
func ZlibLiterals(src []byte, chunk int) []byte { return zlibChunked(src, chunk, true) }

func zlibChunked(src []byte, chunk int, literals bool) []byte {
	if chunk < 4096 || len(src) <= 2*chunk && !literals {
		return Zlib(src)
	}
	n := (len(src) + chunk - 1) / chunk
	parts := make([][]byte, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		lo, hi := i*chunk, min((i+1)*chunk, len(src))
		wg.Add(1)
		go func() {
			defer wg.Done()
			parts[i] = rawPiece(src[lo:hi], literals)
		}()
	}
	wg.Wait()
	size := 2 + 5 + 4
	for _, p := range parts {
		size += len(p)
	}
	out := make([]byte, 0, size)
	out = append(out, 0x78, 0x9c)
	for _, p := range parts {
		out = append(out, p...)
	}
	// An empty final stored block ends the stream.
	out = append(out, 0x01, 0x00, 0x00, 0xff, 0xff)
	sum := adler32.Checksum(src)
	return append(out, byte(sum>>24), byte(sum>>16), byte(sum>>8), byte(sum))
}

// rawPiece compresses src as DEFLATE blocks that end on a byte boundary with the stream still open
// (a sync flush: an empty stored block), so pieces can be joined.
func rawPiece(src []byte, literals bool) []byte {
	st := statePool.Get().(*state)
	w := &bitWriter{out: st.out[:0]}
	e := &encoder{w: w, src: src, st: st, toks: st.toks[:0], open: true, literals: literals, pr: defaultParams}
	e.run()
	w.bits(0, 3)
	w.flush()
	w.out = append(w.out, 0x00, 0x00, 0xff, 0xff)
	res := append([]byte(nil), w.out...)
	if cap(w.out) <= 1<<20 {
		st.out = w.out[:0]
	} else {
		st.out = nil
	}
	if cap(e.toks) <= 1<<17 {
		st.toks = e.toks[:0]
	} else {
		st.toks = nil
	}
	statePool.Put(st)
	return res
}
