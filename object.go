package onepdf

import (
	"iter"
	"math"
)

// Object is a PDF object (ISO 32000-2 7.3): one of Bool, Int, Real, String,
// Name, Ref, *Array, *Dict or *Stream. The PDF null object is the Go value nil.
//
// The set is closed: only this package defines Object types.
type Object interface {
	isObject()
}

// Bool is a PDF boolean.
type Bool bool

// Int is a PDF integer. A number written with more digits than 64 bits can hold is clamped to the 64-bit range.
type Int int64

// Real is a PDF real number.
type Real float64

// String is a PDF string: the bytes after escape and hexadecimal decoding, never text.
// Text reads them as a PDF text string.
type String string

// Name is a PDF name without its leading slash, after "#xx" decoding. A name
// whose bytes are not valid UTF-8 is read as Latin-1 (the family rule for names), so a
// Name read from a file is always valid UTF-8.
type Name string

// Ref is an indirect reference (7.3.10): object number and generation.
// Object numbers start at 1; the zero Ref refers to no object.
type Ref struct {
	Number     int
	Generation int
}

// IsZero reports whether r is the zero Ref, which names no object.
func (r Ref) IsZero() bool { return r.Number == 0 }

func (Bool) isObject()    {}
func (Int) isObject()     {}
func (Real) isObject()    {}
func (String) isObject()  {}
func (Name) isObject()    {}
func (Ref) isObject()     {}
func (*Array) isObject()  {}
func (*Dict) isObject()   {}
func (*Stream) isObject() {}

// Array is a PDF array (7.3.6). Elements are kept as read: a reference stays a
// Ref until a getter resolves it.
type Array struct {
	doc   *Document
	rev   int
	ref   Ref // set when the array is an indirect object's value
	own   int // number of the indirect object this array lives in (-1: the trailer), when the document is editable
	items []Object
}

// NewArray returns an array holding items. It belongs to no document, so its
// getters leave references unresolved.
func NewArray(items ...Object) *Array {
	return &Array{items: append([]Object(nil), items...)}
}

// Len returns the number of elements.
func (a *Array) Len() int {
	if a == nil {
		return 0
	}
	return len(a.items)
}

// Raw returns element i as stored, a Ref left unresolved. An index out of
// range, and a null element, give nil.
func (a *Array) Raw(i int) Object {
	if a == nil || i < 0 || i >= len(a.items) {
		return nil
	}
	return a.items[i]
}

// Get returns element i with references followed. An index out of range, a
// null element and a reference to nothing give nil.
func (a *Array) Get(i int) Object {
	if a == nil {
		return nil
	}
	return a.doc.resolveAt(a.Raw(i), a.rev)
}

// Append adds an element to an array being built. It is for arrays being built: on one that
// belongs to a document it skips the edit checks and the change record. Use Add there.
func (a *Array) Append(v Object) { a.items = append(a.items, v) }

// All yields every element as stored, in order.
func (a *Array) All() iter.Seq2[int, Object] {
	return func(yield func(int, Object) bool) {
		if a == nil {
			return
		}
		for i, v := range a.items {
			if !yield(i, v) {
				return
			}
		}
	}
}

// Resolved yields every element with references followed.
func (a *Array) Resolved() iter.Seq2[int, Object] {
	return func(yield func(int, Object) bool) {
		if a == nil {
			return
		}
		for i := range a.items {
			if !yield(i, a.Get(i)) {
				return
			}
		}
	}
}

// Int returns element i as an integer. A real is truncated toward zero; any
// other type, and a missing element, give def.
func (a *Array) Int(i int, def int64) int64 { return toInt(a.Get(i), def) }

// Real returns element i as a real; an integer converts. Anything else gives def.
func (a *Array) Real(i int, def float64) float64 { return toReal(a.Get(i), def) }

// Name returns element i when it is a name, and "" otherwise; ok says which.
func (a *Array) Name(i int) (name Name, ok bool) {
	n, ok := a.Get(i).(Name)
	return n, ok
}

// Ref returns the reference this array was read through, if it is an indirect
// object's value; otherwise the zero Ref.
func (a *Array) Ref() Ref {
	if a == nil {
		return Ref{}
	}
	return a.ref
}

// Dict is a PDF dictionary (7.3.7). Entries keep the order of the file. A key
// given twice keeps its first position and its last value. An entry whose
// value is null is treated as absent (ISO 32000-2 7.3.7).
type Dict struct {
	doc  *Document
	rev  int
	ref  Ref
	own  int // number of the indirect object this dictionary lives in (-1: the trailer), when the document is editable
	keys []string
	vals []Object
	idx  map[string]int // built for larger dictionaries; read-only after parsing
}

// NewDict returns an empty dictionary that belongs to no document.
func NewDict() *Dict { return &Dict{} }

const dictIndexMin = 12

