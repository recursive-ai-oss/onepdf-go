package sign_test

// The form's default resources after signing. What was there may not change:
// the same tokens, references included, and the same objects behind them. New
// categories and new names may be added where the signature allows changes,
// except a name the signed file already uses without having it.

import (
	"fmt"
	"maps"
	"strings"
	"testing"

	"recursiveai.org/go/onepdf/sign"
)

const (
	drFont = "/Type/Font/Subtype/Type1/BaseFont/Helvetica"
	drHelv = "<<" + drFont + ">>"
	drBase = "<</Font<</Helv " + drHelv + "/F1 6 0 R>>/ProcSet[/PDF/Text]>>"
)

// drSigned signs a form with the given default resources ("" for none): a field
// whose default appearance names /Helv, and objs besides.
func drSigned(t *testing.T, p *laterPKI, level int, dr string, objs map[int]string) []byte {
	t.Helper()
	base := formBase()
	if dr != "" {
		dr = "/DR " + dr
	}
	base[1] = "<</Type/Catalog/Pages 2 0 R/AcroForm<</Fields[21 0 R]" + dr + "/DA(/Helv 10 Tf 0 g)>>>>"
	base[3] = strings.Replace(pageObj, "/Annots[10 0 R]", "/Annots[10 0 R 21 0 R]", 1)
	// The field keeps an appearance of its own, so that no viewer draws it.
	base[fAmount] = widget(30, "/FT/Tx/T(Amount)/V(100)/AP<</N 22 0 R>>")
	base[fAmountAP] = textAP("100")
	maps.Copy(base, objs)
	return p.sign(t, buildBase(base, nil), level)
}

// withDR is the update that gives the form the default resources dr, with objs besides.
func withDR(t *testing.T, prev []byte, dr string, objs map[int]string) []byte {
	t.Helper()
	form := entriesOf(mustOpen(t, prev).Catalog().Dict("AcroForm"))
	form["DR"] = dr
	up := map[int]string{1: catalogWith(t, prev, map[string]string{"AcroForm": dictString(form)})}
	maps.Copy(up, objs)
	return update(t, prev, revision{objs: up})
}

// drCase is one update to a signed file and what it amounts to.
type drCase struct {
	name string
	dr   string         // the signed default resources; "" for none
	objs map[int]string // further objects of the signed file
	new  string         // /DR after the update; "" leaves the form as it was
	up   map[int]string // further objects of the update
	want string         // where changes are allowed; an allowed one is not at level 1
	same bool           // nothing changed, so level 1 allows it too
}

// run judges each case after an approval signature and after certification at
// each level.
func (p *laterPKI) run(t *testing.T, cases []drCase) {
	t.Helper()
	for level := range 4 {
		for _, c := range cases {
			t.Run(fmt.Sprintf("%s/level%d", c.name, level), func(t *testing.T) {
				signed := drSigned(t, p, level, c.dr, c.objs)
				var final []byte
				if c.new == "" {
					final = update(t, signed, revision{objs: c.up})
				} else {
					final = withDR(t, signed, c.new, c.up)
				}
				want := c.want
				if level == 1 && !c.same {
					want = vDisallowed
				}
				p.want(t, fmt.Sprintf("dr-%s-%d", c.name, level), level, final, want)
			})
		}
	}
}

// helv is drBase with the given entries in /Helv.
func helv(entries string) string {
	return strings.Replace(drBase, drHelv, "<<"+entries+">>", 1)
}

// TestDefaultResourcesEntries: an entry that was there is compared as a whole.
func TestDefaultResourcesEntries(t *testing.T) {
	p := newLaterPKI(t)
	change := func(name, dr string) drCase { return drCase{name: name, dr: drBase, new: dr, want: vDisallowed} }
	p.run(t, []drCase{
		change("gains-differences", helv(drFont+"/Encoding<</Differences[49/nine]>>")),
		change("gains-blank-glyph", helv(drFont+"/Encoding<</Differences[48/space]>>")),
		change("gains-widths", helv(drFont+"/FirstChar 48/LastChar 49/Widths[0 0]")),
		change("other-base-font", helv("/Type/Font/Subtype/Type1/BaseFont/Courier")),
		change("loses-a-key", helv("/Type/Font/Subtype/Type1")),
		change("removed", "<</Font<</F1 6 0 R>>/ProcSet[/PDF/Text]>>"),
		change("category-removed", "<</Font<</Helv "+drHelv+"/F1 6 0 R>>>>"),
		change("category-not-a-dictionary", "<</Font[1]/ProcSet[/PDF/Text]>>"),
		change("procset-grows", strings.Replace(drBase, "/Text]", "/Text/ImageC]", 1)),
		change("procset-other-spelling", strings.Replace(drBase, "/Text]", "/T#65xt]", 1)),
		change("other-spelling", helv(strings.Replace(drFont, "/Helvetica", "/Helvetic#61", 1))),
		change("other-reference", strings.Replace(drBase, "6 0 R", "31 0 R", 1)),
	})
}

