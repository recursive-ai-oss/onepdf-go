package sign

import (
	"fmt"
	"maps"
	"testing"
)

const (
	paintsBlock = "<</Type/XObject/Subtype/Form/BBox[0 0 80 20]/Length 14>>\nstream\n0 0 80 20 re f\nendstream"
	utf16Total  = "<FEFF0074006F00740061006C>"
	textTotal   = "/FT/Tx/T(total)"
)

// sameNameDoc describes two widgets that carry one full name in different ways.
// Object 10 is filled; object 11 is the other one.
type sameNameDoc struct {
	name       string
	fields     string // /Fields besides the signature
	set, other string // entries of objects 10 and 11
	parent     string // object 12
	lock       string // the full name as a lock writes it
}

var sameNameDocs = []sameNameDoc{
	{"two top-level fields", "10 0 R 11 0 R", textTotal, textTotal, "", "(total)"},
	{"two kids", "12 0 R", "/Parent 12 0 R/T(total)", "/Parent 12 0 R/T(total)", "<</T(order)/FT/Tx/Kids[10 0 R 11 0 R]>>", "(order.total)"},
	{"a period inside /T", "12 0 R 11 0 R", "/Parent 12 0 R/T(total)", "/FT/Tx/T(order.total)", "<</T(order)/FT/Tx/Kids[10 0 R]>>", "(order.total)"},
	{"a trailing period", "10 0 R 11 0 R", textTotal, "/FT/Tx/T(total.)", "", "(total.)"},
	{"UTF-16", "10 0 R 11 0 R", textTotal, "/FT/Tx/T" + utf16Total, "", utf16Total},
	{"the other not listed", "10 0 R", textTotal, textTotal, "", "(total)"},
	{"the filled one not listed", "11 0 R", textTotal, textTotal, "", "(total)"},
	{"a kid without /Parent", "10 0 R 12 0 R", textTotal, textTotal, "<</T(order)/FT/Tx/Kids[11 0 R]>>", "(order.total)"},
	{"a kid without /Parent, locked by its own name", "10 0 R 12 0 R", textTotal, textTotal, "<</T(order)/FT/Tx/Kids[11 0 R]>>", "(total)"},
	{"a /Parent without /Kids", "10 0 R", "/FT/Tx/T(order.total)", "/Parent 12 0 R/T(total)", "<</T(order)/FT/Tx>>", "(order.total)"},
}

func certified(level int) (catalog, sigDict string) {
	catalog = "<</Type/Catalog/Pages 2 0 R/AcroForm 4 0 R>>"
	if level > 0 {
		catalog = "<</Type/Catalog/Pages 2 0 R/AcroForm 4 0 R/Perms<</DocMDP 6 0 R>>>>"
		sigDict = fmt.Sprintf("/Reference[<</Type/SigRef/TransformMethod/DocMDP/TransformParams<</Type/TransformParams/V/1.2/P %d>>/Data 1 0 R>>]", level)
	}
	return catalog, sigDict
}

func sameNameWidget(entries string) string {
	return "<</Type/Annot/Subtype/Widget/Rect[10 10 90 30]/P 3 0 R" + entries + ">>"
}

// Fields of one full name are one field: what is filled into one has to be
// allowed for all of them.
func TestFieldsOfOneName(t *testing.T) {
	p := newTestPKI(t, false)
	others := []struct {
		name, entries, lock string
		want                Coverage
	}{
		{"all empty and free", "", "", CoverageAllowedChanges},
		{"read-only", "/Ff 1", "", CoverageDisallowedChanges},
		{"a push button", "/FT/Btn/Ff 65536", "", CoverageDisallowedChanges},
		{"locked", "", "Include", CoverageDisallowedChanges},
		{"holding a value", "/V(100)", "", CoverageUncheckedContent},
		{"showing something", "/AP<</N 13 0 R>>", "", CoverageUncheckedContent},
	}
	for _, d := range sameNameDocs {
		for _, c := range others {
			for level := range 4 {
				want := c.want
				if level == 1 {
					want = CoverageDisallowedChanges
				}
				// A widget that the form does not list is an annotation, which
				// only level 3 lets change, and then unchecked at best.
				if d.name == "the filled one not listed" && want != CoverageDisallowedChanges {
					if want = CoverageDisallowedChanges; level == 3 {
						want = CoverageUncheckedContent
					}
				}
				t.Run(fmt.Sprintf("%s, %s, level %d", d.name, c.name, level), func(t *testing.T) {
					catalog, sigDict := certified(level)
					sigField := ""
					if c.lock != "" {
						sigField = "/Lock<</Action/" + c.lock + "/Fields[" + d.lock + "]>>"
					}
					objs := map[int]string{
						1:  catalog,
						3:  "<</Type/Page/Parent 2 0 R/MediaBox[0 0 100 100]/Annots[5 0 R 10 0 R 11 0 R]/Contents 7 0 R>>",
						4:  "<</Fields[5 0 R " + d.fields + "]/SigFlags 3>>",
						10: sameNameWidget(d.set),
						11: sameNameWidget(d.other + c.entries),
						13: paintsBlock,
					}
					if d.parent != "" {
						objs[12] = d.parent
					}
					signed := p.formPDF(t, sigField, sigDict, objs)
					final := appendUpdate(signed, map[int]string{10: sameNameWidget(d.set + "/V(999)")}, 14, "1 0 R")
					p.wantCoverage(t, final, want)
				})
			}
		}
	}
}

