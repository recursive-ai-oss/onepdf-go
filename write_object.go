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
	str   func(String) String
	stack []encFrame
}

type encFrame struct {
	arr  *Array
	dict *Dict
	i    int
}

// encode appends o to e.buf.
func (e *objEncoder) encode(o Object) error {
	e.stack = e.stack[:0]
	cur := o
	for {
		switch v := cur.(type) {
		case *Dict:
			if len(e.stack) >= e.maxDepth && e.maxDepth > 0 {
				return limitErr("MaxNesting", int64(e.maxDepth))
			}
			e.buf = append(e.buf, '<', '<')
			e.stack = append(e.stack, encFrame{dict: v})
		case *Array:
			if len(e.stack) >= e.maxDepth && e.maxDepth > 0 {
				return limitErr("MaxNesting", int64(e.maxDepth))
			}
			e.buf = append(e.buf, '[')
			e.stack = append(e.stack, encFrame{arr: v})
		default:
			e.scalar(cur)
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
					cur = f.arr.items[f.i]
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
					e.buf = writer.AppendName(e.buf, f.dict.keys[i])
					e.buf = append(e.buf, ' ')
					cur = f.dict.vals[i]
					found = true
					break
				}
				if found {
					break
				}
				e.buf = append(e.buf, '>', '>')
			}
			e.stack = e.stack[:len(e.stack)-1]
		}
	}
}

func (e *objEncoder) scalar(o Object) {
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
		e.buf = writer.AppendInt(e.buf, int64(v))
	case Real:
		e.buf = writer.AppendReal(e.buf, float64(v))
	case String:
		if e.str != nil {
			v = e.str(v)
		}
		e.buf = writer.AppendString(e.buf, string(v))
	case Name:
		e.buf = writer.AppendName(e.buf, string(v))
	case Ref:
		e.ref0(v)
	case *Stream:
		// A stream is only ever an object of its own; one met inside a container is written as the reference it has.
		if v != nil {
			e.ref0(v.ref)
		} else {
			e.buf = append(e.buf, "null"...)
		}
	default:
		e.buf = append(e.buf, "null"...)
	}
}

func (e *objEncoder) ref0(r Ref) {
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
	e.buf = writer.AppendInt(e.buf, int64(r.Number))
	e.buf = append(e.buf, ' ')
	e.buf = writer.AppendInt(e.buf, int64(r.Generation))
	e.buf = append(e.buf, ' ', 'R')
}
