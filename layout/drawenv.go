package layout

import (
	"fmt"
	"math"
)

// noted is a diagnostic with the place it holds in the order of a run: the page being laid
// out or drawn, and whether it came from layout (0) or drawing (1).
type noted struct {
	Diagnostic
	key int64
}

// Keys of notes made after the last page: drawing held-back pages and deferred counts, then
// the check of links against anchors.
const (
	keyLateDraw int64 = math.MaxInt64 - 2
	keyFinal    int64 = math.MaxInt64 - 1
)

func (o Options) noteLimit() int {
	if o.MaxDiagnostics <= 0 {
		return 1000
	}
	return o.MaxDiagnostics
}

// drawEnv is what drawing pages records: notes, the anchors drawn and the links to them. One
// goroutine at a time draws into it. Layout never reads it, which is what lets a page be
// drawn while the next is laid out.
type drawEnv struct {
	notes   []noted
	anchors map[string]bool // anchor names drawn
	linked  []string        // anchor names linked to, in drawing order
	limit   int

	// separate gives drawing an engine of its own; fonts and defaults make it.
	separate bool
	fonts    *Fonts
	defaults TextStyle
	eng      *Engine
}

func (e *drawEnv) add(key int64, path, msg string) {
	if len(e.notes) >= e.limit {
		return
	}
	e.notes = append(e.notes, noted{Diagnostic{Path: path, Message: msg}, key})
}

func (e *drawEnv) engine() *Engine {
	if e.eng == nil {
		e.eng = NewEngine(e.fonts)
		e.eng.Defaults = e.defaults
	}
	return e.eng
}

// checkAnchors notes every link to a name no anchor of the document has.
func (e *drawEnv) checkAnchors() {
	seen := map[string]bool{}
	for _, n := range e.linked {
		if !e.anchors[n] && !seen[n] {
			seen[n] = true
			e.add(keyFinal, "Linked", fmt.Sprintf("a link points at anchor %q, which the document does not have", n))
		}
	}
}

// mergeNotes interleaves the notes of layout and of drawing by key, each list being in key
// order already, and keeps the first limit. It returns nil for no notes.
func mergeNotes(layout, draw []noted, limit int) []Diagnostic {
	n := len(layout) + len(draw)
	if n == 0 {
		return nil
	}
	n = min(n, limit)
	out := make([]Diagnostic, 0, n)
	i, j := 0, 0
	for len(out) < n {
		switch {
		case j >= len(draw) || i < len(layout) && layout[i].key <= draw[j].key:
			out = append(out, layout[i].Diagnostic)
			i++
		default:
			out = append(out, draw[j].Diagnostic)
			j++
		}
	}
	return out
}