// A lock of a name keeps every widget of the name as it is drawn.
func TestLockedNameKeepsItsLook(t *testing.T) {
	p := newTestPKI(t, false)
	for _, lock := range []string{"(total)", "(total.)", "(.total)", "(order.total)"} {
		signed := p.formPDF(t, "/Lock<</Action/Include/Fields["+lock+"]>>", "", map[int]string{
			3:  "<</Type/Page/Parent 2 0 R/MediaBox[0 0 100 100]/Annots[5 0 R 11 0 R]/Contents 7 0 R>>",
			4:  "<</Fields[5 0 R 12 0 R]/SigFlags 3>>",
			11: sameNameWidget(textTotal),
			12: "<</T(order)/FT/Tx/Kids[11 0 R]>>",
			13: "<</Type/XObject/Subtype/Form/BBox[0 0 80 20]/Length 0>>\nstream\n\nendstream",
		})
		final := appendUpdate(signed, map[int]string{11: sameNameWidget(textTotal + "/AP<</N 13 0 R>>")}, 14, "1 0 R")
		p.wantCoverage(t, final, CoverageDisallowedChanges)
	}
}

// A field added with the name of another brings its value to that one.
func TestAddedFieldWithAName(t *testing.T) {
	p := newTestPKI(t, false)
	for _, c := range []struct {
		name, signed, added string
		onPage              bool
		want                Coverage
	}{
		{"of no other field", textTotal + "/Ff 1", "/FT/Tx/T(other)/V(999)", false, CoverageUncheckedContent},
		{"of a read-only field", textTotal + "/Ff 1", textTotal + "/V(999)", false, CoverageDisallowedChanges},
		{"of a read-only field, on a page", textTotal + "/Ff 1", textTotal + "/V(999)", true, CoverageDisallowedChanges},
		{"of a read-only field, as a signature", textTotal + "/Ff 1", "/FT/Sig/T(total)/V 6 0 R", false, CoverageDisallowedChanges},
		{"of a read-only field, without a value", textTotal + "/Ff 1", textTotal, false, CoverageAllowedChanges},
	} {
		t.Run(c.name, func(t *testing.T) {
			page := "<</Type/Page/Parent 2 0 R/MediaBox[0 0 100 100]/Annots[5 0 R 11 0 R%s]/Contents 7 0 R>>"
			signed := p.formPDF(t, "", "", map[int]string{
				3:  fmt.Sprintf(page, ""),
				4:  "<</Fields[5 0 R 11 0 R]/SigFlags 3>>",
				11: sameNameWidget(c.signed),
			})
			widget := "<</Type/Annot/Subtype/Widget/Rect[0 0 0 0]/P 3 0 R" + c.added + ">>"
			update := map[int]string{4: "<</Fields[5 0 R 11 0 R 14 0 R]/SigFlags 3>>", 14: widget}
			if c.onPage {
				maps.Copy(update, map[int]string{3: fmt.Sprintf(page, " 14 0 R")})
			}
			p.wantCoverage(t, appendUpdate(signed, update, 15, "1 0 R"), c.want)
		})
	}
}

// A widget that only a page lists gives its value to the others of its name,
// also where the certification lets an annotation change.
func TestUnlistedWidgetOfAReadOnlyName(t *testing.T) {
	p := newTestPKI(t, false)
	catalog, sigDict := certified(3)
	signed := p.formPDF(t, "", sigDict, map[int]string{
		1:  catalog,
		3:  "<</Type/Page/Parent 2 0 R/MediaBox[0 0 100 100]/Annots[5 0 R 10 0 R 11 0 R]/Contents 7 0 R>>",
		4:  "<</Fields[5 0 R 11 0 R]/SigFlags 3>>",
		10: sameNameWidget(textTotal),
		11: sameNameWidget(textTotal + "/Ff 1/V(100)"),
	})
	final := appendUpdate(signed, map[int]string{10: sameNameWidget(textTotal + "/V(999)")}, 12, "1 0 R")
	p.wantCoverage(t, final, CoverageDisallowedChanges)
}

// The value of an added widget may come from a field added above it, which the
// widget names and nothing lists.
func TestAddedParentWithAName(t *testing.T) {
	p := newTestPKI(t, false)
	const page = "<</Type/Page/Parent 2 0 R/MediaBox[0 0 100 100]/Annots[5 0 R 11 0 R%s]/Contents 7 0 R>>"
	signed := p.formPDF(t, "", "", map[int]string{
		3:  fmt.Sprintf(page, ""),
		4:  "<</Fields[5 0 R 11 0 R]/SigFlags 3>>",
		11: sameNameWidget(textTotal + "/Ff 1"),
	})
	update := map[int]string{
		3:  fmt.Sprintf(page, " 14 0 R"),
		14: "<</Type/Annot/Subtype/Widget/Rect[0 0 0 0]/P 3 0 R/Parent 15 0 R>>",
		15: "<<" + textTotal + "/V(999)>>",
	}
	p.wantCoverage(t, appendUpdate(signed, update, 16, "1 0 R"), CoverageDisallowedChanges)
}
