package sign_test

// How a later update is read byte by byte: names, listed offsets, repeated
// copies, generations of container streams, objects that are only a reference
// and the place of startxref.

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/sign"
)

// appendix is an update written piece by piece, with whatever offsets the case wants.
type appendix struct {
	b    *bytes.Buffer
	rows map[int]xrefRow
	sz   int // the /Size to state, when the case sets one
}

type xrefRow struct {
	typ byte // 0: free; 1: at offset a under generation c; 2: member c of object stream a
	a   int
	c   int
}

func newAppendix(signed []byte) *appendix {
	return &appendix{b: bytes.NewBuffer(append(bytes.Clone(signed), '\n')), rows: map[int]xrefRow{}}
}

// put writes "n gen obj" after lead and lists it at the header, moved by shift.
func (u *appendix) put(n, gen int, lead, body string, shift int) {
	u.b.WriteString(lead)
	u.rows[n] = xrefRow{1, u.b.Len() + shift, gen}
	fmt.Fprintf(u.b, "%d %d obj\n%s\nendobj\n", n, gen, body)
}

// table ends the update with a cross-reference table.
func (u *appendix) table(tb testing.TB, signed []byte) []byte {
	trailer := trailerFor(tb, signed, revision{trailer: u.size(tb, signed, 0)})
	start := u.b.Len()
	u.b.WriteString("xref\n")
	for _, n := range sortedKeys(u.rows) {
		fmt.Fprintf(u.b, "%d 1\n%010d %05d %c \n", n, u.rows[n].a, u.rows[n].c, "fn"[u.rows[n].typ])
	}
	fmt.Fprintf(u.b, "trailer\n%s\nstartxref\n%d\n%%%%EOF\n", trailer, start)
	return u.b.Bytes()
}

// stream ends the update with a cross-reference stream, object num of generation gen.
func (u *appendix) stream(tb testing.TB, signed []byte, num, gen int) []byte {
	trailer := trailerFor(tb, signed, revision{trailer: u.size(tb, signed, num)})
	start := u.b.Len()
	u.rows[num] = xrefRow{1, start, gen}
	var data bytes.Buffer
	var index strings.Builder
	for _, n := range sortedKeys(u.rows) {
		r := u.rows[n]
		fmt.Fprintf(&index, "%d 1 ", n)
		data.WriteByte(r.typ)
		data.Write(binary.BigEndian.AppendUint32(nil, uint32(r.a)))
		data.Write(binary.BigEndian.AppendUint16(nil, uint16(r.c)))
	}
	dict := "/Type/XRef/W[1 4 2]/Index[" + index.String() + "]" + strings.TrimSuffix(strings.TrimPrefix(trailer, "<<"), ">>")
	fmt.Fprintf(u.b, "%d %d obj\n%s\nendobj\nstartxref\n%d\n%%%%EOF\n", num, gen, stream(dict, data.String()), start)
	return u.b.Bytes()
}

func (u *appendix) size(tb testing.TB, signed []byte, extra int) map[string]string {
	if u.sz != 0 {
		return map[string]string{"Size": fmt.Sprint(u.sz)}
	}
	size := mustOpen(tb, signed).ObjectCount()
	for _, n := range append(sortedKeys(u.rows), extra) {
		size = max(size, n+1)
	}
	return map[string]string{"Size": fmt.Sprint(size)}
}

// objectStream writes an object stream under the given generation and lists it and its members.
func (u *appendix) objectStream(n, gen int, members map[int]string) {
	u.put(n, gen, "", objStm(members), 0)
	for i, m := range sortedKeys(members) {
		u.rows[m] = xrefRow{2, n, i}
	}
}

// nameBase is the usual file with its font under a name that is not ASCII.
func nameBase(key string) map[int]string {
	objs := baseObjects()
	objs[4] = stream("", strings.Replace(pageContent("Pay 100"), "/F1", key, 1))
	objs[5] = "<</Font<</F1 6 0 R" + key + " 6 0 R>>/XObject<</X1 8 0 R/X9 90 0 R>>>>"
	return objs
}

