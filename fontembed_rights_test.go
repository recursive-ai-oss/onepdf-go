package onepdf

import (
	"bytes"
	"fmt"
	"os"
	"testing"
)

// withFsType returns the test font with its OS/2 fsType set to v.
func withFsType(t *testing.T, v uint16) *FontFile {
	t.Helper()
	data, err := os.ReadFile("testdata/embed/kit-text.ttf")
	if err != nil {
		t.Fatal(err)
	}
	data = append([]byte(nil), data...)
	at := bytes.Index(data, []byte("OS/2"))
	if at < 0 {
		t.Fatal("no OS/2 table")
	}
	off := int(data[at+8])<<24 | int(data[at+9])<<16 | int(data[at+10])<<8 | int(data[at+11])
	data[off+8], data[off+9] = byte(v>>8), byte(v)
	ff, err := OpenFontFile(data, 0)
	if err != nil {
		t.Fatal(err)
	}
	return ff
}

// The OpenType specification (OS/2, fsType) makes Restricted License embedding take effect only when bit 1 is the
// only bit set in bits 0 to 3; with several set, the least restrictive permission wins.
func TestEmbeddingRightsBitCombinations(t *testing.T) {
	for _, c := range []struct {
		fs      uint16
		want    EmbeddingRights
		embeds  bool
		subsets bool
	}{
		{0x0000, RightsInstallable, true, true},
		{0x0002, RightsRestricted, false, true},
		{0x0004, RightsPreviewAndPrint, true, true},
		{0x0008, RightsEditable, true, true},
		{0x0006, RightsPreviewAndPrint, true, true}, // restricted + preview: not restricted
		{0x000A, RightsEditable, true, true},        // restricted + editable
		{0x000C, RightsEditable, true, true},        // preview + editable
		{0x000E, RightsEditable, true, true},        // all three
		{0x0001, RightsInstallable, true, true},     // bit 0 is reserved
		{0x0003, RightsRestricted, false, true},     // reserved bit 0 does not hide bit 1
		{0x0100, RightsInstallable, true, false},
		{0x0106, RightsPreviewAndPrint, true, false},
		{0x0200, RightsBitmapOnly, false, true},
		{0x0202, RightsRestricted, false, true},
		{0x0206, RightsBitmapOnly, false, true},
		{0x0204, RightsBitmapOnly, false, true},
	} {
		t.Run(fmt.Sprintf("%#06x", c.fs), func(t *testing.T) {
			ff := withFsType(t, c.fs)
			if got := ff.FsType(); got != int(c.fs) {
				t.Fatalf("FsType = %#x", got)
			}
			if got := ff.EmbeddingRights(); got != c.want {
				t.Errorf("EmbeddingRights = %v, want %v", got, c.want)
			}
			if got := ff.AllowsEmbedding(); got != c.embeds {
				t.Errorf("AllowsEmbedding = %v, want %v", got, c.embeds)
			}
			if got := ff.AllowsSubsetting(); got != c.subsets {
				t.Errorf("AllowsSubsetting = %v, want %v", got, c.subsets)
			}
		})
	}
}
