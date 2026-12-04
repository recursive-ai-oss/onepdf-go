package tag_test

import (
	"context"
	"testing"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/internal/ctxcheck"
	"recursiveai.org/go/onepdf/tag"
)

// A nil context.Context means context.Background in every exported function that takes one.
func TestNilContext(t *testing.T) {
	var nilCtx context.Context // a typed nil, so vet does not object to passing it
	para := func(tag.BlockInfo) tag.BlockRole { return tag.BlockParagraph() }
	fresh := func() *onepdf.Document {
		d, err := onepdf.OpenBytes(tagSample(), onepdf.WithEditing())
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	tagged := func() *onepdf.Document {
		d := fresh()
		if _, err := tag.Tag(d, tagText(t, d), para); err != nil {
			t.Fatal(err)
		}
		return d
	}
	cases := []ctxcheck.Case{
		{Name: "ApplyContext", Call: func() {
			d := fresh()
			plan, err := tag.PlanBlocks(d, tagText(t, d), para)
			if err != nil {
				t.Fatal(err)
			}
			tag.ApplyContext(nilCtx, d, plan)
		}},
		{Name: "TagContext", Call: func() { d := fresh(); tag.TagContext(nilCtx, d, tagText(t, d), para) }},
		{Name: "PlanBlocksContext", Call: func() { d := fresh(); tag.PlanBlocksContext(nilCtx, d, tagText(t, d), para) }},
		{Name: "RemoveContext", Call: func() { tag.RemoveContext(nilCtx, tagged()) }},
		{Name: "ArtifactGraphicsContext", Call: func() { tag.ArtifactGraphicsContext(nilCtx, fresh()) }},
		{Name: "Elem.TextContext", Call: func() {
			if e := firstElem(tag.Structure(tagged()).Children); e != nil {
				e.TextContext(nilCtx)
			} else {
				t.Fatal("no element")
			}
		}},
		{Name: "Tree.FindMissingContentContext", Call: func() { tag.Structure(tagged()).FindMissingContentContext(nilCtx) }},
	}
	ctxcheck.Run(t, ".", cases)
}
