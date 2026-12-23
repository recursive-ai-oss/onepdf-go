package onepdf

// An update writes a changed object again. What the caller did not change in
// it is copied from the file as it was written: a number, string, name or
// reference written another way is a change to software that compares the two
// revisions, signature verification included. Nothing is remembered while the
// document is read; the save goes back to the bytes of the object it replaces.
//
// Old bytes are used only for a value that reads from them as exactly the value
// being written, so they can never undo an edit.

import (
	"bytes"
	"math"
	"slices"
	"strconv"
	"unicode/utf8"

	"recursiveai.org/go/onepdf/internal/lex"
)

type spellingKind uint8

const (
	spelledNull spellingKind = iota
	spelledScalar
	spelledRef
	spelledArray
	spelledDict
)

// spelling is one value of an object as the file has it. Tokens are decoded
// only when a value is compared with them, so a long string costs nothing until then.
type spelling struct {
	kind spellingKind
	// text is the value's own token; for a reference, the object number's, and
	// gen the generation number's. It is empty for true and false.
	text, gen []byte
	items     []*spelling // of an array
	entries   []spellingEntry
	index     map[string]int // into entries, for larger dictionaries
}

type spellingEntry struct {
	key   []byte // decoded
	name  []byte // the key's bytes in the file; nil if they are not well formed
	value *spelling
}

func (s *spelling) find(key string) int {
	if s.index != nil {
		if i, ok := s.index[key]; ok {
			return i
		}
		return -1
	}
	for i := range s.entries {
		if string(s.entries[i].key) == key {
			return i
		}
	}
	return -1
}

// add records an entry the way the reader takes it: a key given twice has its
// last value that is not null.
func (s *spelling) add(e spellingEntry) {
	var i int
	if s.index != nil {
		var ok bool
		if i, ok = s.index[string(e.key)]; !ok {
			i = -1
		}
	} else {
		i = slices.IndexFunc(s.entries, func(x spellingEntry) bool { return bytes.Equal(x.key, e.key) })
	}
	if i >= 0 {
		if e.value.kind != spelledNull {
			s.entries[i] = e
		}
		return
	}
	if cap(s.entries) == 0 {
		s.entries = make([]spellingEntry, 0, 8)
	}
	s.entries = append(s.entries, e)
	switch {
	case s.index != nil:
		s.index[string(e.key)] = len(s.entries) - 1
	case len(s.entries) >= dictIndexMin:
		s.index = make(map[string]int, len(s.entries))
		for i := range s.entries {
			s.index[string(s.entries[i].key)] = i
		}
	}
}

// entry returns how the value of key was written, nil if the key was not there.
func (s *spelling) entry(key string) (name []byte, value *spelling) {
	if s == nil || s.kind != spelledDict {
		return nil, nil
	}
	i := s.find(key)
	if i < 0 {
		return nil, nil
	}
	return s.entries[i].name, s.entries[i].value
}

// spellingReader reads the value at the lexer's position, taking it apart as
// the parser does, and keeps each token's bytes. It also decodes the tokens
// again for comparison.
type spellingReader struct {
	lx       lex.Lexer
	dec      lex.Lexer
	d        *Document
	maxDepth int // 0: no bound
	// Nodes and their lists are used again for the next value read: a save
	// reads one object at a time.
	chunks      [][]spelling
	chunk, used int // the next free node
	stack       []spellingFrame
}

type spellingFrame struct {
	node *spelling
	// key is set between a key and its value.
	key    spellingEntry
	hasKey bool
}

func (r *spellingReader) node(kind spellingKind, text []byte) *spelling {
	if r.chunk < len(r.chunks) && r.used == len(r.chunks[r.chunk]) {
		r.chunk, r.used = r.chunk+1, 0
	}
	if r.chunk == len(r.chunks) {
		r.chunks = append(r.chunks, make([]spelling, 4<<min(r.chunk, 6)))
	}
	n := &r.chunks[r.chunk][r.used]
	r.used++
	*n = spelling{kind: kind, text: text, items: n.items[:0], entries: n.entries[:0]}
	return n
}

// reset makes every node free; the values read before must be done with.
func (r *spellingReader) reset() { r.chunk, r.used = 0, 0 }

