package tag

import (
	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/device"
	"recursiveai.org/go/onepdf/text"
)

type tagKind int

const (
	tagKBlock tagKind = iota
	tagKLines
	tagKWords
	tagKCell
	tagKGraphics
	tagKAnnot
)

// Content names what an element holds: text an extraction found, marks inside
// an area, or an annotation. Build one with the Tag... constructors; the zero
// value names nothing.
type Content struct {
	kind                      tagKind
	pt                        *text.PageText
	page                      int
	block, line, first, count int
	cell                      int
	rect                      device.Rect
	annot                     *onepdf.Annotation
	err                       error
}

func tagBad(format string, a ...any) Content {
	return Content{err: argErr(format, a...)}
}

// Block names every glyph of block b of an extraction. The extraction must have kept
// its glyphs (WithRetainGlyphs, the default) and come from the document being tagged.
func Block(pt *text.PageText, b int) Content {
	if pt == nil || b < 0 || b >= len(pt.Blocks) {
		return tagBad("the block does not exist")
	}
	return Content{kind: tagKBlock, pt: pt, block: b}
}

// BlockOf is Block for a block taken from pt.Blocks.
func BlockOf(pt *text.PageText, b *text.Block) Content {
	if pt != nil {
		for i := range pt.Blocks {
			if &pt.Blocks[i] == b {
				return Block(pt, i)
			}
		}
	}
	return tagBad("the block is not one of the page's blocks")
}

// Lines names a run of lines of a block, for example one list item of a block that
// holds a whole list.
func Lines(pt *text.PageText, block, first, count int) Content {
	if pt == nil || block < 0 || block >= len(pt.Blocks) || first < 0 || count < 0 || first+count > len(pt.Blocks[block].Lines) {
		return tagBad("the lines do not exist")
	}
	return Content{kind: tagKLines, pt: pt, block: block, first: first, count: count}
}

// Words names a run of words in one line, for example a bullet or a link's text.
func Words(pt *text.PageText, block, line, first, count int) Content {
	if pt == nil || block < 0 || block >= len(pt.Blocks) || line < 0 || line >= len(pt.Blocks[block].Lines) {
		return tagBad("the line does not exist")
	}
	n := len(pt.Blocks[block].Lines[line].Words)
	if first < 0 || count < 0 || first+count > n {
		return tagBad("the words do not exist")
	}
	return Content{kind: tagKWords, pt: pt, block: block, line: line, first: first, count: count}
}

// Cell names the words of one table cell of a line (Line.CellStarts).
func Cell(pt *text.PageText, block, line, cell int) Content {
	if pt == nil || block < 0 || block >= len(pt.Blocks) || line < 0 || line >= len(pt.Blocks[block].Lines) {
		return tagBad("the line does not exist")
	}
	l := &pt.Blocks[block].Lines[line]
	if cell < 0 || cell >= len(l.CellStarts) {
		return tagBad("the cell does not exist")
	}
	return Content{kind: tagKCell, pt: pt, block: block, line: line, cell: cell}
}

// Graphics names the marks that are not text (images, paths, shadings) whose bounds
// lie inside area, in upright page space, give or take one point.
func Graphics(page int, area device.Rect) Content {
	if page < 0 {
		return tagBad("the page does not exist")
	}
	return Content{kind: tagKGraphics, page: page, rect: area}
}

// GraphicsOn is Graphics for the page of an extraction.
func GraphicsOn(pt *text.PageText, area device.Rect) Content {
	if pt == nil {
		return tagBad("no page text")
	}
	return Content{kind: tagKGraphics, pt: pt, page: pt.Index, rect: area}
}

// Annotation ties an annotation (a link, or any other that is not a widget) to the
// element by an object reference.
func Annotation(a *onepdf.Annotation) Content {
	if a == nil || a.Page == nil {
		return tagBad("the annotation belongs to no page")
	}
	return Content{kind: tagKAnnot, annot: a, page: a.Page.Index()}
}
