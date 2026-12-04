package onepdf_test

import (
	"bytes"
	"fmt"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/text"
)

// Tag gives every text block of an untagged file a role and writes the structure tree
// that goes with it. The roles are the caller's; nothing is guessed.
func ExampleDocument_Tag() {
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
	res, err := doc.Tag(pages, func(b onepdf.TagBlockInfo) onepdf.BlockRole {
		if b.BlockIndex == 0 {
			return onepdf.BlockHeading(1)
		}
		return onepdf.BlockParagraph()
	}, onepdf.WithTagLanguage("en-US"))
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println("elements:", res.ElementsWritten)
	for e := range doc.Structure().Elements() {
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
func ExampleTagPlan() {
	doc, _ := onepdf.OpenBytes(tagSample(), onepdf.WithEditing())
	pages, _ := text.Extract(doc, text.WithRetainGlyphs(true))
	plan := doc.NewTagPlan()
	plan.Title = "Sample"
	list, err := plan.Add(onepdf.TagL)
	if err != nil {
		fmt.Println(err)
		return
	}
	item, _ := list.Add(onepdf.TagLI)
	_, _ = item.Add(onepdf.TagLBody, onepdf.TagBlock(pages[0], 0))
	plan.ArtifactHeadersAndFooters(pages)
	if _, err := doc.ApplyTags(plan); err != nil {
		fmt.Println(err)
		return
	}
	for e := range doc.Structure().Elements() {
		fmt.Print(e.StandardType, " ")
	}
	fmt.Println()
	// Output:
	// Document L LI LBody
}

// RemoveTags takes the tags out again: the marked content, the structure tree and the
// catalog entries. A dry run only counts.
func ExampleDocument_RemoveTags() {
	doc, _ := onepdf.OpenBytes(tagSample(), onepdf.WithEditing())
	pages, _ := text.Extract(doc, text.WithRetainGlyphs(true))
	_, _ = doc.Tag(pages, func(onepdf.TagBlockInfo) onepdf.BlockRole { return onepdf.BlockParagraph() })
	res, err := doc.RemoveTags()
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(res.StructureTreeRemoved, res.SequencesRemoved > 0, doc.Structure() == nil)
	var out bytes.Buffer
	_ = doc.Save(&out)
	// Output:
	// true true true
}

// The structure tree is typed and editable: types, Alt text, spans and removal.
func ExampleStructElem_SetAlt() {
	doc, _ := onepdf.OpenBytes(tagSample(), onepdf.WithEditing())
	pages, _ := text.Extract(doc, text.WithRetainGlyphs(true))
	_, _ = doc.Tag(pages, func(onepdf.TagBlockInfo) onepdf.BlockRole { return onepdf.BlockParagraph() })
	for e := range doc.Structure().Elements() {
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
