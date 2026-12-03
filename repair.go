package onepdf

import (
	"errors"
)

// Repair follows the fallback chain of the family's reading rules:
//
//  1. trust the cross-reference data (readStructure);
//  2. when an entry's offset does not lead to its object, find the object by
//     scanning the file once (repairObject);
//  3. when the data cannot be read at all, or the trailer names no catalog,
//     rebuild the table from the scan (repairStructure), and as the last
//     resort use the last /Type /Catalog object the file holds.
//
// Limit errors are never repaired. In strict mode no step runs: the damage is
// the error (Document.warn).

// repairStructure is called when the cross-reference data cannot be read
// (cause says why). It returns nil when it rebuilt a usable structure in d,
// or the error to report.
func (d *Document) repairStructure(cause error) error {
	if !errors.Is(cause, ErrFormat) && !errors.Is(cause, ErrUnsupported) {
		return cause // limits, I/O errors and the rest are not damage
	}
	return d.rebuild(cause)
}

// causeText is the message of a format error without the package prefix.
func causeText(err error) string {
	var fe *FormatError
	if errors.As(err, &fe) {
		return fe.Message
	}
	return err.Error()
}

// rebuild replaces the cross-reference data with what the scan found
// (ISO 32000-2 7.5.4 describes the table it stands in for).
func (d *Document) rebuild(cause error) error {
	if err := d.warn(-1, -1, "the cross-reference data is unusable (%s); rebuilt by scanning the file for objects", causeText(cause)); err != nil {
		return err
	}
	sc := d.scanned()
	if sc.err != nil {
		return sc.err
	}
	if len(sc.offs) == 0 {
		return formatErr(-1, -1, "no objects found in the file")
	}
	entries := make(map[int]xrefEntry, len(sc.offs))
	defPos := make(map[int]int64, len(sc.offs))
	for num, off := range sc.offs {
		entries[num] = xrefEntry{kind: 1, a: off, b: int32(sc.gens[num])}
		defPos[num] = off
	}
	// The trailer: the last candidate with a /Root, with Root, Info, ID and
	// Encrypt each taken from the latest candidate that has them.
	tr := &Dict{doc: d}
	base := -1
	for i, c := range sc.trailers {
		if c.Has("Root") {
			base = i
		}
	}
	if base < 0 && len(sc.trailers) > 0 {
		base = len(sc.trailers) - 1
	}
	if base >= 0 {
		for k, v := range sc.trailers[base].All() {
			switch k {
			case "Type", "W", "Index", "Filter", "DecodeParms", "Length", "Prev", "XRefStm":
			default:
				tr.Set(k, v)
			}
		}
	}
	for _, k := range []string{"Root", "Info", "ID", "Encrypt"} {
		for i := len(sc.trailers) - 1; i >= 0; i-- {
			if v := sc.trailers[i].Raw(k); v != nil {
				tr.Set(k, v)
				break
			}
		}
	}
	size := d.src.size()
	sec := &xrefSection{entries: entries, trailer: tr, end: size, endScan: size}
	d.base = 0
	d.sections = []*xrefSection{sec}
	d.merged = entries
	d.newest = 0
	d.trailer = tr
	d.objects = sc.highest + 1
	if sz := tr.Int("Size", 0); sz > int64(d.objects) && sz <= int64(1<<31) {
		d.objects = int(sz)
	}
	if lim := d.limits.MaxObjects; lim > 0 && d.objects > lim {
		return limitErr("MaxObjects", int64(lim))
	}
	d.mu.Lock()
	d.cache, d.cacheLen, d.objstms, d.stmLen, d.pages = nil, 0, nil, 0, nil
	d.mu.Unlock()
	d.rep.rebuilt = true
	d.rep.defPos = defPos
	d.rep.members = nil
	d.rep.expanded = false
	return nil
}

// memberRef is an object found inside an object stream by the rebuild.
type memberRef struct {
	num, idx int
	off      int64 // where the container sits
}

