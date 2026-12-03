package onepdf

import (
	"bytes"
	"errors"
	"os"
	"testing"
)

// A damaged font program is refused or read, never a panic, and what is read
// embeds the same bytes every time.
func FuzzOpenFontFile(f *testing.F) {
	for _, n := range []string{"kit-text.ttf", "kit-text.otf", "kit-text.cff", "kit-text.ttc", "kit-symbolic.ttf"} {
		b, err := os.ReadFile("testdata/embed/" + n)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b, uint8(0), uint16(2))
	}
	f.Fuzz(func(t *testing.T, data []byte, face uint8, gid uint16) {
		ff, err := OpenFontFile(data, int(face%3))
		if err != nil {
			return
		}
		_ = ff.PostScriptName()
		_ = ff.GlyphForUnicode('A')
		_, _ = ff.AdvanceWidth(int(gid))
		_ = ff.GlyphName(int(gid))
		finish := func() []byte {
			doc, err := New()
			if err != nil {
				t.Fatal(err)
			}
			e, err := NewFontEmbedder(ff, WithIgnoreEmbeddingRestrictions())
			if err != nil {
				return nil
			}
			if e.Use(int(gid), "x") != nil {
				return nil
			}
			ref, err := e.Finish(doc)
			if err != nil {
				return nil
			}
			_ = doc.Catalog().Set("F", ref)
			var out bytes.Buffer
			if doc.Save(&out, WithDocumentID([]byte("0123456789abcdef"))) != nil {
				return nil
			}
			return out.Bytes()
		}
		a, b := finish(), finish()
		if !bytes.Equal(a, b) {
			t.Fatal("embedding the same font twice gives different bytes")
		}
	})
}

// EmbedFontProgram and EmbedSubstituteFonts on a document whose font gets a
// damaged program.
func FuzzEmbedFontProgram(f *testing.F) {
	b, err := os.ReadFile("testdata/embed/kit-text.ttf")
	if err != nil {
		f.Fatal(err)
	}
	f.Add(b, true, uint16(65))
	f.Add(b, false, uint16(300))
	f.Fuzz(func(t *testing.T, data []byte, subset bool, code uint16) {
		ff, err := OpenFontFile(data, 0)
		if err != nil {
			return
		}
		doc, err := New()
		if err != nil {
			t.Fatal(err)
		}
		fd := NewDict()
		fd.set("Type", Name("Font"))
		fd.set("Subtype", Name("TrueType"))
		fd.set("BaseFont", Name("Fuzz"))
		fd.set("FirstChar", Int(65))
		fd.set("LastChar", Int(67))
		fd.set("Widths", NewArray(Int(600), Int(650), Int(700)))
		ref, err := doc.AddObject(fd)
		if err != nil {
			t.Fatal(err)
		}
		obj, _ := doc.Resolve(ref).(*Dict)
		if obj == nil {
			t.Fatal("font dictionary lost")
		}
		_, _ = doc.EmbedFontProgram(obj, ff, WithSubsetting(subset), WithCodes(65, int(code%256)), WithIgnoreEmbeddingRestrictions())
	})
}

// Finish on a damaged program shows several glyphs, with and without
// subsetting: an error matching ErrFontEmbed or a font, never a panic.
func FuzzFontEmbedderFinish(f *testing.F) {
	for _, n := range []string{"kit-text.ttf", "kit-text.otf", "kit-text.cff", "kit-text.ttc", "kit-symbolic.ttf"} {
		b, err := os.ReadFile("testdata/embed/" + n)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b, uint8(0), true, []byte{0, 68, 0, 5, 0, 1, 0, 69})
		f.Add(b, uint8(1), false, []byte{0, 3})
	}
	f.Fuzz(func(t *testing.T, data []byte, face uint8, subset bool, gids []byte) {
		ff, err := OpenFontFile(data, int(face%3))
		if err != nil {
			return
		}
		e, err := NewFontEmbedder(ff, WithSubsetting(subset), WithIgnoreEmbeddingRestrictions())
		if err != nil {
			return
		}
		for i := 0; i+1 < len(gids) && i < 64; i += 2 {
			_ = e.Use(int(gids[i])<<8|int(gids[i+1]), "x")
		}
		doc, err := New()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := e.Finish(doc); err != nil && !errors.Is(err, ErrFontEmbed) {
			t.Fatalf("Finish: %v is not a font embed error", err)
		}
	})
}
