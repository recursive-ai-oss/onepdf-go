package sign_test

// Where the signed file has a field that a viewer may draw itself, an addition
// to the form's default resources can change what that field shows, and the
// check doesn't confirm it. Where it has none, additions are allowed.

import (
	"fmt"
	"maps"
	"strings"
	"testing"
)

// drawnAdd is drBase with one name more.
var drawnAdd = strings.Replace(drBase, "/F1 6 0 R", "/F1 6 0 R/ZaDb<</Type/Font/Subtype/Type1/BaseFont/ZapfDingbats>>", 1)

// drawnSigned signs a form with one widget on the page, listed in the form or
// not, and objs besides.
func drawnSigned(t *testing.T, p *laterPKI, level int, form, fields string, objs map[int]string) []byte {
	t.Helper()
	base := map[int]string{
		1: "<</Type/Catalog/Pages 2 0 R/AcroForm<</Fields[" + fields + "]" + form + "/DA(/Helv 10 Tf 0 g)>>>>",
		3: strings.Replace(pageObj, "/Annots[10 0 R]", "/Annots[10 0 R 21 0 R]", 1),
	}
	all := baseObjects()
	maps.Copy(all, base)
	maps.Copy(all, objs)
	return p.sign(t, buildBase(all, nil), level)
}

// TestDrawnFieldsAndResources: which signed widgets a viewer may draw itself.
func TestDrawnFieldsAndResources(t *testing.T) {
	p := newLaterPKI(t)
	shown := map[int]string{30: textAP("100")}
	plain := func(entries string) map[int]string {
		m := maps.Clone(shown)
		m[21] = widget(30, entries)
		return m
	}
	// kid is a widget of the field 40, which the page does not hold.
	kid := func(parent, widgetEntries string) map[int]string {
		return map[int]string{21: widget(30, widgetEntries), 40: "<<" + parent + ">>", 30: textAP("100")}
	}
	const (
		stored   = "/AP<</N 30 0 R>>"
		text     = "/FT/Tx/T(Sum)/V(100)"
		ticked   = "/FT/Btn/T(Agree)/V/Yes/AS/Yes"
		unticked = "/FT/Btn/T(Agree)/V/Off/AS/Off"
		anew     = "/NeedAppearances true"
	)
	for _, c := range []struct {
		name   string
		form   string
		fields string
		objs   map[int]string
		drawn  bool
	}{
		{"text", "", "21 0 R", plain(text), true},
		{"empty-text", "", "21 0 R", plain("/FT/Tx/T(Sum)"), true},
		{"choice", "", "21 0 R", plain("/FT/Ch/T(Town)/V(Ely)"), true},
		{"ticked-button", "", "21 0 R", plain(ticked), true},
		{"push-button", "", "21 0 R", plain("/FT/Btn/Ff 65536/T(Send)"), true},
		{"not-listed", "", "", plain(text), true},
		{"type-inherited", "", "40 0 R", kid("/FT/Tx/T(Sum)/Kids[21 0 R]", "/Parent 40 0 R"), true},
		{"type-inherited-not-listed", "", "", kid("/FT/Btn/T(Agree)/Kids[21 0 R]", "/Parent 40 0 R"), true},
		{"type-by-kids-only", "", "40 0 R", kid("/FT/Tx/T(Sum)/Kids[21 0 R]", ""), true},
		{"need-appearances", anew, "21 0 R", plain(text + stored), true},
		{"need-appearances-not-listed", anew, "", plain(text + stored), true},
		{"empty-appearance-entry", "", "21 0 R", plain(ticked + "/AP<<>>"), true},
		{"no-appearance-for-state", "", "21 0 R", plain(ticked + "/AP<</N<</Off 30 0 R>>>>"), true},
		{"no-states", "", "21 0 R", plain(ticked + "/AP<</N<<>>>>"), true},

		{"stored-appearance", "", "21 0 R", plain(text + stored), false},
		{"stored-states", "", "21 0 R", plain(ticked + "/AP<</N<</Yes 30 0 R/Off 30 0 R>>>>"), false},
		{"off-left-out", "", "21 0 R", plain(unticked + "/AP<</N<</Yes 30 0 R>>>>"), false},
		{"signature-field", "", "21 0 R", plain("/FT/Sig/T(Next)"), false},
		{"signature-field-need-appearances", anew, "21 0 R", plain("/FT/Sig/T(Next)"), false},
		{"signature-kid", "", "40 0 R", kid("/FT/Sig/T(Next)/Kids[21 0 R]", "/Parent 40 0 R"), false},
		{"signature-kid-by-kids-only", "", "40 0 R", kid("/FT/Sig/T(Next)/Kids[21 0 R]", ""), false},
		{"no-box", anew, "21 0 R", map[int]string{21: "<</Type/Annot/Subtype/Widget/F 4/Rect[0 0 0 0]" + text + ">>"}, false},
	} {
		for level := range 4 {
			t.Run(fmt.Sprintf("%s/level%d", c.name, level), func(t *testing.T) {
				signed := drawnSigned(t, p, level, "/DR "+drBase+c.form, c.fields, c.objs)
				want := vAllowed
				switch {
				case level == 1:
					want = vDisallowed
				case c.drawn:
					want = vUnchecked
				}
				p.want(t, fmt.Sprintf("drawn-%s-%d", c.name, level), level, withDR(t, signed, drawnAdd, nil), want)
			})
		}
	}
}

