package truetype

import "testing"

// Format 2 post tables index the standard Macintosh names for glyph numbers
// below 258, including the accented letters and symbols above ASCII.
func TestMacGlyphNames(t *testing.T) {
	for idx, want := range map[int]string{3: "space", 36: "A", 97: "asciitilde", 112: "eacute", 135: "bullet", 257: "dcroat"} {
		if got := macGlyphNames[idx]; got != want {
			t.Errorf("macGlyphNames[%d] = %q, want %q", idx, got, want)
		}
	}
}
