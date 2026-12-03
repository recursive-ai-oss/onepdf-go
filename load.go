package onepdf

import (
	"bytes"
	"errors"
	"sync"

	"recursiveai.org/go/onepdf/internal/lex"
)

// cacheBudget is the approximate memory the object cache may hold before it is emptied.
const cacheBudget = 64 << 20

// objStreamBudget bounds the decoded object streams kept for member lookups.
const objStreamBudget = 128 << 20

// maxLoadDepth bounds nested loads: a stream length that is an indirect
// object, an object stream that sits in another object stream.
const maxLoadDepth = 8

var errNoObject = errors.New("no object header")

// loadObject returns object number num as revision rev has it. Missing, free
// and null objects give nil with no error.
func (d *Document) loadObject(num, rev, depth int) (Object, error) {
	if num <= 0 || depth > maxLoadDepth {
		return nil, nil
	}
	if rev > d.newest || rev < 0 {
		rev = d.newest
	}
	editing := d.ed != nil && rev == d.newest
	if editing {
		if v, decided := d.ed.lookup(d, num); decided {
			return v, nil
		}
	}
	e, ok := d.entryAt(num, rev)
	if !ok || e.kind == 0 {
		return nil, nil
	}
	key := objKey{num: num, rev: rev, e: e}
	d.mu.Lock()
	v, hit := d.cache[key]
	d.mu.Unlock()
	if hit {
		if editing {
			v = d.ed.pin(d, num, v)
		}
		return v, nil
	}
	var obj Object
	var err error
	if e.kind == 1 {
		obj, err = d.loadInUse(num, e, rev, depth)
	} else {
		obj, err = d.loadCompressed(num, e, rev, depth)
	}
	if err != nil {
		d.note(DiagError, num, -1, "%v", err)
		return nil, err
	}
	if editing {
		obj = d.ed.pin(d, num, obj)
	}
	d.mu.Lock()
	if d.cache == nil || d.cacheLen > cacheBudget {
		d.cache = make(map[objKey]Object)
		d.cacheLen = 0
	}
	d.cache[key] = obj
	d.cacheLen += approxSize(obj)
	d.mu.Unlock()
	return obj, nil
}

func approxSize(o Object) int64 {
	switch v := o.(type) {
	case String:
		return 32 + int64(len(v))
	case *Dict:
		return 64 + 48*int64(len(v.keys))
	case *Array:
		return 48 + 16*int64(len(v.items))
	case *Stream:
		return 128 + 48*int64(v.dict.Len())
	}
	return 32
}

func (d *Document) loadInUse(num int, e xrefEntry, rev, depth int) (Object, error) {
	try := func(base int64) (Object, error) {
		obj, ref, err := d.readIndirectAt(e.a+base, num, rev, depth)
		if err != nil {
			return nil, err
		}
		return withIdentity(obj, ref), nil
	}
	obj, err := try(d.base)
	if errors.Is(err, errNoObject) {
		// The offset may count from the other origin (start of file or header).
		if d.base == 0 && d.hdrOff > 0 {
			obj, err = try(d.hdrOff)
		} else if d.base > 0 {
			obj, err = try(0)
		}
	}
	if errors.Is(err, errNoObject) {
		d.note(DiagWarning, num, e.a+d.base, "object %d is not at its cross-reference offset", num)
		return nil, d.repairObject(num, err)
	}
	if err != nil {
		return nil, err
	}
	if d.sec != nil {
		obj = d.sec.decryptObject(num, int(e.b), obj)
	}
	return obj, nil
}

// withIdentity records the reference an indirect object was read through.
func withIdentity(o Object, r Ref) Object {
	switch v := o.(type) {
	case *Dict:
		v.ref = r
	case *Array:
		v.ref = r
	case *Stream:
		v.ref = r
		v.dict.ref = r
	}
	return o
}

