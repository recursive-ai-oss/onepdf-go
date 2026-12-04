package onepdf

// The editing view: a document opened with WithEditing keeps every object it
// reads in memory, so that a change made through a dictionary, array or stream
// is the change that is saved. Each change marks the indirect object it lives
// in, however deeply nested the changed value is, which is what an incremental
// save writes.

import (
	"slices"

	"recursiveai.org/go/onepdf/internal/deflate"
)

// editState is the record of changes made to a document.
type editState struct {
	pinned  map[int]Object // the current value of every object read or written in the newest revision
	dirty   map[int]bool   // objects changed or added since the document was opened
	freed   map[int]bool   // objects removed since the document was opened
	next    int            // the next object number to hand out
	trailer bool           // the trailer was changed
	hold    int            // while above zero, an edit keeps the flattened page tree (see pageopsHold)
}

// trailerOwner is the owner number of a value that lives directly in the trailer.
const trailerOwner = -1

func newEditState(d *Document) *editState {
	e := &editState{pinned: map[int]Object{}, dirty: map[int]bool{}, freed: map[int]bool{}, next: d.objects}
	if e.next < 1 {
		e.next = 1
	}
	return e
}

// lookup returns the pinned value of num, and whether the edit state decides it (pinned or freed).
func (e *editState) lookup(d *Document, num int) (Object, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if e.freed[num] {
		return nil, true
	}
	v, ok := e.pinned[num]
	return v, ok
}

// pin remembers a freshly read object and returns the instance to use: the
// first one pinned when two readers raced.
func (e *editState) pin(d *Document, num int, o Object) Object {
	if o == nil {
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if v, ok := e.pinned[num]; ok {
		return v
	}
	editSetOwner(o, num, d, d.newest)
	e.pinned[num] = o
	return o
}

// Editable reports whether the document was opened with WithEditing.
func (d *Document) Editable() bool { return d.ed != nil }

// editCheck says whether an object read at revision rev may change.
func (d *Document) editCheck(rev int) error {
	if d.ed == nil {
		return editErr("the document was not opened with WithEditing")
	}
	if rev != d.newest {
		return editErr("the object belongs to an earlier revision")
	}
	return nil
}

// markDirty records that the indirect object owner (or the trailer) changed.
func (d *Document) markDirty(owner int) {
	if d.ed == nil {
		return
	}
	d.mu.Lock()
	switch {
	case owner > 0:
		d.ed.dirty[owner] = true
	case owner == trailerOwner:
		d.ed.trailer = true
	}
	d.mu.Unlock()
	d.editInvalidate()
}

// editInvalidate drops what the document computed from objects that have now changed: the page count,
// the flattened page tree and the catalog data of the model. They are rebuilt on next use. Pages and
// other views taken earlier are not refreshed; take them again.
func (d *Document) editInvalidate() {
	d.mu.Lock()
	if d.ed == nil || d.ed.hold == 0 {
		delete(d.pages, d.newest)
		d.pageTab = pageTable{}
	}
	d.mu.Unlock()
	d.model.mu.Lock()
	d.model.labels, d.model.labelsDone, d.model.dests = nil, false, nil
	d.model.mu.Unlock()
}

// editSetOwner binds o and every container nested in it to document d at
// revision rev, owned by the indirect object owner. It walks with an explicit stack.
func editSetOwner(o Object, owner int, d *Document, rev int) {
	stack := []Object{o}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		switch v := cur.(type) {
		case *Dict:
			v.doc, v.rev, v.own = d, rev, owner
			for _, x := range v.vals {
				stack = pushContainer(stack, x)
			}
		case *Array:
			v.doc, v.rev, v.own = d, rev, owner
			for _, x := range v.items {
				stack = pushContainer(stack, x)
			}
		case *Stream:
			v.dict.doc, v.dict.rev, v.dict.own = d, rev, owner
			for _, x := range v.dict.vals {
				stack = pushContainer(stack, x)
			}
		}
	}
}

func pushContainer(stack []Object, x Object) []Object {
	switch x.(type) {
	case *Dict, *Array:
		return append(stack, x)
	}
	return stack
}