// TestLaterRevisionNameBytes: a name is its bytes after # escapes, though the
// library hands out bytes that are not UTF-8 as Latin-1 text.
func TestLaterRevisionNameBytes(t *testing.T) {
	p := newLaterPKI(t)
	signed := p.sign(t, buildBase(nameBase("/F#E9"), nil), 0)
	resources := func(fonts string) []byte {
		return update(t, signed, revision{objs: map[int]string{5: "<</Font<<" + fonts + ">>/XObject<</X1 8 0 R/X9 90 0 R>>>>"}})
	}
	encoding := func(name string) string {
		return "<</Type/Font/Subtype/Type1/BaseFont/Helvetica/Encoding<</Differences[80/" + name + "]>>>>"
	}
	differences := p.sign(t, buildBase(func() map[int]string {
		objs := baseObjects()
		objs[6] = encoding("g#E9")
		return objs
	}(), nil), 0)
	member := func(font string) []byte {
		u := newAppendix(signed)
		u.objectStream(30, 0, map[int]string{5: "<</Font<</F1 6 0 R" + font + " 6 0 R>>/XObject<</X1 8 0 R/X9 90 0 R>>>>"})
		return u.stream(t, signed, 31, 0)
	}
	for _, c := range []struct {
		name, want string
		file       []byte
	}{
		{"same-spelling", vAllowed, resources("/F1 6 0 R/F#E9 6 0 R")},
		{"same-bytes-other-escape", vDisallowed, resources("/F1 6 0 R/#46#e9 6 0 R")},
		{"renamed-key", vDisallowed, resources("/F1 6 0 R/F#C3#A9 6 0 R")},
		{"renamed-key-in-object-stream", vDisallowed, member("/F#C3#A9")},
		{"same-spelling-in-object-stream", vAllowed, member("/F#E9")},
		{"two-keys", vDisallowed, resources("/F1 6 0 R/F#E9 6 0 R/F#C3#A9 6 0 R")},
		{"two-keys-in-new-object", vUnknown, update(t, signed, revision{objs: map[int]string{60: "<</F#E9 1/F#C3#A9 1>>"}})},
		{"two-keys-other-order", vUnknown, update(t, signed, revision{objs: map[int]string{60: "<</F#C3#A9 1/F#E9 2>>"}})},
		{"two-unlike-keys", vAllowed, update(t, signed, revision{objs: map[int]string{60: "<</F#E9 1/F#C3#A8 1>>"}})},
		{"same-value", vAllowed, update(t, differences, revision{objs: map[int]string{6: encoding("g#E9")}})},
		{"renamed-value", vDisallowed, update(t, differences, revision{objs: map[int]string{6: encoding("g#C3#A9")}})},
	} {
		t.Run(c.name, func(t *testing.T) { p.want(t, "names-"+c.name, 0, c.file, c.want) })
	}
}

// TestLaterRevisionListedOffset: a listed offset may have white space between
// it and the object's header, and nothing else.
func TestLaterRevisionListedOffset(t *testing.T) {
	p := newLaterPKI(t)
	signed := p.sign(t, buildBase(baseObjects(), nil), 0)
	at := func(lead string, shift int) []byte {
		u := newAppendix(signed)
		u.put(7, 0, lead, "<</Title(Paid)>>", shift)
		return u.table(t, signed)
	}
	// An object of an earlier revision, listed again one byte early.
	old := bytes.LastIndex(signed, []byte("\n8 0 obj"))
	again := newAppendix(signed)
	again.put(7, 0, "", "<</Title(Paid)>>", 0)
	again.rows[8] = xrefRow{1, old, 0}
	for _, c := range []struct {
		name, want string
		file       []byte
	}{
		{"exact", vAllowed, at("", 0)},
		{"one-blank", vAllowed, at(" ", -1)},
		{"several-blanks", vAllowed, at(" \r\n\t\x00 ", -6)},
		{"after-comment", vAllowed, at("%note\n", 0)},
		{"blank-ending-comment", vAllowed, at("%note\n", -1)},
		{"in-comment", vUnknown, at("%note\n", -6)},
		{"inside-comment", vUnknown, at("%a note\n", -5)},
		{"past-header", vUnknown, at(" ", 1)},
		{"earlier-object", vAllowed, again.table(t, signed)},
		{"end-of-line-before-the-update", vAllowed, at("", -2)},
		{"end-of-file-marker", vUnknown, at("", -3)},
	} {
		t.Run(c.name, func(t *testing.T) { p.want(t, "offset-"+c.name, 0, c.file, c.want) })
	}
}

