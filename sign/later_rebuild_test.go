package sign_test

// Once anything follows the signed bytes, the file must read the same to a
// reader that drops the cross-reference data and collects the objects itself.
// Each case is paired with the nearest one that does.

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"fmt"
	"slices"
	"strings"
	"testing"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/sign"
)

// layout is a base file written piece by piece.
type layout struct {
	b       bytes.Buffer
	offs    map[int]int
	members map[int][2]int // object number to its stream and place
}

// newLayout writes the usual objects, leaving out the numbers in skip.
func newLayout(skip ...int) *layout {
	l := &layout{offs: map[int]int{}, members: map[int][2]int{}}
	l.b.WriteString("%PDF-1.7\n")
	objs := baseObjects()
	for _, n := range sortedKeys(objs) {
		if !slices.Contains(skip, n) {
			l.obj(n, objs[n])
		}
	}
	return l
}

func (l *layout) raw(s string) *layout { l.b.WriteString(s); return l }

// list places object n where the file stands now.
func (l *layout) list(n int) *layout { l.offs[n] = l.b.Len(); return l }

func (l *layout) obj(n int, body string) *layout {
	l.list(n)
	fmt.Fprintf(&l.b, "%d 0 obj\n%s\nendobj\n", n, body)
	return l
}

func (l *layout) objectStream(n int, members map[int]string) *layout {
	l.obj(n, objStm(members))
	for i, m := range sortedKeys(members) {
		l.members[m] = [2]int{n, i}
	}
	return l
}

// end closes the file with a table, or with a cross-reference stream when an
// object is in an object stream.
func (l *layout) end() []byte {
	highest := slices.Max(sortedKeys(l.offs))
	for n := range l.members {
		highest = max(highest, n)
	}
	start := l.b.Len()
	if len(l.members) == 0 {
		writeTable(&l.b, l.offs, nil)
		fmt.Fprintf(&l.b, "trailer\n<</Size %d/Root 1 0 R/Info 7 0 R>>\n", highest+1)
	} else {
		x := highest + 1
		l.offs[x] = start
		var data bytes.Buffer
		var index strings.Builder
		row := func(n int, typ byte, a, b int) {
			fmt.Fprintf(&index, "%d 1 ", n)
			data.WriteByte(typ)
			data.Write(binary.BigEndian.AppendUint32(nil, uint32(a)))
			data.Write(binary.BigEndian.AppendUint16(nil, uint16(b)))
		}
		row(0, 0, 0, 65535)
		for n := 1; n <= x; n++ {
			if off, ok := l.offs[n]; ok {
				row(n, 1, off, 0)
			} else if m, ok := l.members[n]; ok {
				row(n, 2, m[0], m[1])
			}
		}
		dict := fmt.Sprintf("/Type/XRef/Size %d/Root 1 0 R/Info 7 0 R/W[1 4 2]/Index[%s]", x+1, index.String())
		fmt.Fprintf(&l.b, "%d 0 obj\n%s\nendobj\n", x, stream(dict, data.String()))
	}
	fmt.Fprintf(&l.b, "startxref\n%d\n%%%%EOF\n", start)
	return l.b.Bytes()
}

// retitled appends an update that changes only the document information.
func retitled(tb testing.TB, signed []byte, title string) []byte {
	u := newAppendix(signed)
	u.put(7, 0, "", "<</Title"+title+">>", 0)
	if doc := mustOpen(tb, signed); doc.Revisions()[len(doc.Revisions())-1].Trailer().Has("W") {
		return u.stream(tb, signed, doc.ObjectCount(), 0)
	}
	return u.table(tb, signed)
}

// later signs base and appends an ordinary update.
func (p *laterPKI) later(tb testing.TB, base []byte) []byte {
	return retitled(tb, p.sign(tb, base, 0), "(Paid)")
}

