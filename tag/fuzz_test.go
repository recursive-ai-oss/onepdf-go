package tag_test

import (
	"bytes"
	"testing"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/tag"
	"recursiveai.org/go/onepdf/text"
)

// FuzzTag tags arbitrary page content with a role chosen from the selector byte. Tagging
// must not panic, must give the same bytes every time, and must not change what the page shows.
func FuzzTag(f *testing.F) {
	f.Add("BT /F1 12 Tf 10 80 Td (Title) Tj ET BT /F1 10 Tf 10 50 Td [(Body) -120 (text)] TJ ET", byte(0))
	f.Add("q BT /F1 10 Tf 1 0 0 1 5 5 Tm (a) Tj ET Q /Artifact BMC 0 0 5 5 re f EMC BT (b) Tj ET", byte(3))
	f.Add("BT /F1 9 Tf 10 90 Td (one) ' (two) \" T* (three) Tj ET", byte(5))
	f.Fuzz(func(t *testing.T, content string, sel byte) {
		if len(content) > 4096 {
			return
		}
		data := pdfWith(content, "/Resources <</Font <</F1 5 0 R>>>>", tagFont)
		var outs [2][]byte
		for i := range outs {
			doc, err := onepdf.OpenBytes(data, onepdf.WithEditing())
			if err != nil {
				return
			}
			pages, err := text.Extract(doc, text.WithRetainGlyphs(true))
			if err != nil {
				return
			}
			role := func(b tag.BlockInfo) tag.BlockRole {
				switch (int(sel) + b.BlockIndex) % 4 {
				case 0:
					return tag.BlockHeading(1 + int(sel)%6)
				case 1:
					return tag.BlockListItem()
				case 2:
					return tag.BlockArtifact()
				}
				return tag.BlockParagraph()
			}
			if _, err := tag.Tag(doc, pages, role); err != nil {
				return
			}
			var out bytes.Buffer
			if err := doc.Save(&out); err != nil {
				return
			}
			outs[i] = out.Bytes()
		}
		if !bytes.Equal(outs[0], outs[1]) {
			t.Fatal("tagging is not deterministic")
		}
		if outs[0] != nil && traceOf(t, outs[0]) != traceOf(t, data) {
			t.Fatalf("tagging changed the page\nbefore %s\nafter  %s", traceOf(t, data), traceOf(t, outs[0]))
		}
	})
}
