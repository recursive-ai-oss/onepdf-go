package sign_test

// What comparing later revisions costs: asserted by the work charged, the bytes
// decoded and the memory held, never by time.

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"fmt"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/sign"
)

func (p *laterPKI) options() []sign.VerifyOption {
	return []sign.VerifyOption{sign.WithTrustAnchors(p.root), sign.WithValidationTime(laterEpoch.AddDate(0, 0, 1))}
}

// TestLaterRevisionMalformed appends updates that end inside a dictionary or an array.
func TestLaterRevisionMalformed(t *testing.T) {
	p := newLaterPKI(t)
	signed := p.sign(t, buildBase(baseObjects(), nil), 0)
	for _, body := range []string{"<</A<<", "<</A/B/C<</D 1", "<</A<</B[", "[<</A 1", "<</A 1/B[[<<"} {
		if v := p.verify(t, update(t, signed, revision{objs: map[int]string{20: body}})); v.IsValid || v.Coverage != sign.CoverageUnknown {
			t.Errorf("object %q: %v, valid %v", body, v.Coverage, v.IsValid)
		}
	}
	file := update(t, signed, revision{objs: map[int]string{7: infoObj}})
	i := bytes.LastIndex(file, []byte("trailer\n<<")) + len("trailer\n<<")
	for _, extra := range []string{"/X <</A<<", "/X[<</A["} {
		bad := slices.Concat(file[:i], []byte(extra), file[i:])
		doc := mustOpen(t, bad)
		rep, err := sign.Verify(doc, p.options()...)
		if err != nil {
			t.Fatal(err)
		}
		for _, v := range rep.Signatures {
			if v.IsValid {
				t.Errorf("trailer %q: %v, valid", extra, v.Coverage)
			}
		}
	}
}

// relisted signs a file that holds a large string in an object stream and
// appends updates that each do nothing but list that member again.
func (p *laterPKI) relisted(t *testing.T, size, updates int) []byte {
	members := map[int]string{1: catalogObj, 3: pageObj, 5: resourcesObj, 6: fontObj, 9: "(" + strings.Repeat("a", size) + ")", 10: annotObj}
	var head, body strings.Builder
	for _, n := range sortedKeys(members) {
		fmt.Fprintf(&head, "%d %d ", n, body.Len())
		body.WriteString(members[n] + "\n")
	}
	var z bytes.Buffer
	w := zlib.NewWriter(&z)
	w.Write([]byte(head.String() + body.String()))
	w.Close()
	file := streamedBase(members, stream(fmt.Sprintf("/Type/ObjStm/N %d/First %d/Filter/FlateDecode", len(members), head.Len()), z.String()))
	file = p.sign(t, file, 0)
	index := slices.Index(sortedKeys(members), 9)
	for i := range updates {
		num := 100 + i
		prev := lastStartXref(t, file)
		b := bytes.NewBuffer(slices.Clone(file))
		b.WriteString("\n")
		at := b.Len()
		rows := []byte{2, 0, 0, 0, 11, 0, byte(index), 1}
		rows = binary.BigEndian.AppendUint32(rows, uint32(at))
		rows = append(rows, 0, 0)
		fmt.Fprintf(b, "%d 0 obj\n%s\nendobj\nstartxref\n%d\n%%%%EOF\n", num,
			stream(fmt.Sprintf("/Type/XRef/Size %d/W[1 4 2]/Index[9 1 %d 1]/Root 1 0 R/Info 7 0 R/Prev %d", num+1, num, prev), string(rows)), at)
		file = b.Bytes()
	}
	return file
}

func heap() int64 {
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return int64(m.HeapAlloc)
}

// A stream is decoded once however many revisions read it, and one copy is held.
func TestLaterRevisionDecodedOnce(t *testing.T) {
	p := newLaterPKI(t)
	const size = 4 << 20
	for _, updates := range []int{4, 32} {
		file := p.relisted(t, size, updates)
		doc := mustOpen(t, file)
		before := heap()
		m := sign.VerifyMeasured(doc, 0, p.options()...)
		held := heap() - before
		if v := m.Signatures[0]; v.Coverage != sign.CoverageAllowedChanges {
			t.Fatalf("%d updates: %v %v", updates, v.Coverage, v.Warnings)
		}
		if m.Decoded < size || m.Decoded > 2*size {
			t.Errorf("%d updates decoded %d bytes of a %d byte stream", updates, m.Decoded, size)
		}
		if held > 4*size {
			t.Errorf("%d updates hold %d bytes", updates, held)
		}
		runtime.KeepAlive(m)
	}
}