const (
	strayFont = "<</Type/Font/Subtype/Type1/BaseFont/Courier>>"
	freeFont  = "<</Type/Font/Subtype/Type1/BaseFont/Times-Roman>>"
)

// TestRebuildHeaderSpelling: every way of writing a header counts, wherever it
// stands, here in a string of an ordinary update.
func TestRebuildHeaderSpelling(t *testing.T) {
	p := newLaterPKI(t)
	signed := p.sign(t, newLayout().end(), 0)
	for _, c := range []struct{ name, text, want string }{
		{"no-header", "4 0 R", vAllowed},
		{"in-use", "4 0 obj", vUnknown},
		{"not-in-use", "99 0 obj", vAllowed},
		{"leading-zeros-not-in-use", "0099 00 obj", vAllowed},
		{"leading-zeros", "0004 00 obj", vUnknown},
		{"line-ends", "4\r\n0\r\nobj", vUnknown},
		{"nul", "4\x000\x00obj", vUnknown},
		{"comment-between", "4 %c\n0 obj", vUnknown},
		{"comment-before-keyword", "4 0%c\robj", vUnknown},
		{"escaped-keyword", "4 0 ob#6A", vUnknown},
		{"glued-keyword", "4 0obj", vUnknown},
		{"glued-before", "x4 0 obj", vUnknown},
		{"suffix", "4 0 object", vUnknown},
		{"percent-before", "% 4 0 obj", vUnknown},
		{"sign-not-in-use", "+99 0 obj", vUnknown},
		{"real-not-in-use", "99 0. obj", vUnknown},
		{"number-at-limit", "8388607 0 obj", vAllowed},
		{"number-past-limit", "8388608 0 obj", vUnknown},
		{"generation-past-limit", "99 65536 obj", vUnknown},
		{"one-number", "4 obj", vAllowed},
		{"word-between", "4 x 0 obj", vAllowed},
		{"end-of-object", "4 0 endobj", vAllowed},
	} {
		t.Run(c.name, func(t *testing.T) {
			p.want(t, "rebuild-spelling-"+c.name, 0, retitled(t, signed, "("+c.text+")"), c.want)
		})
	}
}

// TestRebuildPlainHeader: the header of an object in use must be one every
// reader takes for a header.
func TestRebuildPlainHeader(t *testing.T) {
	p := newLaterPKI(t)
	font := func(before, header string) []byte {
		l := newLayout(6).raw(before).list(6)
		return l.raw(header + "\n" + fontObj + "\nendobj\n").end()
	}
	for _, c := range []struct{ name, before, header, want string }{
		{"plain", "", "6 0 obj", vAllowed},
		{"tabs-and-spaces", "", "6 \t 0\t\tobj", vAllowed},
		{"blank-before", " \t", "6 0 obj", vAllowed},
		{"line-end-between", "", "6\n0 obj", vUnknown},
		{"line-end-before-keyword", "", "6 0\nobj", vUnknown},
		{"comment-between", "", "6 %c\n0 obj", vUnknown},
		{"nul-between", "", "6\x000 obj", vUnknown},
		{"glued-to-what-precedes", "[]", "6 0 obj", vUnknown},
		// The same two headers with an earlier version of the object in the file.
		{"older-version-before", "6 0 obj\n" + strayFont + "\nendobj\n", "6 %c\n0 obj", vUnknown},
		{"older-version-before-plain", "6 0 obj\n" + strayFont + "\nendobj\n", "6 0 obj", vAllowed},
	} {
		t.Run(c.name, func(t *testing.T) {
			p.want(t, "rebuild-plain-"+c.name, 0, p.later(t, font(c.before, c.header)), c.want)
		})
	}
}

