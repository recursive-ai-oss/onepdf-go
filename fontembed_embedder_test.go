package onepdf

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"testing"
)

func embedTestFont(t testing.TB, name string) *FontFile {
	t.Helper()
	data, err := os.ReadFile("testdata/embed/" + name)
	if err != nil {
		t.Fatal(err)
	}
	f, err := OpenFontFile(data, 0)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// Both outline formats come back through the reader as the same text, widths
// and glyph shapes, written as Type 0 with Identity-H.
func TestFontEmbedderRoundTrip(t *testing.T) {
	for _, name := range []string{"kit-text.ttf", "kit-text.otf"} {
		t.Run(name, func(t *testing.T) {
			ff := embedTestFont(t, name)
			doc, err := New()
			if err != nil {
				t.Fatal(err)
			}
			e, err := NewFontEmbedder(ff)
			if err != nil {
				t.Fatal(err)
			}
			a, b := ff.GlyphForName("A"), ff.GlyphForName("B")
			if a == 0 || b == 0 {
				t.Fatal("test font lacks A or B")
			}
			must(t, e.Use(a, "A"))
			must(t, e.Use(b, "fi")) // one glyph, two characters
			if err := e.Use(9999, "x"); !errors.Is(err, ErrArgument) {
				t.Errorf("glyph outside the font: %v", err)
			}
			ref, err := e.Finish(doc)
			if err != nil {
				t.Fatal(err)
			}
			if again, _ := e.Finish(doc); again != ref {
				t.Error("second Finish returned another reference")
			}
			// Only reachable objects are saved: hang the font on the catalog.
			must(t, doc.Catalog().Set("KitFont", ref))
			var out bytes.Buffer
			must(t, doc.Save(&out))
			d2, err := OpenBytes(out.Bytes())
			if err != nil {
				t.Fatal(err)
			}
			font := d2.Catalog().Dict("KitFont")
			if font == nil {
				t.Fatalf("no font at %v", ref)
			}
			if st, _ := font.Name("Subtype"); st != "Type0" {
				t.Fatalf("subtype %q", st)
			}
			f, err := loadPDFFont(d2, font)
			if err != nil {
				t.Fatal(err)
			}
			for _, c := range []struct {
				gid  int
				text string
			}{{a, "A"}, {b, "fi"}} {
				g := f.glyph(uint32(c.gid))
				want, _ := ff.AdvanceWidth(c.gid)
				if g.Unicode != c.text || g.Outline == nil || len(g.Outline.Points) == 0 || g.Width*1000 < want-0.01 || g.Width*1000 > want+0.01 {
					t.Errorf("glyph %d: unicode %q width %v outline %v, want %q width %v", c.gid, g.Unicode, g.Width*1000, g.Outline != nil, c.text, want)
				}
			}
			desc := d2.Resolve(font.Array("DescendantFonts").Get(0)).(*Dict)
			base, _ := font.Name("BaseFont")
			if len(base) < 8 || base[6] != '+' {
				t.Errorf("no subset tag: %q", base)
			}
			if sub, _ := desc.Name("Subtype"); (name == "kit-text.ttf") != (sub == "CIDFontType2") {
				t.Errorf("descendant subtype %q", sub)
			}
		})
	}
}

func TestFontEmbedderDeterministic(t *testing.T) {
	ff := embedTestFont(t, "kit-text.otf")
	run := func() []byte {
		doc, _ := New()
		e, _ := NewFontEmbedder(ff)
		e.Use(2, "A")
		e.Use(3, "B")
		ref, err := e.Finish(doc)
		if err != nil {
			t.Fatal(err)
		}
		doc.Catalog().Set("KitFont", ref)
		var out bytes.Buffer
		doc.Save(&out, WithDocumentID([]byte("0123456789abcdef")))
		return out.Bytes()
	}
	if !bytes.Equal(run(), run()) {
		t.Error("two runs differ")
	}
}

func TestFontEmbedderRefusals(t *testing.T) {
	data, err := os.ReadFile("testdata/embed/kit-text.ttf")
	if err != nil {
		t.Fatal(err)
	}
	// fsType 2 in OS/2 forbids embedding.
	bad := append([]byte(nil), data...)
	if at := bytes.Index(bad, []byte("OS/2")); at > 0 {
		off := int(bad[at+8])<<24 | int(bad[at+9])<<16 | int(bad[at+10])<<8 | int(bad[at+11])
		bad[off+8], bad[off+9] = 0, 2
	}
	ff, _ := OpenFontFile(bad, 0)
	_, err = NewFontEmbedder(ff)
	var fe *FontEmbedError
	if !errors.As(err, &fe) || fe.Reason != EmbedProgramForbidsEmbedding || !errors.Is(err, ErrFontEmbed) {
		t.Fatalf("restricted font: %v", err)
	}
	if _, err := NewFontEmbedder(ff, WithIgnoreEmbeddingRestrictions()); err != nil {
		t.Errorf("ignoring restrictions: %v", err)
	}
	e, _ := NewFontEmbedder(embedTestFont(t, "kit-text.ttf"))
	doc, _ := OpenBytes(minimalPDF())
	if _, err := e.Finish(doc); !errors.Is(err, ErrNotEditable) {
		t.Errorf("read-only document: %v", err)
	}
}

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// A composite glyph whose component is numbered above every glyph shown: the
// subset keeps the component and the CID map covers it.
func TestFontEmbedderHighComponent(t *testing.T) {
	data, err := os.ReadFile("testdata/embed/kit-text.ttf")
	if err != nil {
		t.Fatal(err)
	}
	data = append([]byte(nil), data...)
	// Glyph 68 is a composite; point its first component at the last glyph.
	tabs := map[string][2]int{}
	n := int(binary.BigEndian.Uint16(data[4:]))
	for i := range n {
		e := data[12+16*i:]
		tabs[string(e[:4])] = [2]int{int(binary.BigEndian.Uint32(e[8:])), int(binary.BigEndian.Uint32(e[12:]))}
	}
	ng := int(binary.BigEndian.Uint16(data[tabs["maxp"][0]+4:]))
	loca, glyf := tabs["loca"][0], tabs["glyf"][0]
	var off int
	if binary.BigEndian.Uint16(data[tabs["head"][0]+50:]) == 0 {
		off = 2 * int(binary.BigEndian.Uint16(data[loca+2*68:]))
	} else {
		off = int(binary.BigEndian.Uint32(data[loca+4*68:]))
	}
	rec := data[glyf+off:]
	if int16(binary.BigEndian.Uint16(rec)) >= 0 {
		t.Fatal("glyph 68 is not a composite")
	}
	binary.BigEndian.PutUint16(rec[12:], uint16(ng-1))
	ff, err := OpenFontFile(data, 0)
	if err != nil {
		t.Fatal(err)
	}
	doc, _ := New()
	e, err := NewFontEmbedder(ff)
	if err != nil {
		t.Fatal(err)
	}
	must(t, e.Use(68, "x"))
	ref, err := e.Finish(doc)
	if err != nil {
		t.Fatal(err)
	}
	font := doc.Resolve(ref).(*Dict)
	cid := doc.Resolve(font.Array("DescendantFonts").Get(0)).(*Dict)
	m, err := doc.Resolve(cid.Get("CIDToGIDMap")).(*Stream).Decode()
	if err != nil {
		t.Fatal(err)
	}
	if len(m) != 2*ng {
		t.Fatalf("CIDToGIDMap has %d bytes, want %d", len(m), 2*ng)
	}
	// kept: 0, the composite's other component, 68 and ng-1, renumbered in old order
	if got := int(m[2*68])<<8 | int(m[2*68+1]); got != 2 {
		t.Errorf("glyph 68 maps to %d, want 2", got)
	}
	if got := int(m[2*(ng-1)])<<8 | int(m[2*(ng-1)+1]); got != 3 {
		t.Errorf("component maps to %d, want 3", got)
	}
	fd := doc.Resolve(cid.Get("FontDescriptor")).(*Dict)
	prog, err := doc.Resolve(fd.Get("FontFile2")).(*Stream).Decode()
	if err != nil {
		t.Fatal(err)
	}
	sub, err := OpenFontFile(prog, 0)
	if err != nil {
		t.Fatal(err)
	}
	if sub.GlyphCount() != 4 {
		t.Errorf("subset has %d glyphs, want 4", sub.GlyphCount())
	}
}
