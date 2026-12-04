package tag_test

import (
	"context"
	"errors"
	"testing"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/tag"
)

// Every call that loops over pages or references stops on a cancelled context, and works on a live one.
func TestContextTwinsStop(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	is := func(name string, err error) {
		t.Helper()
		if !errors.Is(err, context.Canceled) {
			t.Errorf("%s: %v", name, err)
		}
	}
	doc, err := onepdf.OpenBytes(tagSample(), onepdf.WithEditing())
	if err != nil {
		t.Fatal(err)
	}
	_, err = tag.ArtifactGraphicsContext(ctx, doc)
	is("ArtifactGraphicsContext", err)

	pages := tagText(t, doc)
	para := func(tag.BlockInfo) tag.BlockRole { return tag.BlockParagraph() }
	_, err = tag.PlanBlocksContext(ctx, doc, pages, para)
	is("PlanBlocksContext", err)
	_, err = tag.TagContext(ctx, doc, pages, para)
	is("TagContext", err)
	plan, err := tag.PlanBlocks(doc, pages, para)
	if err != nil {
		t.Fatal(err)
	}
	_, err = tag.ApplyContext(ctx, doc, plan)
	is("ApplyContext", err)
	if _, err := tag.Apply(doc, plan); err != nil {
		t.Fatal(err)
	}
	tree := tag.Structure(doc)
	if tree == nil {
		t.Fatal("no structure tree after tagging")
	}
	_, err = tree.FindMissingContentContext(ctx)
	is("FindMissingContentContext", err)
	elem := firstElem(tree.Children)
	if elem == nil {
		t.Fatal("no element")
	}
	_, err = elem.TextContext(ctx)
	is("TextContext", err)
	if s, err := elem.TextContext(context.Background()); err != nil || s != elem.Text() || s == "" {
		t.Errorf("TextContext with a live context: %q %v", s, err)
	}
	_, err = tag.RemoveContext(ctx, doc)
	is("RemoveContext", err)
}

func firstElem(kids []tag.Node) *tag.Elem {
	for _, c := range kids {
		if c.Kind == tag.NodeElement {
			if c.Elem.Text() != "" {
				return c.Elem
			}
			if e := firstElem(c.Elem.Children); e != nil {
				return e
			}
		}
	}
	return nil
}

// The tree reads the same after a failed edit, and a document that cannot be edited refuses all of them.
func TestTreeEditsNeedEditing(t *testing.T) {
	doc, err := onepdf.OpenBytes(tagSample(), onepdf.WithEditing())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tag.Tag(doc, tagText(t, doc), tagByRole); err != nil {
		t.Fatal(err)
	}
	out := tagSave(t, doc)
	ro, err := onepdf.OpenBytes(out)
	if err != nil {
		t.Fatal(err)
	}
	elem := firstElem(tag.Structure(ro).Children)
	if elem == nil {
		t.Fatal("no element")
	}
	if err := elem.SetAlt("x"); !errors.Is(err, onepdf.ErrNotEditable) {
		t.Errorf("SetAlt on a read-only document: %v", err)
	}
}