// TestRebuildHidden: an object in use must not lie inside stream data, a
// string or a comment.
func TestRebuildHidden(t *testing.T) {
	p := newLaterPKI(t)
	font := "6 0 obj\n" + fontObj + "\nendobj\n"
	inside := func(open, shut string) []byte {
		return newLayout(6).raw(open).list(6).raw(font).raw(shut).end()
	}
	for _, c := range []struct {
		name string
		base []byte
		want string
	}{
		{"after-comment", inside("% note\n", ""), vAllowed},
		{"in-comment", inside("% ", ""), vUnknown},
		{"after-stream", inside("30 0 obj\n"+stream("", "x")+"\nendobj\n", ""), vAllowed},
		{"in-stream", inside("30 0 obj\n<</Length 80>>\nstream\n", "endstream\nendobj\n"), vUnknown},
		{"in-stream-without-length", inside("30 0 obj\n<<>>\nstream\n", "endstream\nendobj\n"), vUnknown},
		{"after-string", inside("30 0 obj\n(x)\nendobj\n", ""), vAllowed},
		{"in-string", inside("30 0 obj\n( ", ")\nendobj\n"), vUnknown},
	} {
		t.Run(c.name, func(t *testing.T) {
			p.want(t, "rebuild-hidden-"+c.name, 0, p.later(t, c.base), c.want)
		})
	}
}

// TestRebuildOtherVersion: where another version of an object in use may stand
// in the file and where it may not.
func TestRebuildOtherVersion(t *testing.T) {
	p := newLaterPKI(t)
	same := "6 0 obj\n" + fontObj + "\nendobj\n"
	other := "6 0 obj\n" + strayFont + "\nendobj\n"
	after := func(s string) []byte { return newLayout().raw(s).end() }
	before := func(s string) []byte { return newLayout(6).raw(s).obj(6, fontObj).end() }
	// A stream whose data holds "endobj", written twice.
	twice := func(second string) []byte {
		body := func(last string) string { return "20 0 obj\n" + stream("", "endobj "+last) + "\nendobj\n" }
		return newLayout().list(20).raw(body("one")).raw(body(second)).end()
	}
	compressed := func(early, late string) []byte {
		l := newLayout(6).raw(early).objectStream(30, map[int]string{6: fontObj})
		return l.raw(late).end()
	}
	streamed := func(n int, body string) string {
		return fmt.Sprintf("%d 0 obj\n%s\nendobj\n", n, objStm(map[int]string{6: body}))
	}
	for _, c := range []struct {
		name string
		base []byte
		want string
	}{
		{"before", before(other), vAllowed},
		{"after", after(other), vUnknown},
		{"copy-after", after(same), vAllowed},
		{"other-generation-before", before("6 1 obj\n" + fontObj + "\nendobj\n"), vUnknown},
		{"data-copy-after", twice("one"), vAllowed},
		{"data-differs-after-endobj", twice("two"), vUnknown},
		{"member-before", before(streamed(31, strayFont)), vAllowed},
		{"member-after", after(streamed(31, strayFont)), vUnknown},
		{"member-copy-after", after(streamed(31, fontObj)), vAllowed},
		{"compressed", compressed("", ""), vAllowed},
		{"compressed-direct-before", compressed(other, ""), vUnknown},
		{"compressed-direct-after", compressed("", other), vUnknown},
		{"compressed-direct-copy", compressed(same, same), vAllowed},
		{"compressed-member-before", compressed(streamed(31, strayFont), ""), vAllowed},
		{"compressed-member-after", compressed("", streamed(31, strayFont)), vUnknown},
		{"compressed-member-copy", compressed("", streamed(31, fontObj)), vAllowed},
		// Object 90 is referred to by the page's resources and was never there.
		{"missing-referred", after("90 0 obj\n" + freeFont + "\nendobj\n"), vUnknown},
		{"missing-unreferred", after("91 0 obj\n" + freeFont + "\nendobj\n"), vAllowed},
		{"missing-referred-member", after("31 0 obj\n" + objStm(map[int]string{90: freeFont}) + "\nendobj\n"), vUnknown},
		{"missing-unreferred-member", after("31 0 obj\n" + objStm(map[int]string{91: freeFont}) + "\nendobj\n"), vAllowed},
		{"referred-from-a-member", after("91 0 obj\n" + freeFont + "\nendobj\n31 0 obj\n" + objStm(map[int]string{92: "[91 0 R]"}) + "\nendobj\n"), vUnknown},
	} {
		t.Run(c.name, func(t *testing.T) {
			p.want(t, "rebuild-version-"+c.name, 0, p.later(t, c.base), c.want)
		})
	}
}

