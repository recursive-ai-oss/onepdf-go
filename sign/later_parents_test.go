package sign

// A field takes what it lacks from the field its /Parent names, whether or not
// the form's /Fields and /Kids say the same.

import "testing"

func (p *testPKI) wantCoverage(t *testing.T, final []byte, want Coverage) {
	t.Helper()
	v := verifyAll(openPDF(t, final), p.opts()...).Signatures[0]
	if v.Coverage != want || v.IsValid != (want == CoverageAllowedChanges) {
		t.Errorf("coverage %v, valid %v; want %v: %+v %q", v.Coverage, v.IsValid, want, v.Changes, v.Warnings)
	}
}

const (
	namedParent = "<</T(order)/FT/Tx/Kids[9 0 R]>>"
	kidWidget   = "<</Type/Annot/Subtype/Widget/Parent 8 0 R/Rect[10 10 90 30]/P 3 0 R"
	// The form lists the widget itself, not the field above it.
	widgetListed = "<</Fields[5 0 R 9 0 R]/SigFlags 3>>"
)

func fieldMDP(action string) string {
	return "/Reference[<</Type/SigRef/TransformMethod/FieldMDP/TransformParams<</Type/TransformParams/V/1.2/Action/" + action + ">>/Data 1 0 R>>]"
}

func TestFieldAttributesThroughParent(t *testing.T) {
	p := newTestPKI(t, false)
	for _, c := range []struct {
		name                    string
		parent, widget, update  string
		form, sigField, sigDict string
		want                    Coverage
	}{
		{name: "empty and free", widget: "/FT/Tx", update: "/V(999)", want: CoverageAllowedChanges},
		{name: "parent holds a value", parent: "/V(100)", widget: "/FT/Tx", update: "/V(999)", want: CoverageUncheckedContent},
		{name: "parent is read-only", parent: "/Ff 1", widget: "/FT/Tx", update: "/V(999)", want: CoverageDisallowedChanges},
		{name: "type from the parent", parent: "/FT/Btn/Ff 65536", update: "/AS/Yes", want: CoverageDisallowedChanges},
		{name: "parent locked", widget: "/FT/Tx", update: "/V(999)", sigField: "/Lock<</Action/Include/Fields[(order)]>>", want: CoverageDisallowedChanges},
		{name: "parent locked by transform", widget: "/FT/Tx", update: "/V(999)", sigDict: fieldMDP("Include/Fields[(order)]"), want: CoverageDisallowedChanges},
		{name: "all but another locked", widget: "/FT/Tx", update: "/V(999)", sigField: "/Lock<</Action/Exclude/Fields[(other)]>>", want: CoverageDisallowedChanges},
		{name: "another field locked", widget: "/FT/Tx", update: "/V(999)", sigDict: fieldMDP("Include/Fields[(other)]"), want: CoverageAllowedChanges},
		{name: "parents in a circle", parent: "/Parent 9 0 R", widget: "/FT/Tx", update: "/V(999)", want: CoverageUncheckedContent},
		{name: "listed both ways", parent: "/V(100)", widget: "/FT/Tx", update: "/V(999)", form: "<</Fields[5 0 R 9 0 R 8 0 R]/SigFlags 3>>", want: CoverageUncheckedContent},
	} {
		t.Run(c.name, func(t *testing.T) {
			form := c.form
			if form == "" {
				form = widgetListed
			}
			signed := p.formPDF(t, c.sigField, c.sigDict, map[int]string{
				4: form, 8: "<</T(order)" + c.parent + "/Kids[9 0 R]>>", 9: kidWidget + c.widget + ">>",
			})
			final := appendUpdate(signed, map[int]string{9: kidWidget + c.widget + c.update + ">>"}, 10, "1 0 R")
			p.wantCoverage(t, final, c.want)
		})
	}
}

// Where the fields along a chain give different types, each counts.
func TestDifferingTypesAlongParents(t *testing.T) {
	p := newTestPKI(t, false)
	for _, form := range []string{widgetListed, "<</Fields[5 0 R 8 0 R]/SigFlags 3>>"} {
		signed := p.formPDF(t, "", "", map[int]string{4: form, 8: "<</T(order)/FT/Sig/Kids[9 0 R]>>", 9: kidWidget + "/FT/Tx>>"})
		p.wantCoverage(t, appendUpdate(signed, map[int]string{9: kidWidget + "/FT/Tx/V(999)>>"}, 10, "1 0 R"), CoverageUncheckedContent)
	}
}

