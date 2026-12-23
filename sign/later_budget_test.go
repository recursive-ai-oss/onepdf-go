package sign_test

// The budget of work: charged for what is read however it is reached, and
// never ending in a result a caller could accept.

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/sign"
)

// smallCache opens a file so that each of its larger objects is over the bound
// of what a revision's cache holds.
func smallCache(t *testing.T, file []byte) *onepdf.Document {
	t.Helper()
	doc, err := onepdf.OpenBytes(file, onepdf.WithObjectCacheBytes(1<<10))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

// listedLarge signs a file with large annotations and appends an update that
// lists each of them again and again, in turn.
func (p *laterPKI) listedLarge(t *testing.T, objects, elements, times int) []byte {
	objs := baseObjects()
	var list []string
	for i := range objects {
		objs[20+i] = "<</Type/Annot/Subtype/Link/Rect[0 0 0 0]/Border[0 0 0]/Big[" + strings.Repeat("0 ", elements) + "]>>"
	}
	for i := range objects * times {
		list = append(list, fmt.Sprintf("%d 0 R", 20+i%objects))
	}
	signed := p.sign(t, buildBase(objs, nil), 0)
	page := strings.Replace(pageWith("[10 0 R "+widgetRef(t, signed)+" "+strings.Join(list, " ")+"]"), "\n", " ", -1)
	return update(t, signed, revision{objs: map[int]string{3: page}})
}

func TestBudgetLargeObjects(t *testing.T) {
	p := newLaterPKI(t)
	const elements, times = 5000, 40
	// One object is read once for each revision, not once for each listing.
	once := sign.VerifyMeasured(smallCache(t, p.listedLarge(t, 1, elements, 1)), 0, p.options()...)
	one := sign.VerifyMeasured(smallCache(t, p.listedLarge(t, 1, elements, times)), 0, p.options()...)
	if limit := once.Parsed + elements; one.Parsed > limit {
		t.Errorf("%d bytes parsed for %d listings, want at most %d", one.Parsed, times, limit)
	}
	// Two in turn push each other out, and each reading is paid for.
	two := sign.VerifyMeasured(smallCache(t, p.listedLarge(t, 2, elements, times)), 0, p.options()...)
	if two.Parsed < times*2*elements {
		t.Fatalf("%d bytes parsed: the objects were not read in turn", two.Parsed)
	}
	if least := int(two.Parsed/2 + two.Parsed>>6); two.Spent < least {
		t.Errorf("%d steps for %d bytes of numbers, want at least %d", two.Spent, two.Parsed, least)
	}
}

// The header of a large object stream is not read again for every member.
func TestBudgetLargeObjectStream(t *testing.T) {
	p := newLaterPKI(t)
	const n = 2000
	members := map[int]string{3: pageObj, 5: resourcesObj, 6: fontObj, 10: annotObj, 20: "(" + strings.Repeat("a", 1<<16) + ")"}
	var refs []string
	for i := range n {
		members[100+i] = "<<>>"
		refs = append(refs, fmt.Sprintf("%d 0 R", 100+i))
	}
	members[1] = "<</Type/Catalog/Pages 2 0 R/PieceInfo[20 0 R " + strings.Join(refs, " ") + "]>>"
	var head, body strings.Builder
	for _, k := range sortedKeys(members) {
		fmt.Fprintf(&head, "%d %d ", k, body.Len())
		body.WriteString(members[k] + "\n")
	}
	signed := p.sign(t, streamedMembers(members, stream(fmt.Sprintf("/Type/ObjStm/N %d/First %d", len(members), head.Len()), head.String()+body.String())), 0)
	m := sign.VerifyMeasured(smallCache(t, update(t, signed, revision{objs: map[int]string{7: infoObj}})), 0, p.options()...)
	if m.Spent < n || m.Spent > 200*n {
		t.Errorf("%d steps for %d members", m.Spent, n)
	}
}

// What is decoded, hashed and passed over is paid for, long tokens and all.
func TestBudgetBytes(t *testing.T) {
	p := newLaterPKI(t)
	const size = 1 << 20
	file := p.relisted(t, size, 4)
	m := sign.VerifyMeasured(mustOpen(t, file), 0, p.options()...)
	if least := int(m.Decoded>>6 + m.Parsed>>6 + int64(len(file))>>8); m.Decoded < size || m.Spent < least {
		t.Errorf("%d steps, %d bytes decoded, %d parsed; want at least %d steps", m.Spent, m.Decoded, m.Parsed, least)
	}
}

// counted is a context that reports itself cancelled after a number of looks.
type counted struct {
	context.Context
	left, after atomic.Int64
}

func (c *counted) Err() error {
	if c.left.Add(-1) >= 0 {
		return nil
	}
	c.after.Add(1)
	return context.Canceled
}

func TestBudgetCancelled(t *testing.T) {
	p := newLaterPKI(t)
	file := p.listedLarge(t, 2, 5000, 40)
	for _, looks := range []int64{5, 20, 60} {
		ctx := &counted{Context: context.Background()}
		ctx.left.Store(looks)
		rep, err := sign.VerifyContext(ctx, smallCache(t, file), p.options()...)
		if err == nil {
			t.Fatalf("after %d looks: not cancelled", looks)
		}
		for _, v := range rep.Signatures {
			if v.IsValid || v.Coverage != sign.CoverageUnknown {
				t.Errorf("after %d looks: coverage %v, valid %v", looks, v.Coverage, v.IsValid)
			}
		}
		// Nothing goes on to load after the load it was in.
		if n := ctx.after.Load(); n > 20 {
			t.Errorf("after %d looks: asked %d more times", looks, n)
		}
	}
}

// However far the budget gets, running out is unknown, never unchecked content
// that a caller may accept, and nothing half made is kept.
func TestBudgetRunsOut(t *testing.T) {
	p := newLaterPKI(t)
	signed := p.sign(t, buildBase(baseObjects(), nil), 0)
	file := update(t, signed, appended(t, signed, false, map[int]string{added: markup("Highlight", "/C[1 1 0]"+line(96, 16))}))
	opts := append(p.options(), sign.WithUncheckedContentAllowed())
	full := sign.VerifyMeasured(mustOpen(t, file), 0, opts...)
	all, _, _, whole := full.Kept()
	for budget := 1; budget < full.Spent; budget += 1 + full.Spent/400 {
		m := sign.VerifyMeasured(mustOpen(t, file), budget, opts...)
		if v := m.Signatures[0]; v.IsValid || v.Coverage != sign.CoverageUnknown && v.Coverage != sign.CoverageDisallowedChanges {
			t.Fatalf("budget %d of %d: coverage %v, valid %v", budget, full.Spent, v.Coverage, v.IsValid)
		}
		outcomes, stopped, _, maps := m.Kept()
		// A comparison that was kept was complete when the budget ran out.
		if outcomes != "" && outcomes != all || stopped != 0 {
			t.Errorf("budget %d: kept %d stopped checks and the comparisons %s", budget, stopped, outcomes)
		}
		for end, n := range maps {
			for i := range n {
				if w, ok := whole[end]; ok && n[i] >= 0 && w[i] >= 0 && n[i] < w[i] {
					t.Errorf("budget %d: a map of %d entries kept, %d when whole", budget, n[i], w[i])
				}
			}
		}
	}
}

// Signatures over the same bytes share one comparison and one digest, and each
// says what it would say alone.
func TestSharedComparisonSameAnswer(t *testing.T) {
	p := newLaterPKI(t)
	for _, c := range []struct {
		name  string
		level int
	}{{"approval", 0}, {"certified", 2}} {
		objs := baseObjects()
		signed := p.sign(t, buildBase(objs, nil), c.level)
		doc := mustOpen(t, signed)
		form := entriesOf(doc.Catalog().Dict("AcroForm"))
		field := doc.Resolve(doc.Catalog().Dict("AcroForm").Array("Fields").Raw(0)).(*onepdf.Dict)
		rev := appended(t, signed, false, map[int]string{added: markup("Highlight", "/C[1 1 0]"+line(96, 16))})
		fields := []string{strings.TrimSuffix(form["Fields"], "]")}
		rev.objs[3000] = "<</FT/Sig/T(again)/V " + pdfValue(field.Raw("V")) + ">>"
		form["Fields"] = strings.Join(append(fields, "3000 0 R]"), " ")
		rev.objs[1] = catalogWith(t, signed, map[string]string{"AcroForm": dictString(form)})
		file := update(t, signed, rev)
		m := sign.VerifyMeasured(mustOpen(t, file), 0, p.options()...)
		if len(m.Signatures) != 2 {
			t.Fatalf("%d signatures", len(m.Signatures))
		}
		if _, _, digests, _ := m.Kept(); digests != 1 {
			t.Errorf("%s: %d digests of the same bytes", c.name, digests)
		}
		a, b := m.Signatures[0], m.Signatures[1]
		if a.Coverage != b.Coverage || a.DocMDP != b.DocMDP || a.IsValid != b.IsValid || !slices.Equal(a.Changes, b.Changes) || !slices.Equal(a.Warnings, b.Warnings) {
			t.Errorf("%s: the second signature says otherwise:\n%v %d %v %+v %q\n%v %d %v %+v %q", c.name,
				a.Coverage, a.DocMDP, a.IsValid, a.Changes, a.Warnings, b.Coverage, b.DocMDP, b.IsValid, b.Changes, b.Warnings)
		}
		if c.level == 0 && a.Coverage != sign.CoverageUncheckedContent {
			t.Errorf("%s: coverage %v", c.name, a.Coverage)
		}
		if a.DocMDP != c.level || len(a.Warnings) == 0 {
			t.Errorf("%s: level %d, warnings %q", c.name, a.DocMDP, a.Warnings)
		}
	}
}

// A report keeps notes of what differs between revisions only up to a bound.
func TestNotesAreBounded(t *testing.T) {
	p := newLaterPKI(t)
	signed := p.sign(t, buildBase(baseObjects(), nil), 0)
	file := update(t, signed, revision{objs: map[int]string{4: newContent}})
	if _, notes := sign.VerifyNoted(mustOpen(t, file), nil, nil, p.options()...); notes != 1 {
		t.Fatalf("%d notes", notes)
	}
	// Another pair of revisions has filled the room.
	full := make([]int, sign.MaxChangedKept)
	if _, notes := sign.VerifyNoted(mustOpen(t, file), &[2]int64{-1, -1}, full, p.options()...); notes != 1 {
		t.Errorf("%d notes with no room left", notes)
	}
}

// A note of what differs between two revisions is neither taken nor left where
// reading needed a repair.
func TestNoteNotUsedAfterRepair(t *testing.T) {
	p := newLaterPKI(t)
	objs := baseObjects()
	objs[6] = fontObj + " junk"
	signed := p.sign(t, buildBase(objs, nil), 0)
	file := update(t, signed, revision{objs: map[int]string{4: newContent}})
	pair := comparedPair(t, file)
	plain, notes := sign.VerifyNoted(mustOpen(t, file), nil, nil, p.options()...)
	if notes != 0 {
		t.Errorf("%d notes left after a repair", notes)
	}
	posed, _ := sign.VerifyNoted(mustOpen(t, file), pair, []int{}, p.options()...)
	if !slices.Equal(plain[0].Changes, posed[0].Changes) {
		t.Errorf("the note was used:\n%+v\n%+v", plain[0].Changes, posed[0].Changes)
	}
}

// streamedMembers is a file whose members are held in object stream 11.
func streamedMembers(members map[int]string, objectStream string) []byte {
	var b bytes.Buffer
	b.WriteString("%PDF-1.7\n")
	offs := writeObjects(&b, map[int]string{2: pagesObj, 4: stream("", pageContent("Pay 100")), 7: infoObj, 8: formXObject(50, "Ref 7")})
	offs[11] = b.Len()
	fmt.Fprintf(&b, "11 0 obj\n%s\nendobj\n", objectStream)
	size := slices.Max(sortedKeys(members)) + 2
	offs[size-1] = b.Len()
	index := map[int]int{}
	for i, n := range sortedKeys(members) {
		index[n] = i
	}
	var rows []byte
	for n := range size {
		var typ byte
		var a uint32
		var c uint16
		if off, ok := offs[n]; ok {
			typ, a = 1, uint32(off)
		} else if i, ok := index[n]; ok {
			typ, a, c = 2, 11, uint16(i)
		}
		rows = binary.BigEndian.AppendUint32(append(rows, typ), a)
		rows = binary.BigEndian.AppendUint16(rows, c)
	}
	fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\nstartxref\n%d\n%%%%EOF\n", size-1,
		stream(fmt.Sprintf("/Type/XRef/Size %d/W[1 4 2]/Root 1 0 R/Info 7 0 R", size), string(rows)), offs[size-1])
	return b.Bytes()
}