// TestLaterRevisionCopyInObjectStream: only copies standing in the file count
// as the same, since strings are enciphered differently inside an object stream.
func TestLaterRevisionCopyInObjectStream(t *testing.T) {
	p := newLaterPKI(t)
	signed := p.sign(t, buildBase(baseObjects(), nil), 0)
	const info = "<</Title(Paid)>>"
	direct := func(listed bool) []byte {
		u := newAppendix(signed)
		if listed {
			u.put(7, 0, "", info, 0)
			fmt.Fprintf(u.b, "7 0 obj\n%s\nendobj\n", info)
			u.objectStream(30, 0, map[int]string{60: info})
		} else {
			fmt.Fprintf(u.b, "7 0 obj\n%s\nendobj\n", info)
			u.objectStream(30, 0, map[int]string{7: info})
		}
		return u.stream(t, signed, 31, 0)
	}
	p.want(t, "copy-two-direct", 0, direct(true), vAllowed)
	p.want(t, "copy-direct-and-member", 0, direct(false), vUnknown)
}

// TestLaterRevisionContainerGeneration: object streams and cross-reference
// streams are found by number alone, so only generation 0 reads one way.
func TestLaterRevisionContainerGeneration(t *testing.T) {
	p := newLaterPKI(t)
	signed := p.sign(t, buildBase(baseObjects(), nil), 0)
	file := func(objStmGen, xrefGen int) []byte {
		u := newAppendix(signed)
		// A new number: one that stands in the file already may not move into a stream.
		u.objectStream(30, objStmGen, map[int]string{60: "<</Title(Paid)>>"})
		return u.stream(t, signed, 31, xrefGen)
	}
	p.want(t, "gen-zero", 0, file(0, 0), vAllowed)
	p.want(t, "gen-object-stream", 0, file(1, 0), vUnknown)
	p.want(t, "gen-xref-stream", 0, file(0, 1), vUnknown)
}

// TestLaterRevisionBareReference: some readers follow an object that is only a
// reference to another and others show nothing for it.
func TestLaterRevisionBareReference(t *testing.T) {
	p := newLaterPKI(t)
	signed := p.sign(t, buildBase(baseObjects(), nil), 0)
	added := func(body string) []byte { return update(t, signed, revision{objs: map[int]string{60: body}}) }
	member := func(body string) []byte {
		u := newAppendix(signed)
		u.objectStream(30, 0, map[int]string{60: body})
		return u.stream(t, signed, 31, 0)
	}
	for _, c := range []struct {
		name, want string
		file       []byte
	}{
		{"added", vUnknown, added("7 0 R")},
		{"added-in-array", vAllowed, added("[7 0 R]")},
		{"added-member", vUnknown, member("7 0 R")},
		{"added-member-in-dictionary", vAllowed, member("<</K 7 0 R>>")},
		{"signed-object", vDisallowed, update(t, signed, revision{objs: map[int]string{4: "8 0 R"}})},
	} {
		t.Run(c.name, func(t *testing.T) { p.want(t, "bare-"+c.name, 0, c.file, c.want) })
	}
}

// TestStartXrefLimit: the last startxref may start up to 1,024 bytes from the end.
func TestStartXrefLimit(t *testing.T) {
	p := newLaterPKI(t)
	signed := p.sign(t, buildBase(baseObjects(), nil), 0)
	updated := update(t, signed, revision{objs: map[int]string{7: "<</Title(Paid)>>"}})
	for name, file := range map[string][]byte{"signed": signed, "updated": updated} {
		for _, from := range []int{1024, 1025} {
			pad := from - (len(file) - bytes.LastIndex(file, []byte("startxref")))
			padded := append(slices.Clone(file), bytes.Repeat([]byte(" "), pad)...)
			want := vUnknown
			if from == 1024 {
				want = vAllowed
				if name == "signed" {
					want = sign.CoverageWholeDocument.String()
				}
			}
			t.Run(fmt.Sprintf("%s-%d", name, from), func(t *testing.T) {
				rep, err := sign.Verify(mustOpen(t, padded), sign.WithTrustAnchors(p.root), sign.WithValidationTime(laterEpoch.AddDate(0, 0, 1)))
				if err != nil {
					t.Fatal(err)
				}
				v := rep.Signatures[0]
				if v.Coverage.String() != want || v.IsValid != (want != vUnknown) {
					t.Errorf("coverage %v, valid %v, warnings %q", v.Coverage, v.IsValid, v.Warnings)
				}
			})
		}
	}
}

