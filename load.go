package onepdf

import (
	"bytes"
	"errors"
	"sync"

	"recursiveai.org/go/onepdf/internal/lex"
)

// maxLoadDepth bounds nested loads: a stream length that is an indirect
// object, an object stream that sits in another object stream.
const maxLoadDepth = 8

// errNoObject is the error for a place that holds no object header; it is damage, so it matches ErrFormat.
var errNoObject error = &FormatError{Object: -1, Offset: -1, Message: "no object header"}

// loadObject returns object number num as revision rev has it. Missing, free
// and null objects give nil with no error.
func (d *Document) loadObject(num, rev, depth int) (Object, error) {
	if num <= 0 || depth > maxLoadDepth {
		return nil, nil
	}
	if rev > d.newest || rev < 0 {
		rev = d.newest
	}
	if err := d.charge(1); err != nil {
		return nil, err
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
	ck := makeCacheKey(cacheObject, key)
	if v, hit := d.cache.get(ck); hit {
		obj, _ := v.(Object)
		if editing {
			obj = d.ed.pin(d, num, obj)
		}
		return obj, nil
	}
	// Goroutines asking for the same object at once share one load. Only a
	// top-level call waits: a nested load (a stream length, an object
	// stream) never does, so two loads that need each other cannot deadlock.
	var fl *flight
	if depth == 0 {
		var led bool
		if fl, led = d.cache.begin(key); !led {
			if fl.err != nil {
				return nil, fl.err
			}
			obj := fl.obj
			if editing {
				obj = d.ed.pin(d, num, obj)
			}
			return obj, nil
		}
	}
	obj, err := d.loadEntry(num, e, key, rev, depth, fl)
	if err != nil {
		return nil, err
	}
	if editing {
		obj = d.ed.pin(d, num, obj)
	}
	return obj, nil
}

// panicOnInternalError makes loadEntry panic again after it has recorded a fault. Only the package's own
// tests set it, so that a fault they or a fuzz target reach is a failure and not a quiet error.
var panicOnInternalError bool

// loadEntry reads the object for a cache miss and stores it. fl is the flight
// this call leads, or nil; it is always ended.
func (d *Document) loadEntry(num int, e xrefEntry, key objKey, rev, depth int, fl *flight) (obj Object, err error) {
	if fl != nil {
		defer func() {
			// A fault while reading is reported as damage in this object, so that it reaches the
			// caller as an error and not as a panic, and the waiting loads get the same answer.
			if r := recover(); r != nil {
				obj, err = nil, formatErr(num, -1, "internal error while reading object %d: %v", num, r)
				d.cache.end(key, fl, obj, err)
				if panicOnInternalError {
					panic(r)
				}
				return
			}
			d.cache.end(key, fl, obj, err)
		}()
	}
	if e.kind == 1 {
		obj, err = d.loadInUse(num, e, rev, depth)
	} else {
		obj, err = d.loadCompressed(num, e, rev, depth)
	}
	if err != nil {
		d.note(DiagError, num, -1, "%v", err)
		return nil, err
	}
	var size int64
	if d.cfg.shared != nil {
		// Several prefixes are held at once within one bound, so what hangs
		// inside an object counts too.
		size = fullSize(obj)
	} else {
		size = approxSize(obj)
	}
	d.cache.putObject(makeCacheKey(cacheObject, key), obj, size)
	return obj, nil
}

// fullSize is approxSize with everything written directly inside o.
func fullSize(o Object) int64 {
	n := int64(0)
	stack := []Object{o}
	for len(stack) > 0 {
		o = stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		n += approxSize(o)
		switch v := o.(type) {
		case Name:
			n += int64(len(v))
		case *Dict:
			stack = append(stack, v.vals...)
		case *Array:
			stack = append(stack, v.items...)
		case *Stream:
			stack = append(stack, v.dict.vals...)
		}
	}
	return n
}

func approxSize(o Object) int64 {
	switch v := o.(type) {
	case String:
		return 32 + int64(len(v))
	case *Dict:
		return 64 + 48*int64(len(v.keys)) + spellingSize(v.written)
	case *Array:
		return 48 + 16*int64(len(v.items)) + spellingSize(v.written)
	case *Stream:
		return 128 + 48*int64(v.dict.Len()) + spellingSize(v.dict.written)
	}
	return 32
}

// spellingSize is what keeping how entries were written takes.
func spellingSize(written []string) int64 {
	n := 16 * int64(len(written))
	for _, s := range written {
		n += int64(len(s))
	}
	return n
}

func (d *Document) loadInUse(num int, e xrefEntry, rev, depth int) (Object, error) {
	gen := 0
	try := func(base int64) (Object, error) {
		obj, ref, err := d.readIndirectAt(e.a+base, num, rev, depth)
		if err != nil {
			return nil, err
		}
		gen = ref.Generation
		return withIdentity(obj, ref), nil
	}
	obj, err := try(d.base)
	first := err
	if errors.Is(err, errNoObject) {
		// The offset may count from the other origin (start of file or header).
		if d.base == 0 && d.hdrOff > 0 {
			obj, err = try(d.hdrOff)
		} else if d.base > 0 {
			obj, err = try(0)
		}
	}
	if errors.Is(err, errNoObject) {
		if werr := d.warn(num, e.a+d.base, "the cross-reference offset does not point at object %d", num); werr != nil {
			return nil, werr
		}
		return d.repairObject(num, rev, depth, err)
	}
	if err != nil {
		return nil, err
	}
	if first != nil {
		d.flawed(num, "object %d is not at its offset as the file counts them", num)
	}
	if gen != int(e.b) {
		d.flawed(num, "the header of object %d gives another generation than the cross-reference data", num)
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
	if abs < 0 || abs >= d.src.size() {
		return nil, Ref{}, errNoObject
	}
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
		v, kw, err := p.next()
		if err != nil && err != errEnd {
			return false, err
		}
		if p.lx.RanOff() && !atEnd {
			return true, nil
		}
		obj = v
		if p.latinName {
			d.markLatinName(ref.Number)
		}
		if p.noting && (p.unsure() || kw != "" && kw != "endobj") {
			d.flawed(ref.Number, "object %d is not written in the standard form", ref.Number)
		}
		if p.recovered {
			if werr := d.warn(ref.Number, abs, "object %d has damaged syntax in an array or dictionary (not closed, a stray closer, or a key without a value)", ref.Number); werr != nil {
				return false, werr
			}
		}
		t := p.lx.Next()
		isStream := t.Kind == lex.Keyword && string(t.Bytes) == "stream"
		if p.noting {
			_, only := v.(Ref)
			if only || oddComment(buf[:min(t.End, len(buf))]) {
				d.flawed(ref.Number, "object %d is only a reference, or holds a comment of other than printable characters", ref.Number)
			}
		}
		if _, isDict := v.(*Dict); !isStream || !isDict {
			// ISO 32000-2 7.3.10: the value is followed by endobj. Anything else is read past.
			if !(t.Kind == lex.Keyword && string(t.Bytes) == "endobj") && !p.recovered {
				if p.lx.RanOff() && !atEnd {
					return true, nil
				}
				if p.noting && kw == "endobj" {
					d.damage.Add(1) // an empty object, which every reader takes for null
				} else if werr := d.warn(ref.Number, abs, "object %d is not followed by endobj", ref.Number); werr != nil {
					return false, werr
				}
			}
		}
		if dc, ok := v.(*Dict); ok {
			if isStream {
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
				if p.noting && !(q < len(buf) && buf[q] == '\n' || q+1 < len(buf) && buf[q] == '\r' && buf[q+1] == '\n') {
					d.flawed(ref.Number, "the stream of object %d does not start on a line of its own", ref.Number)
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
			// What the file stores after the keyword is kept apart, so a conversion that drops the reference can keep it.
			if n, err := d.streamLength(dict, ref.Number, dataFrom, rev, depth); err == nil {
				s.extN = n
			}
		} else {
			n, err := d.streamLength(dict, ref.Number, dataFrom, rev, depth)
			if err != nil {
				return nil, Ref{}, err
			}
			s.n = n
			d.streamEnds(ref.Number, dataFrom+n)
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
func (d *Document) streamLength(dict *Dict, num int, start int64, rev, depth int) (int64, error) {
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
		return length, nil
	}
	if err := d.warn(num, start, "the stream's /Length (%d) is wrong; the data ends at the next endstream", length); err != nil {
		return 0, err
	}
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
			return end - start, nil
		}
	}
	return size - start, nil
}

// endstreamAt reports whether "endstream" (or, for a writer that forgot it, "endobj") follows pos after white space.
func (d *Document) endstreamAt(pos int64) bool {
	buf, err := d.src.window(pos, 32)
	if err != nil {
		return false
	}
	i := 0
	for i < len(buf) && i <= 16 && lex.IsSpace(buf[i]) {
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
		return nil, d.warn(container, -1, "object stream %d is missing; its objects read as null", container)
	}
	key := objKey{num: container, rev: rev, e: e}
	if v, hit := d.cache.get(makeCacheKey(cacheObjStm, key)); hit {
		return v.(*objStream), nil
	}
	v, err := d.loadObject(container, rev, depth)
	if err != nil {
		return nil, err
	}
	s, ok := v.(*Stream)
	if !ok {
		return nil, d.warn(container, -1, "object %d is not an object stream; its objects read as null", container)
	}
	data, err := s.Decode()
	if err != nil {
		d.flawed(container, "object stream %d cannot be decoded in full", container)
	}
	if err != nil && len(data) == 0 {
		if errors.Is(err, ErrLimit) {
			return nil, err
		}
		return nil, d.warn(container, -1, "object stream %d cannot be decoded (%s); its objects read as null", container, causeText(err))
	}
	os, err := d.readObjStmHeader(container, data, s.dict.IntOr("N", -1), s.dict.IntOr("First", -1))
	if err != nil {
		return nil, err
	}
	d.objStmClean(container, s, os)
	d.cache.putObject(makeCacheKey(cacheObjStm, key), os, int64(len(data))+16*int64(len(os.nums)))
	return os, nil
}

func (d *Document) loadCompressed(num int, e xrefEntry, rev, depth int) (Object, error) {
	if int(e.a) == num {
		return nil, formatErr(num, -1, "object %d is stored in itself", num)
	}
	os, err := d.objStream(int(e.a), rev, depth+1)
	if err != nil || os == nil {
		return nil, err
	}
	idx := int(e.b)
	if idx < 0 || idx >= len(os.nums) || os.nums[idx] != num {
		d.flawed(num, "object %d is not where the cross-reference data says in object stream %d", num, e.a)
		// The index in the cross-reference entry is only a hint; the object stream's own header decides.
		if idx = os.find(num); idx < 0 {
			d.note(DiagWarning, num, -1, "object %d is not in object stream %d", num, e.a)
			return nil, nil
		}
	}
	pos := os.first + os.offs[idx]
	if pos >= len(os.data) {
		d.flawed(num, "object %d lies outside its object stream", num)
		return nil, formatErr(num, -1, "object %d lies outside object stream %d", num, e.a)
	}
	p := newParser(os.data, d, rev)
	defer p.release()
	p.lx.SetPos(pos)
	v, kw, err := p.next()
	if err != nil && err != errEnd {
		return nil, err
	}
	end := len(os.data)
	if idx+1 < len(os.offs) {
		end = os.first + os.offs[idx+1]
	}
	d.memberEnds(p, num, pos, end, v, kw, err)
	if p.latinName {
		d.markLatinName(num)
	}
	return withIdentity(v, Ref{Number: num}), nil
}
