package onepdf

// SourceOffset says where in the source the indirect object o was read from,
// as the revision it was read under records it. For an object stored in the
// file it returns the byte offset of its "n g obj" line and container 0. For
// an object inside an object stream it returns the stream's object number as
// container and offset 0 (the object has no offset of its own). ok is false
// for a direct value, an object made or changed in memory, and a reference
// the document does not list.
func (d *Document) SourceOffset(o Object) (offset int64, container int, ok bool) {
	var ref Ref
	rev := d.newest
	switch v := o.(type) {
	case Ref:
		ref = v
	case *Dict:
		ref, rev = v.Ref(), v.rev
	case *Array:
		ref, rev = v.Ref(), v.rev
	case *Stream:
		ref, rev = v.Ref(), v.rev
	}
	if ref.Number <= 0 {
		return 0, 0, false
	}
	e, found := d.lookupAt(ref.Number, rev)
	if !found {
		return 0, 0, false
	}
	switch e.Kind {
	case EntryInUse:
		return e.Offset, 0, true
	case EntryCompressed:
		return 0, e.Container, true
	}
	return 0, 0, false
}

// IsExternal reports whether the stream's data is in another file, named by
// its /F entry (ISO 32000-2 7.3.8.4). The library never opens that file: such
// a stream reads as empty.
func (s *Stream) IsExternal() bool { return s.dict.Has("F") }

// DataOffset returns the byte offset in the document's source where the
// stream's stored bytes start. ok is false for a stream that was not read from
// a document, whose data was replaced, or whose data is external.
func (s *Stream) DataOffset() (offset int64, ok bool) {
	if s.doc == nil || s.mem || s.data != nil || s.IsExternal() {
		return 0, false
	}
	return s.off, true
}
