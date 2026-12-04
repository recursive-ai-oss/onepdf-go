package layout

import (
	"reflect"
	"testing"
)

// styleEqual lists every field of TextStyle; a field added without it would let the cached
// answer for plain text go stale, so adding one must fail here first.
func TestStyleEqualCoversEveryField(t *testing.T) {
	if n := reflect.TypeOf(TextStyle{}).NumField(); n != 15 {
		t.Fatalf("TextStyle has %d fields; update styleEqual and this count", n)
	}
	var base TextStyle
	c := Color{}
	l := &Link{}
	pal := ColorPalette{}
	for name, v := range map[string]TextStyle{
		"Families": {Families: []string{"a"}}, "Size": {Size: 1}, "Weight": {Weight: 1}, "Width": {Width: 1},
		"Italic": {Italic: true}, "Color": {Color: &c}, "LetterSpacing": {LetterSpacing: 1}, "LineHeight": {LineHeight: 1},
		"Underline": {Underline: true}, "Strike": {Strike: true}, "Script": {Script: ScriptNormal + 1}, "Language": {Language: "en"},
		"Features": {Features: []Feature{{Tag: "kern"}}}, "Link": {Link: l}, "Palette": {Palette: &pal},
	} {
		v := v
		if styleEqual(&base, &v) {
			t.Errorf("a difference in %s is not noticed", name)
		}
	}
	if !styleEqual(&base, &TextStyle{}) {
		t.Error("equal styles differ")
	}
}
