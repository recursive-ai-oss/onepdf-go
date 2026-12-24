package sign

// A value set on a field is judged for every widget below it, one with a value
// of its own included, and a widget's own value beside the ones above it.

import "testing"

func TestValueSetAboveWidgetWithItsOwn(t *testing.T) {
	p := newTestPKI(t, false)
	for _, c := range []struct {
		name, widget, sigField, sigDict string
		want                            Coverage
	}{
		{name: "free and empty", widget: "/V()", want: CoverageAllowedChanges},
		{name: "holds a value", widget: "/V(100)", want: CoverageUncheckedContent},
		{name: "read-only", widget: "/V(100)/Ff 1", want: CoverageDisallowedChanges},
		{name: "read-only and empty", widget: "/V()/Ff 1", want: CoverageDisallowedChanges},
		{name: "read-only, named", widget: "/T(total)/V(100)/Ff 1", want: CoverageDisallowedChanges},
		{name: "locked", widget: "/T(total)/V(100)", sigField: "/Lock<</Action/Include/Fields[(order.total)]>>", want: CoverageDisallowedChanges},
		{name: "locked by transform", widget: "/V(100)", sigDict: fieldMDP("Include/Fields[(order)]"), want: CoverageDisallowedChanges},
		{name: "push button", widget: "/FT/Btn/Ff 65536/V(100)", want: CoverageDisallowedChanges},
	} {
		t.Run(c.name, func(t *testing.T) {
			signed := p.formPDF(t, c.sigField, c.sigDict, map[int]string{9: kidWidget + c.widget + ">>"})
			final := appendUpdate(signed, map[int]string{8: "<</T(order)/FT/Tx/Kids[9 0 R]/V(999)>>"}, 10, "1 0 R")
			p.wantCoverage(t, final, c.want)
		})
	}
}

// The widget's own value changes: the field above has its say about it.
func TestOwnValueBelowField(t *testing.T) {
	p := newTestPKI(t, false)
	for _, c := range []struct {
		name, parent string
		want         Coverage
	}{
		{"nothing above", "", CoverageAllowedChanges},
		{"empty above", "/V()", CoverageAllowedChanges},
		{"filled above", "/V(100)", CoverageUncheckedContent},
		{"read-only above", "/Ff 1", CoverageDisallowedChanges},
	} {
		t.Run(c.name, func(t *testing.T) {
			field := "<</T(order)/FT/Tx/Kids[9 0 R]" + c.parent + ">>"
			signed := p.formPDF(t, "", "", map[int]string{8: field, 9: kidWidget + "/Ff 0/V()>>"})
			final := appendUpdate(signed, map[int]string{9: kidWidget + "/Ff 0/V(999)>>"}, 10, "1 0 R")
			p.wantCoverage(t, final, c.want)
		})
	}
}

// The selected entries of a list count as its value does.
func TestSelectionSetAboveReadOnlyWidget(t *testing.T) {
	p := newTestPKI(t, false)
	field := "<</T(order)/FT/Ch/Opt[(a)(b)]/Kids[9 0 R]"
	signed := p.formPDF(t, "", "", map[int]string{8: field + ">>", 9: kidWidget + "/Ff 1>>"})
	p.wantCoverage(t, appendUpdate(signed, map[int]string{8: field + "/I[1]>>"}, 10, "1 0 R"), CoverageDisallowedChanges)
}

// A field typed as a signature field has its say over the widgets below it for
// any value that is no signature.
func TestValueSetOnSignatureTypedParent(t *testing.T) {
	p := newTestPKI(t, false)
	field := "<</T(order)/FT/Sig/Kids[9 0 R]"
	signed := p.formPDF(t, "", "", map[int]string{8: field + ">>", 9: kidWidget + "/FT/Tx/Ff 1>>"})
	p.wantCoverage(t, appendUpdate(signed, map[int]string{8: field + "/V(999)>>"}, 10, "1 0 R"), CoverageDisallowedChanges)
}

func TestValueSetAboveInlineWidget(t *testing.T) {
	p := newTestPKI(t, false)
	for _, c := range []struct {
		widget string
		want   Coverage
	}{{"/V()", CoverageAllowedChanges}, {"/V(100)", CoverageUncheckedContent}, {"/V(100)/Ff 1", CoverageDisallowedChanges}} {
		field := "<</T(order)/FT/Tx/Kids[" + kidWidget + c.widget + ">>]"
		signed := p.formPDF(t, "", "", map[int]string{8: field + ">>"})
		p.wantCoverage(t, appendUpdate(signed, map[int]string{8: field + "/V(999)>>"}, 10, "1 0 R"), c.want)
	}
}