// editBind attaches a stream value that belongs to no document to d as object num.
func (d *Document) editBindStream(s *Stream, num int) {
	s.doc, s.rev, s.ref, s.mem = d, d.newest, Ref{Number: num}, true
	s.dict.ref = s.ref
	editSetOwner(s, num, d, d.newest)
}

// adoptValue prepares v to be stored in a container of document doc that lives in the indirect object
// owner. A value that is already an indirect object of doc is stored as its reference; a stream with no
// document becomes a new object; a direct container without a document joins doc; a direct container
// that is already stored elsewhere is copied. A value of another document is refused. doc may be nil,
// for a container that is being built.
func adoptValue(doc *Document, owner int, v Object) (Object, error) {
	switch x := v.(type) {
	case *Dict:
		switch {
		case x == nil:
			return nil, nil
		case !x.ref.IsZero() && (doc == nil || x.doc == doc):
			return x.ref, nil
		case doc == nil:
			return x, nil
		case x.doc != nil && x.doc != doc:
			return nil, argErr("the dictionary belongs to another document")
		case x.doc == nil:
			editSetOwner(x, owner, doc, doc.newest)
			return x, nil
		case x.own != 0:
			return editClone(x)
		}
		editSetOwner(x, owner, doc, doc.newest)
		return x, nil
	case *Array:
		switch {
		case x == nil:
			return nil, nil
		case !x.ref.IsZero() && (doc == nil || x.doc == doc):
			return x.ref, nil
		case doc == nil:
			return x, nil
		case x.doc != nil && x.doc != doc:
			return nil, argErr("the array belongs to another document")
		case x.doc == nil:
			editSetOwner(x, owner, doc, doc.newest)
			return x, nil
		case x.own != 0:
			return editClone(x)
		}
		editSetOwner(x, owner, doc, doc.newest)
		return x, nil
	case *Stream:
		switch {
		case x == nil:
			return nil, nil
		case !x.ref.IsZero() && (doc == nil || x.doc == doc):
			return x.ref, nil
		case doc == nil:
			return x, nil
		case x.doc != nil:
			return nil, argErr("the stream belongs to another document")
		}
		return doc.AddObject(x)
	}
	return v, nil
}

// editClone copies a direct container and everything direct inside it, as a value that belongs to no document.
func editClone(o Object) (Object, error) { return editCloneDepth(o, 0) }

func editCloneDepth(o Object, depth int) (Object, error) {
	if depth > 256 {
		return nil, limitErr("MaxNesting", 256)
	}
	switch v := o.(type) {
	case *Dict:
		c := &Dict{keys: slices.Clone(v.keys), vals: make([]Object, len(v.vals))}
		for i, x := range v.vals {
			y, err := editCloneDepth(x, depth+1)
			if err != nil {
				return nil, err
			}
			c.vals[i] = y
		}
		if len(c.keys) >= dictIndexMin {
			c.buildIndex()
		}
		return c, nil
	case *Array:
		c := &Array{items: make([]Object, len(v.items))}
		for i, x := range v.items {
			y, err := editCloneDepth(x, depth+1)
			if err != nil {
				return nil, err
			}
			c.items[i] = y
		}
		return c, nil
	}
	return o, nil
}

// ---- dictionaries -------------------------------------------------------------------------------

func (d *Dict) editCheck() error {
	if d == nil {
		return argErr("nil dictionary")
	}
	if d.doc == nil {
		return nil
	}
	return d.doc.editCheck(d.rev)
}

func (d *Dict) touch() {
	if d.doc != nil {
		d.doc.markDirty(d.own)
	}
}