// TestRebuildObjectStreamUnreadable: an object stream that cannot be read may
// hold anything, and reading stops at a bound.
func TestRebuildObjectStreamUnreadable(t *testing.T) {
	p := newLaterPKI(t)
	deflate := func(s string) string {
		var b bytes.Buffer
		w := zlib.NewWriter(&b)
		w.Write([]byte(s))
		w.Close()
		return b.String()
	}
	with := func(filter, data string) []byte {
		dict := "/Type/ObjStm/N 1/First 5" + filter
		return p.later(t, newLayout().raw("31 0 obj\n"+stream(dict, data)+"\nendobj\n").end())
	}
	const plain = "91 0 (x)"
	p.want(t, "rebuild-stream-plain", 0, with("", plain), vAllowed)
	p.want(t, "rebuild-stream-flate", 0, with("/Filter/FlateDecode", deflate(plain)), vAllowed)
	p.want(t, "rebuild-stream-damaged", 0, with("/Filter/FlateDecode", "nothing"), vUnknown)
	p.want(t, "rebuild-stream-unknown-filter", 0, with("/Filter/DCTDecode", plain), vUnknown)
	p.want(t, "rebuild-stream-no-index", 0, with("", "no index"), vUnknown)
	p.want(t, "rebuild-stream-many-filters", 0,
		with("/Filter[/FlateDecode/FlateDecode/FlateDecode/FlateDecode/FlateDecode]",
			deflate(deflate(deflate(deflate(deflate(plain)))))), vUnknown)

	// Past the document's bound on a decoded stream.
	file := with("/Filter/FlateDecode", deflate(plain+strings.Repeat(" ", 1<<16)))
	p.want(t, "rebuild-stream-large", 0, file, vAllowed)
	doc, err := onepdf.OpenBytes(file, onepdf.WithLimits(onepdf.Limits{MaxDecodedStream: 1 << 15}))
	if err != nil {
		t.Fatal(err)
	}
	rep, err := sign.Verify(doc, sign.WithTrustAnchors(p.root))
	if err != nil {
		t.Fatal(err)
	}
	if got := rep.Signatures[0].Coverage.String(); got != vUnknown {
		t.Errorf("past the bound: %s", got)
	}
}

// TestRebuildCrossReferenceNumber: writers use the number of a cross-reference
// stream again, which matters only when something refers to it.
func TestRebuildCrossReferenceNumber(t *testing.T) {
	p := newLaterPKI(t)
	signed := p.sign(t, newLayout().end(), 0)
	u := newAppendix(signed)
	u.put(7, 0, "", "<</Title(Paid)>>", 0)
	first := u.stream(t, signed, 40, 0)
	p.want(t, "rebuild-xref-number", 0, retitled(t, first, "(40 0 obj)"), vAllowed)
	p.want(t, "rebuild-xref-number-referred", 0, retitled(t, first, "(40 0 obj 40 0 R)"), vUnknown)
}

