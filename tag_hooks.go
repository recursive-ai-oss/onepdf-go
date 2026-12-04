package onepdf

import (
	"recursiveai.org/go/onepdf/internal/hook"
)

func init() {
	hook.MarkedContentIDs = func(doc any, page int, stream any) (map[int]bool, error) {
		d, ok := doc.(*Document)
		if !ok || d == nil {
			return nil, argErr("reading marked content needs an open document")
		}
		return d.markedContentIDs(page, stream)
	}
	hook.ArtifactizeContent = func(doc any, page int, stream any, mcids map[int]bool) error {
		d, ok := doc.(*Document)
		if !ok || d == nil {
			return argErr("rewriting marked content needs an open document")
		}
		return d.artifactizeContent(page, stream, mcids)
	}
}

// markedContentIDs lists the /MCID values of the BDC operators in a page's content, or in a form
// stream's.
func (d *Document) markedContentIDs(page int, stream any) (map[int]bool, error) {
	var data []byte
	var res *Dict
	if stm, ok := stream.(*Stream); ok && stm != nil {
		data, _ = stm.Decode()
		res = stm.Dict().Dict("Resources")
	} else {
		if page < 0 || page >= d.numPages() {
			return map[int]bool{}, nil
		}
		p, err := d.Page(page)
		if err != nil {
			return map[int]bool{}, nil
		}
		data, _ = d.tagPageData(p)
		res = p.Resources()
	}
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
	return ids, nil
}

// artifactizeContent turns the marked content with the given MCIDs into /Artifact sequences.
func (d *Document) artifactizeContent(page int, stream any, set map[int]bool) error {
	decide := func(tag string, props *Dict, named string) tagMCAction {
		if props != nil {
			if m := int(props.IntOr("MCID", -1)); m >= 0 && set[m] {
				return tagMCAction{kind: tagMCArtifact}
			}
		}
		return tagMCAction{}
	}
	if stm, ok := stream.(*Stream); ok && stm != nil {
		_, err := d.tagRewriteStream(stm, nil, decide, false)
		return err
	}
	p, err := d.Page(page)
	if err != nil {
		return nil
	}
	_, err = d.tagRewritePage(p, decide, false)
	return err
}
