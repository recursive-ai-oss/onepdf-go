package sign_test

import (
	"slices"
	"strings"
	"testing"

	"recursiveai.org/go/onepdf/sign"
)

// A comparison is shared only by signatures that cover the same bytes: one made
// after a change does not answer with what the earlier one found.
func TestSharedComparisonOwnRevision(t *testing.T) {
	p := newLaterPKI(t)
	first := p.sign(t, buildBase(baseObjects(), nil), 0)
	second := p.sign(t, update(t, first, revision{objs: map[int]string{4: newContent}}), 0)
	file := update(t, second, revision{objs: map[int]string{7: "<</Title(Invoice 2)>>"}})
	m := sign.VerifyMeasured(mustOpen(t, file), 0, p.options()...)
	if len(m.Signatures) != 2 {
		t.Fatalf("%d signatures", len(m.Signatures))
	}
	if a, b := m.Signatures[0], m.Signatures[1]; a.Coverage != sign.CoverageDisallowedChanges || b.Coverage != sign.CoverageAllowedChanges {
		t.Errorf("coverage %v and %v", a.Coverage, b.Coverage)
	}
}

// A list of objects cut short is not left for the next signature, which has to
// find the cut for itself.
func TestNoteNotStoredAfterCut(t *testing.T) {
	p := newLaterPKI(t)
	first := p.sign(t, buildBase(baseObjects(), nil), 0)
	second := p.sign(t, first, 0)
	doc := mustOpen(t, second)
	limit := doc.ObjectCount() + 4
	many := map[int]string{}
	for i := range 20 {
		many[limit+i] = "<<>>"
	}
	// Both signatures compare the same two revisions at the last step.
	file := update(t, update(t, second, revision{objs: map[int]string{7: "<</Title(Again)>>"}}), revision{objs: many})
	sign.CompareAtMost(t, limit)
	m := sign.VerifyMeasured(mustOpen(t, file), 0, p.options()...)
	if len(m.Signatures) != 2 {
		t.Fatalf("%d signatures", len(m.Signatures))
	}
	for i, v := range m.Signatures {
		cut := slices.ContainsFunc(v.Warnings, func(w string) bool { return strings.Contains(w, "too many objects") })
		if v.IsValid || !cut {
			t.Errorf("signature %d: valid %v, warnings %q", i, v.IsValid, v.Warnings)
		}
	}
}

// Once an object needs a repair, a note of what differs is left and every
// number is looked at again.
func TestNoteLeftAfterRepair(t *testing.T) {
	p := newLaterPKI(t)
	signed := p.sign(t, buildBase(baseObjects(), nil), 0)
	file := update(t, signed, revision{objs: map[int]string{3: pageObj + " junk", 4: newContent}})
	pair := comparedPair(t, file)
	// The note names the object that needs the repair and one after the other
	// changed one.
	out, _ := sign.VerifyNoted(mustOpen(t, file), pair, []int{3, 10}, p.options()...)
	if !slices.ContainsFunc(out[0].Changes, func(c sign.Change) bool { return c.Object == 4 && !c.Allowed }) {
		t.Errorf("the replaced content was not looked at: %v %+v", out[0].Coverage, out[0].Changes)
	}
}
