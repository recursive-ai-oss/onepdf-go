package onepdf

import (
	"context"

	"recursiveai.org/go/onepdf/internal/hook"
)

func init() {
	hook.TagRemove = func(ctx context.Context, doc any, cfg hook.RemoveConfig) (*hook.RemoveResult, error) {
		d, ok := doc.(*Document)
		if !ok || d == nil {
			return nil, argErr("removing tags needs an open document")
		}
		return d.tagRemove(ctx, cfg)
	}
}

// tagRemove makes the file untagged: it removes the structure tree with its parent tree, id tree, role
// map and class map, /MarkInfo, every /StructParents and /StructParent and every marked-content sequence
// that has an /MCID, in pages, form XObjects (shared ones edited once), tiling patterns, Type 3 glyph
// procedures, soft-mask groups and annotation appearances.
func (d *Document) tagRemove(ctx context.Context, opts hook.RemoveConfig) (*hook.RemoveResult, error) {
	if !opts.DryRun {
		if err := d.editCheck(d.newest); err != nil {
			return nil, err
		}
	}
	res := &hook.RemoveResult{}
	decide := func(tag string, props *Dict, named string) tagMCAction {
		if props != nil && props.IntOr("MCID", -1) >= 0 {
			if props.Has("ActualText") {
				return tagMCAction{kind: tagMCActual}
			}
			if opts.MarkedContent == 1 {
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
	res    *hook.RemoveResult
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