func (d *Dict) find(key string) int {
	if d == nil {
		return -1
	}
	if d.idx != nil {
		if i, ok := d.idx[key]; ok {
			return i
		}
		return -1
	}
	for i, k := range d.keys {
		if k == key {
			return i
		}
	}
	return -1
}

// Len returns the number of entries.
func (d *Dict) Len() int {
	if d == nil {
		return 0
	}
	return len(d.keys)
}

// Has reports whether key is present, even with a null value.
func (d *Dict) Has(key string) bool { return d.find(key) >= 0 }

// Raw returns the value of key as stored, a Ref left unresolved. A missing key
// and a null value give nil.
func (d *Dict) Raw(key string) Object {
	i := d.find(key)
	if i < 0 {
		return nil
	}
	return d.vals[i]
}

// Get returns the value of key with references followed. A missing key, a null
// value and a reference to nothing give nil.
func (d *Dict) Get(key string) Object {
	if d == nil {
		return nil
	}
	return d.doc.resolveAt(d.Raw(key), d.rev)
}

// Set stores v under key on a dictionary being built, replacing an earlier
// value. It is for dictionaries being built: on one that belongs to a document it
// skips the edit checks and the change record, so the change may not be saved. Use Put there.
func (d *Dict) Set(key string, v Object) {
	if i := d.find(key); i >= 0 {
		d.vals[i] = v
		return
	}
	d.keys = append(d.keys, key)
	d.vals = append(d.vals, v)
	if d.idx != nil {
		d.idx[key] = len(d.keys) - 1
	}
}

// Delete removes key from a dictionary being built; see Set for dictionaries that belong to a document (use Remove).
func (d *Dict) Delete(key string) {
	i := d.find(key)
	if i < 0 {
		return
	}
	d.keys = append(d.keys[:i], d.keys[i+1:]...)
	d.vals = append(d.vals[:i], d.vals[i+1:]...)
	d.idx = nil
	if len(d.keys) >= dictIndexMin {
		d.buildIndex()
	}
}

func (d *Dict) buildIndex() {
	d.idx = make(map[string]int, len(d.keys))
	for i, k := range d.keys {
		d.idx[k] = i
	}
}

// Keys returns the keys in file order.
func (d *Dict) Keys() []string {
	if d == nil {
		return nil
	}
	return append([]string(nil), d.keys...)
}

// All yields every entry as stored, in file order.
func (d *Dict) All() iter.Seq2[string, Object] {
	return func(yield func(string, Object) bool) {
		if d == nil {
			return
		}
		for i, k := range d.keys {
			if !yield(k, d.vals[i]) {
				return
			}
		}
	}
}

// Int returns the value of key as an integer. A real is truncated toward
// zero; any other type, a null and a missing key give def.
func (d *Dict) Int(key string, def int64) int64 { return toInt(d.Get(key), def) }

// Real returns the value of key as a real; an integer converts. Anything else gives def.
func (d *Dict) Real(key string, def float64) float64 { return toReal(d.Get(key), def) }

// Bool returns the value of key when it is a boolean, and def otherwise.
func (d *Dict) Bool(key string, def bool) bool {
	if b, ok := d.Get(key).(Bool); ok {
		return bool(b)
	}
	return def
}

// Name returns the value of key when it is a name; ok is false for any other type.
func (d *Dict) Name(key string) (name Name, ok bool) {
	n, ok := d.Get(key).(Name)
	return n, ok
}

// String returns the value of key when it is a string; ok is false for any other type.
func (d *Dict) String(key string) (s String, ok bool) {
	v, ok := d.Get(key).(String)
	return v, ok
}

// Array returns the value of key when it is an array, and nil otherwise.
func (d *Dict) Array(key string) *Array {
	a, _ := d.Get(key).(*Array)
	return a
}

// Dict returns the value of key when it is a dictionary, or the dictionary of
// a stream; otherwise nil.
func (d *Dict) Dict(key string) *Dict {
	switch v := d.Get(key).(type) {
	case *Dict:
		return v
	case *Stream:
		return v.dict
	}
	return nil
}

// Stream returns the value of key when it is a stream, and nil otherwise.
func (d *Dict) Stream(key string) *Stream {
	s, _ := d.Get(key).(*Stream)
	return s
}

// Ref returns the reference this dictionary was read through, if it is an
// indirect object's value; otherwise the zero Ref.
func (d *Dict) Ref() Ref {
	if d == nil {
		return Ref{}
	}
	return d.ref
}

func toInt(v Object, def int64) int64 {
	switch n := v.(type) {
	case Int:
		return int64(n)
	case Real:
		f := float64(n)
		switch {
		case math.IsNaN(f):
			return def
		case f >= math.MaxInt64:
			return math.MaxInt64
		case f <= math.MinInt64:
			return math.MinInt64
		}
		return int64(f)
	}
	return def
}

func toReal(v Object, def float64) float64 {
	switch n := v.(type) {
	case Int:
		return float64(n)
	case Real:
		return float64(n)
	}
	return def
}
