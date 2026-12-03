// Package cmap reads CMaps (Adobe Technical Notes 5014 and 5099; ISO 32000-2
// 9.7.5 and 9.10.3): the embedded streams of Type 0 fonts and /ToUnicode, and
// the predefined CMaps of the Adobe character collections.
package cmap

import (
	"sort"
	"sync"
	"unicode/utf16"

	"recursiveai.org/go/onepdf/internal/fontdata"
	"recursiveai.org/go/onepdf/internal/lex"
)

const (
	maxRanges   = 1 << 20
	maxUseDepth = 8
	maxTextLen  = 64
)

type codespace struct {
	n      int
	lo, hi uint32
}

type rng struct {
	lo, hi uint32
	cid    uint32
}

type bfRange struct {
	lo, hi uint32
	base   string // the destination of lo; later codes add to its last rune
}

// CMap maps character codes to CIDs and, for a /ToUnicode CMap, to text.
type CMap struct {
	Name  string
	WMode int
	// Use is the CMap this one extends.
	Use *CMap

	identity bool
	cs       []codespace
	cid      [5][]rng
	bfChars  map[uint32]string
	bfRanges []bfRange
	sorted   bool
}

// Identity returns Identity-H or Identity-V: two-byte codes that are their own CIDs.
func Identity(vertical bool) *CMap {
	c := &CMap{Name: "Identity-H", identity: true, cs: []codespace{{2, 0, 0xFFFF}}}
	if vertical {
		c.Name, c.WMode = "Identity-V", 1
	}
	return c
}

var (
	predefMu sync.Mutex
	predef   = map[string]*CMap{}
)

// Predefined returns a predefined CMap by name, or nil.
func Predefined(name string) *CMap {
	switch name {
	case "Identity-H":
		return Identity(false)
	case "Identity-V":
		return Identity(true)
	}
	predefMu.Lock()
	defer predefMu.Unlock()
	return predefined(name, 0)
}

func predefined(name string, depth int) *CMap {
	if c, ok := predef[name]; ok {
		return c
	}
	d := fontdata.PredefinedCMap(name)
	if d == nil || depth > maxUseDepth {
		return nil
	}
	c := &CMap{Name: name, WMode: d.WMode, sorted: true}
	for _, s := range d.Codespaces {
		c.cs = append(c.cs, codespace{s.N, s.Lo, s.Hi})
	}
	for _, r := range d.Ranges {
		if r.N >= 1 && r.N <= 4 {
			c.cid[r.N] = append(c.cid[r.N], rng{r.Lo, r.Hi, r.CID})
		}
	}
	if d.Use != "" {
		c.Use = predefined(d.Use, depth+1)
	}
	predef[name] = c
	return c
}

func codeOf(b []byte) (uint32, int) {
	if len(b) == 0 || len(b) > 4 {
		return 0, 0
	}
	var v uint32
	for _, c := range b {
		v = v<<8 | uint32(c)
	}
	return v, len(b)
}

func decodeUTF16(b []byte) string {
	u := make([]uint16, 0, len(b)/2)
	for i := 0; i+1 < len(b); i += 2 {
		u = append(u, uint16(b[i])<<8|uint16(b[i+1]))
	}
	if len(b) == 1 {
		u = append(u, uint16(b[0]))
	}
	return string(utf16.Decode(u))
}

