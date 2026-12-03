package onepdf

import (
	"context"
)

// MarkedContentRemoval says what RemoveTags does with a sequence that has an /MCID.
type MarkedContentRemoval int

const (
	// RemoveSequences drops the BDC and EMC around the content.
	RemoveSequences MarkedContentRemoval = iota
	// ConvertSequencesToBMC keeps the tag as a plain BMC sequence.
	ConvertSequencesToBMC
)

// RemoveTagsOption changes what RemoveTags does. Without options every sequence
// with an /MCID is dropped and artifact marks are kept.
type RemoveTagsOption interface {
	applyRemoveTags(*removeTagsConfig)
}

type removeTagsOpt func(*removeTagsConfig)

func (f removeTagsOpt) applyRemoveTags(c *removeTagsConfig) { f(c) }

// WithMarkedContentRemoval says what happens to a sequence with an /MCID:
// RemoveSequences (the default) or ConvertSequencesToBMC.
func WithMarkedContentRemoval(m MarkedContentRemoval) RemoveTagsOption {
	return removeTagsOpt(func(c *removeTagsConfig) { c.MarkedContent = m })
}

// WithRemoveTagsDryRun reads everything and returns the counts without changing the document;
// it works on a document opened without WithEditing.
func WithRemoveTagsDryRun() RemoveTagsOption {
	return removeTagsOpt(func(c *removeTagsConfig) { c.DryRun = true })
}

// WithRemoveArtifactMarks drops /Artifact sequences as well. By default they stay.
func WithRemoveArtifactMarks() RemoveTagsOption {
	return removeTagsOpt(func(c *removeTagsConfig) { c.RemoveArtifactMarks = true })
}

func newRemoveTagsConfig(opts []RemoveTagsOption) removeTagsConfig {
	var c removeTagsConfig
	for _, o := range opts {
		if o != nil {
			o.applyRemoveTags(&c)
		}
	}
	return c
}

// removeTagsConfig is what the RemoveTags options set.
type removeTagsConfig struct {
	// MarkedContent says what happens to a sequence with an /MCID.
	MarkedContent MarkedContentRemoval
	// DryRun reads everything and returns the counts without changing the document;
	// it works on a document opened without WithEditing.
	DryRun bool
	// RemoveArtifactMarks drops /Artifact sequences as well.
	RemoveArtifactMarks bool
}

// RemoveTagsResult counts what RemoveTags did, or with DryRun would do. A file
// holds tags or remnants of them when any count is non-zero.
type RemoveTagsResult struct {
	MarkInfoRemoved          bool
	StructureTreeRemoved     bool
	ActualTextKept           int
	ArtifactSequencesRemoved int
	SequencesRemoved         int
	StreamsChanged           int
	StructParentsRemoved     int
	Warnings                 []string
}

// RemoveTags makes the file untagged. It removes the structure tree with its
// parent tree, id tree, role map and class map, /MarkInfo, every /StructParents
// and /StructParent (pages, forms, images, annotations) and every marked-content
// sequence that has an /MCID, in pages, form XObjects (also shared ones, edited
// once), tiling patterns, Type 3 glyph procedures, soft-mask groups and
// annotation appearances. What the pages paint does not change: only BDC and EMC
// operators are touched.
//
// By default a sequence with an /MCID loses its BDC and EMC; /Artifact sequences,
// optional content and other marked content stay; a sequence whose property list
// has /ActualText keeps a BDC with that text alone, because extraction reads it from
// the content. Half-tagged files are cleaned too, so Tag accepts them afterwards.
//
// The document needs WithEditing unless DryRun is set. A structure tree read before
// is stale afterwards. A full save invalidates signatures; an incremental save keeps
// the signed revision.
func (d *Document) RemoveTags(opts ...RemoveTagsOption) (*RemoveTagsResult, error) {
	return d.RemoveTagsContext(context.Background(), opts...)
}