func (r *spellingReader) read() *spelling {
	r.stack = r.stack[:0]
	lx := &r.lx
	for {
		tok := lx.Next()
		var v *spelling
		text := lx.Buf()[tok.Start:tok.End]
		switch tok.Kind {
		case lex.EOF:
			return closeSpellings(r.stack)
		case lex.Int:
			v = r.node(spelledScalar, text)
			if tok.Int >= 0 && tok.Int <= math.MaxInt32 {
				save := lx.Pos()
				t2 := lx.Next()
				if t2.Kind == lex.Int && t2.Int >= 0 && t2.Int <= math.MaxInt32 {
					t3 := lx.Next()
					if t3.Kind == lex.Keyword && string(t3.Bytes) == "R" {
						v.kind, v.gen = spelledRef, lx.Buf()[t2.Start:t2.End]
						break
					}
				}
				lx.SetPos(save)
			}
		case lex.Real, lex.String, lex.Name:
			v = r.node(spelledScalar, text)
		case lex.Keyword:
			switch string(tok.Bytes) {
			case "true", "false":
				v = r.node(spelledScalar, nil)
			case "null":
				v = r.node(spelledNull, nil)
			case "endobj", "stream", "endstream", "obj", "xref", "trailer", "startxref":
				return closeSpellings(r.stack)
			default:
				if len(r.stack) == 0 {
					return nil
				}
				continue
			}
		case lex.ArrayOpen, lex.DictOpen:
			if r.maxDepth > 0 && len(r.stack) >= r.maxDepth {
				return nil
			}
			kind := spelledArray
			if tok.Kind == lex.DictOpen {
				kind = spelledDict
			}
			r.stack = append(r.stack, spellingFrame{node: r.node(kind, nil)})
			continue
		case lex.ArrayClose, lex.DictClose:
			if len(r.stack) == 0 || (tok.Kind == lex.DictClose) != (r.stack[len(r.stack)-1].node.kind == spelledDict) {
				continue
			}
			v = r.stack[len(r.stack)-1].node
			r.stack = r.stack[:len(r.stack)-1]
		default:
			continue
		}
		if len(r.stack) == 0 {
			return v
		}
		r.put(&r.stack[len(r.stack)-1], v)
	}
}

// put adds v to the open container f.
func (r *spellingReader) put(f *spellingFrame, v *spelling) {
	if f.node.kind == spelledArray {
		f.node.items = append(f.node.items, v)
		return
	}
	if f.hasKey {
		f.key.value, f.hasKey = v, false
		f.node.add(f.key)
		return
	}
	// Only a name can be a key; anything else here is skipped.
	if v.kind != spelledScalar || len(v.text) == 0 || v.text[0] != '/' {
		return
	}
	// Most keys are read as they stand, and need no copy.
	key := v.text[1:]
	if bytes.IndexByte(key, '#') >= 0 || !utf8.Valid(key) {
		key = []byte(r.d.name(r.token(v).Bytes))
	}
	f.key, f.hasKey = spellingEntry{key: key}, true
	if wellFormedName(v.text) {
		f.key.name = v.text
	}
}

// closeSpellings closes the containers left open and returns the outermost.
func closeSpellings(stack []spellingFrame) *spelling {
	if len(stack) == 0 {
		return nil
	}
	for i := len(stack) - 1; i > 0; i-- {
		p := &stack[i-1]
		if p.node.kind == spelledArray {
			p.node.items = append(p.node.items, stack[i].node)
		} else if p.hasKey {
			p.key.value, p.hasKey = stack[i].node, false
			p.node.add(p.key)
		}
	}
	return stack[0].node
}

// plainNumberToken reports a number every reader takes the same way.
func plainNumberToken(b []byte) bool { return len(b) <= maxNumberLen && lex.PlainNumber(b) }

// wellFormedString reports a literal string closed where it ends, or a
// hexadecimal string that has only digits and white space inside.
func wellFormedString(b []byte) bool {
	if len(b) < 2 {
		return false
	}
	if b[0] == '<' {
		if b[len(b)-1] != '>' {
			return false
		}
		for _, c := range b[1 : len(b)-1] {
			if !lex.IsSpace(c) && !(c >= '0' && c <= '9') && !(c >= 'a' && c <= 'f') && !(c >= 'A' && c <= 'F') {
				return false
			}
		}
		return true
	}
	depth := 0
	for i := 0; i < len(b); i++ {
		switch b[i] {
		case '\\':
			i++
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return i == len(b)-1
			}
		}
	}
	return false
}

// wellFormedName reports that every "#" starts an escape of a byte other than
// zero (ISO 32000-2 7.3.5).
func wellFormedName(b []byte) bool {
	for i := 0; i < len(b); i++ {
		if b[i] != '#' {
			continue
		}
		if i+2 >= len(b) {
			return false
		}
		if n, err := strconv.ParseUint(string(b[i+1:i+3]), 16, 8); err != nil || n == 0 {
			return false
		}
	}
	return true
}

// token decodes the scalar s again.
func (r *spellingReader) token(s *spelling) lex.Token {
	r.dec.Reset(s.text)
	return r.dec.Next()
}

