package tag_test

import (
	"bytes"
	"fmt"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/tag"
	"recursiveai.org/go/onepdf/text"
)

// Tag gives every text block of an untagged file a role and writes the structure tree
// that goes with it. The roles are the caller's; nothing is guessed.
func ExampleTag() {
	doc, err := onepdf.OpenBytes(tagSample(), onepdf.WithEditing())
	if err != nil {
		fmt.Println(err)
		return
	}
	pages, err := text.Extract(doc, text.WithRetainGlyphs(true))
	if err != nil {
		fmt.Println(err)
		return
	}
	res, err := tag.Tag(doc, pages, func(b tag.BlockInfo) tag.BlockRole {
		if b.BlockIndex == 0 {
			return tag.BlockHeading(1)
		}
		return tag.BlockParagraph()
	}, tag.WithLanguage("en-US"))
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println("elements:", res.ElementsWritten)
	for e := range tag.Structure(doc).Elements() {
		fmt.Println(e.StandardType, e.Text())
	}
	// Output:
	// elements: 3
	// Document Title Bodytexthere second line
	// H1 Title
	// P Bodytexthere second line
}

// A plan names the elements and the content each one holds: a block, some lines, words,
// a table cell, the graphics inside a rectangle or an annotation.
func ExamplePlan() {
	doc, _ := onepdf.OpenBytes(tagSample(), onepdf.WithEditing())
	pages, _ := text.Extract(doc, text.WithRetainGlyphs(true))
	plan := tag.NewPlan(doc)
	plan.Title = "Sample"
	list, err := plan.Add(tag.L)
	if err != nil {
		fmt.Println(err)
		return
	}
	item, _ := list.Add(tag.LI)
	_, _ = item.Add(tag.LBody, tag.Block(pages[0], 0))
	plan.ArtifactHeadersAndFooters(pages)
	if _, err := tag.Apply(doc, plan); err != nil {
		fmt.Println(err)
		return
	}
	for e := range tag.Structure(doc).Elements() {
		fmt.Print(e.StandardType, " ")
	}
	fmt.Println()
	// Output:
	// Document L LI LBody
}

// Remove takes the tags out again: the marked content, the structure tree and the
// catalog entries. A dry run only counts.
func ExampleRemove() {
	doc, _ := onepdf.OpenBytes(tagSample(), onepdf.WithEditing())
	pages, _ := text.Extract(doc, text.WithRetainGlyphs(true))
	_, _ = tag.Tag(doc, pages, func(tag.BlockInfo) tag.BlockRole { return tag.BlockParagraph() })
	res, err := tag.Remove(doc)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(res.StructureTreeRemoved, res.SequencesRemoved > 0, tag.Structure(doc) == nil)
	var out bytes.Buffer
	_ = doc.Save(&out)
	// Output:
	// true true true
}

// The structure tree is typed and editable: types, Alt text, spans and removal.
func ExampleElem_SetAlt() {
	doc, _ := onepdf.OpenBytes(tagSample(), onepdf.WithEditing())
	pages, _ := text.Extract(doc, text.WithRetainGlyphs(true))
	_, _ = tag.Tag(doc, pages, func(tag.BlockInfo) tag.BlockRole { return tag.BlockParagraph() })
	for e := range tag.Structure(doc).Elements() {
		if e.StandardType == "P" {
			_ = e.SetType("Sect")
			_ = e.SetAlt("Opening text")
			fmt.Println(e.Type, e.Alt)
			break
		}
	}
	// Output:
	// Sect Opening text
}

// Structure reads the tree of a tagged file; Elements walks it depth first.
func ExampleStructure() {
	doc, _ := onepdf.OpenBytes(tagSample(), onepdf.WithEditing())
	pages, _ := text.Extract(doc, text.WithRetainGlyphs(true))
	_, _ = tag.Tag(doc, pages, func(b tag.BlockInfo) tag.BlockRole {
		if b.BlockIndex == 0 {
			return tag.BlockHeading(2)
		}
		return tag.BlockParagraph()
	})
	tree := tag.Structure(doc)
	fmt.Println(tree.ElementCount(), "elements")
	for e := range tree.Elements() {
		fmt.Println(e.Type, len(e.Children))
	}
	// Output:
	// 3 elements
	// Document 2
	// H2 1
	// P 1
}

// ArtifactGraphics wraps what a tagged file paints outside any marked content in
// artifact sequences, so a PDF/UA check finds nothing left untagged.
func ExampleArtifactGraphics() {
	data := pdfWith("0 0 50 50 re f", "")
	doc, _ := onepdf.OpenBytes(data, onepdf.WithEditing())
	res, err := tag.ArtifactGraphics(doc)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(res.Wrapped, "wrapped in", res.StreamsChanged, "stream")
	// Output:
	// 1 wrapped in 1 stream
}
