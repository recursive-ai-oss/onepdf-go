package tag

import (
	"context"

	"recursiveai.org/go/onepdf/internal/hook"
)

// FindMissingContent lists the marked-content references of the tree whose /MCID no
// sequence carries in the page's content, or in the form stream a reference names.
// A Link or Figure that points at content that is not there is common in files from
// some producers.
func (t *Tree) FindMissingContent() ([]Node, error) {
	return t.FindMissingContentContext(context.Background())
}

// FindMissingContentContext is FindMissingContent that stops when ctx is done
// and returns ctx's error with what it had found. It checks between references.
func (t *Tree) FindMissingContentContext(ctx context.Context) ([]Node, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if t.IsStale() {
		return nil, staleError{}
	}
	d := t.doc
	pageIDs := map[int]map[int]bool{}
	streamIDs := map[any]map[int]bool{}
	var out []Node
	type frame struct {
		kids []Node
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
		case NodeElement:
			stack = append(stack, frame{c.Elem.Children, 0})
		case NodeContent:
			if err := ctx.Err(); err != nil {
				return out, err
			}
			var ids map[int]bool
			switch {
			case c.Stream != nil:
				if ids = streamIDs[c.Stream]; ids == nil {
					ids, _ = hook.MarkedContentIDs(d, -1, c.Stream)
					streamIDs[c.Stream] = ids
				}
			case c.Page >= 0 && c.Page < d.PageCount():
				if ids = pageIDs[c.Page]; ids == nil {
					ids, _ = hook.MarkedContentIDs(d, c.Page, nil)
					pageIDs[c.Page] = ids
				}
			}
			if !ids[c.MCID] {
				out = append(out, c)
			}
		}
	}
	return out, nil
}