// reads reports whether the token of s is plainly written and reads as the scalar v.
func (r *spellingReader) reads(s *spelling, v Object) bool {
	if s == nil || s.kind != spelledScalar || len(s.text) == 0 {
		return false
	}
	tok := r.token(s)
	switch x := v.(type) {
	case Int:
		return tok.Kind == lex.Int && tok.Int == int64(x) && plainNumberToken(s.text)
	case Real:
		return tok.Kind == lex.Real && math.Float64bits(tok.Real) == math.Float64bits(float64(x)) && plainNumberToken(s.text)
	case String:
		return tok.Kind == lex.String && string(tok.Bytes) == string(x) && wellFormedString(s.text)
	case Name:
		// A name that is not UTF-8 reads as another one (see internName).
		return tok.Kind == lex.Name && (string(tok.Bytes) == string(x) || !utf8.Valid(tok.Bytes) && r.d.name(tok.Bytes) == string(x)) && wellFormedName(s.text)
	}
	return false
}

// readsRef reports whether s is a plainly written reference to v.
func (r *spellingReader) readsRef(s *spelling, v Ref) bool {
	return s != nil && s.kind == spelledRef && plainNumberToken(s.text) && plainNumberToken(s.gen) &&
		r.token(s).Int == int64(v.Number) && r.token(&spelling{text: s.gen}).Int == int64(v.Generation)
}

// matchItems returns for each item of an array the item of the file it is taken
// to be, nil for a new one. Items can have been inserted or removed, so they
// are matched by what they hold: first from both ends, then by value, and last
// the containers that changed in the order they stand. A wrong match costs a
// spelling at most, never a value.
func (r *spellingReader) matchItems(items []Object, old []*spelling) []*spelling {
	out := make([]*spelling, len(items))
	now := func(i int) uint64 { return valueMark(items[i]) }
	lo := 0
	for lo < len(items) && lo < len(old) && now(lo) == r.mark(old[lo]) {
		out[lo] = old[lo]
		lo++
	}
	hi, end := len(items), len(old)
	for hi > lo && end > lo && now(hi-1) == r.mark(old[end-1]) {
		hi, end = hi-1, end-1
		out[hi] = old[end]
	}
	if lo == hi || lo == end {
		return out
	}
	waiting := make(map[uint64][]int)
	for j := lo; j < end; j++ {
		m := r.mark(old[j])
		waiting[m] = append(waiting[m], j)
	}
	used := make([]bool, end)
	for i := lo; i < hi; i++ {
		m := now(i)
		if q := waiting[m]; len(q) > 0 {
			out[i], used[q[0]], waiting[m] = old[q[0]], true, q[1:]
		}
	}
	var next [2]int // where the search for an unused array and dictionary goes on
	next[0], next[1] = lo, lo
	for i := lo; i < hi; i++ {
		kind, n := spelledArray, 0
		switch items[i].(type) {
		case *Array:
		case *Dict:
			kind, n = spelledDict, 1
		default:
			continue
		}
		if out[i] != nil {
			continue
		}
		for next[n] < end && (used[next[n]] || old[next[n]].kind != kind) {
			next[n]++
		}
		if next[n] < end {
			out[i] = old[next[n]]
			next[n]++
		}
	}
	return out
}

// valueMark and mark reduce a value to a number for matching array items. They
// look no deeper than a container's own scalar entries, so that matching stays
// linear.
func valueMark(o Object) uint64 {
	switch v := o.(type) {
	case *Array:
		h := markText('a', "")
		for _, x := range v.items {
			h = h*1099511628211 ^ scalarMark(x)
		}
		return h
	case *Dict:
		h := markText('d', "")
		for i, k := range v.keys {
			if v.vals[i] != nil {
				h += markText('k', k) * (scalarMark(v.vals[i]) | 1)
			}
		}
		return h
	}
	return scalarMark(o)
}

func (r *spellingReader) mark(s *spelling) uint64 {
	switch s.kind {
	case spelledArray:
		h := markText('a', "")
		for _, x := range s.items {
			h = h*1099511628211 ^ r.scalarMarkOf(x)
		}
		return h
	case spelledDict:
		h := markText('d', "")
		for _, e := range s.entries {
			if e.value.kind != spelledNull {
				h += markText('k', e.key) * (r.scalarMarkOf(e.value) | 1)
			}
		}
		return h
	}
	return r.scalarMarkOf(s)
}

func (r *spellingReader) scalarMarkOf(s *spelling) uint64 {
	switch s.kind {
	case spelledArray:
		return markText('A', "")
	case spelledDict:
		return markText('D', "")
	case spelledRef:
		return scalarMark(Ref{Number: int(r.token(s).Int), Generation: int(r.token(&spelling{text: s.gen}).Int)})
	case spelledNull:
		return scalarMark(nil)
	}
	if len(s.text) == 0 {
		return markText('b', "") // true or false
	}
	switch tok := r.token(s); tok.Kind {
	case lex.Int:
		return scalarMark(Int(tok.Int))
	case lex.Real:
		return scalarMark(Real(tok.Real))
	case lex.String:
		return markText('s', tok.Bytes)
	case lex.Name:
		return markText('n', r.d.name(tok.Bytes))
	}
	return markText('z', "")
}

