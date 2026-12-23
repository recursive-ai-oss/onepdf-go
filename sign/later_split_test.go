package sign_test

import (
	"bytes"
	"strings"
	"testing"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/sign"
)

// A signature field whose widgets are objects of their own is judged by those
// widgets, as one merged with its widget is by itself.
func TestSignatureFieldApart(t *testing.T) {
	p := newLaterPKI(t)
	other := newLaterPKI(t)
	const area, none, blank = "100 100 300 150", "0 0 0 0", "/AP<</N 41 0 R>>"
	type field struct {
		name    string
		entry   string         // the field, object 20
		more    map[int]string // its widgets
		nothing bool
	}
	widgetAt := func(rect, rest string) string {
		return "<</Type/Annot/Subtype/Widget/F 4/Rect[" + rect + "]" + rest + ">>"
	}
	var fields []field
	for _, c := range []struct {
		name, rect, ap string
		nothing        bool
	}{
		{"area", area, "", false},
		{"area-blank", area, blank, false},
		{"no-area", none, "", true},
		{"no-area-blank", none, blank, true},
	} {
		fields = append(fields,
			field{"merged-" + c.name, widgetAt(c.rect, c.ap+"/FT/Sig/T(Second)"), nil, c.nothing},
			field{"apart-" + c.name, "<</FT/Sig/T(Second)/Kids[29 0 R]>>", map[int]string{29: widgetAt(c.rect, c.ap+"/Parent 20 0 R")}, c.nothing})
	}
	// A field with a rectangle of its own is judged, and so is each widget below it.
	for _, c := range []struct {
		name, rect string
		nothing    bool
	}{{"area", area, false}, {"no-area", none, true}} {
		fields = append(fields, field{"rect-and-widget-" + c.name, "<</FT/Sig/T(Second)/Rect[" + none + "]/Kids[29 0 R]>>",
			map[int]string{29: widgetAt(c.rect, "/Parent 20 0 R")}, c.nothing})
	}
	fields = append(fields,
		field{"two-widgets-one-with-area", "<</FT/Sig/T(Second)/Kids[29 0 R 30 0 R]>>", map[int]string{
			29: widgetAt(none, "/Parent 20 0 R"), 30: widgetAt(area, "/Parent 20 0 R")}, false},
		field{"widget-missing", "<</FT/Sig/T(Second)/Kids[999 0 R]>>", nil, false},
		field{"widgets-in-a-ring", "<</FT/Sig/T(Second)/Kids[29 0 R]>>", map[int]string{29: "<</Parent 20 0 R/Kids[20 0 R 29 0 R]>>"}, true})

	base := func(f field) []byte {
		objs := formBase()
		objs[fEmpty], objs[41] = f.entry, sizedForm("", "")
		for n, o := range f.more {
			objs[n] = o
		}
		return p.sign(t, buildBase(objs, nil), 0)
	}
	want := func(t *testing.T, file []byte, coverage sign.Coverage) {
		t.Helper()
		rep, err := sign.Verify(mustOpen(t, file), sign.WithTrustAnchors(p.root), sign.WithValidationTime(laterEpoch.AddDate(0, 0, 1)))
		if err != nil {
			t.Fatal(err)
		}
		if v := rep.Signatures[0]; v.Coverage != coverage || v.IsValid != (coverage == sign.CoverageAllowedChanges) {
			t.Errorf("%v, valid %v, want %v: %+v %q", v.Coverage, v.IsValid, coverage, v.Changes, v.Warnings)
		}
	}
	for _, f := range fields {
		t.Run(f.name, func(t *testing.T) {
			signed := base(f)
			found := sign.CoverageUncheckedContent
			if f.nothing {
				found = sign.CoverageAllowedChanges
			}
			// Without a key: the field is given a value that only says it is one.
			for _, typ := range []string{"Sig", "DocTimeStamp"} {
				valued := strings.TrimSuffix(f.entry, ">>") + "/V 300 0 R>>"
				want(t, update(t, signed, revision{objs: map[int]string{fEmpty: valued, 300: "<</Type/" + typ + ">>"}}), found)
			}
			// Signed by someone the caller does not trust, and by someone it does.
			for _, by := range []*laterPKI{other, p} {
				doc, err := onepdf.OpenBytes(signed, onepdf.WithEditing())
				if err != nil {
					t.Fatal(err)
				}
				var out bytes.Buffer
				if _, err := sign.Sign(doc, &out, by.cred, sign.WithSigningTime(laterEpoch), sign.WithFieldName("Second")); err != nil {
					t.Log("not signed:", err)
					return
				}
				switch {
				case by == p:
					want(t, out.Bytes(), sign.CoverageAllowedChanges)
				case f.name == "merged-area" || f.name == "apart-area" || f.name == "rect-and-widget-area":
					// Signing gave the widget an appearance it did not have.
					want(t, out.Bytes(), sign.CoverageDisallowedChanges)
				default:
					want(t, out.Bytes(), found)
				}
			}
		})
	}
}