// expandObjStms adds the objects inside object streams to a rebuilt table.
// An object stream counts as defined where it sits in the file: a later
// direct definition of a number wins over its contents, and a later object
// stream over an earlier one. It runs after decryption is set up, because the
// streams may be encrypted.
func (d *Document) expandObjStms() error {
	if d.rep.expanded {
		return nil
	}
	d.rep.expanded = true
	sc := d.scanned()
	for _, c := range sc.objstms {
		if sc.offs[c.num] != c.off {
			continue // a later definition replaced this stream
		}
		os, err := d.objStream(c.num, 0, 0)
		if err == nil && os == nil {
			continue // the container was not usable; objStream said so
		}
		if err != nil {
			if errors.Is(err, ErrLimit) {
				return err
			}
			if werr := d.warn(c.num, c.off, "object stream %d cannot be read and is skipped: %s", c.num, causeText(err)); werr != nil {
				return werr
			}
			continue
		}
		for i, n := range os.nums {
			if p, ok := d.rep.defPos[n]; ok && p >= c.off {
				continue
			}
			if n <= 0 || n >= 1<<31-1 {
				continue
			}
			d.rep.defPos[n] = c.off
			e := xrefEntry{kind: 2, a: int64(c.num), b: int32(i)}
			d.merged[n] = e
			d.sections[0].entries[n] = e
			d.rep.members = append(d.rep.members, memberRef{n, i, c.off})
			if n >= d.objects {
				d.objects = n + 1
			}
		}
		if lim := d.limits.MaxObjects; lim > 0 && d.objects > lim {
			return limitErr("MaxObjects", int64(lim))
		}
	}
	return nil
}

// ensureCatalog makes sure the trailer's /Root leads to a dictionary. When it
// does not, the file is rebuilt (if that has not happened), and if no
// catalog is reachable even then, the last /Type /Catalog object is used.
func (d *Document) ensureCatalog() error {
	if d.rep.rebuilt {
		if err := d.expandObjStms(); err != nil {
			return err
		}
	}
	if d.hasCatalog() {
		return nil
	}
	if !d.rep.rebuilt {
		if err := d.rebuild(formatErr(-1, -1, "the trailer's /Root does not lead to a dictionary")); err != nil {
			return err
		}
		if d.sec == nil {
			if err := d.setupSecurity(); err != nil {
				return err
			}
		}
		if err := d.expandObjStms(); err != nil {
			return err
		}
		if d.hasCatalog() {
			return nil
		}
	}
	num, off := d.lastCatalog()
	if num == 0 {
		return formatErr(-1, -1, "the document has no catalog")
	}
	if err := d.warn(num, off, "the trailer's /Root does not lead to a dictionary; the last /Type /Catalog object (%d) was used", num); err != nil {
		return err
	}
	d.trailer.Set("Root", Ref{Number: num, Generation: int(d.merged[num].b)})
	return nil
}

// lastCatalog finds the last object in the file whose /Type is /Catalog.
func (d *Document) lastCatalog() (int, int64) {
	sc := d.scanned()
	best, bestOff := 0, int64(-1)
	for i := len(sc.catalogs) - 1; i >= 0; i-- {
		if c := sc.catalogs[i]; sc.offs[c.num] == c.off {
			best, bestOff = c.num, c.off
			break
		}
	}
	for i := len(d.rep.members) - 1; i >= 0; i-- {
		m := d.rep.members[i]
		if m.off <= bestOff {
			break
		}
		if e := d.merged[m.num]; e.kind != 2 || e.a == 0 || d.rep.defPos[m.num] != m.off {
			continue
		}
		if o, _ := d.loadObject(m.num, 0, 0); o != nil {
			if dd, ok := o.(*Dict); ok {
				if t, _ := dd.Name("Type"); t == "Catalog" {
					return m.num, m.off
				}
			}
		}
	}
	return best, bestOff
}

// repairObject is called when an object is not where the cross-reference data
// says. It looks for the object's header with the shared scan; an object the
// file does not hold reads as null with an error diagnostic.
func (d *Document) repairObject(num, rev, depth int, cause error) (Object, error) {
	sc := d.scanned()
	if sc.err != nil {
		return nil, sc.err
	}
	off, ok := sc.offs[num]
	if !ok {
		d.note(DiagError, num, -1, "object %d is not in the file", num)
		return nil, nil
	}
	obj, ref, err := d.readIndirectAt(off, num, rev, depth)
	if err != nil {
		return nil, err
	}
	obj = withIdentity(obj, ref)
	if d.sec != nil {
		obj = d.sec.decryptObject(num, ref.Generation, obj)
	}
	return obj, nil
}

// rebindObject points every container inside o at document d and revision
// rev. Objects the scan reads belong to a throwaway copy of the document;
// the ones it keeps (trailers) move to the real one. An explicit stack keeps
// the walk off the call stack however deep the input nests.
func rebindObject(o Object, d *Document, rev int) {
	stack := []Object{o}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		switch v := cur.(type) {
		case *Dict:
			v.doc, v.rev = d, rev
			stack = append(stack, v.vals...)
		case *Array:
			v.doc, v.rev = d, rev
			stack = append(stack, v.items...)
		}
	}
}
