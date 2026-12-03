package onepdf_test

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/device"
)

// glyphTrace records every glyph a page shows with its position, so a rewrite that moves
// or drops a glyph shows up as a different trace.
type glyphTrace struct {
	device.Base
	sb strings.Builder
}

func (g *glyphTrace) ShowText(run *device.GlyphRun, st *device.State) {
	for _, gl := range run.Glyphs {
		x, y := run.Matrix.Apply(gl.X, gl.Y)
		x, y = st.CTM.Apply(x, y)
		fmt.Fprintf(&g.sb, "%s@%.3f,%.3f ", gl.Unicode, x, y)
	}
}

func traceOf(t testing.TB, data []byte) string {
	t.Helper()
	doc, err := onepdf.OpenBytes(data)
	if err != nil {
		t.Fatal(err)
	}
	var sb strings.Builder
	for i := 0; i < doc.NumPages(); i++ {
		p, err := doc.Page(i)
		if err != nil {
			t.Fatal(err)
		}
		g := &glyphTrace{}
		if err := p.Interpret(g); err != nil {
			t.Fatal(err)
		}
		sb.WriteString(g.sb.String())
		sb.WriteString("|")
	}
	return sb.String()
}

const tagFont = "<</Type /Font/Subtype /Type1/BaseFont /Courier>>"

func tagSample() []byte {
	return drawingPDF(
		"BT /F1 12 Tf 10 80 Td (Title) Tj ET BT /F1 10 Tf 10 50 Td [(Body) -120 (text) 30 (here)] TJ 0 -14 Td (second line) Tj ET",
		"/Resources <</Font <</F1 5 0 R>>>>", tagFont)
}

func tagByRole(info onepdf.TagBlockInfo) onepdf.BlockRole {
	if info.BlockIndex == 0 {
		return onepdf.BlockHeading(1)
	}
	return onepdf.BlockParagraph()
}

func tagText(t testing.TB, doc *onepdf.Document) []*onepdf.PageText {
	t.Helper()
	pages, err := doc.Text(onepdf.WithRetainGlyphs(true), onepdf.WithTextMode(onepdf.TextContentOrder))
	if err != nil {
		t.Fatal(err)
	}
	return pages
}

