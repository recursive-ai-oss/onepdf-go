package onepdf

import (
	"context"
	"sort"

	"recursiveai.org/go/onepdf/device"
)

// fontUse collects the codes pages show with chosen font dictionaries.
type fontUse struct {
	want  []*Dict
	codes map[int]map[uint32]bool // by index into want
}

func fontSameDict(a, b *Dict) bool {
	if a == b {
		return true
	}
	ra, rb := a.Ref(), b.Ref()
	return !ra.IsZero() && ra == rb
}

// fontCodesShown interprets every page, with annotation appearances and with
// hidden optional content counted, and returns for each font dictionary the
// codes shown with it. A page that cannot be interpreted adds what it showed
// before it failed.
func (d *Document) fontCodesShown(ctx context.Context, fonts []*Dict) []map[uint32]bool {
	u := &fontUse{want: fonts, codes: map[int]map[uint32]bool{}}
	out := make([]map[uint32]bool, len(fonts))
	for i := range out {
		out[i] = map[uint32]bool{}
		u.codes[i] = out[i]
	}
	// Runs show one font many times in a row: the wanted fonts a dictionary matches are looked up once.
	var lastFd *Dict
	var hits []int
	hook := func(fd *Dict, code uint32, _ *device.GlyphRun) {
		if fd != lastFd || lastFd == nil {
			lastFd, hits = fd, hits[:0]
			for i, w := range u.want {
				if fontSameDict(fd, w) {
					hits = append(hits, i)
				}
			}
		}
		for _, i := range hits {
			u.codes[i][code] = true
		}
	}
	opt := interpretOpt(func(c *interpConfig) { c.fontShown = hook })
	for p := range d.Pages() {
		if ctx.Err() != nil {
			break
		}
		_ = p.InterpretContext(ctx, device.Base{}, WithGlyphOutlines(false), WithGeneratedAppearances(false),
			WithOptionalContent(func(*Dict) (bool, bool) { return true, true }), opt)
	}
	return out
}

// fontSortedCodes returns the codes of a set, ascending.
func fontSortedCodes(m map[uint32]bool) []int {
	out := make([]int, 0, len(m))
	for c := range m {
		out = append(out, int(c))
	}
	sort.Ints(out)
	return out
}