// Pages that share their annotation list cost no more for each annotation.
func TestLaterRevisionSharedList(t *testing.T) {
	p := newLaterPKI(t)
	const pages, annots = 200, 2000
	objs := baseObjects()
	var kids []string
	for i := range pages {
		objs[1000+i] = "<</Type/Page/Parent 2 0 R/MediaBox[0 0 200 200]/Annots 500 0 R>>"
		kids = append(kids, fmt.Sprintf("%d 0 R", 1000+i))
	}
	objs[2] = fmt.Sprintf("<</Type/Pages/Kids[3 0 R %s]/Count %d>>", strings.Join(kids, " "), pages+1)
	objs[500] = "[" + strings.Repeat("10 0 R ", annots) + "]"
	file := update(t, p.sign(t, buildBase(objs, nil), 0), revision{objs: map[int]string{7: "<</Title(x)>>"}})
	m := sign.VerifyMeasured(mustOpen(t, file), 0, p.options()...)
	if v := m.Signatures[0]; v.Coverage != sign.CoverageAllowedChanges {
		t.Fatalf("%v %v", v.Coverage, v.Warnings)
	}
	if m.Spent > pages*annots/4 {
		t.Errorf("%d pages of %d annotations took %d steps", pages, annots, m.Spent)
	}
}

// sameValueFields adds n signature fields that hold the first signature's value.
func (p *laterPKI) sameValueFields(t *testing.T, n int) []byte {
	objs := baseObjects()
	for i := range 300 {
		objs[1000+i] = "<</A 1>>"
	}
	var refs []string
	for i := range 300 {
		refs = append(refs, fmt.Sprintf("%d 0 R", 1000+i))
	}
	objs[1] = "<</Type/Catalog/Pages 2 0 R/PieceInfo[" + strings.Join(refs, " ") + "]>>"
	signed := p.sign(t, buildBase(objs, nil), 0)
	doc := mustOpen(t, signed)
	form := entriesOf(doc.Catalog().Dict("AcroForm"))
	field := doc.Resolve(doc.Catalog().Dict("AcroForm").Array("Fields").Raw(0)).(*onepdf.Dict)
	up := map[int]string{}
	var more []string
	for i := range n {
		up[3000+i] = fmt.Sprintf("<</FT/Sig/T(x%d)/V %s>>", i, pdfValue(field.Raw("V")))
		more = append(more, fmt.Sprintf("%d 0 R", 3000+i))
	}
	form["Fields"] = strings.TrimSuffix(form["Fields"], "]") + " " + strings.Join(more, " ") + "]"
	up[1] = catalogWith(t, signed, map[string]string{"AcroForm": dictString(form)})
	return update(t, signed, revision{objs: up})
}

// Signatures that cover the same bytes share one comparison.
func TestLaterRevisionComparedOnce(t *testing.T) {
	p := newLaterPKI(t)
	one := sign.VerifyMeasured(mustOpen(t, p.sameValueFields(t, 1)), 0, p.options()...)
	many := sign.VerifyMeasured(mustOpen(t, p.sameValueFields(t, 40)), 0, p.options()...)
	if len(one.Signatures) != 2 || len(many.Signatures) != 41 {
		t.Fatalf("%d and %d signatures", len(one.Signatures), len(many.Signatures))
	}
	// Each signature pays for checking itself, which is taken off as the cost of
	// a report that leaves later changes alone.
	checks := func(n int) int {
		doc := mustOpen(t, p.sameValueFields(t, n))
		return sign.VerifyMeasured(doc, 0, append(p.options(), sign.WithChangeAnalysis(false))...).Spent
	}
	// Every report holds its own copy of the lists, at 64 steps an entry.
	listed := func(m *sign.Measured) (steps int) {
		for _, v := range m.Signatures {
			steps += 64 * (len(v.Changes) + len(v.Warnings))
		}
		return steps
	}
	if a, b := one.Spent-listed(one)-checks(1), many.Spent-listed(many)-checks(40); b > 3*a {
		t.Errorf("besides the lists and the checks, 2 signatures took %d steps and 41 took %d", a, b)
	}
	for _, v := range many.Signatures {
		if v.Coverage != one.Signatures[0].Coverage || !reflect.DeepEqual(v.Changes, many.Signatures[0].Changes) {
			t.Errorf("%v %v, want %v", v.Coverage, v.Changes, one.Signatures[0].Coverage)
		}
	}
}

// several signs three times, each in an update of its own, and changes the
// information dictionary in between.
func (p *laterPKI) several(t *testing.T) []byte {
	file := p.sign(t, buildBase(baseObjects(), nil), 0)
	for i := range 2 {
		file = update(t, file, revision{objs: map[int]string{7: fmt.Sprintf("<</Title(%d)>>", i)}})
		file = p.sign(t, file, 0)
	}
	return update(t, file, revision{objs: map[int]string{4: stream("", pageContent("Pay 900"))}})
}

// What a report says of a signature is what checking it alone says.
func TestLaterRevisionReportAsAlone(t *testing.T) {
	p := newLaterPKI(t)
	for name, file := range map[string][]byte{"several": p.several(t), "one value": p.sameValueFields(t, 3)} {
		doc := mustOpen(t, file)
		rep, err := sign.Verify(doc, p.options()...)
		if err != nil {
			t.Fatal(err)
		}
		for i, s := range sign.Signatures(mustOpen(t, file)) {
			alone, err := s.Verify(p.options()...)
			if err != nil {
				t.Fatal(err)
			}
			got := rep.Signatures[i]
			if got.Coverage != alone.Coverage || got.IsValid != alone.IsValid || got.DocMDP != alone.DocMDP ||
				!reflect.DeepEqual(got.Changes, alone.Changes) || !reflect.DeepEqual(got.Warnings, alone.Warnings) {
				t.Errorf("%s %d: in the report %v %v %v, alone %v %v %v", name, i, got.Coverage, got.Changes, got.Warnings, alone.Coverage, alone.Changes, alone.Warnings)
			}
		}
	}
}