// TestDefaultResourcesAdditions: new names and new categories, and the old ones
// written in another order.
func TestDefaultResourcesAdditions(t *testing.T) {
	p := newLaterPKI(t)
	add := func(name, dr string, up map[int]string) drCase {
		return drCase{name: name, dr: drBase, new: dr, up: up, want: vAllowed}
	}
	order := add("order-and-space", "<< /ProcSet [ /PDF /Text ]\n/Font << /F1 6 0 R /Helv << /BaseFont /Helvetica /Subtype /Type1 /Type /Font >> >> >>", nil)
	order.same = true
	p.run(t, []drCase{
		order,
		add("name", strings.Replace(drBase, "/F1 6 0 R", "/F1 6 0 R/Cour<</Type/Font/Subtype/Type1/BaseFont/Courier>>", 1), nil),
		add("name-by-reference", strings.Replace(drBase, "/F1 6 0 R", "/F1 6 0 R/F2 100 0 R", 1), map[int]string{100: otherFontObj}),
		add("category", strings.Replace(drBase, "/ProcSet", "/ExtGState<</G0<</CA 1>>>>/ProcSet", 1), nil),
	})
}

// TestDefaultResourcesReferences: what an entry reaches through references
// counts as part of it, and a reference is not the value it names.
func TestDefaultResourcesReferences(t *testing.T) {
	p := newLaterPKI(t)
	const nested = "/Type/Font/Subtype/Type1/BaseFont/Helvetica/Encoding 32 0 R"
	enc := "<</BaseEncoding/WinAnsiEncoding>>"
	gained := "<<" + drFont + "/Encoding<</Differences[49/nine]>>>>"
	ref := helvRef("31 0 R")
	chain := map[int]string{31: "<<" + nested + ">>", 32: enc}
	p.run(t, []drCase{
		{name: "now-a-reference", dr: drBase, new: ref, up: map[int]string{31: drHelv}, want: vDisallowed},
		{name: "now-direct", dr: ref, objs: map[int]string{31: drHelv}, new: drBase, want: vDisallowed},
		{name: "another-object-alike", dr: ref, objs: map[int]string{31: drHelv}, new: helvRef("100 0 R"), up: map[int]string{100: drHelv}, want: vDisallowed},
		{name: "font-rewritten", dr: ref, objs: map[int]string{31: drHelv}, up: map[int]string{31: gained}, want: vDisallowed},
		{name: "nested-rewritten", dr: ref, objs: chain, up: map[int]string{32: "<</Differences[49/nine]>>"}, want: vDisallowed},
		{name: "nested-rewritten-and-a-name-added", dr: ref, objs: chain,
			new: strings.Replace(ref, "/F1 6 0 R", "/F1 6 0 R/F2 6 0 R", 1), up: map[int]string{32: "<</Differences[49/nine]>>"}, want: vDisallowed},
		{name: "nested-redirected", dr: ref, objs: chain, up: map[int]string{31: "<<" + strings.Replace(nested, "32 0 R", "100 0 R", 1) + ">>", 100: enc}, want: vDisallowed},
		{name: "name-added-beside-references", dr: ref, objs: chain,
			new: strings.Replace(ref, "/F1 6 0 R", "/F1 6 0 R/F2 6 0 R", 1), want: vAllowed},
		{name: "the-resources-rewritten", dr: "30 0 R", objs: map[int]string{30: drBase}, up: map[int]string{30: helv(drFont + "/Encoding<</Differences[49/nine]>>")}, want: vDisallowed},
		{name: "a-category-rewritten", dr: "<</Font 30 0 R>>", objs: map[int]string{30: "<</Helv " + drHelv + ">>"}, up: map[int]string{30: "<</Helv " + gained + ">>"}, want: vDisallowed},
		// An object that holds resources is content: rewriting it is refused
		// even when it only gains a name.
		{name: "the-resources-gain-a-name-in-place", dr: "30 0 R", objs: map[int]string{30: drBase}, up: map[int]string{30: strings.Replace(drBase, "/F1 6 0 R", "/F1 6 0 R/F2 6 0 R", 1)}, want: vDisallowed},
	})
}

func helvRef(ref string) string { return strings.Replace(drBase, drHelv, ref, 1) }

// TestDefaultResourcesStoredAppearance: an appearance without resources of its
// own takes its names from the form's.
func TestDefaultResourcesStoredAppearance(t *testing.T) {
	p := newLaterPKI(t)
	objs := map[int]string{
		21: widget(30, "/FT/Tx/T(Amount)/V(100)/AP<</N 30 0 R>>"),
		30: stream("/Type/XObject/Subtype/Form/BBox[0 0 100 14]", "/Tx BMC BT /Helv 10 Tf 2 3 Td (100) Tj ET EMC"),
	}
	p.run(t, []drCase{
		{name: "gains-differences", dr: drBase, objs: objs, new: helv(drFont + "/Encoding<</Differences[49/nine]>>"), want: vDisallowed},
	})
}

