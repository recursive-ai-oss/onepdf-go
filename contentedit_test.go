package onepdf

import (
	"bytes"
	"strings"
	"testing"
)

// span registers the first occurrence of text at or after *pos as one operator.
func spanOf(r *contentRewrite, src, text string, pos *int, inline bool) int {
	i := strings.Index(src[*pos:], text) + *pos
	*pos = i + len(text)
	return r.add(i, *pos, inline)
}

func TestContentRewriteKeepsUntouchedBytes(t *testing.T) {
	src := "q 1 0 0 rg % secret note (not text)\n10 10 20 20 re f Q BT (a%b) Tj ET"
	r := newContentRewrite([]byte(src))
	pos := 0
	for _, op := range []string{"q", "1 0 0 rg % secret note (not text)\n10 10 20 20 re", "f", "Q", "BT", "(a%b) Tj", "ET"} {
		spanOf(r, src, op, &pos, false)
	}
	if r.changed() {
		t.Error("changed without an edit")
	}
	got := string(r.bytes())
	if strings.Contains(got, "secret") {
		t.Errorf("a comment survived: %q", got)
	}
	if !strings.Contains(got, "(a%b) Tj") {
		t.Errorf("a percent sign inside a string was taken for a comment: %q", got)
	}
}

func TestContentRewriteNeverGluesTokens(t *testing.T) {
	// Each of these operators ends where the next begins with no space between them in the
	// source; a rewrite that dropped or replaced one must not run its neighbours together.
	src := "BT 0 0 Td(T)Tj T*(U)'0 Tw(V)Tj ET 1 0 0 rgq"
	r := newContentRewrite([]byte(src))
	pos := 0
	ops := []string{"BT", "0 0 Td", "(T)Tj", "T*", "(U)'", "0 Tw", "(V)Tj", "ET", "1 0 0 rg", "q"}
	idx := make([]int, len(ops))
	for i, op := range ops {
		idx[i] = spanOf(r, src, op, &pos, false)
	}
	r.drop(idx[2])
	r.replace(idx[4], []byte("[(W)] TJ"))
	r.insertBefore(idx[5], []byte("1 Tc"))
	r.insertAfter(idx[8], []byte("0 g"))
	r.prefix = []byte("q")
	r.suffix = []byte("Q")
	got := string(r.bytes())
	want := "q\nBT\n0 0 Td\nT*\n[(W)] TJ\n1 Tc\n0 Tw\n(V)Tj\nET\n1 0 0 rg\n0 g\nq\nQ\n"
	if got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	if !r.changed() {
		t.Error("not changed")
	}
}

func TestContentRewriteInlineImageVerbatim(t *testing.T) {
	img := "BI /W 2 /H 1 /CS /G /BPC 8 ID \x00\xff%(\nEI x EI"
	src := "q " + img + " Q"
	r := newContentRewrite([]byte(src))
	pos := 0
	spanOf(r, src, "q", &pos, false)
	spanOf(r, src, img, &pos, true)
	spanOf(r, src, "Q", &pos, false)
	if got := r.bytes(); !bytes.Contains(got, []byte(img)) {
		t.Errorf("inline image changed: %q", got)
	}
}

// Redaction rewrites a stream whose operators touch each other without white space.
func TestRedactDoesNotGlueTokens(t *testing.T) {
	content := "BT/F1 10 Tf 10 80 Td(SECRET)Tj 0 -15 Td(keep)Tj 14 TL T*(AAA)' 0 Tw 1 0 0 rg(BBB)Tj ET q 1 0 0 rg q Q Q"
	d := redOpen(t, redTestFile(content).bytes())
	res, err := d.Redact([]RedactRegion{redRegion(11, 79, 45, 91)})
	if err != nil {
		t.Fatal(err)
	}
	if res.GlyphsRemoved != 6 {
		t.Fatalf("%+v", res)
	}
	raw, out := redSave(t, d)
	if got := redPageText(t, out, 0); got != "keepAAABBB" {
		t.Errorf("text %q", got)
	}
	if bytes.Contains(redEverything(t, raw), []byte("SECRET")) {
		t.Error("text survived")
	}
	p, _ := out.Page(0)
	var buf bytes.Buffer
	for _, s := range p.Contents() {
		b, err := s.Decode()
		if err != nil {
			t.Fatal(err)
		}
		buf.Write(b)
	}
	for _, glued := range []string{"TdT", "'0", "rgq", "TjT"} {
		if bytes.Contains(buf.Bytes(), []byte(glued)) {
			t.Errorf("%q appears in %q", glued, buf.String())
		}
	}
}