// The budget is the report's: what is left over from it is all a later
// signature has, and reaching it never allows anything.
func TestLaterRevisionReportBudget(t *testing.T) {
	p := newLaterPKI(t)
	file := p.sign(t, p.sign(t, buildBase(baseObjects(), nil), 0), 0)
	for i := range 3 {
		file = update(t, file, revision{objs: map[int]string{7: fmt.Sprintf("<</Title(%d)>>", i)}})
	}
	full := sign.VerifyMeasured(mustOpen(t, file), 0, p.options()...)
	if len(full.Signatures) != 2 || !full.Signatures[0].IsValid || !full.Signatures[1].IsValid {
		t.Fatalf("%d signatures, not both valid", len(full.Signatures))
	}
	// One step short: what the first signature pays for both, such as the
	// search of the whole file, is not the second's to spend again.
	short := sign.VerifyMeasured(mustOpen(t, file), full.Spent-1, p.options()...)
	if !short.Signatures[0].IsValid {
		t.Errorf("the first signature: %v %v", short.Signatures[0].Coverage, short.Signatures[0].Warnings)
	}
	if v := short.Signatures[1]; v.IsValid || v.Coverage != sign.CoverageUnknown {
		t.Errorf("the second signature: %v, valid %v", v.Coverage, v.IsValid)
	}
}

// One document may be verified by several goroutines at once.
func TestLaterRevisionConcurrent(t *testing.T) {
	p := newLaterPKI(t)
	for _, file := range [][]byte{p.several(t), p.relisted(t, 1<<16, 3)} {
		doc := mustOpen(t, file)
		want, err := sign.Verify(mustOpen(t, file), p.options()...)
		if err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		for range 8 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				rep, err := sign.Verify(doc, p.options()...)
				if err != nil || len(rep.Signatures) != len(want.Signatures) {
					t.Error(err)
					return
				}
				for i, v := range rep.Signatures {
					if v.Coverage != want.Signatures[i].Coverage || v.IsValid != want.Signatures[i].IsValid {
						t.Errorf("signature %d: %v, want %v", i, v.Coverage, want.Signatures[i].Coverage)
					}
				}
			}()
		}
		wg.Wait()
	}
}

// streamedBase is a file whose members are in object stream 11, with a
// cross-reference stream.
func streamedBase(members map[int]string, objectStream string) []byte {
	var b bytes.Buffer
	b.WriteString("%PDF-1.7\n")
	offs := writeObjects(&b, map[int]string{2: pagesObj, 4: stream("", pageContent("Pay 100")), 7: infoObj, 8: formXObject(50, "Ref 7")})
	offs[11] = b.Len()
	fmt.Fprintf(&b, "11 0 obj\n%s\nendobj\n", objectStream)
	const size = 13
	offs[12] = b.Len()
	var rows []byte
	for n := range size {
		var typ byte
		var a uint32
		var c uint16
		if off, ok := offs[n]; ok {
			typ, a = 1, uint32(off)
		} else if i := slices.Index(sortedKeys(members), n); i >= 0 {
			typ, a, c = 2, 11, uint16(i)
		}
		rows = binary.BigEndian.AppendUint32(append(rows, typ), a)
		rows = binary.BigEndian.AppendUint16(rows, c)
	}
	fmt.Fprintf(&b, "12 0 obj\n%s\nendobj\nstartxref\n%d\n%%%%EOF\n",
		stream(fmt.Sprintf("/Type/XRef/Size %d/W[1 4 2]/Root 1 0 R/Info 7 0 R", size), string(rows)), offs[12])
	return b.Bytes()
}

// TestLaterRevisionStreamDictionaryReference: an object that only the dictionary
// of a signed object stream refers to is a signed object too.
func TestLaterRevisionStreamDictionaryReference(t *testing.T) {
	p := newLaterPKI(t)
	members := map[int]string{1: catalogObj, 3: pageObj, 5: "<</Font<</F1 6 0 R>>>>", 6: fontObj, 10: annotObj}
	var head, body strings.Builder
	for _, n := range sortedKeys(members) {
		fmt.Fprintf(&head, "%d %d ", n, body.Len())
		body.WriteString(members[n] + "\n")
	}
	dict := fmt.Sprintf("/Type/ObjStm/N %d/First %d/Extra 8 0 R", len(members), head.Len())
	signed := p.sign(t, streamedBase(members, stream(dict, head.String()+body.String())), 0)
	final := update(t, signed, revision{objs: map[int]string{8: formXObject(50, "Ref 9")}})
	if v := p.verify(t, final); v.IsValid {
		t.Errorf("coverage %v, valid; changes %+v", v.Coverage, v.Changes)
	}
}
