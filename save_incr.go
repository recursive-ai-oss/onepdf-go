package onepdf

import (
	"context"
	"crypto/sha256"
	"io"
	"slices"

	"recursiveai.org/go/onepdf/internal/writer"
)

// SaveIncremental writes the original file byte for byte, then an update
// (ISO 32000-2 7.5.6): the objects changed or added since the document was
// opened (a changed object keeps its number and generation), the objects removed
// as free entries chained onto the existing free list, a cross-reference
// section for them alone and a trailer whose /Prev names the previous section.
// In a changed object, and in the trailer, what did not change is written as
// the file has it: numbers, strings, names, references and entries whose value
// is null. A value set to what it already was counts as unchanged. New values,
// damaged tokens and strings that are encrypted again are written afresh, and
// comments are not carried over.
// The update continues the newest revision's cross-reference form unless
// WithXRefFormat says otherwise; a hybrid-reference file gets a table.
//
// /ID keeps its first string and gets a new second one: the given
// WithDocumentID, or a SHA-256 of the previous second string and the update.
// Each call writes the changes since the document was opened, on top of the original file.
// An update with no changes is still a valid update.
//
// Encryption cannot be added or removed this way: those options are refused with ErrArgument.
// A file that was rebuilt from a scan has no section to chain to; use Save for it.
func (d *Document) SaveIncremental(w io.Writer, opts ...SaveOption) error {
	return d.SaveIncrementalContext(context.Background(), w, opts...)
}

// SaveIncrementalContext is SaveIncremental with cancellation, checked between objects.
func (d *Document) SaveIncrementalContext(ctx context.Context, w io.Writer, opts ...SaveOption) (err error) {
	if ctx == nil {
		ctx = context.Background()
	}
	defer recoverSave(&err)
	cfg := newSaveConfig(opts)
	if cfg.pdfa != nil {
		return argErr("a PDF/A save rewrites the whole file: use Save, not SaveIncremental")
	}
	out := newSaveOut(w)
	if err := d.saveIncremental(ctx, out, cfg); err != nil {
		return err
	}
	return out.finish()
}