// RemoveTagsContext is RemoveTags with cancellation, checked between pages; a cancelled call changes nothing it had not already written.
func (d *Document) RemoveTagsContext(ctx context.Context, options ...RemoveTagsOption) (*RemoveTagsResult, error) {
	opts := newRemoveTagsConfig(options)
	if !opts.DryRun {
		if err := d.editCheck(d.newest); err != nil {
			return nil, err
		}
	}
	res := &RemoveTagsResult{}
	decide := func(tag string, props *Dict, named string) tagMCAction {
		if props != nil && props.IntOr("MCID", -1) >= 0 {
			if props.Has("ActualText") {
				return tagMCAction{kind: tagMCActual}
			}
			if opts.MarkedContent == ConvertSequencesToBMC {
				return tagMCAction{kind: tagMCBMC}
			}
			return tagMCAction{kind: tagMCDrop}
		}
		if tag == "Artifact" && opts.RemoveArtifactMarks {
			return tagMCAction{kind: tagMCDrop}
		}
		return tagMCAction{}
	}
	w := &tagWalker{d: d, seen: map[any]bool{}, decide: decide, dry: opts.DryRun, res: res}
	for pi := 0; pi < d.numPages(); pi++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		p, err := d.Page(pi)
		if err != nil {
			res.Warnings = append(res.Warnings, "page "+itoa(pi)+" could not be read: "+err.Error())
			continue
		}
		if err := w.page(p); err != nil {
			return nil, err
		}
	}
	cat := d.Catalog()
	if cat != nil {
		res.StructureTreeRemoved = cat.Has("StructTreeRoot")
		res.MarkInfoRemoved = cat.Has("MarkInfo")
		if !opts.DryRun {
			if err := cat.Delete("StructTreeRoot"); err != nil {
				return nil, err
			}
			if err := cat.Delete("MarkInfo"); err != nil {
				return nil, err
			}
		}
	}
	if !opts.DryRun {
		d.structInvalidate()
	}
	return res, nil
}

// tagWalker visits every content stream reachable from a page once.
type tagWalker struct {
	d      *Document
	seen   map[any]bool
	decide tagMCDecide
	dry    bool
	res    *RemoveTagsResult
	work   []tagWork
}

type tagWork struct {
	stm *Stream
	res *Dict // the resources the stream runs with
}

func tagStreamKey(s *Stream) any {
	if r := s.Dict().Ref(); !r.IsZero() {
		return r.Number
	}
	return s
}

func (w *tagWalker) stripKey(d *Dict, key string) error {
	if !d.Has(key) {
		return nil
	}
	w.res.StructParentsRemoved++
	if w.dry {
		return nil
	}
	return d.Delete(key)
}

func (w *tagWalker) note(st tagMCStats) {
	w.res.SequencesRemoved += st.mcid
	w.res.ArtifactSequencesRemoved += st.artifact
	w.res.ActualTextKept += st.actual
	if st.changed {
		w.res.StreamsChanged++
	}
}

func (w *tagWalker) page(p *Page) error {
	if err := w.stripKey(p.dict, "StructParents"); err != nil {
		return err
	}
	st, err := w.d.tagRewritePage(p, w.decide, w.dry)
	if err != nil {
		w.res.Warnings = append(w.res.Warnings, "the content of page "+itoa(p.index)+" could not be read: "+err.Error())
	}
	w.note(st)
	w.collect(p.Resources(), p.Resources())
	for _, a := range w.d.pageAnnotDicts(p) {
		if err := w.stripKey(a, "StructParent"); err != nil {
			return err
		}
		w.annotAP(a, p.Resources())
	}
	return w.drain()
}

func (w *tagWalker) annotAP(a *Dict, pageRes *Dict) {
	ap := a.Dict("AP")
	if ap == nil {
		return
	}
	for _, k := range []string{"N", "R", "D"} {
		switch v := ap.Get(k).(type) {
		case *Stream:
			w.push(v, pageRes)
		case *Dict:
			for _, sk := range v.Keys() {
				if s, ok := v.Get(sk).(*Stream); ok {
					w.push(s, pageRes)
				}
			}
		}
	}
}

func (w *tagWalker) push(s *Stream, inherited *Dict) {
	if s == nil || len(w.work) > 1<<20 {
		return
	}
	k := tagStreamKey(s)
	if w.seen[k] {
		return
	}
	w.seen[k] = true
	res := s.Dict().Dict("Resources")
	if res == nil {
		res = inherited
	}
	w.work = append(w.work, tagWork{s, res})
}