// A widget whose parents give no type is not taken for a signature's because a
// signature field lists it.
func TestUntypedWidgetUnderSignatureField(t *testing.T) {
	p := newTestPKI(t, false)
	for _, c := range []struct {
		name, parent string
		want         Coverage
	}{
		{"parents give the type", "<</T(order)/FT/Sig>>", CoverageAllowedChanges},
		{"parents give none", "<</T(order)>>", CoverageUncheckedContent},
	} {
		t.Run(c.name, func(t *testing.T) {
			signed := p.formPDF(t, "", "", map[int]string{
				4: "<</Fields[5 0 R 11 0 R]/SigFlags 3>>", 8: c.parent, 9: kidWidget + ">>",
				11: "<</FT/Sig/T(other)/Kids[9 0 R]>>",
			})
			final := appendUpdate(signed, map[int]string{4: "<</Fields[5 0 R 11 0 R]/SigFlags 3/DR<</Font<</F9 12 0 R>>>>>>", 12: "<</Type/Font/Subtype/Type1/BaseFont/Courier>>"}, 13, "1 0 R")
			p.wantCoverage(t, final, c.want)
		})
	}
}

// A widget that names a field as its parent takes its value, listed or not.
func TestWidgetMissingFromFields(t *testing.T) {
	p := newTestPKI(t, false)
	form := map[string]string{
		"named as a kid": namedParent,
		"not listed":     "<</T(order)/FT/Tx>>",
	}
	painted := "/AP<</N 10 0 R>>"
	for listed, parent := range form {
		for _, c := range []struct {
			name, widget, sigField string
			want                   Coverage
		}{
			{name: "free", want: CoverageAllowedChanges},
			{name: "read-only", widget: "/Ff 1", want: CoverageDisallowedChanges},
			{name: "locked", widget: "/T(total)", sigField: "/Lock<</Action/Include/Fields[(order.total)]>>", want: CoverageDisallowedChanges},
			{name: "showed something", widget: painted, want: CoverageUncheckedContent},
		} {
			t.Run(listed+", "+c.name, func(t *testing.T) {
				signed := p.formPDF(t, c.sigField, "", map[int]string{
					8: parent, 9: kidWidget + c.widget + ">>",
					10: "<</Type/XObject/Subtype/Form/BBox[0 0 80 20]/Length 14>>\nstream\n0 0 80 20 re f\nendstream",
				})
				final := appendUpdate(signed, map[int]string{8: parent[:len(parent)-2] + "/V(999)>>"}, 11, "1 0 R")
				p.wantCoverage(t, final, c.want)
			})
		}
	}
}

// A lock counts also where its signature is found only from a page.
func TestLockOfUnlistedSignature(t *testing.T) {
	p := newTestPKI(t, false)
	signed := p.formPDF(t, "", "", map[int]string{
		3:  "<</Type/Page/Parent 2 0 R/MediaBox[0 0 100 100]/Annots[5 0 R 9 0 R 11 0 R]/Contents 7 0 R>>",
		9:  kidWidget + ">>",
		11: "<</Type/Annot/Subtype/Widget/FT/Sig/T(Old)/Rect[0 0 0 0]/V 12 0 R/Lock<</Action/Include/Fields[(order)]>>>>",
		12: "<</Type/Sig/Contents<00>/ByteRange[0 1 2 3]>>",
	})
	final := appendUpdate(signed, map[int]string{8: "<</T(order)/FT/Tx/Kids[9 0 R]/V(999)>>"}, 13, "1 0 R")
	p.wantCoverage(t, final, CoverageDisallowedChanges)
}

