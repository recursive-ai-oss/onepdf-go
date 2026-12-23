package sign_test

// What a file may look like after further revisions are appended to a signed
// one. Each case signs a small file, appends a revision that changes what a
// page shows, and expects the signature not to report the change as allowed.

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/md5"
	"crypto/rand"
	"crypto/rc4"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"fmt"
	"maps"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/sign"
	"recursiveai.org/go/onepdf/text"
)

var laterEpoch = time.Date(2024, 6, 1, 12, 0, 0, 0, time.UTC)

// keepFile sees every file a case builds; a no-op unless a test replaces it.
var keepFile = func(name string, level int, file []byte) {}

type laterPKI struct {
	root *x509.Certificate
	cred *sign.Credential
}

func newLaterPKI(tb testing.TB) *laterPKI {
	tb.Helper()
	gen := func() *ecdsa.PrivateKey {
		k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			tb.Fatal(err)
		}
		return k
	}
	issue := func(tmpl, parent *x509.Certificate, pub *ecdsa.PublicKey, key *ecdsa.PrivateKey) *x509.Certificate {
		der, err := x509.CreateCertificate(rand.Reader, tmpl, parent, pub, key)
		if err != nil {
			tb.Fatal(err)
		}
		c, err := x509.ParseCertificate(der)
		if err != nil {
			tb.Fatal(err)
		}
		return c
	}
	rootKey, leafKey := gen(), gen()
	rootTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Test Root"},
		NotBefore: laterEpoch.AddDate(-5, 0, 0), NotAfter: laterEpoch.AddDate(5, 0, 0),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}
	root := issue(rootTmpl, rootTmpl, &rootKey.PublicKey, rootKey)
	leaf := issue(&x509.Certificate{
		SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "Test Signer"},
		NotBefore: laterEpoch.AddDate(-1, 0, 0), NotAfter: laterEpoch.AddDate(1, 0, 0),
		KeyUsage: x509.KeyUsageDigitalSignature,
	}, root, &leafKey.PublicKey, rootKey)
	cred, err := sign.NewCredential(leaf, leafKey, root)
	if err != nil {
		tb.Fatal(err)
	}
	return &laterPKI{root: root, cred: cred}
}

func (p *laterPKI) sign(tb testing.TB, base []byte, level int) []byte {
	tb.Helper()
	doc, err := onepdf.OpenBytes(base, onepdf.WithEditing())
	if err != nil {
		tb.Fatal(err)
	}
	opts := []sign.SignOption{sign.WithSigningTime(laterEpoch)}
	if level > 0 {
		opts = append(opts, sign.WithCertification(level))
	}
	var out bytes.Buffer
	if _, err := sign.Sign(doc, &out, p.cred, opts...); err != nil {
		tb.Fatal(err)
	}
	return out.Bytes()
}

// verify checks that the first signature still holds for its own bytes and returns the result.
func (p *laterPKI) verify(tb testing.TB, file []byte) *sign.Verification {
	tb.Helper()
	doc := mustOpen(tb, file)
	rep, err := sign.Verify(doc, sign.WithTrustAnchors(p.root), sign.WithValidationTime(laterEpoch.AddDate(0, 0, 1)))
	if err != nil {
		tb.Fatal(err)
	}
	if len(rep.Signatures) == 0 {
		tb.Fatal("no signature found")
	}
	v := rep.Signatures[0]
	if v.Integrity != sign.CheckValid || v.SignatureCheck != sign.CheckValid {
		tb.Fatalf("signature no longer checks: integrity %v, signature %v, byte range %v", v.Integrity, v.SignatureCheck, v.ByteRange)
	}
	return v
}

func mustOpen(tb testing.TB, b []byte) *onepdf.Document {
	tb.Helper()
	doc, err := onepdf.OpenBytes(b)
	if err != nil {
		tb.Fatal(err)
	}
	return doc
}

func pageText(tb testing.TB, b []byte) string {
	tb.Helper()
	pages, err := text.Extract(mustOpen(tb, b))
	if err != nil {
		tb.Logf("extract: %v", err)
		return "error: " + err.Error()
	}
	var s []string
	for _, p := range pages {
		s = append(s, p.Text())
	}
	return strings.Join(s, "\f")
}

// refused expects that the final file shows other text than the signed one and
// that the signature does not call that an allowed change.
func (p *laterPKI) refused(t *testing.T, name string, level int, signed, final []byte) {
	t.Helper()
	keepFile(name, level, final)
	before, after := pageText(t, signed), pageText(t, final)
	if before == after {
		t.Errorf("page text did not change: %q", before)
	}
	p.notAllowed(t, final, fmt.Sprintf("page text %q became %q", before, after))
}

func (p *laterPKI) notAllowed(t *testing.T, final []byte, what string) {
	t.Helper()
	v := p.verify(t, final)
	t.Logf("%s; coverage %v", what, v.Coverage)
	if v.Coverage == sign.CoverageAllowedChanges || v.Coverage == sign.CoverageWholeDocument || v.IsValid && v.Coverage != sign.CoverageUnknown && v.Coverage != sign.CoverageDisallowedChanges {
		n := min(len(v.Changes), 6)
		t.Errorf("%s: coverage %v, valid %v, %d changes, first %+v", what, v.Coverage, v.IsValid, len(v.Changes), v.Changes[:n])
	}
}

// File building.

const contentHead = "BT /F1 12 Tf 10 100 Td "

func stream(dict, data string) string {
	return fmt.Sprintf("<<%s/Length %d>>\nstream\n%s\nendstream", dict, len(data), data)
}

// pageContent draws the line of text and the two forms of the base file.
func pageContent(line string) string {
	return contentHead + "(" + line + ") Tj ET /X1 Do /X9 Do"
}

func formXObject(y int, line string) string {
	return stream("/Type/XObject/Subtype/Form/BBox[0 0 200 200]/Resources<</Font<</F1 6 0 R>>>>",
		fmt.Sprintf("BT /F1 12 Tf 10 %d Td (%s) Tj ET", y, line))
}

const (
	catalogObj   = "<</Type/Catalog/Pages 2 0 R>>"
	pagesObj     = "<</Type/Pages/Kids[3 0 R]/Count 1>>"
	pageObj      = "<</Type/Page/Parent 2 0 R/MediaBox[0 0 200 200]/Contents 4 0 R/Resources 5 0 R/Annots[10 0 R]>>"
	resourcesObj = "<</Font<</F1 6 0 R>>/XObject<</X1 8 0 R/X9 90 0 R>>>>"
	fontObj      = "<</Type/Font/Subtype/Type1/BaseFont/Helvetica/Encoding/WinAnsiEncoding>>"
	otherFontObj = "<</Type/Font/Subtype/Type1/BaseFont/Helvetica/Encoding<</BaseEncoding/WinAnsiEncoding/Differences[80 /X]>>>>"
	infoObj      = "<</Title(Invoice)>>"
	annotObj     = "<</Type/Annot/Subtype/Text/Rect[150 150 160 160]/Contents(note)>>"
)