// collect pushes the streams a resource dictionary reaches.
func (w *tagWalker) collect(res, inherited *Dict) {
	if res == nil {
		return
	}
	if xo := res.Dict("XObject"); xo != nil {
		for _, k := range xo.Keys() {
			s, ok := xo.Get(k).(*Stream)
			if !ok {
				continue
			}
			if sub, _ := s.Dict().Name("Subtype"); sub == "Form" {
				w.push(s, inherited)
			} else if key := tagStreamKey(s); !w.seen[key] {
				w.seen[key] = true
				_ = w.stripKey(s.Dict(), "StructParent")
				_ = w.stripKey(s.Dict(), "StructParents")
			}
		}
	}
	if pd := res.Dict("Pattern"); pd != nil {
		for _, k := range pd.Keys() {
			if s, ok := pd.Get(k).(*Stream); ok && s.Dict().IntOr("PatternType", 0) == 1 {
				w.push(s, inherited)
			}
		}
	}
	if fd := res.Dict("Font"); fd != nil {
		for _, k := range fd.Keys() {
			f := fd.Dict(k)
			if f == nil {
				continue
			}
			if st, _ := f.Name("Subtype"); st != "Type3" {
				continue
			}
			cp := f.Dict("CharProcs")
			if cp == nil {
				continue
			}
			fres := f.Dict("Resources")
			if fres == nil {
				fres = inherited
			}
			for _, ck := range cp.Keys() {
				if s, ok := cp.Get(ck).(*Stream); ok {
					w.pushWith(s, fres)
				}
			}
		}
	}
	if gd := res.Dict("ExtGState"); gd != nil {
		for _, k := range gd.Keys() {
			g := gd.Dict(k)
			if g == nil {
				continue
			}
			if sm := g.Dict("SMask"); sm != nil {
				if s, ok := sm.Get("G").(*Stream); ok {
					w.push(s, inherited)
				}
			}
		}
	}
}

// pushWith is push for a stream that runs on the given resources when it has none of its own.
func (w *tagWalker) pushWith(s *Stream, res *Dict) { w.push(s, res) }

func (w *tagWalker) drain() error {
	for len(w.work) > 0 {
		it := w.work[len(w.work)-1]
		w.work = w.work[:len(w.work)-1]
		st, err := w.d.tagRewriteStream(it.stm, it.res, w.decide, w.dry)
		if err != nil {
			w.res.Warnings = append(w.res.Warnings, "a content stream could not be read: "+err.Error())
		}
		w.note(st)
		if err := w.stripKey(it.stm.Dict(), "StructParents"); err != nil {
			return err
		}
		w.collect(it.res, it.res)
	}
	return nil
}

// FindMissingContent lists the marked-content references of the tree whose /MCID no
// sequence carries in the page's content, or in the form stream a reference names.
// A Link or Figure that points at content that is not there is common in files from
// some producers.
func (t *StructTree) FindMissingContent() ([]StructChild, error) {
	return t.FindMissingContentContext(context.Background())
}

// FindMissingContentContext is FindMissingContent that stops when ctx is done
// and returns ctx's error with what it had found. It checks between references.
func (t *StructTree) FindMissingContentContext(ctx context.Context) ([]StructChild, error) {
	if t.stale {
		return nil, structStaleError{}
	}
	d := t.doc
	pageIDs := map[int]map[int]bool{}
	streamIDs := map[*Stream]map[int]bool{}
	collect := func(data []byte, res *Dict) map[int]bool {
		ids := map[int]bool{}
		tagScan(d, data, func(op *tagOp) bool {
			if op.name == "BDC" {
				if _, props, _ := tagMarkProps(op, res); props != nil {
					if m := int(props.IntOr("MCID", -1)); m >= 0 {
						ids[m] = true
					}
				}
			}
			return true
		})
		return ids
	}
	var out []StructChild
	type frame struct {
		kids []StructChild
		i    int
	}
	stack := []frame{{t.Children, 0}}
	for len(stack) > 0 {
		f := &stack[len(stack)-1]
		if f.i >= len(f.kids) {
			stack = stack[:len(stack)-1]
			continue
		}
		c := f.kids[f.i]
		f.i++
		switch c.Kind {
		case StructElement:
			stack = append(stack, frame{c.Elem.Children, 0})
		case StructContent:
			if err := ctx.Err(); err != nil {
				return out, err
			}
			var ids map[int]bool
			if c.Stream != nil {
				if ids = streamIDs[c.Stream]; ids == nil {
					data, _ := c.Stream.Decode()
					ids = collect(data, c.Stream.Dict().Dict("Resources"))
					streamIDs[c.Stream] = ids
				}
			} else if c.Page >= 0 && c.Page < d.numPages() {
				if ids = pageIDs[c.Page]; ids == nil {
					ids = map[int]bool{}
					if p, err := d.Page(c.Page); err == nil {
						data, _ := d.tagPageData(p)
						ids = collect(data, p.Resources())
					}
					pageIDs[c.Page] = ids
				}
			} else {
				ids = map[int]bool{}
			}
			if !ids[c.MCID] {
				out = append(out, c)
			}
		}
	}
	return out, nil
}
