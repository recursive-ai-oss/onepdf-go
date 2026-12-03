package onepdf

// Rewriting marked-content sequences in content streams: dropping them, turning
// them into plain or artifact sequences. RemoveTags and the structure tree's
// removal to artifacts are built on it.

type tagMCKind int

const (
	tagMCKeep     tagMCKind = iota // leave the sequence as it is
	tagMCDrop                      // remove its BDC and EMC
	tagMCBMC                       // /Tag BMC in place of the BDC
	tagMCArtifact                  // /Artifact BMC in place of the BDC
	tagMCActual                    // keep a BDC with the property list's /ActualText alone
)

type tagMCAction struct{ kind tagMCKind }

// tagMCDecide chooses what happens to a sequence from its tag and property list.
type tagMCDecide func(tag string, props *Dict, named string) tagMCAction

// tagMCStats counts what a rewrite did, by what the sequence was.
type tagMCStats struct {
	mcid     int // sequences with an /MCID that were dropped, converted or reduced
	artifact int // /Artifact sequences dropped
	actual   int // sequences reduced to their /ActualText
	changed  bool
}

func (s *tagMCStats) add(o tagMCStats) {
	s.mcid += o.mcid
	s.artifact += o.artifact
	s.actual += o.actual
	s.changed = s.changed || o.changed
}

// tagMCRewrite applies decide to the sequences of data and returns the new bytes.
func (d *Document) tagMCRewrite(data []byte, res *Dict, decide tagMCDecide) ([]byte, tagMCStats) {
	type open struct {
		idx  int
		kind tagMCKind
	}
	var st tagMCStats
	rw := newContentRewrite(data)
	var stack []open
	tagScan(d, data, func(op *tagOp) bool {
		idx := rw.add(op.start, op.end, op.inline)
		switch op.name {
		case "BDC", "BMC":
			tag, props, named := tagMarkProps(op, res)
			act := decide(tag, props, named)
			stack = append(stack, open{idx, act.kind})
			hasID := props != nil && props.Int("MCID", -1) >= 0
			switch act.kind {
			case tagMCDrop:
				rw.drop(idx)
			case tagMCBMC:
				w := &editWriter{}
				w.name(tag).op("BMC")
				rw.replace(idx, w.b)
			case tagMCArtifact:
				w := &editWriter{}
				w.name("Artifact").op("BMC")
				rw.replace(idx, w.b)
			case tagMCActual:
				nd := NewDict()
				for _, k := range []string{"ActualText"} {
					if props != nil && props.Has(k) {
						nd.Set(k, redCopyRaw(props.Raw(k)))
					}
				}
				w := &editWriter{}
				w.name(tag)
				enc := &objEncoder{maxDepth: 64}
				if enc.encode(nd) == nil {
					w.raw(string(enc.buf))
				}
				w.op("BDC")
				rw.replace(idx, w.b)
			}
			if act.kind != tagMCKeep {
				st.changed = true
				switch {
				case act.kind == tagMCActual:
					st.mcid++
					st.actual++
				case hasID:
					st.mcid++
				case tag == "Artifact" && act.kind == tagMCDrop:
					st.artifact++
				}
			}
		case "EMC":
			if n := len(stack); n > 0 {
				top := stack[n-1]
				stack = stack[:n-1]
				if top.kind == tagMCDrop {
					rw.drop(idx)
				}
			}
		}
		return true
	})
	if !st.changed {
		return nil, st
	}
	return rw.bytes(), st
}

// tagRewriteStream rewrites one content stream in place. dry computes the counts only.
func (d *Document) tagRewriteStream(stm *Stream, res *Dict, decide tagMCDecide, dry bool) (tagMCStats, error) {
	data, err := stm.Decode()
	if err != nil && len(data) == 0 {
		return tagMCStats{}, err
	}
	if res == nil {
		res = stm.Dict().Dict("Resources")
	}
	out, st := d.tagMCRewrite(data, res, decide)
	if st.changed && !dry {
		if err := stm.SetData(out, true); err != nil {
			return st, err
		}
	}
	return st, nil
}

// tagPageData returns the page's content streams joined as the interpreter reads them.
func (d *Document) tagPageData(p *Page) ([]byte, error) {
	var out []byte
	for i, s := range p.Contents() {
		b, err := s.Decode()
		if err != nil && len(b) == 0 {
			return nil, err
		}
		if i > 0 {
			out = append(out, '\n')
		}
		out = append(out, b...)
	}
	return out, nil
}

// tagRewritePage rewrites the page's content into one new stream when anything changed.
func (d *Document) tagRewritePage(p *Page, decide tagMCDecide, dry bool) (tagMCStats, error) {
	data, err := d.tagPageData(p)
	if err != nil {
		return tagMCStats{}, err
	}
	out, st := d.tagMCRewrite(data, p.Resources(), decide)
	if st.changed && !dry {
		if err := d.tagSetPageContent(p, out); err != nil {
			return st, err
		}
	}
	return st, nil
}

func (d *Document) tagSetPageContent(p *Page, data []byte) error {
	stm := NewStream(NewDict(), nil)
	if err := stm.SetData(data, true); err != nil {
		return err
	}
	ref, err := d.AddObject(stm)
	if err != nil {
		return err
	}
	return p.dict.Put("Contents", ref)
}
