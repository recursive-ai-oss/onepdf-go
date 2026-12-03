package onepdf

import "context"

// UntaggedGraphicsResult says what ArtifactUntaggedGraphics did.
type UntaggedGraphicsResult struct {
	// Wrapped counts the painting operations wrapped as artifacts.
	Wrapped int
	// StreamsChanged counts the page contents rewritten.
	StreamsChanged int
	// UntaggedTextOperators counts text-showing operators outside any marked content: whether
	// text is decoration is the caller's decision, so they are left.
	UntaggedTextOperators int
	// FormsLeft counts forms drawn outside marked content that were left alone because they
	// show text of their own, tag content of their own or cannot be read.
	FormsLeft int
	// Pages says it page by page, for the pages where anything was found.
	Pages []UntaggedGraphicsPage
	// Warnings name the pages whose content could not be decoded.
	Warnings []string
}

// UntaggedGraphicsPage is the result for one page.
type UntaggedGraphicsPage struct {
	PageIndex             int
	Wrapped               int
	UntaggedTextOperators int
	FormsLeft             int
}

// ArtifactUntaggedGraphics wraps the graphics a tagged file paints outside any marked
// content in /Artifact sequences, because ISO 14289-1 7.1 wants every piece of content to
// be real content or an artifact. A path is wrapped with its construction operators (re, m,
// l and the rest, up to f, S, B and the other painting operators); Do, sh and an inline image
// are wrapped alone; a clipping path that is never painted is left alone. Nothing else
// changes, so the page paints, extracts and interprets as before.
//
// The scan follows the rules of the PDF/UA check: a sequence with an /MCID is tagged, an
// /Artifact sequence is an artifact, and any other sequence (a /Span) is neither, so a
// graphic inside it is wrapped inside it. A form drawn outside marked content is wrapped
// where it is drawn, never inside. Text is never wrapped; untagged text is counted. A form
// that shows text outside marked content, tags content of its own or cannot be read is
// left alone and counted in FormsLeft. Annotation appearances and content reached only
// from patterns or from inside other forms are not edited. Running it again wraps nothing.
//
// The document needs WithEditing. A full save invalidates signatures; an incremental save
// keeps the signed revision.
func (d *Document) ArtifactUntaggedGraphics() (*UntaggedGraphicsResult, error) {
	return d.ArtifactUntaggedGraphicsContext(context.Background())
}

// ArtifactUntaggedGraphicsContext is ArtifactUntaggedGraphics that stops when
// ctx is done, between pages, and returns ctx's error with the result so far.
// Pages already done keep their change; running it again does the rest.
func (d *Document) ArtifactUntaggedGraphicsContext(ctx context.Context) (*UntaggedGraphicsResult, error) {
	if err := d.editCheck(d.newest); err != nil {
		return nil, err
	}
	res := &UntaggedGraphicsResult{}
	for i := 0; i < d.NumPages(); i++ {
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
func (d *Document) artifactScan(data []byte, res *Dict) ([]byte, UntaggedGraphicsPage) {
	var pr UntaggedGraphicsPage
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
