package onepdf

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"recursiveai.org/go/onepdf/device"
	"recursiveai.org/go/onepdf/internal/hook"
	"recursiveai.org/go/onepdf/internal/pagetext"
)

// endStream turns the operators recorded for a finished stream into a rewritten stream.
func (ro *tagObserver) endStream(s *stream) {
	n := len(ro.stack)
	if n == 0 {
		return
	}
	fr := ro.stack[n-1]
	ro.stack = ro.stack[:n-1]
	if !fr.edit {
		return
	}
	if fr.kind == srcPage {
		ro.root = ro.emit(fr)
		return
	}
	sum := &tagChildSum{owners: fr.owners, crefs: map[int]int{}}
	for _, r := range fr.recs {
		for _, p := range r.pieces {
			if _, ok := sum.crefs[p.owner]; !ok {
				sum.crefs[p.owner] = p.cref
			}
		}
	}
	if len(fr.owners) >= 2 {
		sum.unit = ro.emit(fr)
	}
	if n > 1 {
		ro.stack[n-2].child = sum
	}
}

// tagBDC writes the opening operator of a sequence for the piece's owner and says its MCID.
func (ro *tagObserver) tagBDC(u *tagUnit, p tagPiece) (text string, mcid int) {
	if p.owner >= 1 {
		mcid = u.nextID
		u.nextID++
		w := &editWriter{}
		w.name(ro.claims.roleOf(p.owner)).raw("<</MCID " + strconv.Itoa(mcid) + ">>").op("BDC")
		return string(w.b), mcid
	}
	switch -p.owner {
	case tagArtHeader:
		return "/Artifact <</Type /Pagination /Subtype /Header>> BDC", -1
	case tagArtFooter:
		return "/Artifact <</Type /Pagination /Subtype /Footer>> BDC", -1
	case tagArtWatermark:
		return "/Artifact <</Type /Pagination /Subtype /Watermark>> BDC", -1
	case tagArtLayout:
		return "/Artifact <</Type /Layout>> BDC", -1
	case tagArtPage:
		return "/Artifact <</Type /Page>> BDC", -1
	}
	return "/Artifact BMC", -1
}

// emit writes the marked-content operators of a stream into its rewriter.
//
// A sequence never crosses q, Q, BT, ET or a kept marked-content operator, so it begins
// and ends at one graphics-state level and in one text object (ISO 32000-2 14.6).
// Adjacent operators with the same owner share a sequence.
func (ro *tagObserver) emit(fr *tagFrame) *tagUnit {
	u := &tagUnit{res: fr.res, form: fr.src.stm, newX: fr.newX}
	rw := fr.rw
	type openSeq struct {
		owner int
		last  int
	}
	var open *openSeq
	closeSeq := func() {
		if open != nil {
			rw.insertAfter(open.last, []byte("EMC"))
			open = nil
		}
	}
	for ri := range fr.recs {
		r := &fr.recs[ri]
		switch r.kind {
		case tagRecBoundary:
			closeSeq()
			if r.copy != nil {
				w := &editWriter{}
				w.name(r.newDo).op("Do")
				rw.replace(r.idx, w.b)
			}
		case tagRecPaint:
			var buf []byte
			for pi, p := range r.pieces {
				if open == nil || open.owner != p.owner {
					if open != nil {
						if pi == 0 {
							closeSeq()
						} else {
							buf = append(buf, "EMC\n"...)
							open = nil
						}
					}
					bdc, mcid := ro.tagBDC(u, p)
					u.seqs = append(u.seqs, tagSeq{owner: p.owner, cref: p.cref, mcid: mcid})
					if pi == 0 {
						rw.insertBefore(r.idx, []byte(bdc))
					} else {
						buf = append(append(buf, bdc...), '\n')
					}
					open = &openSeq{owner: p.owner}
				}
				if r.split {
					buf = append(append(buf, p.text...), '\n')
				}
			}
			if r.split {
				rw.replace(r.idx, buf)
			}
			if open != nil {
				open.last = r.last
			}
		}
	}
	closeSeq()
	if rw.changed() {
		u.changed = true
		u.data = rw.bytes()
	}
	return u
}

// roleOf is the structure type of an element of the plan.
func (c *tagPageClaims) roleOf(id int) string {
	if id >= 0 && id < len(c.roles) {
		return c.roles[id]
	}
	return "P"
}

// tagPlanPage reads one page and plans its rewrite. slotsWant is the number of glyph
// slots the extractions saw (-1 when no extraction named the page).
func (d *Document) tagPlanPage(ctx context.Context, p *Page, claims *tagPageClaims) (*tagUnit, error) {
	fail := func(r uint8, why string) error { return tagErr(r, p.index, "%s", why) }
	for _, s := range p.Contents() {
		if _, derr := s.Decode(); derr != nil {
			return nil, fail(hook.TagContentUnreadable, "the page content could not be decoded")
		}
	}
	td := pagetext.NewDevice()
	switch lim := d.limits.MaxGlyphs; {
	case lim < 0:
		td.MaxGlyphs = 0
	case lim > 0:
		td.MaxGlyphs = lim
	}
	ro := &tagObserver{Device: td, claims: claims}
	icfg := newInterpConfig([]InterpretOption{WithBox(device.CropBox), WithRotation(true), WithUserUnit(false), WithScale(1),
		WithAnnotations(AnnotationsNone), WithGlyphOutlines(false)})
	in := newInterp(d, ctx, ro, icfg)
	in.obs, ro.in = ro, in
	var rerr error
	func() {
		defer func() {
			if r := recover(); r != nil {
				ro.problem(fmt.Sprintf("the page could not be interpreted: %v", r))
			}
		}()
		rerr = in.runPage(p)
	}()
	if rerr != nil {
		if errors.Is(rerr, ErrLimit) || errors.Is(rerr, context.Canceled) || errors.Is(rerr, context.DeadlineExceeded) {
			return nil, rerr
		}
		if ro.problems == "" {
			ro.problem("the page could not be read completely: " + rerr.Error())
		}
	}
	if ro.problems != "" {
		return nil, fail(hook.TagContentUnreadable, ro.problems)
	}
	if ro.dupe != "" {
		return nil, fail(hook.TagDuplicateContent, ro.dupe)
	}
	if ro.root == nil {
		return nil, fail(hook.TagContentUnreadable, "the page content could not be read")
	}
	if claims.slotsN >= 0 && td.Slot != claims.slotsN {
		return nil, fail(hook.TagContentChanged, "the page shows a different number of glyphs than the extraction saw")
	}
	return ro.root, nil
}