// Set stores v under key and records the change. A nil v removes the key (a
// null value is never stored, ISO 32000-2 7.3.7). A dictionary, array or stream that is
// already an indirect object of the same document is stored as its reference;
// a stream that belongs to no document is added to this one as a new object
// and stored as its reference; a direct dictionary or array joins the
// document (the caller keeps editing it through the same value, and a value
// already stored elsewhere is copied instead). A value of another document is
// refused with ErrArgument, copy it first.
//
// On a dictionary that belongs to a document, Set needs a document opened with
// WithEditing and an object of its newest revision, and returns ErrNotEditable
// otherwise. On a dictionary that belongs to no document (NewDict), or to a
// document being built (New), it never fails with ErrNotEditable, as
// bytes.Buffer.Write never fails: callers building such a value may ignore the
// error when they pass values of their own.
func (d *Dict) Set(key string, v Object) error {
	if err := d.editCheck(); err != nil {
		return err
	}
	if v == nil {
		d.removeKey(key)
		d.touch()
		return nil
	}
	a, err := adoptValue(d.doc, d.own, v)
	if err != nil {
		return err
	}
	if a == nil {
		d.removeKey(key)
	} else {
		d.set(key, a)
	}
	d.touch()
	return nil
}

// Delete removes key and records the change. Removing a key that is absent is not an error.
// It fails like Set on a document that cannot be edited.
func (d *Dict) Delete(key string) error {
	if err := d.editCheck(); err != nil {
		return err
	}
	d.removeKey(key)
	d.touch()
	return nil
}

func (d *Dict) removeKey(key string) { d.del(key) }

// ---- arrays -------------------------------------------------------------------------------------

func (a *Array) editCheck() error {
	if a == nil {
		return argErr("nil array")
	}
	if a.doc == nil {
		return nil
	}
	return a.doc.editCheck(a.rev)
}

func (a *Array) touch() {
	if a.doc != nil {
		a.doc.markDirty(a.own)
	}
}

func (a *Array) adopt(v Object) (Object, error) {
	if v == nil {
		return nil, nil
	}
	return adoptValue(a.doc, a.own, v)
}

// Append adds the elements at the end and records the change; each is treated as
// Dict.Set treats a value, and a nil element is stored as the null object. If any
// value is refused nothing is added. On an array that belongs to no document, or
// to one being built, it never fails with ErrNotEditable.
func (a *Array) Append(v ...Object) error {
	if err := a.editCheck(); err != nil {
		return err
	}
	adopted := make([]Object, len(v))
	for i, x := range v {
		y, err := a.adopt(x)
		if err != nil {
			return err
		}
		adopted[i] = y
	}
	a.items = append(a.items, adopted...)
	a.touch()
	return nil
}

// Insert stores v before element i, which may be Len to append. An index out
// of range is ErrArgument.
func (a *Array) Insert(i int, v Object) error {
	if err := a.editCheck(); err != nil {
		return err
	}
	if i < 0 || i > len(a.items) {
		return argErr("array index %d out of range 0..%d", i, len(a.items))
	}
	x, err := a.adopt(v)
	if err != nil {
		return err
	}
	a.items = slices.Insert(a.items, i, x)
	a.touch()
	return nil
}

// SetAt replaces element i. An index out of range is ErrArgument.
func (a *Array) SetAt(i int, v Object) error {
	if err := a.editCheck(); err != nil {
		return err
	}
	if i < 0 || i >= len(a.items) {
		return argErr("array index %d out of range 0..%d", i, len(a.items)-1)
	}
	x, err := a.adopt(v)
	if err != nil {
		return err
	}
	a.items[i] = x
	a.touch()
	return nil
}

// RemoveAt deletes element i. An index out of range is ErrArgument.
func (a *Array) RemoveAt(i int) error {
	if err := a.editCheck(); err != nil {
		return err
	}
	if i < 0 || i >= len(a.items) {
		return argErr("array index %d out of range 0..%d", i, len(a.items)-1)
	}
	a.items = slices.Delete(a.items, i, i+1)
	a.touch()
	return nil
}

// Clear deletes every element.
func (a *Array) Clear() error {
	if err := a.editCheck(); err != nil {
		return err
	}
	clear(a.items)
	a.items = a.items[:0]
	a.touch()
	return nil
}

// ---- streams ------------------------------------------------------------------------------------

func (s *Stream) editCheck() error {
	if s == nil {
		return argErr("nil stream")
	}
	if s.doc == nil {
		return nil
	}
	return s.doc.editCheck(s.rev)
}