func tagSave(t testing.TB, doc *onepdf.Document) []byte {
	t.Helper()
	var out bytes.Buffer
	if err := doc.Save(&out); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// Tagging inserts marked content and writes a tree; what the page shows stays the same,
// including the glyphs of a TJ array that is split between elements.
func TestTagKeepsVisibleOutput(t *testing.T) {
	data := tagSample()
	before := traceOf(t, data)
	doc, err := onepdf.OpenBytes(data, onepdf.WithEditing())
	if err != nil {
		t.Fatal(err)
	}
	res, err := doc.Tag(tagText(t, doc), tagByRole)
	if err != nil {
		t.Fatal(err)
	}
	if res.ContentSequences == 0 || res.ElementsWritten < 3 {
		t.Fatalf("result %+v", res)
	}
	out := tagSave(t, doc)
	if after := traceOf(t, out); after != before {
		t.Fatalf("glyphs moved:\nbefore %s\nafter  %s", before, after)
	}
	re, err := onepdf.OpenBytes(out)
	if err != nil {
		t.Fatal(err)
	}
	types := map[string]int{}
	for e := range re.Structure().Elements() {
		types[e.StandardType]++
	}
	if types["H1"] != 1 || types["P"] < 1 || types["Document"] != 1 {
		t.Fatalf("element types %v", types)
	}
}

// A document that has tags is refused, and RemoveTags makes it taggable again.
func TestTagRefusesTaggedAndRemoveTags(t *testing.T) {
	doc, _ := onepdf.OpenBytes(tagSample(), onepdf.WithEditing())
	if _, err := doc.Tag(tagText(t, doc), tagByRole); err != nil {
		t.Fatal(err)
	}
	_, err := doc.Tag(tagText(t, doc), tagByRole)
	var te *onepdf.TagError
	if !errors.Is(err, onepdf.ErrTagging) || !errors.As(err, &te) || te.Reason != onepdf.TagAlreadyTagged {
		t.Fatalf("second Tag: %v", err)
	}
	dry, err := doc.RemoveTags(onepdf.RemoveTagsOptions{DryRun: true})
	if err != nil || !dry.StructureTreeRemoved || dry.SequencesRemoved == 0 {
		t.Fatalf("dry run %+v %v", dry, err)
	}
	res, err := doc.RemoveTags(onepdf.RemoveTagsOptions{})
	if err != nil || res.SequencesRemoved != dry.SequencesRemoved {
		t.Fatalf("remove %+v %v", res, err)
	}
	out := tagSave(t, doc)
	if traceOf(t, out) != traceOf(t, tagSample()) {
		t.Fatal("text changed by removing tags")
	}
	re, _ := onepdf.OpenBytes(out)
	if re.Structure() != nil {
		t.Fatal("a structure tree is left")
	}
}

// Editing the tree: types, Alt, spans and removal reach the saved file.
func TestStructureEditRoundTrip(t *testing.T) {
	doc, _ := onepdf.OpenBytes(tagSample(), onepdf.WithEditing())
	if _, err := doc.Tag(tagText(t, doc), tagByRole); err != nil {
		t.Fatal(err)
	}
	tree := doc.Structure()
	var h, p *onepdf.StructElem
	for e := range tree.Elements() {
		switch e.StandardType {
		case "H1":
			h = e
		case "P":
			if p == nil {
				p = e
			}
		}
	}
	if h == nil || p == nil {
		t.Fatal("no H1 or P")
	}
	if err := h.SetType("H2"); err != nil {
		t.Fatal(err)
	}
	if err := h.SetAlt("Heading"); err != nil {
		t.Fatal(err)
	}
	if err := p.SetColSpan(3); err != nil {
		t.Fatal(err)
	}
	if n, ok := p.ColSpan(); !ok || n != 3 {
		t.Fatalf("ColSpan %d %v", n, ok)
	}
	if err := p.Remove(onepdf.StructToArtifacts); err != nil {
		t.Fatal(err)
	}
	if !p.IsRemoved() {
		t.Fatal("not removed")
	}
	if _, err := tree.Items(); err != nil {
		t.Fatal(err)
	}
	re, err := onepdf.OpenBytes(tagSave(t, doc))
	if err != nil {
		t.Fatal(err)
	}
	got := ""
	for e := range re.Structure().Elements() {
		got += e.Type + ":" + e.Alt + ";"
	}
	if !strings.Contains(got, "H2:Heading;") || strings.Contains(got, "H1:") {
		t.Fatalf("saved tree %q", got)
	}
}

// A tree read before an edit by another route is marked stale rather than silently wrong.
func TestStructureStaleAfterRemoveTags(t *testing.T) {
	doc, _ := onepdf.OpenBytes(tagSample(), onepdf.WithEditing())
	if _, err := doc.Tag(tagText(t, doc), tagByRole); err != nil {
		t.Fatal(err)
	}
	old := doc.Structure()
	if _, err := doc.RemoveTags(onepdf.RemoveTagsOptions{}); err != nil {
		t.Fatal(err)
	}
	if !old.IsStale() {
		t.Fatal("old tree is not stale")
	}
	if _, err := old.Items(); !errors.Is(err, onepdf.ErrStaleStructure) {
		t.Fatalf("Items on a stale tree: %v", err)
	}
}

// Content that two elements claim, or a table row outside a table, is refused with a typed
// error and the document stays untouched.
func TestTagPlanRefusals(t *testing.T) {
	data := tagSample()
	doc, _ := onepdf.OpenBytes(data, onepdf.WithEditing())
	pages := tagText(t, doc)
	plan := doc.NewTagPlan()
	p1, err := plan.Add(onepdf.TagP, onepdf.TagBlock(pages[0], 0))
	if err != nil || p1 == nil {
		t.Fatal(err)
	}
	if _, err := plan.Add(onepdf.TagP, onepdf.TagBlock(pages[0], 0)); err == nil {
		if _, err = doc.ApplyTags(plan); !errors.Is(err, onepdf.ErrTagging) {
			t.Fatalf("double claim: %v", err)
		}
	}
	bad := doc.NewTagPlan()
	if _, err := bad.Add(onepdf.TagTR, onepdf.TagBlock(pages[0], 0)); err == nil {
		if _, err = doc.ApplyTags(bad); !errors.Is(err, onepdf.ErrTagging) {
			t.Fatalf("TR outside Table: %v", err)
		}
	}
	if traceOf(t, tagSave(t, doc)) != traceOf(t, data) || doc.Structure() != nil {
		t.Fatal("a refused plan changed the document")
	}
}

// Tagging the same bytes twice gives the same bytes.
func TestTagDeterministic(t *testing.T) {
	var outs [2][]byte
	for i := range outs {
		doc, _ := onepdf.OpenBytes(tagSample(), onepdf.WithEditing())
		if _, err := doc.Tag(tagText(t, doc), tagByRole); err != nil {
			t.Fatal(err)
		}
		outs[i] = tagSave(t, doc)
	}
	if !bytes.Equal(outs[0], outs[1]) {
		t.Fatal("output differs between runs")
	}
}

// A kerning number ahead of the first string of a TJ moves the first glyph; splitting the
// array between owners must keep it.
func TestTagKeepsLeadingKerning(t *testing.T) {
	data := drawingPDF("BT /F1 10 Tf 81 0 Td [1 (0000)] TJ ET", "/Resources <</Font <</F1 5 0 R>>>>", tagFont)
	doc, _ := onepdf.OpenBytes(data, onepdf.WithEditing())
	// The extraction merges the fourth glyph with another, so the run is split between a
	// paragraph and an artifact.
	if _, err := doc.Tag(tagText(t, doc), func(onepdf.TagBlockInfo) onepdf.BlockRole { return onepdf.BlockParagraph() }); err != nil {
		t.Fatal(err)
	}
	if got, want := traceOf(t, tagSave(t, doc)), traceOf(t, data); got != want {
		t.Fatalf("glyphs moved:\nbefore %s\nafter  %s", want, got)
	}
}

// PDF/UA preparation edits the tree's dictionaries, so a tree read before it is stale afterwards.
func TestStructureStaleAfterPreparePDFUA(t *testing.T) {
	doc, _ := onepdf.OpenBytes(tagSample(), onepdf.WithEditing())
	if _, err := doc.Tag(tagText(t, doc), tagByRole); err != nil {
		t.Fatal(err)
	}
	old := doc.Structure()
	_, _ = doc.PreparePDFUA(onepdf.PDFUAOptions{})
	if !old.IsStale() {
		t.Fatal("the tree read before PreparePDFUA is not stale")
	}
	if doc.Structure() == nil {
		t.Fatal("no tree after preparation")
	}
}