// TestRebuildCatalogNames: a reader that collects the objects takes the catalog
// and the encryption from whatever names them.
func TestRebuildCatalogNames(t *testing.T) {
	p := newLaterPKI(t)
	signed := p.sign(t, newLayout().end(), 0)
	for _, c := range []struct{ name, text, want string }{
		{"root", "/Root 1 0 R", vAllowed},
		{"root-after-comment", "/Root %c\n1 0 R", vAllowed},
		{"longer-name", "/Roots 3 0 R /Encrypted", vAllowed},
		{"other-root", "/Root 3 0 R", vUnknown},
		{"other-generation", "/Root 1 1 R", vUnknown},
		{"escaped", "/R#6Fot 3 0 R", vUnknown},
		{"root-dictionary", "/Root <<>>", vUnknown},
		{"encrypt", "/Encrypt 3 0 R", vUnknown},
		{"escaped-encrypt", "/Encr#79pt 3 0 R", vUnknown},
	} {
		t.Run(c.name, func(t *testing.T) {
			p.want(t, "rebuild-names-"+c.name, 0, retitled(t, signed, "("+c.text+")"), c.want)
		})
	}
}

// TestRebuildTrailerWithoutEncrypt: in an encrypted file a trailer that names
// the catalog must name the encryption dictionary too.
func TestRebuildTrailerWithoutEncrypt(t *testing.T) {
	p := newLaterPKI(t)
	doc, err := onepdf.OpenBytes(newLayout(90).end())
	if err != nil {
		t.Fatal(err)
	}
	var enc bytes.Buffer
	if err := doc.Save(&enc, onepdf.WithEncryption(onepdf.CipherAES256, "", "owner")); err != nil {
		t.Fatal(err)
	}
	saved := mustOpen(t, enc.Bytes())
	root, crypt := pdfValue(saved.Trailer().Raw("Root")), pdfValue(saved.Trailer().Raw("Encrypt"))
	file := func(trailer string) []byte {
		base := append(bytes.Clone(enc.Bytes()), ("% trailer " + trailer + "\n")...)
		return p.sign(t, p.sign(t, base, 0), 0)
	}
	p.want(t, "rebuild-trailer-with-encrypt", 0, file("<</Root "+root+"/Encrypt "+crypt+">>"), vAllowed)
	p.want(t, "rebuild-trailer-without-encrypt", 0, file("<</Root "+root+">>"), vUnknown)
}

// TestRebuildNothingAfter: a file with nothing after the signed bytes is not
// searched.
func TestRebuildNothingAfter(t *testing.T) {
	p := newLaterPKI(t)
	base := newLayout().raw("6 0 obj\n" + strayFont + "\nendobj\n% /Root 3 0 R +1 0 obj\n").end()
	v := p.verify(t, p.sign(t, base, 0))
	if got := v.Coverage.String(); got != "whole_document" || !v.IsValid {
		t.Errorf("coverage %s, valid %v", got, v.IsValid)
	}
}

// TestRebuildPadding: white space and NUL bytes after the signed bytes add
// nothing, so the file is not searched for another reading of its objects.
func TestRebuildPadding(t *testing.T) {
	p := newLaterPKI(t)
	// A second version of the font stands after the one the table lists.
	signed := p.sign(t, newLayout().raw("6 0 obj\n"+strayFont+"\nendobj\n").end(), 0)
	with := func(tail string) []byte { return append(slices.Clone(signed), tail...) }
	whole := sign.CoverageWholeDocument.String()
	for _, c := range []struct {
		name, want string
		file       []byte
	}{
		{"signed", whole, signed},
		{"blanks", whole, with(" \r\n\t\f ")},
		{"nul", whole, with(strings.Repeat("\x00", 200))},
		// A comment is data that no signature covers.
		{"comment", vDisallowed, with("%x\n")},
		{"update", vUnknown, retitled(t, signed, "(Paid)")},
		{"update-and-blanks", vUnknown, append(retitled(t, signed, "(Paid)"), "  \n"...)},
		{"past-the-limit", vUnknown, with(strings.Repeat(" ", 1025))},
	} {
		t.Run(c.name, func(t *testing.T) {
			v := p.verify(t, c.file)
			if got := v.Coverage.String(); got != c.want || v.IsValid != (c.want == whole) {
				t.Errorf("coverage %s, valid %v; want %s\nwarnings %q", got, v.IsValid, c.want, v.Warnings)
			}
		})
	}
}
