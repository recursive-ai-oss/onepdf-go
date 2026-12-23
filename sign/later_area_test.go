package sign_test

import (
	"strings"
	"testing"
)

// TestEmptyRectangle: a widget without appearance shows nothing only if its
// rectangle is empty and it is not drawn at a fixed size or upright; one with
// no rectangle is not known to be empty. An appearance has to paint nothing
// whatever the rectangle.
func TestEmptyRectangle(t *testing.T) {
	p := newLaterPKI(t)
	signed := p.sign(t, buildBase(baseObjects(), nil), 0)
	drawn := stream("/Type/XObject/Subtype/Form/BBox[0 0 200 200]/Resources<</Font<</F1 6 0 R>>>>", "BT /F1 12 Tf 10 100 Td (Pay 999) Tj ET")
	const empty = "/Rect[0 0 0 0]"
	text := "/FT/Tx/T(X)/AP<</N 61 0 R>>"
	stamp := "/FT/Sig/T(X)/V 62 0 R/AP<</N 61 0 R>>"
	for _, c := range []struct{ name, widget, want string }{
		{"text", text + empty + "/F 4", vUnchecked},
		{"field", "/FT/Tx/T(X)" + empty + "/F 4", vAllowed},
		{"text-no-zoom", text + empty + "/F 12", vUnchecked},
		{"text-no-rotate", text + empty + "/F 20", vUnchecked},
		{"text-no-rectangle", text + "/F 4", vUnchecked},
		{"time-stamp", stamp + empty + "/F 132", vUnchecked},
		{"time-stamp-without-drawing", "/FT/Sig/T(X)/V 62 0 R" + empty + "/F 132", vAllowed},
		{"time-stamp-no-zoom", stamp + empty + "/F 140", vUnchecked},
		{"time-stamp-no-rectangle", stamp + "/F 132", vUnchecked},
		{"bare-signature-field", "/FT/Sig/T(X)/F 132" + empty, vAllowed},
		{"bare-signature-field-no-rectangle", "/FT/Sig/T(X)/F 132", vUnchecked},
	} {
		t.Run(c.name, func(t *testing.T) {
			objs := map[int]string{60: "<</Type/Annot/Subtype/Widget" + c.widget + ">>"}
			if strings.Contains(c.widget, "/AP") {
				objs[61] = drawn
			}
			if strings.Contains(c.widget, "/V ") {
				objs[62] = "<</Type/DocTimeStamp/Contents<00>>>"
			}
			final := appended(t, signed, true, objs)
			p.want(t, "area-"+c.name, 0, update(t, signed, final), c.want)
		})
	}
}