// SetData replaces the stream's data with data, which is taken as the
// unfiltered content. The /Filter and /DecodeParms entries are removed and,
// when compress is set, the data is stored Flate-compressed with /Filter
// /FlateDecode. /Length is written at save time.
//
// It works on streams being built (NewStream) and, like Dict.Set, on streams
// of a document opened with WithEditing.
func (s *Stream) SetData(data []byte, compress bool) error {
	if err := s.editCheck(); err != nil {
		return err
	}
	if err := s.dict.Delete("Filter"); err != nil {
		return err
	}
	if err := s.dict.Delete("DecodeParms"); err != nil {
		return err
	}
	stored := append([]byte(nil), data...)
	plain := stored
	if compress {
		stored = deflate.Zlib(stored)
		if err := s.dict.Set("Filter", Name("FlateDecode")); err != nil {
			return err
		}
	}
	s.setStored(stored)
	if compress {
		if s.doc == nil {
			s.plain = plain // kept until a document adopts the stream
		} else {
			s.primeDecoded(plain)
		}
	}
	return nil
}

// SetStoredBytes replaces the stream's stored bytes with data exactly as
// given. The caller keeps /Filter and /DecodeParms in step with them.
func (s *Stream) SetStoredBytes(data []byte) error {
	if err := s.editCheck(); err != nil {
		return err
	}
	s.setStored(append([]byte(nil), data...))
	return nil
}

// primeDecoded records that the stream's stored bytes decode to plain, which the caller owns no more, so the
// first read of a stream just written need not inflate what was just deflated. The size limit a decode would
// check still applies.
func (s *Stream) primeDecoded(plain []byte) {
	if s.doc == nil || len(plain) == 0 || !s.doc.cache.fits(int64(len(plain))) {
		return
	}
	if lim := bound(s.doc.limits.MaxDecodedStream); lim > 0 && int64(len(plain)) > lim {
		return
	}
	if st, ok := s.decodeStamp(); ok {
		s.doc.cache.putDecoded(s, st, plain, int64(len(plain))+64)
	}
}

func (s *Stream) setStored(b []byte) {
	s.plain = nil
	if b == nil {
		b = []byte{}
	}
	s.data, s.mem = b, true
	if s.doc != nil {
		s.doc.markDirty(s.dict.own)
	}
}

// ---- indirect objects ---------------------------------------------------------------------------

// AddObject stores v as a new indirect object, with the next free number and
// generation 0, and returns its reference. v is a dictionary, array, stream or
// a simple value; a stream that belongs to no document becomes this
// document's. A reference cannot be an object's value and nil cannot be
// stored; both are ErrArgument. An object that is already an indirect object
// of this document returns its own reference.
func (d *Document) AddObject(v Object) (Ref, error) {
	if err := d.editCheck(d.newest); err != nil {
		return Ref{}, err
	}
	switch x := v.(type) {
	case nil:
		return Ref{}, argErr("the null object cannot be stored")
	case Ref:
		return Ref{}, argErr("a reference cannot be the value of an object")
	case *Dict:
		if x == nil {
			return Ref{}, argErr("nil dictionary")
		}
		if x.doc == d && !x.ref.IsZero() {
			return x.ref, nil
		}
	case *Array:
		if x == nil {
			return Ref{}, argErr("nil array")
		}
		if x.doc == d && !x.ref.IsZero() {
			return x.ref, nil
		}
	case *Stream:
		if x == nil {
			return Ref{}, argErr("nil stream")
		}
		if x.doc == d && !x.ref.IsZero() {
			return x.ref, nil
		}
	}
	d.mu.Lock()
	num := d.ed.next
	if lim := d.limits.MaxObjects; lim > 0 && num >= lim {
		d.mu.Unlock()
		return Ref{}, limitErr("MaxObjects", int64(lim))
	}
	d.mu.Unlock()
	if err := d.editStore(num, v); err != nil {
		return Ref{}, err
	}
	d.mu.Lock()
	d.ed.next = num + 1
	d.objects = d.ed.next
	d.mu.Unlock()
	return Ref{Number: num}, nil
}