// TestLaterRevisionSize: every number an update lists, free ones included, is
// below its /Size, and /Size itself is one that readers can hold.
func TestLaterRevisionSize(t *testing.T) {
	p := newLaterPKI(t)
	signed := p.sign(t, buildBase(baseObjects(), nil), 0)
	// The update adds object 60, or lists a free number, under the /Size given.
	file := func(size, free int, asStream bool) []byte {
		u := newAppendix(signed)
		u.sz = size
		u.put(60, 0, "", "<<>>", 0)
		if free != 0 {
			u.rows[free] = xrefRow{0, 0, 0}
		}
		if asStream {
			return u.stream(t, signed, 40, 0)
		}
		return u.table(t, signed)
	}
	for _, asStream := range []bool{false, true} {
		kind := "table"
		if asStream {
			kind = "stream"
		}
		for _, c := range []struct {
			name, want string
			size, free int
		}{ // want "" is for a number past the reader's own limit
			{"used-below", vAllowed, 61, 0},
			{"used-at", vUnknown, 60, 0},
			{"free-below", vAllowed, 100, 99},
			{"free-at", vUnknown, 100, 100},
			{"free-far-above", "", 100, 2000000000},
			{"size-limit", vAllowed, 1 << 23, 0},
			{"size-over-limit", "", 1<<23 + 1, 0},
			{"size-huge", vUnknown, 999999999999, 0},
		} {
			t.Run(kind+"-"+c.name, func(t *testing.T) {
				final := file(c.size, c.free, asStream)
				if c.want != "" {
					p.want(t, "size-"+kind+"-"+c.name, 0, final, c.want)
					return
				}
				if _, err := onepdf.OpenBytes(final); !errors.Is(err, onepdf.ErrLimit) {
					t.Fatalf("opened with the default limits: %v", err)
				}
				// A caller who raises the limit still gets no allowed result.
				doc, err := onepdf.OpenBytes(final, onepdf.WithLimits(onepdf.Limits{MaxObjects: math.MaxInt32}))
				if err != nil {
					t.Fatal(err)
				}
				rep, err := sign.Verify(doc, sign.WithTrustAnchors(p.root), sign.WithValidationTime(laterEpoch.AddDate(0, 0, 1)))
				if err != nil || len(rep.Signatures) != 1 {
					t.Fatal(rep, err)
				}
				if v := rep.Signatures[0]; v.Coverage != sign.CoverageUnknown || v.IsValid {
					t.Errorf("coverage %v, valid %v, warnings %q", v.Coverage, v.IsValid, v.Warnings)
				}
			})
		}
	}
}

// TestLaterRevisionSignedNumbers: the offset and generation in a table are
// digits only.
func TestLaterRevisionSignedNumbers(t *testing.T) {
	p := newLaterPKI(t)
	signed := p.sign(t, buildBase(baseObjects(), nil), 0)
	u := newAppendix(signed)
	u.put(7, 0, "", "<</Title(Paid)>>", 0)
	file := u.table(t, signed)
	row := fmt.Sprintf("%010d 00000 n", u.rows[7].a)
	for _, c := range []struct{ name, row, want string }{
		{"digits", row, vAllowed},
		{"offset", "+" + row[1:], vUnknown},
		{"generation", row[:11] + "+0000 n", vUnknown},
	} {
		t.Run(c.name, func(t *testing.T) {
			p.want(t, "digits-"+c.name, 0, bytes.Replace(file, []byte(row), []byte(c.row), 1), c.want)
		})
	}
}
