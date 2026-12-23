package onepdf

import (
	"recursiveai.org/go/onepdf/internal/writer"
)

// objEncoder serialises objects (ISO 32000-2 7.3). Nesting is walked with an
// explicit stack, so the depth of the value never becomes the depth of the
// call stack, and it is refused beyond maxDepth.
type objEncoder struct {
	buf      []byte
	maxDepth int
	// ref maps a reference found in a value to the reference to write; ok false writes null.
	ref func(Ref) (Ref, bool)
	// str, when set, transforms every string as it is written (encryption).
	str func(String) String
	// old, when set, is how the object about to be encoded was written in the file
	// (see write_spelling.go); encode uses it once.
	old     *spelling
	spelled *spellingReader // set with old, to decode its tokens
	stack   []encFrame
}

type encFrame struct {
	arr  *Array
	dict *Dict
	i    int
	old  *spelling   // of a dictionary
	item []*spelling // of an array, one for each item
}

// encode appends o to e.buf.
func (e *objEncoder) encode(o Object) error {
	e.stack = e.stack[:0]
	cur, old := o, e.old
	e.old = nil
	for {
		switch v := cur.(type) {
		case *Dict:
			if len(e.stack) >= e.maxDepth && e.maxDepth > 0 {
				return limitErr("MaxNesting", int64(e.maxDepth))
			}
			e.buf = append(e.buf, '<', '<')
			f := encFrame{dict: v}
			if old != nil && old.kind == spelledDict {
				f.old = old
			}
			e.stack = append(e.stack, f)
		case *Array:
			if len(e.stack) >= e.maxDepth && e.maxDepth > 0 {
				return limitErr("MaxNesting", int64(e.maxDepth))
			}
			e.buf = append(e.buf, '[')
			f := encFrame{arr: v}
			if old != nil && old.kind == spelledArray {
				f.item = e.spelled.matchItems(v.items, old.items)
			}
			e.stack = append(e.stack, f)
		default:
			e.scalar(cur, old)
		}
		for {
			if len(e.stack) == 0 {
				return nil
			}
			f := &e.stack[len(e.stack)-1]
			if f.arr != nil {
				if f.i < len(f.arr.items) {
					if f.i > 0 {
						e.buf = append(e.buf, ' ')
					}
					cur, old = f.arr.items[f.i], nil
					if f.item != nil {
						old = f.item[f.i]
					}
					f.i++
					break
				}
				e.buf = append(e.buf, ']')
			} else {
				found := false
				for f.i < len(f.dict.keys) {
					i := f.i
					f.i++
					if f.dict.vals[i] == nil {
						continue
					}
					name, was := f.old.entry(f.dict.keys[i])
					if name != nil {
						e.buf = append(e.buf, name...)
					} else {
						e.buf = writer.AppendName(e.buf, f.dict.keys[i])
					}
					e.buf = append(e.buf, ' ')
					cur, old = f.dict.vals[i], was
					found = true
					break
				}
				if found {
					break
				}
				e.nulls(f.dict, f.old)
				e.buf = append(e.buf, '>', '>')
			}
			e.stack = e.stack[:len(e.stack)-1]
		}
	}
}

// nulls writes the entries the file gave as null and d still has no value for.
// They mean nothing (ISO 32000-2 7.3.7), but leaving one out changes how the
// object is written.
func (e *objEncoder) nulls(d *Dict, old *spelling) {
	if old == nil {
		return
	}
	for _, x := range old.entries {
		if x.value.kind == spelledNull && x.name != nil && d.Raw(string(x.key)) == nil {
			e.buf = append(e.buf, x.name...)
			e.buf = append(e.buf, " null"...)
		}
	}
}

// scalar writes o, in the bytes of old where those read as what is to be written.
func (e *objEncoder) scalar(o Object, old *spelling) {
	switch v := o.(type) {
	case nil:
		e.buf = append(e.buf, "null"...)
	case Bool:
		if v {
			e.buf = append(e.buf, "true"...)
		} else {
			e.buf = append(e.buf, "false"...)
		}
	case Int:
		if e.spelled.reads(old, v) {
			e.buf = append(e.buf, old.text...)
			return
		}
		e.buf = writer.AppendInt(e.buf, int64(v))
	case Real:
		if e.spelled.reads(old, v) {
			e.buf = append(e.buf, old.text...)
			return
		}
		e.buf = writer.AppendReal(e.buf, float64(v))
	case String:
		if e.str != nil {
			v = e.str(v)
		}
		if e.spelled.reads(old, v) {
			e.buf = append(e.buf, old.text...)
			return
		}
		e.buf = writer.AppendString(e.buf, string(v))
	case Name:
		if e.spelled.reads(old, v) {
			e.buf = append(e.buf, old.text...)
			return
		}
		e.buf = writer.AppendName(e.buf, string(v))
	case Ref:
		e.ref0(v, old)
	case *Stream:
		// A stream is only ever an object of its own; one met inside a container is written as the reference it has.
		if v != nil {
			e.ref0(v.ref, old)
		} else {
			e.buf = append(e.buf, "null"...)
		}
	default:
		e.buf = append(e.buf, "null"...)
	}
}

func (e *objEncoder) ref0(r Ref, old *spelling) {
	if e.ref != nil {
		n, ok := e.ref(r)
		if !ok {
			e.buf = append(e.buf, "null"...)
			return
		}
		r = n
	}
	if r.Number <= 0 {
		e.buf = append(e.buf, "null"...)
		return
	}
	if e.spelled.readsRef(old, r) {
		e.buf = append(e.buf, old.text...)
		e.buf = append(e.buf, ' ')
		e.buf = append(e.buf, old.gen...)
		e.buf = append(e.buf, ' ', 'R')
		return
	}
	e.buf = writer.AppendInt(e.buf, int64(r.Number))
	e.buf = append(e.buf, ' ')
	e.buf = writer.AppendInt(e.buf, int64(r.Generation))
	e.buf = append(e.buf, ' ', 'R')
}