// SetObject replaces the content of object num, keeping its number and
// generation; v is taken as AddObject takes it. The number must be one the
// document has allotted (below ObjectCount), else ErrArgument.
func (d *Document) SetObject(num int, v Object) error {
	if err := d.editCheck(d.newest); err != nil {
		return err
	}
	if num < 1 || num >= d.ed.next {
		return argErr("object %d does not exist", num)
	}
	switch v.(type) {
	case nil:
		return argErr("the null object cannot be stored; use RemoveObject")
	case Ref:
		return argErr("a reference cannot be the value of an object")
	}
	if r := objectRef(v); !r.IsZero() && r.Number != num {
		return argErr("the value is already object %d", r.Number)
	}
	return d.editStore(num, v)
}

func objectRef(v Object) Ref {
	switch x := v.(type) {
	case *Dict:
		return x.ref
	case *Array:
		return x.ref
	case *Stream:
		return x.ref
	}
	return Ref{}
}

// editStore makes v the value of object num.
func (d *Document) editStore(num int, v Object) error {
	gen := 0
	if e, ok := d.entryAt(num, d.newest); ok && e.kind == 1 {
		gen = int(e.b)
	}
	switch x := v.(type) {
	case *Dict:
		if x.doc != nil && x.doc != d {
			return argErr("the dictionary belongs to another document")
		}
		if x.doc == d && !x.ref.IsZero() {
			return nil // already this object, or refused above
		}
		if x.doc == d && x.own != 0 {
			c, err := editClone(x)
			if err != nil {
				return err
			}
			x = c.(*Dict)
			v = x
		}
		x.ref = Ref{num, gen}
		editSetOwner(x, num, d, d.newest)
	case *Array:
		if x.doc != nil && x.doc != d {
			return argErr("the array belongs to another document")
		}
		if x.doc == d && !x.ref.IsZero() {
			return nil
		}
		if x.doc == d && x.own != 0 {
			c, err := editClone(x)
			if err != nil {
				return err
			}
			x = c.(*Array)
			v = x
		}
		x.ref = Ref{num, gen}
		editSetOwner(x, num, d, d.newest)
	case *Stream:
		if x.doc != nil && x.doc != d {
			return argErr("the stream belongs to another document")
		}
		if x.doc == d && !x.ref.IsZero() {
			return nil
		}
		d.editBindStream(x, num)
		x.ref.Generation = gen
		x.dict.ref = x.ref
		if x.plain != nil {
			x.primeDecoded(x.plain)
			x.plain = nil
		}
	}
	d.mu.Lock()
	d.ed.pinned[num] = v
	d.ed.dirty[num] = true
	delete(d.ed.freed, num)
	d.mu.Unlock()
	d.editInvalidate()
	return nil
}

// RemoveObject frees object num: references to it read as null from then on.
// The number must belong to an object of the document, else ErrArgument. A
// full save leaves the object out; an incremental save lists it as free.
func (d *Document) RemoveObject(num int) error {
	if err := d.editCheck(d.newest); err != nil {
		return err
	}
	// A damaged object that cannot be read can still be removed: the cross-reference data says it exists.
	if v, _ := d.loadObject(num, d.newest, 0); v == nil {
		if e, ok := d.entryAt(num, d.newest); !ok || e.kind == 0 {
			return argErr("object %d does not exist", num)
		}
	}
	if r, ok := d.trailer.Raw("Root").(Ref); ok && r.Number == num {
		return argErr("object %d is the catalog", num)
	}
	// /Root may reach the catalog through other references (object 1 is "2 0 R", object 2 the dictionary):
	// the object that holds the dictionary is the catalog too.
	if cat := d.Catalog(); cat != nil && cat.Ref().Number == num {
		return argErr("object %d is the catalog", num)
	}
	d.mu.Lock()
	delete(d.ed.pinned, num)
	if _, existed := d.entryAt(num, d.newest); existed {
		d.ed.freed[num] = true
	}
	delete(d.ed.dirty, num)
	d.mu.Unlock()
	d.editInvalidate()
	return nil
}