// Only a signature dictionary is a value of a signature field that shows nothing.
func TestAddedSignatureFieldWithAnotherValue(t *testing.T) {
	p := newTestPKI(t, false)
	const widget = "<</Type/Annot/Subtype/Widget/T(order)/Rect[0 0 0 0]"
	signed := p.formPDF(t, "", "", nil)
	for _, c := range []struct {
		name string
		objs map[int]string
		want Coverage
	}{
		{"none", map[int]string{10: widget + "/FT/Sig>>"}, CoverageAllowedChanges},
		{"its own string", map[int]string{10: widget + "/FT/Sig/V(999)>>"}, CoverageUncheckedContent},
		{"its own dictionary of another kind", map[int]string{10: widget + "/FT/Sig/V<</S(999)>>>>"}, CoverageUncheckedContent},
		{"an inherited string", map[int]string{10: "<</FT/Sig/T(n)/V(999)/Kids[11 0 R]>>", 11: widget + "/Parent 10 0 R>>"}, CoverageUncheckedContent},
		{"a field without a widget", map[int]string{10: "<</FT/Sig/T(order)/V(999)>>"}, CoverageUncheckedContent},
	} {
		t.Run(c.name, func(t *testing.T) {
			c.objs[4] = "<</Fields[5 0 R 8 0 R 10 0 R]/SigFlags 3>>"
			p.wantCoverage(t, appendUpdate(signed, c.objs, 12, "1 0 R"), c.want)
		})
	}
}

// A number that any object of the signed file refers to cannot be given to a
// new object, whether or not the trailer leads to the reference.
func TestNumberReferredToByUnusedObject(t *testing.T) {
	p := newTestPKI(t, false)
	for _, c := range []struct {
		name, unused string
		want         Coverage
	}{
		{"not referred to", "<<>>", CoverageAllowedChanges},
		{"referred to", "<</Later 60 0 R>>", CoverageUnknown},
		{"under another generation", "<</Later[60 1 R]>>", CoverageUnknown},
	} {
		t.Run(c.name, func(t *testing.T) {
			signed := p.formPDF(t, "", "", map[int]string{40: c.unused})
			final := appendUpdate(signed, map[int]string{60: "<<>>"}, 61, "1 0 R")
			p.wantCoverage(t, final, c.want)
		})
	}
}

// A widget two parents below the field that is filled takes its value, also
// when no /Kids leads to it.
func TestWidgetTwoParentsBelow(t *testing.T) {
	p := newTestPKI(t, false)
	for _, c := range []struct {
		name, widget, sigField string
		want                   Coverage
	}{
		{name: "free", want: CoverageAllowedChanges},
		{name: "read-only", widget: "/Ff 1", want: CoverageDisallowedChanges},
		{name: "locked", sigField: "/Lock<</Action/Include/Fields[(order.mid.total)]>>", want: CoverageDisallowedChanges},
	} {
		t.Run(c.name, func(t *testing.T) {
			signed := p.formPDF(t, c.sigField, "", map[int]string{
				8:  "<</T(order)/FT/Tx>>",
				9:  "<</Type/Annot/Subtype/Widget/Parent 10 0 R/T(total)/Rect[10 10 90 30]/P 3 0 R" + c.widget + ">>",
				10: "<</T(mid)/Parent 8 0 R>>",
			})
			final := appendUpdate(signed, map[int]string{8: "<</T(order)/FT/Tx/V(999)>>"}, 11, "1 0 R")
			p.wantCoverage(t, final, c.want)
		})
	}
}

// A listed widget takes the value of the field it names as its /Parent, not only
// that of a field it is listed under.
func TestListedWidgetNamingAnotherParent(t *testing.T) {
	p := newTestPKI(t, false)
	for _, c := range []struct {
		name, form, other string
	}{
		{"listed in the fields", "<</Fields[5 0 R 8 0 R 9 0 R]/SigFlags 3>>", "<<>>"},
		{"listed under another field", "<</Fields[5 0 R 8 0 R 10 0 R]/SigFlags 3>>", "<</T(other)/Kids[9 0 R]>>"},
	} {
		for _, r := range []struct{ name, widget, sigField string }{
			{name: "read-only", widget: "/Ff 1"},
			{name: "locked", sigField: "/Lock<</Action/Include/Fields[(order.total)]>>"},
		} {
			t.Run(c.name+", "+r.name, func(t *testing.T) {
				signed := p.formPDF(t, r.sigField, "", map[int]string{
					4: c.form, 8: "<</T(order)/FT/Tx>>", 9: kidWidget + "/T(total)" + r.widget + ">>", 10: c.other,
				})
				final := appendUpdate(signed, map[int]string{8: "<</T(order)/FT/Tx/V(999)>>"}, 11, "1 0 R")
				p.wantCoverage(t, final, CoverageDisallowedChanges)
			})
		}
	}
}
