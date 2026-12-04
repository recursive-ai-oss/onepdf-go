package layout

import (
	"iter"
	"slices"
)

// maxPasses bounds the layouts of a document with a table of contents.
const maxPasses = 4

// contentsCollector is a canvas that only records the bookmarks drawn.
type contentsCollector struct {
	CanvasBase
	page    PageInfo
	entries []ContentsEntry
}

func (c *contentsCollector) add(e ContentsEntry) {
	e.Page = c.page.Label
	c.entries = append(c.entries, e)
}

// resolvedPages lays the document out until the bookmarks settle, then yields
// the pages of the last layout.
func (r *Run) resolvedPages() iter.Seq2[*Page, error] {
	return func(yield func(*Page, error) bool) {
		var entries []ContentsEntry
		names := map[*Bookmark]string{}
		for pass := 0; ; pass++ {
			sub := r.doc.Begin()
			sub.ctx.toc, sub.ctx.bmNames, sub.ctx.done = entries, names, r.ctx.done
			var pages []*Page
			for p, err := range sub.pages() {
				if err != nil {
					*r = *sub
					yield(nil, err)
					return
				}
				pages = append(pages, p)
			}
			col := &contentsCollector{}
			for _, p := range pages {
				col.page = p.Info
				p.Draw(col, sub.total, sub.secTot[p.Info.Section])
			}
			settled := slices.Equal(col.entries, entries)
			if settled || pass+1 >= maxPasses {
				if !settled {
					sub.ctx.Note("the table of contents did not settle in %d layouts", maxPasses)
				}
				*r = *sub
				for _, p := range pages {
					if !yield(p, nil) {
						return
					}
				}
				return
			}
			entries = col.entries
		}
	}
}