// comparedPair is where the two revisions end that a report compares for a file
// of one signature and one update.
func comparedPair(t *testing.T, file []byte) *[2]int64 {
	doc := mustOpen(t, file)
	br := sign.Signatures(doc)[0].ByteRange()
	revs := doc.Revisions()
	return &[2]int64{br[2] + br[3], revs[len(revs)-1].EndOffset()}
}

// Signatures over the same bytes are compared once, but each report holds a
// copy of the lists, so each copy is paid for by what it holds.
func TestBudgetCopiedLists(t *testing.T) {
	p := newLaterPKI(t)
	file := p.sameValueFields(t, 40)
	listed := func(m *sign.Measured) (n int) {
		for _, v := range m.Signatures {
			n += len(v.Changes) + len(v.Warnings)
		}
		return n
	}
	full := sign.VerifyMeasured(mustOpen(t, file), 0, p.options()...)
	// Each entry is paid for, the first signature's and each copy, on top of
	// what checking the signatures costs.
	checks := sign.VerifyMeasured(mustOpen(t, file), 0, append(p.options(), sign.WithChangeAnalysis(false))...).Spent
	if full.Spent-checks < 64*listed(full) {
		t.Fatalf("%d steps besides the checks for %d entries listed", full.Spent-checks, listed(full))
	}
	// Short of budget, the lists stay within it.
	budget := full.Spent / 2
	short := sign.VerifyMeasured(mustOpen(t, file), budget, p.options()...)
	// Each signature may still say that it could not be finished.
	if most := budget/64 + 3*len(short.Signatures); listed(short) > most {
		t.Errorf("%d entries listed, want at most %d", listed(short), most)
	}
	if v := short.Signatures[len(short.Signatures)-1]; v.IsValid || v.Coverage != sign.CoverageUnknown {
		t.Errorf("the last signature: %v %v %v", v.IsValid, v.Coverage, v.Warnings)
	}
}

// Once the budget is gone, no further signature is read or checked.
func TestBudgetSignaturesLeft(t *testing.T) {
	p := newLaterPKI(t)
	file := p.sameValueFields(t, 10)
	for _, opts := range [][]sign.VerifyOption{p.options(), append(p.options(), sign.WithUncheckedContentAllowed())} {
		m := sign.VerifyMeasured(mustOpen(t, file), 1, opts...)
		if len(m.Signatures) != 11 {
			t.Fatalf("%d signatures", len(m.Signatures))
		}
		for i, v := range m.Signatures {
			if v.IsValid || v.Coverage != sign.CoverageUnknown || v.Integrity != sign.CheckNotChecked ||
				v.Signer != nil || len(v.Changes) != 0 || len(v.Warnings) != 1 || !strings.Contains(v.Warnings[0], "was not checked") {
				t.Errorf("signature %d: %v %v %v %v %v", i, v.IsValid, v.Coverage, v.Integrity, v.Changes, v.Warnings)
			}
		}
	}
}