// TestDefaultResourcesFirst: resources the signed form lacked, and names the
// signed file uses without having them.
func TestDefaultResourcesFirst(t *testing.T) {
	p := newLaterPKI(t)
	p.run(t, []drCase{
		{name: "first-with-a-used-name", new: drBase, want: vUnchecked},
		{name: "first-with-other-names", new: "<</Font<</F2 6 0 R>>>>", want: vAllowed},
		{name: "used-name-in-another-category", dr: "<</XObject<</Helv 8 0 R>>>>", new: "<</XObject<</Helv 8 0 R>>/Font<</Helv " + drHelv + ">>>>", want: vUnchecked},
		{name: "used-name-again-in-another-category", dr: drBase, new: strings.Replace(drBase, "/ProcSet", "/XObject<</Helv 8 0 R>>/ProcSet", 1), want: vUnchecked},
		{name: "first-not-a-dictionary", new: "[1]", want: vDisallowed},
	})
}

// TestDefaultResourcesSeveralUpdates: each update is held to the one before it.
func TestDefaultResourcesSeveralUpdates(t *testing.T) {
	p := newLaterPKI(t)
	one := strings.Replace(drBase, "/F1 6 0 R", "/F1 6 0 R/F2 "+drHelv, 1)
	two := strings.Replace(one, "/F1 6 0 R", "/F1 6 0 R/F3 6 0 R", 1)
	gained := "<<" + drFont + "/Encoding<</Differences[49/nine]>>>>"
	for level := range 4 {
		signed := drSigned(t, p, level, drBase, nil)
		first := withDR(t, signed, one, nil)
		for _, c := range []struct {
			name  string
			final []byte
			want  string
		}{
			{"two-additions", withDR(t, first, two, nil), vAllowed},
			{"then-a-signed-entry-gains", withDR(t, first, strings.Replace(one, "/Helv "+drHelv, "/Helv "+gained, 1), nil), vDisallowed},
			{"then-an-added-entry-gains", withDR(t, first, strings.Replace(one, "/F2 "+drHelv, "/F2 "+gained, 1), nil), vDisallowed},
			{"changed-and-changed-back", withDR(t, withDR(t, signed, helv(drFont+"/Encoding<</Differences[49/nine]>>"), nil), drBase, nil), vDisallowed},
		} {
			if level == 1 {
				c.want = vDisallowed
			}
			t.Run(fmt.Sprintf("%s/level%d", c.name, level), func(t *testing.T) {
				p.want(t, fmt.Sprintf("dr-%s-%d", c.name, level), level, c.final, c.want)
			})
		}
	}
}

// TestDefaultResourcesCycles: objects that reach themselves are gone through once.
func TestDefaultResourcesCycles(t *testing.T) {
	p := newLaterPKI(t)
	ref := helvRef("31 0 R")
	added := strings.Replace(ref, "/F1 6 0 R", "/F1 6 0 R/F2 6 0 R", 1)
	own := map[int]string{31: "<<" + drFont + "/Self 31 0 R>>"}
	pair := map[int]string{31: "<<" + drFont + "/Next 32 0 R>>", 32: "[31 0 R 32 0 R 33 0 R]", 33: "33 0 R"}
	p.run(t, []drCase{
		{name: "itself", dr: ref, objs: own, new: added, want: vAllowed},
		// Objects that are only references have to be repaired to be read.
		{name: "one-another", dr: ref, objs: pair, new: added, want: sign.CoverageUnknown.String()},
	})
}

// TestDefaultResourcesWork: going through what the entries reach is charged.
func TestDefaultResourcesWork(t *testing.T) {
	p := newLaterPKI(t)
	const length = 3000
	chain := map[int]string{31 + length: "<<>>"}
	for i := range length {
		chain[31+i] = fmt.Sprintf("<</Next %d 0 R>>", 32+i)
	}
	// Many references to one object cost little more than one.
	chain[30] = "[" + strings.Repeat("31 0 R ", length) + "]"
	ref := helvRef("30 0 R")
	signed := drSigned(t, p, 0, ref, chain)
	// A new category without names: nothing else has to be looked up for it.
	final := withDR(t, signed, strings.Replace(ref, "/ProcSet", "/ExtGState<<>>/ProcSet", 1), nil)
	doc := mustOpen(t, final)
	measure := func(budget int) *sign.Measured { return sign.VerifyMeasured(doc, budget, p.options()...) }

	full := measure(0)
	if v := full.Signatures[0]; v.Coverage.String() != vAllowed {
		t.Fatalf("coverage %v, warnings %q", v.Coverage, v.Warnings)
	}
	// The same file with the resources written as they were: nothing to go through.
	plain := sign.VerifyMeasured(mustOpen(t, withDR(t, signed, ref, nil)), 0, p.options()...)
	more := full.Spent - plain.Spent
	if more < 2*length || more > 200*length {
		t.Errorf("going through %d objects cost %d steps more (%d and %d)", length, more, full.Spent, plain.Spent)
	}
	for _, short := range []int{1, more / 4, more / 2} {
		if v := measure(full.Spent - short).Signatures[0]; v.IsValid {
			t.Errorf("%d steps short of %d: %v, valid", short, full.Spent, v.Coverage)
		}
	}
}