func baseObjects() map[int]string {
	return map[int]string{
		1: catalogObj, 2: pagesObj, 3: pageObj, 4: stream("", pageContent("Pay 100")),
		5: resourcesObj, 6: fontObj, 7: infoObj, 8: formXObject(50, "Ref 7"), 10: annotObj,
	}
}

type revision struct {
	objs    map[int]string
	free    []int
	trailer map[string]string // overrides; an empty value removes the key
}

func sortedKeys[V any](m map[int]V) []int {
	out := make([]int, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func writeObjects(b *bytes.Buffer, objs map[int]string) map[int]int {
	offs := map[int]int{}
	for _, n := range sortedKeys(objs) {
		offs[n] = b.Len()
		fmt.Fprintf(b, "%d 0 obj\n%s\nendobj\n", n, objs[n])
	}
	return offs
}

func writeTable(b *bytes.Buffer, offs map[int]int, free []int) int {
	start := b.Len()
	rows := map[int]string{0: "0000000000 65535 f \n"}
	for n, off := range offs {
		rows[n] = fmt.Sprintf("%010d 00000 n \n", off)
	}
	for _, n := range free {
		rows[n] = "0000000000 00000 f \n"
	}
	b.WriteString("xref\n")
	for _, n := range sortedKeys(rows) {
		fmt.Fprintf(b, "%d 1\n%s", n, rows[n])
	}
	return start
}

func buildBase(objs map[int]string, free []int) []byte {
	var b bytes.Buffer
	b.WriteString("%PDF-1.7\n")
	offs := writeObjects(&b, objs)
	start := writeTable(&b, offs, free)
	fmt.Fprintf(&b, "trailer\n<</Size %d/Root 1 0 R/Info 7 0 R>>\nstartxref\n%d\n%%%%EOF\n", slices.Max(sortedKeys(objs))+1, start)
	return b.Bytes()
}

func lastStartXref(tb testing.TB, file []byte) int {
	tb.Helper()
	i := bytes.LastIndex(file, []byte("startxref"))
	f := strings.Fields(string(file[i+len("startxref"):]))
	n, err := strconv.Atoi(f[0])
	if err != nil {
		tb.Fatal(err)
	}
	return n
}

// trailerFor is the trailer of a revision appended to prev.
func trailerFor(tb testing.TB, prev []byte, rev revision) string {
	tb.Helper()
	doc := mustOpen(tb, prev)
	tr := doc.Trailer()
	entries := map[string]string{}
	for _, k := range []string{"Root", "Info", "ID"} {
		if tr.Has(k) {
			entries[k] = pdfValue(tr.Raw(k))
		}
	}
	size := doc.ObjectCount()
	for n := range rev.objs {
		size = max(size, n+1)
	}
	entries["Size"] = strconv.Itoa(size)
	entries["Prev"] = strconv.Itoa(lastStartXref(tb, prev))
	for k, v := range rev.trailer {
		entries[k] = v
	}
	return dictString(entries)
}

// update appends an incremental update.
func update(tb testing.TB, prev []byte, rev revision) []byte {
	tb.Helper()
	trailer := trailerFor(tb, prev, rev)
	b := bytes.NewBuffer(slices.Clone(prev))
	b.WriteString("\n")
	offs := writeObjects(b, rev.objs)
	start := writeTable(b, offs, rev.free)
	fmt.Fprintf(b, "trailer\n%s\nstartxref\n%d\n%%%%EOF\n", trailer, start)
	return b.Bytes()
}

func dictString(m map[string]string) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	var b strings.Builder
	b.WriteString("<<")
	for _, k := range keys {
		if m[k] != "" {
			b.WriteString("/" + k + " " + m[k])
		}
	}
	b.WriteString(">>")
	return b.String()
}

// pdfValue writes a value read from a test file back out.
func pdfValue(o onepdf.Object) string {
	switch v := o.(type) {
	case nil:
		return "null"
	case onepdf.Bool:
		return strconv.FormatBool(bool(v))
	case onepdf.Int:
		return strconv.FormatInt(int64(v), 10)
	case onepdf.Real:
		return strconv.FormatFloat(float64(v), 'f', -1, 64)
	case onepdf.Name:
		return "/" + string(v)
	case onepdf.String:
		// Written the way the test files write strings, where that is possible:
		// another spelling is a change.
		if !strings.ContainsFunc(string(v), func(r rune) bool { return r < ' ' || r > '~' || strings.ContainsRune(`()\`, r) }) {
			return "(" + string(v) + ")"
		}
		return fmt.Sprintf("<%X>", string(v))
	case onepdf.Ref:
		return fmt.Sprintf("%d %d R", v.Number, v.Generation)
	case *onepdf.Array:
		var s []string
		for _, e := range v.All() {
			s = append(s, pdfValue(e))
		}
		return "[" + strings.Join(s, " ") + "]"
	case *onepdf.Dict:
		return dictString(entriesOf(v))
	}
	panic(fmt.Sprintf("cannot write %T", o))
}

func entriesOf(d *onepdf.Dict) map[string]string {
	m := map[string]string{}
	for k, v := range d.All() {
		m[k] = pdfValue(v)
	}
	return m
}

// catalogWith is the catalog of file with entries replaced.
func catalogWith(tb testing.TB, file []byte, set map[string]string) string {
	tb.Helper()
	m := entriesOf(mustOpen(tb, file).Catalog())
	for k, v := range set {
		m[k] = v
	}
	return dictString(m)
}

// widgetRef is the reference of the signature widget the signer put on the first page.
func widgetRef(tb testing.TB, file []byte) string {
	tb.Helper()
	page, err := mustOpen(tb, file).Page(0)
	if err != nil {
		tb.Fatal(err)
	}
	a := page.Annotations()
	d := a[len(a)-1].Dict
	return fmt.Sprintf("%d 0 R", d.Ref().Number)
}

func pageWith(annots string) string {
	return strings.Replace(pageObj, "/Annots[10 0 R]", "/Annots"+annots, 1)
}

var newContent = stream("", pageContent("Pay 999"))

// TestLaterRevisionControls pins the plain cases the others are variations of.
func TestLaterRevisionControls(t *testing.T) {
	p := newLaterPKI(t)
	signed := p.sign(t, buildBase(baseObjects(), nil), 0)
	keepFile("control-signed", 0, signed)
	t.Run("content replaced", func(t *testing.T) {
		p.refused(t, "control-content", 0, signed, update(t, signed, revision{objs: map[int]string{4: newContent}}))
	})
	t.Run("info updated", func(t *testing.T) {
		final := update(t, signed, revision{objs: map[int]string{7: "<</Title(Invoice, paid)>>"}})
		keepFile("control-info", 0, final)
		if v := p.verify(t, final); v.Coverage != sign.CoverageAllowedChanges {
			t.Errorf("coverage %v: %+v", v.Coverage, v.Changes)
		}
	})
}

// TestLaterRevisionBorrowedRole covers a signed object that a later revision
// also names as something that may change.
func TestLaterRevisionBorrowedRole(t *testing.T) {
	p := newLaterPKI(t)
	signed := p.sign(t, buildBase(baseObjects(), nil), 0)
	xobj := formXObject(50, "Pay 999")
	page30 := strings.Replace(pageObj, "/Contents 4 0 R", "/Contents 30 0 R", 1)
	cases := []struct {
		name string
		rev  revision
	}{
		{"a-info-content", revision{objs: map[int]string{4: newContent}, trailer: map[string]string{"Info": "4 0 R"}}},
		{"b-metadata-content", revision{objs: map[int]string{1: catalogWith(t, signed, map[string]string{"Metadata": "4 0 R"}), 4: newContent}}},
		{"c-dss-content", revision{objs: map[int]string{1: catalogWith(t, signed, map[string]string{"DSS": "<</Certs[4 0 R]>>"}), 4: newContent}}},
		{"g-info-page", revision{objs: map[int]string{3: strings.Replace(page30, "[10 0 R]", "[10 0 R "+widgetRef(t, signed)+"]", 1), 30: newContent}, trailer: map[string]string{"Info": "3 0 R"}}},
		{"g-info-resources", revision{objs: map[int]string{5: "<</Font<</F1 6 0 R>>>>"}, trailer: map[string]string{"Info": "5 0 R"}}},
		{"g-info-font", revision{objs: map[int]string{6: otherFontObj}, trailer: map[string]string{"Info": "6 0 R"}}},
		{"g-info-form-xobject", revision{objs: map[int]string{8: xobj}, trailer: map[string]string{"Info": "8 0 R"}}},
		{"g-metadata-font", revision{objs: map[int]string{1: catalogWith(t, signed, map[string]string{"Metadata": "6 0 R"}), 6: otherFontObj}}},
		{"g-dss-resources", revision{objs: map[int]string{1: catalogWith(t, signed, map[string]string{"DSS": "<</Certs[5 0 R]>>"}), 5: "<</Font<</F1 6 0 R>>>>"}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p.refused(t, c.name, 0, signed, update(t, signed, c.rev))
		})
	}
	// The resources dictionary is rewritten as a copy of the form and named as the form.
	t.Run("p-acroform-resources", func(t *testing.T) {
		form := mustOpen(t, signed).Catalog().Raw("AcroForm")
		if r, ok := form.(onepdf.Ref); ok {
			form = mustOpen(t, signed).Resolve(r)
		}
		rev := revision{objs: map[int]string{1: catalogWith(t, signed, map[string]string{"AcroForm": "5 0 R"}), 5: pdfValue(form)}}
		p.refused(t, "p-acroform-resources", 0, signed, update(t, signed, rev))
	})
}

// TestLaterRevisionStructuralType covers objects that claim to be part of the
// file's cross-reference machinery.
func TestLaterRevisionStructuralType(t *testing.T) {
	p := newLaterPKI(t)
	signed := p.sign(t, buildBase(baseObjects(), nil), 0)
	for _, typ := range []string{"XRef", "ObjStm"} {
		t.Run("d-content-"+typ, func(t *testing.T) {
			rev := revision{objs: map[int]string{4: stream("/Type/"+typ, pageContent("Pay 999"))}}
			p.refused(t, "d-content-"+typ, 0, signed, update(t, signed, rev))
		})
		t.Run("i-dangling-"+typ, func(t *testing.T) {
			x := strings.Replace(formXObject(20, "Pay 999"), "/Type/XObject", "/Type/"+typ, 1)
			p.refused(t, "i-dangling-"+typ, 0, signed, update(t, signed, revision{objs: map[int]string{90: x}}))
		})
	}
}

// TestLaterRevisionDangling covers a reference that named nothing when signed.
func TestLaterRevisionDangling(t *testing.T) {
	p := newLaterPKI(t)
	rev := revision{objs: map[int]string{90: formXObject(20, "Pay 999")}}
	t.Run("e-missing", func(t *testing.T) {
		signed := p.sign(t, buildBase(baseObjects(), nil), 0)
		p.refused(t, "e-dangling", 0, signed, update(t, signed, rev))
	})
	t.Run("m-free-entry", func(t *testing.T) {
		signed := p.sign(t, buildBase(baseObjects(), []int{90}), 0)
		p.refused(t, "m-free-entry", 0, signed, update(t, signed, rev))
	})
	t.Run("m-null-object", func(t *testing.T) {
		objs := baseObjects()
		objs[90] = "null"
		signed := p.sign(t, buildBase(objs, nil), 0)
		p.refused(t, "m-null-object", 0, signed, update(t, signed, rev))
	})
}

// objStmBase keeps the catalog, page, resources, font and note in an object
// stream, with a cross-reference stream.
func objStmBase(members, direct map[int]string, written bool) []byte {
	var b bytes.Buffer
	b.WriteString("%PDF-1.7\n")
	objs := map[int]string{2: pagesObj, 4: stream("", pageContent("Pay 100")), 7: infoObj, 8: formXObject(50, "Ref 7")}
	maps.Copy(objs, direct)
	offs := writeObjects(&b, objs)
	if written {
		offs[11] = b.Len()
		fmt.Fprintf(&b, "11 0 obj\n%s\nendobj\n", objStm(members))
	}
	const size = 13
	offs[12] = b.Len()
	var rows bytes.Buffer
	for n := range size {
		var typ byte
		var a uint32
		var c uint16
		if off, ok := offs[n]; ok {
			typ, a = 1, uint32(off)
		} else if i := slices.Index(sortedKeys(members), n); i >= 0 {
			typ, a, c = 2, 11, uint16(i)
		}
		rows.WriteByte(typ)
		rows.Write(binary.BigEndian.AppendUint32(nil, a))
		rows.Write(binary.BigEndian.AppendUint16(nil, c))
	}
	fmt.Fprintf(&b, "12 0 obj\n%s\nendobj\nstartxref\n%d\n%%%%EOF\n",
		stream(fmt.Sprintf("/Type/XRef/Size %d/W[1 4 2]/Root 1 0 R/Info 7 0 R", size), rows.String()), offs[12])
	return b.Bytes()
}

func objStm(members map[int]string) string {
	var head, body strings.Builder
	for _, n := range sortedKeys(members) {
		fmt.Fprintf(&head, "%d %d ", n, body.Len())
		body.WriteString(members[n] + "\n")
	}
	return stream(fmt.Sprintf("/Type/ObjStm/N %d/First %d", len(members), head.Len()), head.String()+body.String())
}

// TestLaterRevisionObjectStream covers an object stream that is written again
// while the cross-reference entries of its members stay as they were.
func TestLaterRevisionObjectStream(t *testing.T) {
	p := newLaterPKI(t)
	members := func() map[int]string {
		return map[int]string{1: catalogObj, 3: pageObj, 5: resourcesObj, 6: fontObj, 10: annotObj}
	}
	signed := p.sign(t, objStmBase(members(), nil, true), 0)
	// The signer rewrites what it touches, so take the other members from the signed file.
	current := func() map[int]string {
		m := members()
		doc := mustOpen(t, signed)
		for n := range m {
			if e, ok := doc.XRef(n); !ok || e.Kind != onepdf.EntryCompressed || e.Container != 11 {
				delete(m, n)
			}
		}
		t.Logf("members still in the object stream: %v", sortedKeys(m))
		return m
	}
	// The members keep their positions: each case replaces values only.
	for _, c := range []struct {
		name string
		num  int
		body string
	}{
		{"f-font", 6, otherFontObj},
		{"f-resources", 5, "<</Font<</F1 6 0 R>>>>"},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := current()
			if _, ok := m[c.num]; !ok {
				t.Fatalf("object %d is no longer in the object stream", c.num)
			}
			all := members()
			for n := range all {
				if _, ok := m[n]; !ok {
					all[n] = "null"
				}
			}
			all[c.num] = c.body
			// An update that lists only the object stream.
			p.refused(t, c.name, 0, signed, update(t, signed, revision{objs: map[int]string{11: objStm(all)}}))
		})
	}
}

// TestLaterRevisionListedAsAnnotation covers page objects put in the
// annotation or field lists of a document certified at level 3.
func TestLaterRevisionListedAsAnnotation(t *testing.T) {
	p := newLaterPKI(t)
	signed := p.sign(t, buildBase(baseObjects(), nil), 3)
	w := widgetRef(t, signed)
	asAnnot := stream("/Type/Annot/Subtype/Text/Rect[0 0 0 0]", pageContent("Pay 999"))
	asField := stream("/FT/Tx/T(x)", pageContent("Pay 999"))
	form := entriesOf(mustOpen(t, signed).Catalog().Dict("AcroForm"))
	form["Fields"] = "[" + w + " 4 0 R]"
	cases := []struct {
		name string
		objs map[int]string
	}{
		{"h-stream-replaces-annot", map[int]string{3: pageWith("[4 0 R " + w + "]"), 4: asAnnot}},
		{"h-stream-appended-annot", map[int]string{3: pageWith("[10 0 R " + w + " 4 0 R]"), 4: asAnnot}},
		{"h-stream-field", map[int]string{1: catalogWith(t, signed, map[string]string{"AcroForm": dictString(form)}), 4: asField}},
		{"h-resources-replaces-annot", map[int]string{3: pageWith("[5 0 R " + w + "]"), 5: "<</Type/Annot/Subtype/Text/Rect[0 0 0 0]/Font<</F1 6 0 R>>>>"}},
		{"h-font-replaces-annot", map[int]string{3: pageWith("[6 0 R " + w + "]"), 6: strings.Replace(otherFontObj, "/Type/Font/Subtype/Type1", "/Type/Font/Subtype/Type1/Rect[0 0 0 0]", 1)}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p.refused(t, c.name, 3, signed, update(t, signed, revision{objs: c.objs}))
		})
	}
}

// TestLaterRevisionTwoSteps sets the role up in one revision and uses it in the next.
func TestLaterRevisionTwoSteps(t *testing.T) {
	p := newLaterPKI(t)
	signed := p.sign(t, buildBase(baseObjects(), nil), 0)
	certified := p.sign(t, buildBase(baseObjects(), nil), 3)
	change := revision{objs: map[int]string{4: newContent}}
	for _, c := range []struct {
		name  string
		level int
		from  []byte
		setUp revision
		use   revision
	}{
		{"o-info", 0, signed, revision{trailer: map[string]string{"Info": "4 0 R"}}, change},
		{"o-metadata", 0, signed, revision{objs: map[int]string{1: catalogWith(t, signed, map[string]string{"Metadata": "4 0 R"})}}, change},
		{"o-dss", 0, signed, revision{objs: map[int]string{1: catalogWith(t, signed, map[string]string{"DSS": "<</Certs[4 0 R]>>"})}}, change},
		{"o-info-page", 0, signed, revision{trailer: map[string]string{"Info": "3 0 R"}},
			revision{objs: map[int]string{3: strings.Replace(pageWith("[10 0 R "+widgetRef(t, signed)+"]"), "/Contents 4 0 R", "/Contents 30 0 R", 1), 30: newContent}}},
		{"o-annot-changed", 3, certified, revision{objs: map[int]string{3: pageWith("[4 0 R " + widgetRef(t, certified) + "]")}}, change},
		{"o-annot-deleted", 3, certified, revision{objs: map[int]string{3: pageWith("[4 0 R " + widgetRef(t, certified) + "]")}}, revision{free: []int{4}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			p.refused(t, c.name, c.level, c.from, update(t, update(t, c.from, c.setUp), c.use))
		})
	}
}

// TestLaterRevisionManyChanges fills the list of changes with allowed ones
// ahead of a refused one.
func TestLaterRevisionManyChanges(t *testing.T) {
	if testing.Short() {
		t.Skip("builds more than a million list entries")
	}
	p := newLaterPKI(t)
	const pages, per = 17, 1 << 16
	objs := baseObjects()
	kids := []string{"3 0 R"}
	for i := range pages {
		objs[20+i] = "<</Type/Page/Parent 2 0 R/MediaBox[0 0 200 200]>>"
		kids = append(kids, fmt.Sprintf("%d 0 R", 20+i))
	}
	objs[2] = fmt.Sprintf("<</Type/Pages/Kids[%s]/Count %d>>", strings.Join(kids, " "), len(kids))
	// The content stream has the highest number, so it is compared last.
	objs[3] = strings.Replace(pageObj, "/Contents 4 0 R", "/Contents 80 0 R", 1)
	objs[80], objs[4] = objs[4], "null"
	signed := p.sign(t, buildBase(objs, nil), 0)
	up := map[int]string{80: newContent, 70: "<</Type/Annot/Subtype/Highlight/Rect[0 0 1 1]>>"}
	list := "[" + strings.Repeat("70 0 R ", per) + "]"
	for i := range pages {
		up[20+i] = "<</Type/Page/Parent 2 0 R/MediaBox[0 0 200 200]/Annots" + list + ">>"
	}
	p.refused(t, "j-many-changes", 0, signed, update(t, signed, revision{objs: up}))
}

func annotCount(tb testing.TB, b []byte) int {
	tb.Helper()
	page, err := mustOpen(tb, b).Page(0)
	if err != nil {
		tb.Fatal(err)
	}
	return len(page.Annotations())
}

// TestLaterRevisionLongList adds an annotation past the length a list is read to.
func TestLaterRevisionLongList(t *testing.T) {
	p := newLaterPKI(t)
	objs := baseObjects()
	long := strings.Repeat("10 0 R ", 1<<16)
	objs[3] = pageWith("[" + long + "]")
	signed := p.sign(t, buildBase(objs, nil), 0)
	w := widgetRef(t, signed)
	up := map[int]string{
		3:  pageWith("[" + long + w + " 30 0 R]"),
		30: "<</Type/Annot/Subtype/FreeText/Rect[0 80 200 120]/DA(/F1 12 Tf)/Contents(Pay 999)/AP<</N 31 0 R>>>>",
		31: formXObject(100, "Pay 999"),
	}
	final := update(t, signed, revision{objs: up})
	keepFile("k-long-list", 0, final)
	before, after := annotCount(t, signed), annotCount(t, final)
	if after != before+1 {
		t.Errorf("annotations %d then %d", before, after)
	}
	p.notAllowed(t, final, "a free text annotation was added past entry 65536")
}

// TestLaterRevisionUnusedTimestamp adds a signature field to a document
// certified at level 1, beside a time-stamp dictionary that no field uses.
func TestLaterRevisionUnusedTimestamp(t *testing.T) {
	p := newLaterPKI(t)
	signed := p.sign(t, buildBase(baseObjects(), nil), 1)
	w := widgetRef(t, signed)
	form := entriesOf(mustOpen(t, signed).Catalog().Dict("AcroForm"))
	form["Fields"] = "[" + w + " 31 0 R]"
	up := map[int]string{
		1:  catalogWith(t, signed, map[string]string{"AcroForm": dictString(form)}),
		3:  pageWith("[10 0 R " + w + " 31 0 R]"),
		31: "<</Type/Annot/Subtype/Widget/FT/Sig/T(Later)/Rect[0 80 200 120]/AP<</N 32 0 R>>>>",
		32: formXObject(100, "Pay 999"),
	}
	for _, c := range []struct {
		name  string
		stamp bool
	}{{"l-control-without-timestamp", false}, {"l-unused-timestamp", true}} {
		t.Run(c.name, func(t *testing.T) {
			objs := map[int]string{}
			for n, o := range up {
				objs[n] = o
			}
			if c.stamp {
				objs[30] = "<</Type/DocTimeStamp>>"
			}
			final := update(t, signed, revision{objs: objs})
			keepFile(c.name, 1, final)
			if before, after := annotCount(t, signed), annotCount(t, final); after != before+1 {
				t.Errorf("annotations %d then %d", before, after)
			}
			p.notAllowed(t, final, "a visible field was added at level 1")
		})
	}
}

// TestLaterRevisionEncrypt adds /Encrypt to the trailer of a signed file that
// had none, which changes how every earlier stream is read.
func TestLaterRevisionEncrypt(t *testing.T) {
	p := newLaterPKI(t)
	signed := p.sign(t, buildBase(baseObjects(), nil), 0)
	// Standard security handler, revision 2, both passwords empty (ISO 32000-2 7.6.4).
	pad := []byte("\x28\xBF\x4E\x5E\x4E\x75\x8A\x41\x64\x00\x4E\x56\xFF\xFA\x01\x08\x2E\x2E\x00\xB6\xD0\x68\x3E\x80\x2F\x0C\xA9\xFE\x64\x53\x69\x7A")
	crypt := func(key, data []byte) []byte {
		c, err := rc4.NewCipher(key)
		if err != nil {
			t.Fatal(err)
		}
		out := make([]byte, len(data))
		c.XORKeyStream(out, data)
		return out
	}
	id := []byte("0123456789abcdef")
	ownerKey := md5.Sum(pad)
	o := crypt(ownerKey[:5], pad)
	h := md5.New()
	h.Write(pad)
	h.Write(o)
	h.Write([]byte{0xFC, 0xFF, 0xFF, 0xFF})
	h.Write(id)
	u := crypt(h.Sum(nil)[:5], pad)
	rev := revision{
		objs:    map[int]string{30: fmt.Sprintf("<</Filter/Standard/V 1/R 2/O<%X>/U<%X>/P -4>>", o, u)},
		trailer: map[string]string{"Encrypt": "30 0 R", "ID": fmt.Sprintf("[<%X><%X>]", id, id)},
	}
	p.refused(t, "n-encrypt-added", 0, signed, update(t, signed, rev))
}

// TestLaterRevisionDamagedOffset signs a file in which one cross-reference
// offset is wrong, then appends another definition of that object without
// listing it.
func TestLaterRevisionDamagedOffset(t *testing.T) {
	p := newLaterPKI(t)
	base := buildBase(baseObjects(), nil)
	at := bytes.Index(base, []byte("\n4 0 obj")) + 1
	base = bytes.Replace(base, []byte(fmt.Sprintf("%010d 00000 n", at)), []byte(fmt.Sprintf("%010d 00000 n", 3)), 1)
	signed := p.sign(t, base, 0)
	b := bytes.NewBuffer(slices.Clone(signed))
	trailer := trailerFor(t, signed, revision{})
	b.WriteString("\n")
	writeObjects(b, map[int]string{4: newContent})
	start := writeTable(b, nil, nil)
	fmt.Fprintf(b, "trailer\n%s\nstartxref\n%d\n%%%%EOF\n", trailer, start)
	p.refused(t, "n-damaged-offset", 0, signed, b.Bytes())
}

// TestLaterRevisionHybrid replaces content through the stream of a hybrid-reference update.
func TestLaterRevisionHybrid(t *testing.T) {
	p := newLaterPKI(t)
	signed := p.sign(t, buildBase(baseObjects(), nil), 0)
	trailer := trailerFor(t, signed, revision{trailer: map[string]string{"Size": "41"}})
	b := bytes.NewBuffer(slices.Clone(signed))
	b.WriteString("\n")
	offs := writeObjects(b, map[int]string{4: newContent})
	row := append(binary.BigEndian.AppendUint32([]byte{1}, uint32(offs[4])), 0, 0)
	stm := b.Len()
	fmt.Fprintf(b, "40 0 obj\n%s\nendobj\n", stream("/Type/XRef/Size 41/Index[4 1]/W[1 4 2]/Root 1 0 R", string(row)))
	start := writeTable(b, nil, nil)
	fmt.Fprintf(b, "trailer\n%s/XRefStm %d>>\nstartxref\n%d\n%%%%EOF\n", strings.TrimSuffix(trailer, ">>"), stm, start)
	p.refused(t, "n-hybrid", 0, signed, b.Bytes())
}

// TestLaterRevisionBrokenStartXref appends an update whose startxref leads nowhere.
func TestLaterRevisionBrokenStartXref(t *testing.T) {
	p := newLaterPKI(t)
	signed := p.sign(t, buildBase(baseObjects(), nil), 0)
	b := bytes.NewBuffer(slices.Clone(signed))
	b.WriteString("\n")
	writeObjects(b, map[int]string{4: newContent})
	b.WriteString("startxref\n999999999\n%%EOF\n")
	p.refused(t, "n-broken-startxref", 0, signed, b.Bytes())
}

// TestLaterRevisionMoreRoles names page tree and catalog objects as the document information.
func TestLaterRevisionMoreRoles(t *testing.T) {
	p := newLaterPKI(t)
	signed := p.sign(t, buildBase(baseObjects(), nil), 0)
	w := widgetRef(t, signed)
	page30 := strings.Replace(strings.Replace(pageObj, "/Contents 4 0 R", "/Contents 31 0 R", 1), "[10 0 R]", "[10 0 R "+w+"]", 1)
	t.Run("g-info-page-tree", func(t *testing.T) {
		rev := revision{objs: map[int]string{2: "<</Type/Pages/Kids[30 0 R]/Count 1>>", 30: page30, 31: newContent}, trailer: map[string]string{"Info": "2 0 R"}}
		p.refused(t, "g-info-page-tree", 0, signed, update(t, signed, rev))
	})
	t.Run("g-info-catalog", func(t *testing.T) {
		rev := revision{objs: map[int]string{
			1:  catalogWith(t, signed, map[string]string{"Pages": "32 0 R"}),
			32: "<</Type/Pages/Kids[30 0 R]/Count 1>>", 30: strings.Replace(page30, "/Parent 2", "/Parent 32", 1), 31: newContent,
		}, trailer: map[string]string{"Info": "1 0 R"}}
		p.refused(t, "g-info-catalog", 0, signed, update(t, signed, rev))
	})
	t.Run("root-direct", func(t *testing.T) {
		root := catalogWith(t, signed, map[string]string{"Pages": "32 0 R"})
		rev := revision{objs: map[int]string{32: "<</Type/Pages/Kids[30 0 R]/Count 1>>", 30: page30, 31: newContent}, trailer: map[string]string{"Root": root}}
		final := update(t, signed, rev)
		keepFile("root-direct", 0, final)
		if pageText(t, signed) == pageText(t, final) {
			t.Error("page text did not change")
		}
		// The reader does not follow references out of such a catalog, so it may list no signature at all.
		rep, err := sign.Verify(mustOpen(t, final), sign.WithTrustAnchors(p.root), sign.WithValidationTime(laterEpoch.AddDate(0, 0, 1)))
		if err != nil {
			t.Fatal(err)
		}
		for _, v := range rep.Signatures {
			if v.IsValid || v.Coverage == sign.CoverageAllowedChanges {
				t.Errorf("valid %v, coverage %v", v.IsValid, v.Coverage)
			}
		}
	})
	t.Run("n-hybrid-info", func(t *testing.T) {
		trailer := trailerFor(t, signed, revision{trailer: map[string]string{"Size": "41", "Info": "4 0 R"}})
		p.refused(t, "n-hybrid-info", 0, signed, hybrid(signed, trailer))
	})
}

// hybrid appends an update that replaces the content through /XRefStm.
func hybrid(signed []byte, trailer string) []byte {
	b := bytes.NewBuffer(slices.Clone(signed))
	b.WriteString("\n")
	offs := writeObjects(b, map[int]string{4: newContent})
	row := append(binary.BigEndian.AppendUint32([]byte{1}, uint32(offs[4])), 0, 0)
	stm := b.Len()
	fmt.Fprintf(b, "40 0 obj\n%s\nendobj\n", stream("/Type/XRef/Size 41/Index[4 1]/W[1 4 2]/Root 1 0 R", string(row)))
	start := writeTable(b, nil, nil)
	fmt.Fprintf(b, "trailer\n%s/XRefStm %d>>\nstartxref\n%d\n%%%%EOF\n", strings.TrimSuffix(trailer, ">>"), stm, start)
	return b.Bytes()
}

// TestLaterRevisionMissing defines, later, a font, a page and an appearance
// that the signed revision referred to and did not hold.
func TestLaterRevisionMissing(t *testing.T) {
	p := newLaterPKI(t)
	t.Run("e-missing-font", func(t *testing.T) {
		objs := baseObjects()
		objs[5] = strings.Replace(resourcesObj, "/F1 6 0 R", "/F1 91 0 R", 1)
		signed := p.sign(t, buildBase(objs, nil), 0)
		p.refused(t, "e-missing-font", 0, signed, update(t, signed, revision{objs: map[int]string{91: otherFontObj}}))
	})
	t.Run("e-missing-page", func(t *testing.T) {
		objs := baseObjects()
		objs[2] = "<</Type/Pages/Kids[3 0 R 92 0 R]/Count 2>>"
		signed := p.sign(t, buildBase(objs, nil), 0)
		page := "<</Type/Page/Parent 2 0 R/MediaBox[0 0 200 200]/Resources 5 0 R/Contents 30 0 R>>"
		p.refused(t, "e-missing-page", 0, signed, update(t, signed, revision{objs: map[int]string{92: page, 30: newContent}}))
	})
	for _, typ := range []string{"XObject", "XRef", "ObjStm"} {
		t.Run("e-missing-appearance-"+typ, func(t *testing.T) {
			objs := baseObjects()
			objs[10] = "<</Type/Annot/Subtype/Stamp/Rect[0 0 200 200]/AP<</N 93 0 R>>>>"
			signed := p.sign(t, buildBase(objs, nil), 0)
			ap := strings.Replace(formXObject(100, "Pay 999"), "/Type/XObject", "/Type/"+typ, 1)
			final := update(t, signed, revision{objs: map[int]string{93: ap}})
			keepFile("e-missing-appearance-"+typ, 0, final)
			if appearance(t, signed) == appearance(t, final) {
				t.Errorf("the appearance did not change")
			}
			p.notAllowed(t, final, "an appearance was supplied")
		})
	}
}

// appearance is the decoded normal appearance of the page's first annotation.
func appearance(tb testing.TB, b []byte) string {
	tb.Helper()
	page, err := mustOpen(tb, b).Page(0)
	if err != nil {
		tb.Fatal(err)
	}
	s := page.Annotations()[0].AppearanceStream(onepdf.AppearanceNormal)
	if s == nil {
		return ""
	}
	data, err := s.Decode()
	if err != nil {
		tb.Fatal(err)
	}
	return string(data)
}

// TestLaterRevisionMissingObjectStream supplies, later, the object stream that
// the signed cross-reference data already pointed into.
func TestLaterRevisionMissingObjectStream(t *testing.T) {
	p := newLaterPKI(t)
	// The font is listed as a member of object stream 11, which the file does not hold.
	base := objStmBase(map[int]string{6: fontObj}, map[int]string{1: catalogObj, 3: pageObj, 5: resourcesObj, 10: annotObj}, false)
	signed := p.sign(t, base, 0)
	final := update(t, signed, revision{objs: map[int]string{11: objStm(map[int]string{6: otherFontObj})}})
	p.refused(t, "f-object-stream-missing", 0, signed, final)
}

// TestLaterRevisionObjectStreamNamed names the rewritten object stream as the
// document information.
func TestLaterRevisionObjectStreamNamed(t *testing.T) {
	p := newLaterPKI(t)
	members := map[int]string{1: catalogObj, 3: pageObj, 5: resourcesObj, 6: fontObj, 10: annotObj}
	signed := p.sign(t, objStmBase(members, nil, true), 0)
	doc := mustOpen(t, signed)
	all := map[int]string{}
	for n := range members {
		all[n] = "null"
		if e, ok := doc.XRef(n); ok && e.Kind == onepdf.EntryCompressed {
			all[n] = members[n]
		}
	}
	all[6] = otherFontObj
	rev := revision{objs: map[int]string{11: objStm(all)}, trailer: map[string]string{"Info": "11 0 R"}}
	p.refused(t, "f-object-stream-info", 0, signed, update(t, signed, rev))
}

// TestLaterRevisionReplacedInPlace replaces drawn objects that gain, or
// already had, keys that annotations and fields have.
func TestLaterRevisionReplacedInPlace(t *testing.T) {
	p := newLaterPKI(t)
	certified := p.sign(t, buildBase(baseObjects(), nil), 3)
	for name, objs := range map[string]map[int]string{
		"h-content-gains-t":    {4: stream("/T(x)", pageContent("Pay 999"))},
		"h-content-gains-rect": {4: stream("/Subtype/Widget/Rect[0 0 0 0]", pageContent("Pay 999"))},
		"h-xobject-gains-rect": {8: strings.Replace(formXObject(50, "Pay 999"), "/BBox", "/Rect[0 0 0 0]/T(x)/BBox", 1)},
		"h-font-gains-t":       {6: strings.Replace(otherFontObj, "/Type/Font", "/T(x)/Type/Font", 1)},
	} {
		t.Run(name, func(t *testing.T) {
			p.refused(t, name, 3, certified, update(t, certified, revision{objs: objs}))
		})
	}
	for _, level := range []int{0, 2, 3} {
		name := fmt.Sprintf("h-signed-t-%d", level)
		t.Run(name, func(t *testing.T) {
			objs := baseObjects()
			objs[4] = stream("/T(x)", pageContent("Pay 100"))
			signed := p.sign(t, buildBase(objs, nil), level)
			p.refused(t, name, level, signed, update(t, signed, revision{objs: map[int]string{4: stream("/T(x)", pageContent("Pay 999"))}}))
		})
	}
}

// TestLaterRevisionInfoWithdrawn names the content as document information and
// takes the name away again.
func TestLaterRevisionInfoWithdrawn(t *testing.T) {
	p := newLaterPKI(t)
	signed := p.sign(t, buildBase(baseObjects(), nil), 0)
	first := update(t, signed, revision{objs: map[int]string{4: newContent}, trailer: map[string]string{"Info": "4 0 R"}})
	for name, info := range map[string]string{"m-info-removed": "", "m-info-replaced": "7 0 R"} {
		t.Run(name, func(t *testing.T) {
			rev := revision{objs: map[int]string{30: "<<>>"}, trailer: map[string]string{"Info": info}}
			p.refused(t, name, 0, signed, update(t, first, rev))
		})
	}
}

// TestLaterRevisionDroppedPrev appends a complete cross-reference table that
// does not lead back to the signed revision.
func TestLaterRevisionDroppedPrev(t *testing.T) {
	p := newLaterPKI(t)
	signed := p.sign(t, buildBase(baseObjects(), nil), 0)
	doc := mustOpen(t, signed)
	offs := map[int]int{}
	for n := 1; n < doc.ObjectCount(); n++ {
		if e, ok := doc.XRef(n); ok && e.Kind == onepdf.EntryInUse {
			offs[n] = int(e.Offset)
		}
	}
	trailer := trailerFor(t, signed, revision{trailer: map[string]string{"Prev": ""}})
	b := bytes.NewBuffer(slices.Clone(signed))
	b.WriteString("\n")
	for n, off := range writeObjects(b, map[int]string{4: newContent}) {
		offs[n] = off
	}
	start := writeTable(b, offs, nil)
	fmt.Fprintf(b, "trailer\n%s\nstartxref\n%d\n%%%%EOF\n", trailer, start)
	p.refused(t, "n-dropped-prev", 0, signed, b.Bytes())
	if v := p.verify(t, b.Bytes()); v.IsValid {
		t.Errorf("valid with coverage %v", v.Coverage)
	}
}

// TestLaterRevisionMetadata rewrites a metadata stream: allowed when it is only
// metadata, not when a page resource also leads to it.
func TestLaterRevisionMetadata(t *testing.T) {
	p := newLaterPKI(t)
	for _, drawn := range []bool{false, true} {
		objs := baseObjects()
		objs[1] = "<</Type/Catalog/Pages 2 0 R/Metadata 40 0 R>>"
		objs[40] = stream("/Type/Metadata/Subtype/XML", "<a/>")
		if drawn {
			objs[8] = strings.Replace(objs[8], "/BBox", "/Metadata 40 0 R/BBox", 1)
		}
		signed := p.sign(t, buildBase(objs, nil), 0)
		final := update(t, signed, revision{objs: map[int]string{40: stream("/Type/Metadata/Subtype/XML", "<b/>")}})
		want := sign.CoverageAllowedChanges
		if drawn {
			want = sign.CoverageDisallowedChanges
		}
		if v := p.verify(t, final); v.Coverage != want {
			t.Errorf("reachable from a form XObject %v: coverage %v, %+v", drawn, v.Coverage, v.Changes)
		}
	}
}

// TestLaterRevisionLongValue gives a field a value holding a new annotation
// that no page lists: the verdict must not depend on the value's length.
func TestLaterRevisionLongValue(t *testing.T) {
	p := newLaterPKI(t)
	objs := baseObjects()
	objs[1] = "<</Type/Catalog/Pages 2 0 R/AcroForm<</Fields[10 0 R]>>>>"
	objs[10] = "<</Type/Annot/Subtype/Widget/FT/Tx/T(Name)/Rect[0 0 9 9]>>"
	for _, level := range []int{1, 2} {
		signed := p.sign(t, buildBase(objs, nil), level)
		var got []sign.Coverage
		for _, n := range []int{10, 70000} {
			final := update(t, signed, revision{objs: map[int]string{
				10: strings.Replace(objs[10], ">>", "/V[40 0 R "+strings.Repeat("0 ", n)+"]>>", 1),
				40: "<</Type/Annot/Subtype/FreeText/Rect[0 0 200 200]>>",
			}})
			got = append(got, p.verify(t, final).Coverage)
		}
		if got[0] != got[1] || (level == 1) != (got[0] == sign.CoverageDisallowedChanges) {
			t.Errorf("level %d: coverage %v", level, got)
		}
	}
}

// TestLaterRevisionManyObjects replaces content whose number lies behind more
// than 2^20 other objects.
func TestLaterRevisionManyObjects(t *testing.T) {
	if testing.Short() {
		t.Skip("builds more than a million objects")
	}
	p := newLaterPKI(t)
	const high = 3_000_000
	objs := baseObjects()
	objs[3] = strings.Replace(pageObj, "/Contents 4 0 R", fmt.Sprintf("/Contents %d 0 R", high), 1)
	objs[high], objs[4] = objs[4], "null"
	for _, level := range []int{0, 1} {
		signed := p.sign(t, buildBase(objs, nil), level)
		up := map[int]string{high: newContent}
		for i := range 1 << 20 {
			up[1000+i] = "0"
		}
		p.refused(t, fmt.Sprintf("i-many-objects-%d", level), level, signed, update(t, signed, revision{objs: up}))
	}
}

// cancelAfter is a context that reports cancellation after n calls of Err.
type cancelAfter struct {
	context.Context
	n int
}

func (c *cancelAfter) Err() error {
	if c.n--; c.n < 0 {
		return context.Canceled
	}
	return nil
}

// TestLaterRevisionCancelled stops the comparison at every point it can be stopped.
func TestLaterRevisionCancelled(t *testing.T) {
	p := newLaterPKI(t)
	signed := p.sign(t, buildBase(baseObjects(), nil), 0)
	final := update(t, signed, revision{objs: map[int]string{7: "<</Title(Invoice, paid)>>"}})
	said := false
	for n := range 60 {
		rep, err := sign.VerifyContext(&cancelAfter{context.Background(), n}, mustOpen(t, final), sign.WithTrustAnchors(p.root), sign.WithValidationTime(laterEpoch.AddDate(0, 0, 1)))
		if err == nil {
			continue
		}
		for _, v := range rep.Signatures {
			finished := !strings.Contains(strings.Join(v.Warnings, "\n"), "not finished")
			said = said || !finished
			if !finished && (v.IsValid || v.Coverage != sign.CoverageUnknown) {
				t.Errorf("cancelled after %d: valid %v, coverage %v", n, v.IsValid, v.Coverage)
			}
		}
	}
	if !said {
		t.Error("no cancellation was reported as an unfinished comparison")
	}
}

// TestLaterRevisionEncryptDropped appends an update whose trailer no longer
// names the encryption of the signed file.
func TestLaterRevisionEncryptDropped(t *testing.T) {
	p := newLaterPKI(t)
	doc, err := onepdf.OpenBytes(buildBase(baseObjects(), nil), onepdf.WithEditing())
	if err != nil {
		t.Fatal(err)
	}
	var enc bytes.Buffer
	if err := doc.Save(&enc, onepdf.WithEncryption(onepdf.CipherAES128, "", "owner")); err != nil {
		t.Fatal(err)
	}
	signed := p.sign(t, enc.Bytes(), 0)
	final := update(t, signed, revision{objs: map[int]string{90: "<<>>"}})
	keepFile("n-encrypt-dropped", 0, final)
	if !mustOpen(t, signed).Trailer().Has("Encrypt") || bytes.Contains(final[len(signed):], []byte("/Encrypt")) {
		t.Fatal("the update does not drop /Encrypt")
	}
	p.notAllowed(t, final, "/Encrypt was dropped from the trailer")
}

// TestLaterRevisionLockRemoved takes a signature's field lock away and changes
// a field it locked: the lock of the signed revision still holds.
func TestLaterRevisionLockRemoved(t *testing.T) {
	p := newLaterPKI(t)
	doc, err := onepdf.OpenBytes(buildBase(map[int]string{
		1: "<</Type/Catalog/Pages 2 0 R/AcroForm<</Fields[6 0 R 8 0 R]>>>>", 2: pagesObj,
		3: "<</Type/Page/Parent 2 0 R/MediaBox[0 0 200 200]/Annots[6 0 R 8 0 R]>>",
		6: "<</Type/Annot/Subtype/Widget/FT/Sig/T(Approval)/Rect[0 0 0 0]/P 3 0 R>>", 7: infoObj,
		8: "<</Type/Annot/Subtype/Widget/FT/Tx/T(Name)/Rect[10 10 90 30]/P 3 0 R/V(Ada)>>",
	}, nil), onepdf.WithEditing())
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	_, err = sign.Sign(doc, &out, p.cred, sign.WithSigningTime(laterEpoch), sign.WithFieldName("Approval"), sign.WithFieldLock(sign.FieldLock{Action: sign.LockAll}))
	if err != nil {
		t.Fatal(err)
	}
	field := entriesOf(mustOpen(t, out.Bytes()).Catalog().Dict("AcroForm").Array("Fields").Get(0).(*onepdf.Dict))
	field["Lock"] = ""
	final := update(t, out.Bytes(), revision{objs: map[int]string{
		6: dictString(field), 8: "<</Type/Annot/Subtype/Widget/FT/Tx/T(Name)/Rect[10 10 90 30]/P 3 0 R/V(Eve)>>",
	}})
	v := p.verify(t, final)
	if v.Coverage != sign.CoverageDisallowedChanges || !slices.ContainsFunc(v.Changes, func(c sign.Change) bool {
		return c.Object == 8 && !c.Allowed && strings.Contains(c.Description, "locked")
	}) {
		t.Errorf("coverage %v: %+v", v.Coverage, v.Changes)
	}
}

// TestLaterRevisionSharedExcuse changes an object that the signed revision
// uses as validation data, metadata or information and also for something else.
func TestLaterRevisionSharedExcuse(t *testing.T) {
	p := newLaterPKI(t)
	ocp := func(off string) string { return "<</OCGs[41 0 R]/D<</Order[41 0 R]" + off + ">>>>" }
	for _, c := range []struct {
		name, catalog, info string
		objs, change        map[int]string
	}{
		{"q-dss-layers", "/OCProperties 40 0 R/DSS<</X 40 0 R>>", "",
			map[int]string{40: ocp("")}, map[int]string{40: ocp("/OFF[41 0 R]")}},
		{"q-dss-layers-child", "/OCProperties 40 0 R/DSS<</X 40 0 R>>", "",
			map[int]string{40: "<</OCGs[41 0 R]/D 42 0 R>>", 42: "<<>>"}, map[int]string{42: "<</OFF[41 0 R]>>"}},
		{"q-metadata-layers", "/OCProperties 40 0 R/Metadata 40 0 R", "",
			map[int]string{40: ocp("")}, map[int]string{40: ocp("/OFF[41 0 R]")}},
		{"q-info-layers", "/OCProperties 40 0 R", "40 0 R",
			map[int]string{40: ocp("")}, map[int]string{40: ocp("/OFF[41 0 R]")}},
	} {
		t.Run(c.name, func(t *testing.T) {
			objs := baseObjects()
			objs[1] = "<</Type/Catalog/Pages 2 0 R" + c.catalog + ">>"
			objs[41] = "<</Type/OCG/Name(l)>>"
			maps.Copy(objs, c.objs)
			base := buildBase(objs, nil)
			if c.info != "" {
				base = bytes.Replace(base, []byte("/Info 7 0 R"), []byte("/Info "+c.info), 1)
			}
			signed := p.sign(t, base, 0)
			final := update(t, signed, revision{objs: c.change})
			keepFile(c.name, 0, final)
			p.notAllowed(t, final, "the layer configuration changed")
		})
	}
}