// readIndirectAt parses the indirect object whose "n g obj" line starts at abs.
// want is the number the caller expects, or -1 for any. The error wraps
// errNoObject when no object header is there.
func (d *Document) readIndirectAt(abs int64, want, rev, depth int) (Object, Ref, error) {
	var (
		obj      Object
		ref      Ref
		dict     *Dict
		dataFrom int64 = -1
		bad      error
	)
	err := d.withWindow(abs, 4096, func(buf []byte, atEnd bool) (bool, error) {
		obj, dict, dataFrom, bad = nil, nil, -1, nil
		p := newParser(buf, d, rev)
		defer p.release()
		lx := &p.lx
		a, b, c := lx.Next(), lx.Next(), lx.Next()
		if a.Kind != lex.Int || b.Kind != lex.Int || c.Kind != lex.Keyword || string(c.Bytes) != "obj" {
			if lx.RanOff() && !atEnd {
				return true, nil
			}
			bad = errNoObject
			return false, nil
		}
		if want >= 0 && a.Int != int64(want) {
			bad = errNoObject
			return false, nil
		}
		ref = Ref{Number: int(clampInt32(a.Int)), Generation: int(clampInt32(b.Int))}
		lx.ClearRanOff()
		v, _, err := p.next()
		if err != nil && err != errEnd {
			return false, err
		}
		if p.lx.RanOff() && !atEnd {
			return true, nil
		}
		obj = v
		if p.recovered {
			d.note(DiagWarning, ref.Number, abs, "object %d is missing a closing delimiter", ref.Number)
		}
		if dc, ok := v.(*Dict); ok {
			t := p.lx.Next()
			if t.Kind == lex.Keyword && string(t.Bytes) == "stream" {
				// ISO 32000-2 7.3.8.1: "stream" is followed by CRLF or LF; a lone CR is accepted too.
				if t.End+2 > len(buf) && !atEnd {
					return true, nil
				}
				q := t.End
				// Trailing blanks before the end of line are tolerated.
				r := q
				for r < len(buf) && (buf[r] == ' ' || buf[r] == '\t') {
					r++
				}
				switch {
				case r+1 < len(buf) && buf[r] == '\r' && buf[r+1] == '\n':
					q = r + 2
				case r < len(buf) && (buf[r] == '\n' || buf[r] == '\r'):
					q = r + 1
				}
				dict, dataFrom = dc, abs+int64(q)
			}
		}
		return false, nil
	})
	if err != nil {
		return nil, Ref{}, err
	}
	if bad != nil {
		return nil, Ref{}, bad
	}
	if dict != nil {
		s := &Stream{dict: dict, doc: d, rev: rev, ref: ref, off: dataFrom}
		if dict.Has("F") {
			// The data lives in an external file, which is never opened (7.3.8.4): the stream is empty.
			s.n = 0
		} else {
			s.n = d.streamLength(dict, dataFrom, rev, depth)
		}
		obj = s
	}
	return obj, ref, nil
}

func clampInt32(v int64) int64 {
	if v > 1<<31-1 {
		return 1<<31 - 1
	}
	if v < 0 {
		return 0
	}
	return v
}

// streamLength returns the number of data bytes of the stream whose data starts at start.
// It trusts /Length when "endstream" follows that many bytes (7.3.8.2) and
// otherwise looks for "endstream" itself.
func (d *Document) streamLength(dict *Dict, start int64, rev, depth int) int64 {
	size := d.src.size()
	length := int64(-1)
	switch l := dict.Raw("Length").(type) {
	case Int:
		length = int64(l)
	case Ref:
		if v, _ := d.loadObject(l.Number, rev, depth+1); v != nil {
			if n, ok := v.(Int); ok {
				length = int64(n)
			}
		}
	}
	if length >= 0 && start+length <= size && d.endstreamAt(start+length) {
		return length
	}
	d.note(DiagWarning, dict.ref.Number, start, "stream length %d does not lead to endstream; scanning for it", length)
	for _, kw := range []string{"endstream", "endobj"} {
		if pos := d.scanFor(start, kw); pos >= 0 {
			end := pos
			if end-2 >= start {
				if b, err := d.src.window(end-2, 2); err == nil && len(b) == 2 {
					switch {
					case b[0] == '\r' && b[1] == '\n':
						end -= 2
					case b[1] == '\n' || b[1] == '\r':
						end--
					}
				}
			} else if end-1 >= start {
				if b, err := d.src.window(end-1, 1); err == nil && len(b) == 1 && (b[0] == '\n' || b[0] == '\r') {
					end--
				}
			}
			return end - start
		}
	}
	return size - start
}

// endstreamAt reports whether "endstream" (or, for a writer that forgot it, "endobj") follows pos after white space.
func (d *Document) endstreamAt(pos int64) bool {
	buf, err := d.src.window(pos, 32)
	if err != nil {
		return false
	}
	i := 0
	for i < len(buf) && lex.IsSpace(buf[i]) {
		i++
	}
	return bytes.HasPrefix(buf[i:], []byte("endstream")) || bytes.HasPrefix(buf[i:], []byte("endobj"))
}

