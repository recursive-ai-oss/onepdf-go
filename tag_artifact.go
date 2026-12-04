package onepdf

import (
	"context"

	"recursiveai.org/go/onepdf/internal/hook"
)

func init() {
	hook.TagArtifactGraphics = func(ctx context.Context, doc any) (*hook.UntaggedGraphicsResult, error) {
		d, ok := doc.(*Document)
		if !ok || d == nil {
			return nil, argErr("wrapping graphics needs an open document")
		}
		return d.artifactUntagged(ctx)
	}
}

// artifactUntagged wraps the graphics a tagged file paints outside any marked content in /Artifact
// sequences (ISO 14289-1 7.1). Pages already done keep their change when ctx ends the walk.
func (d *Document) artifactUntagged(ctx context.Context) (*hook.UntaggedGraphicsResult, error) {
	if err := d.editCheck(d.newest); err != nil {
		return nil, err
	}
	res := &hook.UntaggedGraphicsResult{}
	for i := 0; i < d.numPages(); i++ {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		p, err := d.Page(i)
		if err != nil {
			continue
		}
		data, err := d.tagPageData(p)
		if err != nil {
			res.Warnings = append(res.Warnings, "the content of page "+itoa(i)+" could not be decoded; it is left as it is")
			continue
		}
		out, pr := d.artifactScan(data, p.Resources())
		pr.PageIndex = i
		if out != nil {
			if err := d.tagSetPageContent(p, out); err != nil {
				return nil, err
			}
			res.StreamsChanged++
		}
		res.Wrapped += pr.Wrapped
		res.UntaggedTextOperators += pr.UntaggedTextOperators
		res.FormsLeft += pr.FormsLeft
		if pr.Wrapped+pr.UntaggedTextOperators+pr.FormsLeft > 0 {
			res.Pages = append(res.Pages, pr)
		}
	}
	return res, nil
}

type artMC uint8

const (
	artPlain artMC = iota
	artTagged
	artArtifact
)

// artifactScan wraps the uncovered graphics of one content stream and returns the new bytes, or nil when nothing changed.
func (d *Document) artifactScan(data []byte, res *Dict) ([]byte, hook.UntaggedGraphicsPage) {
	var pr hook.UntaggedGraphicsPage
	rw := newContentRewrite(data)
	var stack []artMC
	covered := 0
	pathFirst := -1
	wrap := func(first, last int) {
		rw.insertBefore(first, []byte("/Artifact BMC"))
		rw.insertAfter(last, []byte("EMC"))
		pr.Wrapped++
	}
	tagScan(d, data, func(op *tagOp) bool {
		idx := rw.add(op.start, op.end, op.inline)
		switch {
		case tagIsPathBuild(op.name):
			if pathFirst < 0 {
				pathFirst = idx
			}
		case op.name == "n":
			pathFirst = -1
		case tagIsPathPaint(op.name):
			first := idx
			if pathFirst >= 0 {
				first = pathFirst
			}
			pathFirst = -1
			if covered == 0 {
				wrap(first, idx)
			}
		case op.name == "sh" || op.name == "BI":
			if covered == 0 {
				wrap(idx, idx)
			}
		case op.name == "Tj" || op.name == "TJ" || op.name == "'" || op.name == "\"":
			if covered == 0 {
				pr.UntaggedTextOperators++
			}
		case op.name == "Do":
			if covered > 0 || len(op.operands) == 0 {
				break
			}
			name, ok := op.operands[len(op.operands)-1].(Name)
			if !ok || res == nil {
				break
			}
			xd := res.Dict("XObject")
			if xd == nil {
				break
			}
			stm, _ := xd.Get(string(name)).(*Stream)
			if stm == nil {
				break
			}
			if sub, _ := stm.Dict().Name("Subtype"); sub == "Form" && !d.artifactFormClean(stm, res, 0) {
				pr.FormsLeft++
				break
			}
			wrap(idx, idx)
		case op.name == "BDC" || op.name == "BMC":
			kind := artPlain
			tag, props, _ := tagMarkProps(op, res)
			switch {
			case props != nil && props.Has("MCID"):
				kind = artTagged
			case tag == "Artifact":
				kind = artArtifact
			}
			stack = append(stack, kind)
			if kind != artPlain {
				covered++
			}
		case op.name == "EMC":
			if n := len(stack); n > 0 {
				if stack[n-1] != artPlain {
					covered--
				}
				stack = stack[:n-1]
			}
		}
		return true
	})
	if !rw.changed() {
		return nil, pr
	}
	return rw.bytes(), pr
}

// artifactFormClean reports whether a form can be wrapped whole as an artifact: it can be
// read, shows no text outside marked content and tags nothing itself. Forms it draws are
// checked the same way, to a bounded depth.
func (d *Document) artifactFormClean(stm *Stream, parent *Dict, depth int) bool {
	if depth > 8 {
		return false
	}
	data, err := stm.Decode()
	if err != nil && len(data) == 0 {
		return false
	}
	res := stm.Dict().Dict("Resources")
	if res == nil {
		res = parent
	}
	clean := true
	covered := 0
	var stack []artMC
	tagScan(d, data, func(op *tagOp) bool {
		switch op.name {
		case "Tj", "TJ", "'", "\"":
			if covered == 0 {
				clean = false
			}
		case "BDC", "BMC":
			kind := artPlain
			tag, props, _ := tagMarkProps(op, res)
			switch {
			case props != nil && props.Has("MCID"):
				clean = false
				kind = artTagged
			case tag == "Artifact":
				kind = artArtifact
			}
			stack = append(stack, kind)
			if kind != artPlain {
				covered++
			}
		case "EMC":
			if n := len(stack); n > 0 {
				if stack[n-1] != artPlain {
					covered--
				}
				stack = stack[:n-1]
			}
		case "Do":
			if len(op.operands) == 0 || res == nil {
				break
			}
			name, ok := op.operands[len(op.operands)-1].(Name)
			if !ok {
				break
			}
			if xd := res.Dict("XObject"); xd != nil {
				if s, _ := xd.Get(string(name)).(*Stream); s != nil {
					if sub, _ := s.Dict().Name("Subtype"); sub == "Form" && covered == 0 && !d.artifactFormClean(s, res, depth+1) {
						clean = false
					}
				}
			}
		}
		return clean
	})
	return clean
}
