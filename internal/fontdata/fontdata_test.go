package fontdata

import "testing"

func TestGlyphToUnicode(t *testing.T) {
	for name, want := range map[string]string{
		"A": "A", "eacute": "é", "fi": "\uFB01", "uni0416": "Ж", "u1F600": "\U0001F600", "a1": "✁",
		"f_f_i": "ffi", "A.swash": "A", "uni00410042": "AB", "nosuchglyph": "", "uni00zz": "", "": "", ".notdef": "",
		"uniD800": "", "unia041": "",
	} {
		if got := GlyphToUnicode(name); got != want {
			t.Errorf("%q: %q, want %q", name, got, want)
		}
	}
}

func TestEncodings(t *testing.T) {
	for _, c := range []struct {
		enc  string
		code int
		name string
	}{
		{"WinAnsiEncoding", 0x80, "Euro"}, {"WinAnsiEncoding", 0x95, "bullet"}, {"WinAnsiEncoding", 0x81, "bullet"}, {"WinAnsiEncoding", 0xA0, "space"},
		{"MacRomanEncoding", 0x8E, "eacute"}, {"MacRomanEncoding", 0xCA, "space"},
		{"StandardEncoding", 0xC1, "grave"}, {"StandardEncoding", 0x27, "quoteright"},
		{"Symbol", 0x61, "alpha"}, {"ZapfDingbats", 0x21, "a1"}, {"ZapfDingbats", 0x80, "a89"},
	} {
		if got := Encoding(c.enc)[c.code]; got != c.name {
			t.Errorf("%s %#x: %q, want %q", c.enc, c.code, got, c.name)
		}
	}
	if Encoding("Nope") != nil {
		t.Error("unknown encoding")
	}
}

func TestCore14(t *testing.T) {
	h := Core14Face("Helvetica")
	if h == nil || h.ByName["A"] != 667 || !h.HasCode['A'] || h.ByCode['A'] != 667 {
		t.Fatalf("%+v", h)
	}
	if Core14Face("Courier").ByName["m"] != 600 || Core14Face("Comic") != nil {
		t.Error("Courier or unknown face")
	}
}

func TestCMapsAndCollections(t *testing.T) {
	c := PredefinedCMap("UniJIS-UCS2-H")
	if c == nil || len(c.Ranges) == 0 || len(c.Codespaces) == 0 {
		t.Fatal("UniJIS-UCS2-H missing")
	}
	u := CIDToUnicode("Japan1")
	if len(u) < 20000 || u[843] != 0x3042 {
		t.Errorf("Japan1 table: %d entries, CID 843 = %#x", len(u), u[843])
	}
	for _, o := range []string{"GB1", "CNS1", "Korea1", "KR"} {
		if len(CIDToUnicode(o)) < 1000 {
			t.Errorf("%s table missing", o)
		}
	}
}

func TestCFFTables(t *testing.T) {
	if CFFStandardStrings[1] != "space" || CFFStandardStrings[390] != "Semibold" || len(CFFExpertCharset) != 165 || len(CFFExpertSubsetCharset) != 86 {
		t.Error("CFF predefined data")
	}
	if CFFStandardEncoding[65] != 34 || CFFExpertEncoding[0x21] == 0 {
		t.Error("CFF predefined encodings")
	}
}