// scanFor returns the offset of the first occurrence of kw at or after from, or -1.
func (d *Document) scanFor(from int64, kw string) int64 {
	size := d.src.size()
	const chunk = 1 << 16
	pat := []byte(kw)
	for from < size {
		buf, err := d.src.window(from, chunk+len(pat))
		if err != nil || len(buf) == 0 {
			return -1
		}
		if i := bytes.Index(buf, pat); i >= 0 {
			return from + int64(i)
		}
		if int64(len(buf)) <= chunk {
			return -1
		}
		from += chunk
	}
	return -1
}

// objStream is a decoded object stream (7.5.7).
type objStream struct {
	data  []byte
	first int
	nums  []int
	offs  []int
	once  sync.Once
	byNum map[int]int
}

func (o *objStream) find(num int) int {
	o.once.Do(func() {
		o.byNum = make(map[int]int, len(o.nums))
		for i, n := range o.nums {
			if _, dup := o.byNum[n]; !dup {
				o.byNum[n] = i
			}
		}
	})
	if i, ok := o.byNum[num]; ok {
		return i
	}
	return -1
}

func (d *Document) objStream(container, rev, depth int) (*objStream, error) {
	e, ok := d.entryAt(container, rev)
	if !ok || e.kind != 1 {
		return nil, formatErr(container, -1, "object stream %d is not stored in the file", container)
	}
	key := objKey{num: container, rev: rev, e: e}
	d.mu.Lock()
	os, hit := d.objstms[key]
	d.mu.Unlock()
	if hit {
		return os, nil
	}
	v, err := d.loadObject(container, rev, depth)
	if err != nil {
		return nil, err
	}
	s, ok := v.(*Stream)
	if !ok {
		return nil, formatErr(container, -1, "object %d is not an object stream", container)
	}
	data, err := s.Decode()
	if err != nil && len(data) == 0 {
		return nil, err
	}
	n := s.dict.Int("N", -1)
	first := s.dict.Int("First", -1)
	if n < 0 || first < 0 || first > int64(len(data)) || n > first/2+1 {
		return nil, formatErr(container, -1, "object stream %d has a bad /N or /First", container)
	}
	if lim := d.limits.MaxObjects; lim > 0 && n > int64(lim) {
		return nil, limitErr("MaxObjects", int64(lim))
	}
	os = &objStream{data: data, first: int(first), nums: make([]int, 0, n), offs: make([]int, 0, n)}
	lx := lex.New(data[:first])
	for i := int64(0); i < n; i++ {
		a, b := lx.Next(), lx.Next()
		if a.Kind != lex.Int || b.Kind != lex.Int {
			break
		}
		if a.Int < 0 || b.Int < 0 || a.Int > 1<<31-1 || b.Int > int64(len(data)) {
			break
		}
		os.nums = append(os.nums, int(a.Int))
		os.offs = append(os.offs, int(b.Int))
	}
	d.mu.Lock()
	if d.objstms == nil || d.stmLen > objStreamBudget {
		d.objstms = make(map[objKey]*objStream)
		d.stmLen = 0
	}
	d.objstms[key] = os
	d.stmLen += int64(len(data))
	d.mu.Unlock()
	return os, nil
}

func (d *Document) loadCompressed(num int, e xrefEntry, rev, depth int) (Object, error) {
	if int(e.a) == num {
		return nil, formatErr(num, -1, "object %d is stored in itself", num)
	}
	os, err := d.objStream(int(e.a), rev, depth+1)
	if err != nil {
		return nil, err
	}
	idx := int(e.b)
	if idx < 0 || idx >= len(os.nums) || os.nums[idx] != num {
		// The index in the cross-reference entry is only a hint; the object stream's own header decides.
		if idx = os.find(num); idx < 0 {
			d.note(DiagWarning, num, -1, "object %d is not in object stream %d", num, e.a)
			return nil, nil
		}
	}
	pos := os.first + os.offs[idx]
	if pos >= len(os.data) {
		return nil, formatErr(num, -1, "object %d lies outside object stream %d", num, e.a)
	}
	p := newParser(os.data, d, rev)
	defer p.release()
	p.lx.SetPos(pos)
	v, _, err := p.next()
	if err != nil && err != errEnd {
		return nil, err
	}
	return withIdentity(v, Ref{Number: num}), nil
}