func (d *Document) saveIncremental(ctx context.Context, out *saveOut, cfg saveConfig) error {
	if err := d.createBeforeSave(); err != nil {
		return err
	}
	if err := d.incrementalCheck(cfg); err != nil {
		return err
	}
	size := d.src.size()
	n, err := out.copySource(d)
	if err != nil {
		return err
	}
	if n != size {
		return ErrSourceChanged
	}
	// The update starts on a line of its own.
	if last, err := d.src.window(size-1, 1); err == nil && len(last) == 1 && last[0] != '\n' && last[0] != '\r' {
		out.Write([]byte{'\n'})
	}

	out.h.Reset() // the identifier is derived from the update alone

	s := &saver{d: d, ctx: ctx, cfg: cfg, out: out, gens: map[int]int{}, old: &spellings{d: d}}
	s.enc.maxDepth = int(bound(int64(d.limits.MaxNesting)))
	s.enc.ref = func(r Ref) (Ref, bool) { return r, true }
	// What the update adds is encrypted like the rest of the file (7.5.6, 7.6).
	if h, ok := d.sec.(*standardHandler); ok {
		s.wc = &writeCrypto{h: h, r: h.info.Revision}
		if r, ok := d.trailer.Raw("Encrypt").(Ref); ok {
			s.encNum = r.Number
		}
	}

	var changed, freed []int
	size0 := d.objects
	if d.ed != nil {
		d.mu.Lock()
		for num := range d.ed.dirty {
			changed = append(changed, num)
		}
		for num := range d.ed.freed {
			freed = append(freed, num)
		}
		size0 = d.ed.next
		d.mu.Unlock()
	}
	slices.Sort(changed)
	slices.Sort(freed)
	s.ents = make([]saveEntry, size0)
	for _, num := range changed {
		if e, ok := d.entryAt(num, d.newest); ok && e.kind == 1 {
			s.gens[num] = int(e.b)
		}
	}

	for _, num := range changed {
		if err := ctx.Err(); err != nil {
			return err
		}
		v, err := d.loadObject(num, d.newest, 0)
		if err != nil && v == nil && isLimit(err) {
			return err
		}
		if err := s.writeObject(num, v); err != nil {
			return err
		}
	}

	// Free entries: the removed objects, then whatever the old list continued with (7.5.4).
	oldHead := int64(0)
	if e, ok := d.entryAt(0, d.newest); ok && e.kind == 0 {
		oldHead = e.a
	}
	ents := make([]writer.StreamEntry, 0, len(changed)+len(freed)+1)
	head := oldHead
	if len(freed) > 0 {
		head = int64(freed[0])
	}
	ents = append(ents, writer.StreamEntry{Number: 0, Type: 0, A: head, B: 65535})
	freeGen := map[int]int{}
	for _, num := range freed {
		g := 0
		if e, ok := d.entryAt(num, d.newest); ok {
			g = int(e.b)
			if e.kind == 2 {
				g = 0
			}
		}
		if g < 65535 {
			g++
		}
		freeGen[num] = g
	}
	merged := make([]int, 0, len(changed)+len(freed))
	merged = append(merged, changed...)
	merged = append(merged, freed...)
	slices.Sort(merged)
	isFree := map[int]bool{}
	for _, num := range freed {
		isFree[num] = true
	}
	for _, num := range merged {
		if isFree[num] {
			next := oldHead
			if j := slices.Index(freed, num); j+1 < len(freed) {
				next = int64(freed[j+1])
			}
			ents = append(ents, writer.StreamEntry{Number: num, Type: 0, A: next, B: int64(freeGen[num])})
		} else {
			e := s.ents[num]
			ents = append(ents, writer.StreamEntry{Number: num, Type: 1, A: e.a, B: int64(s.gens[num])})
		}
	}

	// The trailer: the document's own entries, a new /Prev and /ID.
	tr := NewDict()
	for i, k := range d.trailer.keys {
		switch k {
		case "Prev", "Size", "XRefStm", "Length", "Filter", "DecodeParms", "Type", "W", "Index", "DL":
			continue
		}
		tr.set(k, d.trailer.vals[i])
	}
	prev := d.sections[d.newest].offset
	id := incrementalID(d.trailer, cfg.id, out)
	tr.set("ID", NewArray(String(id[0]), String(id[1])))
	tr.set("Prev", Int(prev))

	useXS := cfg.xref == XRefStream || (cfg.xref == XRefAuto && d.sections[d.newest].stream)
	base := d.base
	// Offsets count from the header when the file has junk in front of it, as the file itself does.
	for i := range ents {
		if ents[i].Type == 1 {
			ents[i].A -= base
		}
	}
	if useXS {
		xrefNum := size0
		xrefPos := out.n
		ents = append(ents, writer.StreamEntry{Number: xrefNum, Type: 1, A: xrefPos - base})
		td := trailerDict(tr, size0+1)
		return s.writeXRefStream(xrefNum, xrefPos-base, ents, td)
	}
	if out.n-base > maxTableOffset {
		return limitErr("classic cross-reference table offset", maxTableOffset)
	}
	xrefPos := out.n
	tents := make([]writer.TableEntry, len(ents))
	for i, e := range ents {
		tents[i] = writer.TableEntry{Number: e.Number, Free: e.Type == 0, Value: e.A, Generation: int(e.B)}
	}
	out.Write(writer.AppendTable(nil, tents))
	s.enc.buf = s.enc.buf[:0]
	s.enc.ref, s.enc.str = nil, nil
	s.enc.old, s.enc.spelled = s.old.trailer(), &s.old.r
	if err := s.enc.encode(trailerDict(tr, size0)); err != nil {
		return err
	}
	out.Write([]byte("trailer\n"))
	out.Write(s.enc.buf)
	out.Write(startxref(xrefPos - base))
	return out.err
}

func (d *Document) incrementalCheck(cfg saveConfig) error {
	if cfg.ua != nil {
		return argErr("a PDF/UA conformance save rewrites the document; use Save, not SaveIncremental")
	}
	if d.IsRedacted() {
		return editErr("a redacted document needs a full Save: an incremental save would keep the removed bytes")
	}
	if cfg.encAction != encKeep {
		return argErr("an incremental save cannot add or remove encryption; use Save")
	}
	if d.sections[d.newest].offset < 0 {
		return formatErr(-1, -1, "the file was rebuilt and has no cross-reference section to extend; use Save")
	}
	return nil
}

// incrementalID returns the identifier strings of an update (14.4): the first one stays.
func incrementalID(trailer *Dict, given []byte, out *saveOut) [2]string {
	var first, second string
	have := false
	if a := trailer.Array("ID"); a.Len() == 2 {
		x, ok1 := a.Get(0).(String)
		y, ok2 := a.Get(1).(String)
		if ok1 && ok2 {
			first, second, have = string(x), string(y), true
		}
	}
	if len(given) > 0 {
		if !have {
			first = string(given)
		}
		return [2]string{first, string(given)}
	}
	h := sha256.New()
	h.Write([]byte(second))
	// out.h holds the hash of the update's objects, which is all that is new.
	h.Write(out.h.Sum(nil))
	sum := string(h.Sum(nil)[:16])
	if !have {
		first = sum
	}
	return [2]string{first, sum}
}
