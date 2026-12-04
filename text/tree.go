package text

import (
	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/internal/hook"
	"recursiveai.org/go/onepdf/internal/textlayout"
)

// treeFor returns the reading order of one page from the structure tree, or nil when
// the document has none.
func treeFor(doc *onepdf.Document, page int) *textlayout.TreeInfo {
	return treesByPage(doc, page+1)[page]
}

// treesByPage ranks the marked-content ids of each of the first pages pages in
// structure-tree order: the ids under one element form a group, and inline-level
// elements share the group of the element around them.
func treesByPage(doc *onepdf.Document, pages int) map[int]*textlayout.TreeInfo {
	if doc == nil || pages <= 0 {
		return nil
	}
	return hook.StructReadingOrder(doc, pages)
}
