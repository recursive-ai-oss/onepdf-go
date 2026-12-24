package sign

import (
	"fmt"
	"maps"
	"testing"
)

// wantEither checks the coverage with and without unchecked content allowed.
func (p *testPKI) wantEither(t *testing.T, final []byte, want Coverage) {
	t.Helper()
	p.wantCoverage(t, final, want)
	v := verifyAll(openPDF(t, final), append(p.opts(), WithUncheckedContentAllowed())...).Signatures[0]
	if v.Coverage != want {
		t.Errorf("with unchecked content allowed: %v; want %v: %+v", v.Coverage, want, v.Changes)
	}
}

// filledBeside signs a file with an empty field, object 10, and another of its
// own, object 11, with the extra entries, and then fills the first.
func (p *testPKI) filledBeside(t *testing.T, form, other string, more map[int]string) []byte {
	t.Helper()
	objs := map[int]string{
		3:  "<</Type/Page/Parent 2 0 R/MediaBox[0 0 100 100]/Annots[5 0 R 10 0 R 11 0 R]/Contents 7 0 R>>",
		4:  "<</Fields[5 0 R 10 0 R 11 0 R]/SigFlags 3" + form + ">>",
		10: sameNameWidget(textTotal),
		11: sameNameWidget(other),
	}
	maps.Copy(objs, more)
	signed := p.formPDF(t, "", "", objs)
	return appendUpdate(signed, map[int]string{10: sameNameWidget(textTotal + "/V(999)")}, 14, "1 0 R")
}

// Once a value is filled in, an entry of any field that is not of its type
// leaves the changes unjudged. One that is missing, or refers to nothing, does
// not.
func TestEntriesOfTheWrongType(t *testing.T) {
	p := newTestPKI(t, false)
	const other = "/FT/Tx/T(other)"
	for _, entry := range []string{
		"/T/total", "/T 5", "/T[(total)]", "/DA 5", "/FT(Tx)", "/AS(on)", "/Subtype(Widget)",
		"/Ff(1)", "/Ff 1.0", "/MaxLen(2)", "/Q(1)", "/Parent 5", "/MK 5",
		"/Kids 5", "/Kids<<>>", "/Kids[5]", "/I 0", "/I[(0)]", "/Opt 5", "/Opt[5]", "/Opt[[(a)]]", "/RV 5", "/AP 5", "/AP<</N 5>>",
		"/AP<</D(x)>>", "/Lock 5", "/Lock<</Action(All)>>", "/Lock<</P(1)>>",
		"/Lock<</Fields[/total]>>", "/V 5", "/V true", "/V/total",
	} {
		t.Run(entry, func(t *testing.T) {
			// The entry comes after the good ones, so that it replaces
			// none of them: a key given twice needs a repair.
			entries := other
			switch {
			case entry[1] == 'T':
				entries = "/FT/Tx"
			case entry[1:3] == "FT":
				entries = "/T(other)"
			}
			p.wantEither(t, p.filledBeside(t, "", entries+entry, nil), CoverageUnknown)
		})
	}
	for _, widget := range []string{
		"<</Type/Annot/Subtype(Widget)/Rect[10 10 90 30]/FT/Tx/T(other)>>",
		"<</Type/Annot/Subtype/Widget/Rect 5/FT/Tx/T(other)>>",
		"<</Type/Annot/Subtype/Widget/Rect[0 0 0]/FT/Tx/T(other)>>",
		"<</Type/Annot/Subtype/Widget/Rect[10 10 90 30]/F(4)/FT/Tx/T(other)>>",
	} {
		p.wantEither(t, p.filledBeside(t, "", "", map[int]string{11: widget}), CoverageUnknown)
	}
	for i, form := range []string{"/DA 5", "/Q(1)", "/DR 5", "/NeedAppearances(true)"} {
		t.Run(fmt.Sprint("form ", i), func(t *testing.T) {
			p.wantEither(t, p.filledBeside(t, form, other, nil), CoverageUnknown)
		})
	}
	for _, entry := range []string{"", "/Ff 99 0 R", "/V 99 0 R", "/V null", "/AP 99 0 R", "/Kids[null 99 0 R]", "/V()", "/Opt[(a)[(b)(c)]]", "/AP<</N<</Length 0>>>>"} {
		t.Run("fine "+entry, func(t *testing.T) {
			p.wantEither(t, p.filledBeside(t, "", other+entry, nil), CoverageAllowedChanges)
		})
	}
}

// Without a change to a field or the form nothing rests on the entries.
func TestEntriesUnchangedForm(t *testing.T) {
	p := newTestPKI(t, false)
	signed := p.formPDF(t, "", "", map[int]string{8: "<</T/total/FT/Tx>>"})
	p.wantEither(t, appendUpdate(signed, map[int]string{30: "<</Title(x)>>"}, 31, "1 0 R/Info 30 0 R"), CoverageAllowedChanges)
}

// A field whose /T is no string has every name: it may be the read-only one
// that takes the value. A lock that lists something that is no name covers
// every field.
func TestNamesThatCannotBeCompared(t *testing.T) {
	p := newTestPKI(t, false)
	for _, name := range []string{"/T/total", "/T 5", "/T[(total)]"} {
		final := p.filledBeside(t, "", "/FT/Tx"+name+"/Ff 1/V(100)", nil)
		p.wantEither(t, final, CoverageDisallowedChanges)
	}
	// Above the widget, too.
	final := p.filledBeside(t, "", "/Parent 12 0 R", map[int]string{
		4:  "<</Fields[5 0 R 10 0 R 12 0 R]/SigFlags 3>>",
		12: "<</T/total/FT/Tx/Ff 1/V(100)/Kids[11 0 R]>>",
	})
	p.wantEither(t, final, CoverageDisallowedChanges)
	for _, c := range []struct {
		lock string
		want Coverage
	}{
		{"/Action/Include/Fields[/total]", CoverageDisallowedChanges},
		{"/Action/Include/Fields(total)", CoverageDisallowedChanges},
		{"/Action/Include/Fields[(other)7]", CoverageDisallowedChanges},
		{"/Action/Exclude/Fields[(total)/total]", CoverageUnknown},
		{"/Action/Include/Fields[(other)]", CoverageAllowedChanges},
		{"/Action/Exclude/Fields[(total)]", CoverageAllowedChanges},
	} {
		t.Run(c.lock, func(t *testing.T) {
			signed := p.formPDF(t, "/Lock<<"+c.lock+">>", "", map[int]string{
				3:  "<</Type/Page/Parent 2 0 R/MediaBox[0 0 100 100]/Annots[5 0 R 10 0 R]/Contents 7 0 R>>",
				4:  "<</Fields[5 0 R 10 0 R]/SigFlags 3>>",
				10: sameNameWidget(textTotal),
			})
			p.wantEither(t, appendUpdate(signed, map[int]string{10: sameNameWidget(textTotal + "/V(999)")}, 11, "1 0 R"), c.want)
		})
	}
}