func scalarMark(o Object) uint64 {
	switch v := o.(type) {
	case nil:
		return markText('z', "")
	case Bool:
		return markText('b', "")
	case Int:
		return markText('i', "") ^ uint64(v)*1099511628211
	case Real:
		return markText('f', "") ^ math.Float64bits(float64(v))*1099511628211
	case String:
		return markText('s', string(v))
	case Name:
		return markText('n', string(v))
	case Ref:
		return markText('r', "") ^ (uint64(v.Number)<<16|uint64(v.Generation))*1099511628211
	case *Array:
		return markText('A', "")
	case *Dict:
		return markText('D', "")
	case *Stream:
		if v != nil {
			return scalarMark(v.ref)
		}
	}
	return markText('z', "")
}

// markText is FNV-1a.
func markText[S string | []byte](kind byte, s S) uint64 {
	h := (uint64(14695981039346656037) ^ uint64(kind)) * 1099511628211
	for i := 0; i < len(s); i++ {
		h = (h ^ uint64(s[i])) * 1099511628211
	}
	return h
}

// spellings reads how the objects an update replaces were written.
type spellings struct {
	d *Document
	r spellingReader
	// streams keeps the object streams split, one split for all their members.
	streams map[int]*splitStream
	// last is the object read most recently, whose nodes are still in use.
	last    *spelling
	lastNum int
}

type splitStream struct {
	nums []int64
	offs []int
	body []byte
}

func (s *spellings) reader() *spellingReader {
	s.r.d, s.r.maxDepth = s.d, int(bound(int64(s.d.limits.MaxNesting)))
	s.r.reset()
	return &s.r
}

// object returns how object num stands in the newest revision of the file, nil
// if it is new or cannot be found where the file says.
func (s *spellings) object(num int) *spelling {
	if s.lastNum != num {
		s.last, s.lastNum = s.find(num), num
	}
	return s.last
}

func (s *spellings) find(num int) *spelling {
	d := s.d
	e, ok := d.entryAt(num, d.newest)
	if !ok {
		return nil
	}
	switch e.kind {
	case 1:
		// As when loading, the offset may count from either origin.
		for _, base := range []int64{d.base, d.hdrOff, 0} {
			if v := s.at(e.a+base, func(lx *lex.Lexer) bool {
				n, g, obj := lx.Next(), lx.Next(), lx.Next()
				return n.Kind == lex.Int && n.Int == int64(num) && g.Kind == lex.Int &&
					obj.Kind == lex.Keyword && string(obj.Bytes) == "obj"
			}); v != nil {
				return v
			}
		}
	case 2:
		c := int(e.a)
		m := s.streams[c]
		if m == nil {
			m = &splitStream{}
			if c != num {
				m.nums, m.offs, m.body, _ = d.objStmIndex(c)
			}
			if s.streams == nil {
				s.streams = map[int]*splitStream{}
			}
			s.streams[c] = m
		}
		i := int(e.b)
		if i < 0 || i >= len(m.nums) || m.nums[i] != int64(num) {
			i = slices.Index(m.nums, int64(num))
		}
		if i < 0 || m.offs[i] < 0 || m.offs[i] >= len(m.body) {
			return nil
		}
		r := s.reader()
		r.lx.Reset(m.body)
		r.lx.SetPos(m.offs[i])
		return r.read()
	}
	return nil
}

// trailer returns how the newest trailer was written.
func (s *spellings) trailer() *spelling {
	d := s.d
	s.lastNum = 0 // its nodes are used again
	sec := d.sections[d.newest]
	if sec.offset < 0 {
		return nil
	}
	return s.at(sec.offset+d.base, func(lx *lex.Lexer) bool {
		for {
			switch tok := lx.Next(); {
			case tok.Kind == lex.EOF:
				return false
			case tok.Kind == lex.Keyword && (string(tok.Bytes) == "trailer" || string(tok.Bytes) == "obj"):
				return true
			}
		}
	})
}

// at reads the value that follows header at offset off of the file.
func (s *spellings) at(off int64, header func(*lex.Lexer) bool) (v *spelling) {
	d := s.d
	if off < 0 || off >= d.src.size() {
		return nil
	}
	err := d.withWindow(off, 4096, func(buf []byte, atEnd bool) (bool, error) {
		r := s.reader()
		r.lx.Reset(buf)
		ok := header(&r.lx)
		if ok {
			v = r.read()
		}
		// A value the window may have cut short is read again from a longer one.
		if r.lx.RanOff() && !atEnd {
			v = nil
			return true, nil
		}
		return false, nil
	})
	if err != nil {
		return nil
	}
	return v
}
