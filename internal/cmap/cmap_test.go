package cmap

import "testing"

func TestEmbedded(t *testing.T) {
	src := `/CIDInit /ProcSet findresource begin 12 dict begin begincmap
/CMapName /Test def /WMode 1 def
2 begincodespacerange <00> <7F> <8140> <FEFE> endcodespacerange
2 begincidrange <20> <7e> 1 <8140> <817e> 633 endcidrange
1 begincidchar <8180> 700 endcidchar
endcmap`
	c := Parse([]byte(src), nil)
	c.Prepare()
	if c.Name != "Test" || c.WMode != 1 {
		t.Fatalf("%q %d", c.Name, c.WMode)
	}
	code, n := c.NextCode([]byte{0x81, 0x41, 0x41})
	if code != 0x8141 || n != 2 {
		t.Fatalf("code %x n %d", code, n)
	}
	if cid, ok := c.CID(0x8141, 2); !ok || cid != 634 {
		t.Errorf("cid %d %v", cid, ok)
	}
	if cid, ok := c.CID('A', 1); !ok || cid != 1+('A'-0x20) {
		t.Errorf("cid %d %v", cid, ok)
	}
	if cid, ok := c.CID(0x8180, 2); !ok || cid != 700 {
		t.Errorf("char cid %d %v", cid, ok)
	}
	if _, ok := c.CID(0x9999, 2); ok {
		t.Error("unmapped code found")
	}
	// A byte that starts no codespace range is consumed alone.
	if _, n := c.NextCode([]byte{0xFF, 0x00}); n < 1 {
		t.Error("no progress on an invalid code")
	}
}

func TestToUnicode(t *testing.T) {
	src := `begincmap 1 begincodespacerange <0000> <FFFF> endcodespacerange
2 beginbfchar <0001> <0041> <0002> <D835DC00> endbfchar
2 beginbfrange <0010> <0012> <0061> <0020> <0021> [<0058> <0059>] endbfrange endcmap`
	c := Parse([]byte(src), nil)
	c.Prepare()
	for code, want := range map[uint32]string{1: "A", 2: "\U0001D400", 0x11: "b", 0x20: "X", 0x21: "Y"} {
		if got, ok := c.Unicode(code); !ok || got != want {
			t.Errorf("%x: %q %v, want %q", code, got, ok, want)
		}
	}
}

func TestPredefined(t *testing.T) {
	c := Predefined("90ms-RKSJ-H")
	if c == nil {
		t.Fatal("missing")
	}
	// Shift-JIS: 0x82A0 is hiragana A, CID 843 in Adobe-Japan1.
	code, n := c.NextCode([]byte{0x82, 0xA0})
	if n != 2 {
		t.Fatalf("n %d", n)
	}
	if cid, ok := c.CID(code, n); !ok || cid != 843 {
		t.Errorf("cid %d", cid)
	}
	if v := Predefined("UniJIS-UCS2-V"); v == nil || v.WMode != 1 || v.Use == nil {
		t.Error("vertical CMap does not extend the horizontal one")
	}
	if Predefined("NoSuchCMap") != nil {
		t.Error("unknown CMap found")
	}
}

func FuzzParse(f *testing.F) {
	f.Add([]byte("1 begincodespacerange <00> <FF> endcodespacerange 1 begincidrange <00> <ff> 0 endcidrange"))
	f.Add([]byte("1 beginbfrange <00> <10> [<0041>] endbfrange 1 beginbfchar <01> <0042> endbfchar /Foo usecmap"))
	f.Fuzz(func(t *testing.T, data []byte) {
		c := Parse(data, nil)
		c.Prepare()
		s := data
		for i := 0; i < 32 && len(s) > 0; i++ {
			code, n := c.NextCode(s)
			if n < 1 || n > len(s) {
				t.Fatalf("NextCode consumed %d of %d", n, len(s))
			}
			c.CID(code, n)
			c.Unicode(code)
			s = s[n:]
		}
	})
}