// TestDrawnFieldsAdditions: every kind of addition counts, and a change that
// adds nothing does not.
func TestDrawnFieldsAdditions(t *testing.T) {
	p := newLaterPKI(t)
	field := map[int]string{21: widget(30, "/FT/Tx/T(Sum)/V(100)")}
	with := func(more map[int]string) map[int]string {
		m := maps.Clone(field)
		maps.Copy(m, more)
		return m
	}
	category := func(c string) string { return strings.Replace(drBase, "/ProcSet", c+"/ProcSet", 1) }
	fonts := "<</Helv " + drHelv + ">>"
	more := "<</Helv " + drHelv + "/F1 6 0 R>>"
	for _, c := range []struct {
		name string
		dr   string // signed; "" for none
		objs map[int]string
		new  string
		up   map[int]string
		want string
	}{
		{"name", drBase, field, drawnAdd, nil, vUnchecked},
		{"default-colour-space", drBase, field, category("/ColorSpace<</DefaultRGB/DeviceRGB>>"), nil, vUnchecked},
		{"empty-category", drBase, field, category("/ExtGState<<>>"), nil, vUnchecked},
		{"first", "", field, "<</Font<</F2 6 0 R>>>>", nil, vUnchecked},
		{"first-and-empty", "", field, "<<>>", nil, vUnchecked},
		{"resources-by-reference", "30 0 R", with(map[int]string{30: drBase}), "100 0 R", map[int]string{100: drawnAdd}, vUnchecked},
		{"category-by-reference", "<</Font 30 0 R>>", with(map[int]string{30: fonts}), "<</Font 100 0 R>>", map[int]string{100: more}, vUnchecked},
		{"resources-moved-only", "30 0 R", with(map[int]string{30: drBase}), "100 0 R", map[int]string{100: drBase}, vAllowed},
		{"other-order", drBase, field, "<</ProcSet[/PDF/Text]/Font<</F1 6 0 R/Helv " + drHelv + ">>>>", nil, vAllowed},
	} {
		for level := range 4 {
			t.Run(fmt.Sprintf("%s/level%d", c.name, level), func(t *testing.T) {
				form := ""
				if c.dr != "" {
					form = "/DR " + c.dr
				}
				signed := drawnSigned(t, p, level, form, "21 0 R", c.objs)
				want := c.want
				// Level 1 allows no change; another order is none.
				if level == 1 && c.name != "other-order" {
					want = vDisallowed
				}
				p.want(t, fmt.Sprintf("drawn-%s-%d", c.name, level), level, withDR(t, signed, c.new, c.up), want)
			})
		}
	}
}

// TestDrawnFieldsSeveralUpdates: the signed file decides, whatever the updates
// in between did.
func TestDrawnFieldsSeveralUpdates(t *testing.T) {
	p := newLaterPKI(t)
	two := strings.Replace(drawnAdd, "/F1 6 0 R", "/F1 6 0 R/F3 6 0 R", 1)
	signed := drawnSigned(t, p, 0, "/DR "+drBase, "21 0 R", map[int]string{21: widget(30, "/FT/Tx/T(Sum)")})
	filled := update(t, signed, revision{objs: map[int]string{21: widget(30, "/FT/Tx/T(Sum)/V(x)/AP<</N 101 0 R>>"), 101: textAP("x")}})
	for name, final := range map[string][]byte{
		"after-a-fill":   withDR(t, filled, drawnAdd, nil),
		"twice":          withDR(t, withDR(t, signed, drawnAdd, nil), two, nil),
		"then-something": update(t, withDR(t, signed, drawnAdd, nil), revision{objs: map[int]string{7: "<</Title(Paid)>>"}}),
	} {
		t.Run(name, func(t *testing.T) { p.want(t, "drawn-"+name, 0, final, vUnchecked) })
	}
	// A later form that asks for new appearances is refused, with an addition or without.
	t.Run("need-appearances-later", func(t *testing.T) {
		stored := drawnSigned(t, p, 0, "/DR "+drBase, "21 0 R", map[int]string{21: widget(30, "/FT/Tx/T(Sum)/V(100)/AP<</N 30 0 R>>"), 30: textAP("100")})
		form := entriesOf(mustOpen(t, stored).Catalog().Dict("AcroForm"))
		form["DR"], form["NeedAppearances"] = drawnAdd, "true"
		final := update(t, stored, revision{objs: map[int]string{1: catalogWith(t, stored, map[string]string{"AcroForm": dictString(form)})}})
		p.want(t, "drawn-need-appearances-later", 0, final, vDisallowed)
	})
}
