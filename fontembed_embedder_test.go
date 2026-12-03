package onepdf

import (
	"bytes"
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
			must(t, doc.Catalog().Put("KitFont", ref))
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
		doc.Catalog().Put("KitFont", ref)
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
	ff, _ := OpenFontFile(bad, 0)
	if at := bytes.Index(bad, []byte("OS/2")); at > 0 {
		off := int(bad[at+8])<<24 | int(bad[at+9])<<16 | int(bad[at+10])<<8 | int(bad[at+11])
		bad[off+8], bad[off+9] = 0, 2
	}
	ff, _ = OpenFontFile(bad, 0)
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