// Parse reads a CMap program. use resolves "usecmap" names (the predefined
// CMaps when nil). Malformed input yields what was read up to the error.
func Parse(data []byte, use func(name string) *CMap) *CMap {
	if use == nil {
		use = Predefined
	}
	c := &CMap{}
	lx := lex.New(data)
	type tok = lex.Token
	var prev, prev2 tok
	count := 0
	// Token bytes live in the lexer's scratch buffer until the next call.
	next := func() tok {
		t := lx.Next()
		if t.Kind == lex.String || t.Kind == lex.Name || t.Kind == lex.Keyword {
			t.Bytes = append([]byte(nil), t.Bytes...)
		}
		return t
	}
	str := func(t tok) []byte { return t.Bytes }
	for {
		t := next()
		if t.Kind == lex.EOF {
			break
		}
		if t.Kind != lex.Keyword {
			prev2, prev = prev, t
			if t.Kind == lex.Int && prev2.Kind == lex.Name && string(prev2.Bytes) == "WMode" {
				c.WMode = int(t.Int)
			}
			continue
		}
		kw := string(t.Bytes)
		switch kw {
		case "usecmap":
			if prev.Kind == lex.Name && c.Use == nil {
				c.Use = use(string(prev.Bytes))
			}
		case "def":
			if prev.Kind == lex.Name && prev2.Kind == lex.Name && string(prev2.Bytes) == "CMapName" {
				c.Name = string(prev.Bytes)
			}
			if prev.Kind == lex.Int && prev2.Kind == lex.Name && string(prev2.Bytes) == "WMode" {
				c.WMode = int(prev.Int)
			}
		case "begincodespacerange":
			for {
				a := next()
				if a.Kind != lex.String {
					break
				}
				b := next()
				if b.Kind != lex.String {
					break
				}
				lo, n := codeOf(a.Bytes)
				hi, n2 := codeOf(b.Bytes)
				if n > 0 && n == n2 && len(c.cs) < 256 {
					c.cs = append(c.cs, codespace{n, lo, hi})
				}
			}
		case "begincidrange", "beginnotdefrange":
			for {
				a := next()
				if a.Kind != lex.String {
					break
				}
				b, cid := next(), next()
				if b.Kind != lex.String || cid.Kind != lex.Int {
					break
				}
				lo, n := codeOf(a.Bytes)
				hi, n2 := codeOf(b.Bytes)
				if kw == "begincidrange" && n > 0 && n == n2 && hi >= lo && count < maxRanges && cid.Int >= 0 {
					c.cid[n] = append(c.cid[n], rng{lo, hi, uint32(cid.Int)})
					count++
				}
			}
		case "begincidchar", "beginnotdefchar":
			for {
				a := next()
				if a.Kind != lex.String {
					break
				}
				cid := next()
				if cid.Kind != lex.Int {
					break
				}
				lo, n := codeOf(a.Bytes)
				if kw == "begincidchar" && n > 0 && count < maxRanges && cid.Int >= 0 {
					c.cid[n] = append(c.cid[n], rng{lo, lo, uint32(cid.Int)})
					count++
				}
			}
		case "beginbfchar":
			for {
				a := next()
				if a.Kind != lex.String {
					break
				}
				b := next()
				if b.Kind != lex.String {
					break
				}
				if code, n := codeOf(a.Bytes); n > 0 && count < maxRanges {
					if c.bfChars == nil {
						c.bfChars = map[uint32]string{}
					}
					c.bfChars[code] = decodeUTF16(str(b))
					count++
				}
			}
		case "beginbfrange":
			for {
				a := next()
				if a.Kind != lex.String {
					break
				}
				b := next()
				if b.Kind != lex.String {
					break
				}
				lo, n := codeOf(a.Bytes)
				hi, n2 := codeOf(b.Bytes)
				d := next()
				switch d.Kind {
				case lex.String:
					if n > 0 && n == n2 && hi >= lo && count < maxRanges {
						c.bfRanges = append(c.bfRanges, bfRange{lo, hi, decodeUTF16(str(d))})
						count++
					}
				case lex.ArrayOpen:
					i := uint32(0)
					for {
						e := next()
						if e.Kind != lex.String {
							break
						}
						if n > 0 && count < maxRanges && lo+i <= hi {
							if c.bfChars == nil {
								c.bfChars = map[uint32]string{}
							}
							c.bfChars[lo+i] = decodeUTF16(str(e))
							count++
						}
						i++
					}
				default:
					goto bfDone
				}
			}
		bfDone:
		}
		prev, prev2 = tok{}, tok{}
	}
	return c
}

func (c *CMap) sortRanges() {
	if c.sorted {
		return
	}
	for n := 1; n <= 4; n++ {
		r := c.cid[n]
		sort.SliceStable(r, func(i, j int) bool { return r[i].lo < r[j].lo })
	}
	sort.SliceStable(c.bfRanges, func(i, j int) bool { return c.bfRanges[i].lo < c.bfRanges[j].lo })
	c.sorted = true
}

// Prepare sorts the tables; call once before concurrent use.
func (c *CMap) Prepare() {
	for x, d := c, 0; x != nil && d <= maxUseDepth; x, d = x.Use, d+1 {
		x.sortRanges()
	}
}

// codespaces collects the codespace ranges of the CMap and the ones it uses.
func (c *CMap) codespaces() []codespace {
	var out []codespace
	for x, d := c, 0; x != nil && d <= maxUseDepth; x, d = x.Use, d+1 {
		out = append(out, x.cs...)
	}
	return out
}

func inSpace(s codespace, code uint32, n int) bool {
	if s.n != n {
		return false
	}
	for i := 0; i < n; i++ {
		sh := uint(8 * (n - 1 - i))
		b, lo, hi := byte(code>>sh), byte(s.lo>>sh), byte(s.hi>>sh)
		if b < lo || b > hi {
			return false
		}
	}
	return true
}

// NextCode reads one character code from s (ISO 32000-2 9.7.6.2): the
// shortest prefix inside a codespace range; with none, the bytes of the
// shortest range that begins like s, else one byte. It returns 0 bytes only
// for empty input.
func (c *CMap) NextCode(s []byte) (code uint32, n int) {
	if len(s) == 0 {
		return 0, 0
	}
	spaces := c.codespaces()
	if len(spaces) == 0 {
		return uint32(s[0]), 1
	}
	var v uint32
	for i := 1; i <= 4 && i <= len(s); i++ {
		v = v<<8 | uint32(s[i-1])
		for _, sp := range spaces {
			if inSpace(sp, v, i) {
				return v, i
			}
		}
	}
	// No range matches: consume as many bytes as the shortest range whose first
	// byte matches, or the shortest range length.
	minN := 4
	for _, sp := range spaces {
		if sp.n < minN {
			minN = sp.n
		}
		if len(s) >= sp.n && byte(sp.lo>>uint(8*(sp.n-1))) <= s[0] && s[0] <= byte(sp.hi>>uint(8*(sp.n-1))) {
			minN = sp.n
			break
		}
	}
	minN = min(minN, len(s))
	v = 0
	for i := 0; i < minN; i++ {
		v = v<<8 | uint32(s[i])
	}
	return v, minN
}

// CID maps a code of n bytes to a CID. ok is false when no range covers it
// (the CID is then 0, ISO 32000-2 9.7.6.3).
func (c *CMap) CID(code uint32, n int) (cid uint32, ok bool) {
	for x, d := c, 0; x != nil && d <= maxUseDepth; x, d = x.Use, d+1 {
		if x.identity {
			return code, n == 2
		}
		if n < 1 || n > 4 {
			return 0, false
		}
		r := x.cid[n]
		i := sort.Search(len(r), func(i int) bool { return r[i].lo > code })
		for k := i - 1; k >= 0 && k >= i-16; k-- {
			if code >= r[k].lo && code <= r[k].hi {
				return r[k].cid + (code - r[k].lo), true
			}
		}
	}
	return 0, false
}

// Unicode returns the text a /ToUnicode CMap gives a code.
func (c *CMap) Unicode(code uint32) (string, bool) {
	for x, d := c, 0; x != nil && d <= maxUseDepth; x, d = x.Use, d+1 {
		if s, ok := x.bfChars[code]; ok {
			return s, true
		}
		r := x.bfRanges
		i := sort.Search(len(r), func(i int) bool { return r[i].lo > code })
		for k := i - 1; k >= 0 && k >= i-16; k-- {
			if code >= r[k].lo && code <= r[k].hi {
				rs := []rune(r[k].base)
				if len(rs) == 0 {
					return "", false
				}
				if len(rs) > maxTextLen {
					return "", false
				}
				rs[len(rs)-1] += rune(code - r[k].lo)
				return string(rs), true
			}
		}
	}
	return "", false
}

// HasUnicode reports whether the CMap has any text mapping.
func (c *CMap) HasUnicode() bool { return len(c.bfChars) > 0 || len(c.bfRanges) > 0 }

// IsUnicodeCoded reports whether a predefined CMap's codes are Unicode
// (UCS2, UTF16): the Uni* CMaps.
func (c *CMap) IsUnicodeCoded() bool {
	n := c.Name
	return len(n) > 3 && n[:3] == "Uni" && n != "Uni"
}

// CodeLen returns the byte length a code was read with: the shortest length
// whose codespace range contains it, or the number of bytes it needs.
func (c *CMap) CodeLen(code uint32) int {
	spaces := c.codespaces()
	for n := 1; n <= 4; n++ {
		if n < 4 && code >= 1<<(8*uint(n)) {
			continue
		}
		for _, sp := range spaces {
			if inSpace(sp, code, n) {
				return n
			}
		}
	}
	switch {
	case code < 1<<8:
		return 1
	case code < 1<<16:
		return 2
	case code < 1<<24:
		return 3
	}
	return 4
}

// EachRange calls fn for every code range of n bytes, in this CMap and then
// in the ones it uses, until fn returns false.
func (c *CMap) EachRange(n int, fn func(lo, hi, cid uint32) bool) {
	if n < 1 || n > 4 {
		return
	}
	for x, d := c, 0; x != nil && d <= maxUseDepth; x, d = x.Use, d+1 {
		for _, r := range x.cid[n] {
			if !fn(r.lo, r.hi, r.cid) {
				return
			}
		}
	}
}
