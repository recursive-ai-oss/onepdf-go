package sign

import (
	"fmt"
	"maps"
	"runtime"
	"strings"
	"testing"

	"recursiveai.org/go/onepdf"
)

// A long name that many fields stand under is not built for each of them, nor
// are the names of a lock read once for each widget of its signature.
func TestLongNameAboveManyFields(t *testing.T) {
	p := newTestPKI(t, false)
	const fields = 500
	long := strings.Repeat("a", 1<<18)
	for _, c := range []struct {
		name, sigField string
		listed         bool // under /Kids, or naming the parent only
	}{
		{name: "named as parent"},
		{name: "named as parent and locked", sigField: "/Lock<</Action/Include/Fields[(x)(y)]>>"},
		{name: "listed as kids", listed: true},
		{name: "listed as kids and locked", sigField: "/Lock<</Action/Include/Fields[(x)(y)]>>", listed: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			objs := map[int]string{}
			var refs, kids []string
			for n := 20; n < 20+fields; n++ {
				objs[n] = "<</FT/Tx/Parent 10 0 R>>"
				refs = append(refs, fmt.Sprintf("%d 0 R", n))
			}
			if c.listed {
				kids, refs = refs, []string{"10 0 R"}
			}
			objs[10] = "<</T(" + long + ")/Kids[" + strings.Join(kids, " ") + "]>>"
			objs[4] = "<</Fields[5 0 R " + strings.Join(refs, " ") + "]/SigFlags 3>>"
			signed := p.formPDF(t, c.sigField, "", objs)
			// Every field is filled, so each is judged and named.
			update := map[int]string{}
			for n := 20; n < 20+fields; n++ {
				update[n] = "<</FT/Tx/Parent 10 0 R/V(1)>>"
			}
			doc := openPDF(t, appendUpdate(signed, maps.Clone(update), 20+fields, "1 0 R"))
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			v := verifyAll(doc, p.opts()...).Signatures[0]
			runtime.ReadMemStats(&after)
			// A name of its own for each field would be 128 MiB.
			if got := after.TotalAlloc - before.TotalAlloc; got > 48<<20 {
				t.Errorf("%d MiB allocated; coverage %v", got>>20, v.Coverage)
			}
			for _, ch := range v.Changes {
				if len(ch.Description) > 1024 {
					t.Fatalf("a description of %d bytes", len(ch.Description))
				}
			}
		})
	}
}

func TestLockNamesByPart(t *testing.T) {
	st := &stepper{v: newVerifier(newConfig(nil), nil)}
	for _, c := range []struct {
		parts []onepdf.String
		want  string
		named bool
	}{
		{[]onepdf.String{"order", "total"}, "order.total", true},
		{[]onepdf.String{"order", "total"}, "order", true},
		{[]onepdf.String{"order", "total"}, "ord", false},
		{[]onepdf.String{"order", "total"}, "order.tot", false},
		{[]onepdf.String{"order", "total"}, "order.total.x", false},
		{[]onepdf.String{"", "total"}, "total", true},
		{[]onepdf.String{"order", ""}, "order.", true},
		{[]onepdf.String{"a.b", "c"}, "a", true},
		{[]onepdf.String{"\xfe\xff\x00a\x00b", "c"}, "ab.c", true},
		{[]onepdf.String{onepdf.String("\xfe\xff" + strings.Repeat("\x00\x1b\x00e\x00n\x00\x1b", 40) + "\x00z")}, "z", true},
		{[]onepdf.String{onepdf.String(strings.Repeat("a", 1000))}, "a", false},
		{[]onepdf.String{onepdf.String("a." + strings.Repeat("b", 1000))}, "a", true},
		{nil, "a", false},
	} {
		var full *fieldName
		for _, part := range c.parts {
			full = &fieldName{up: full, part: part}
		}
		if got := st.within(st.canon(full), st.lockName(c.want)); got != c.named {
			t.Errorf("%.20q named by %q: %v", c.parts, c.want, got)
		}
	}
}

// A /V that refers to nothing is no value: the one above it is the field's.
func TestValueReferringToNothing(t *testing.T) {
	p := newTestPKI(t, false)
	const gone = "/V 30 0 R"
	mid := func(more string) string { return "<</T(mid)/Parent 8 0 R" + more + "/Kids[9 0 R]>>" }
	widget := func(parent, more string) string {
		return "<</Type/Annot/Subtype/Widget/Parent " + parent + " 0 R/Rect[10 10 90 30]/P 3 0 R" + more + ">>"
	}
	for _, c := range []struct {
		name         string
		set, updated map[int]string
		want         Coverage
	}{
		{"read-only widget",
			map[int]string{9: widget("8", "/Ff 1"+gone)},
			map[int]string{8: "<</T(order)/FT/Tx/Kids[9 0 R]/V(999)>>"}, CoverageDisallowedChanges},
		{"read-only node between",
			map[int]string{8: "<</T(order)/FT/Tx/Kids[10 0 R]>>", 9: widget("10", ""), 10: mid("/Ff 1" + gone)},
			map[int]string{8: "<</T(order)/FT/Tx/Kids[10 0 R]/V(999)>>"}, CoverageDisallowedChanges},
		{"value from above",
			map[int]string{8: "<</T(order)/FT/Tx/Kids[9 0 R]/V(100)>>", 9: widget("8", gone)},
			map[int]string{9: widget("8", "/V(999)")}, CoverageUncheckedContent},
		{"signature field given a value",
			map[int]string{8: "<</T(order)/FT/Sig/Kids[9 0 R]>>", 9: widget("8", gone)},
			map[int]string{9: widget("8", "/V(999)")}, CoverageDisallowedChanges},
	} {
		t.Run(c.name, func(t *testing.T) {
			signed := p.formPDF(t, "", "", c.set)
			p.wantCoverage(t, appendUpdate(signed, c.updated, 31, "1 0 R"), c.want)
		})
	}
}

// A /V that leads to null, directly or through another reference, is no value
// either.
func TestValueLeadingNowhere(t *testing.T) {
	p := newTestPKI(t, false)
	for name, target := range map[string]string{"null": "null", "a reference to null": "32 0 R", "a stray closer": "] null"} {
		t.Run(name, func(t *testing.T) {
			signed := p.formPDF(t, "", "", map[int]string{
				9:  "<</Type/Annot/Subtype/Widget/Parent 8 0 R/Rect[10 10 90 30]/P 3 0 R/Ff 1/V 30 0 R>>",
				30: target,
			})
			final := appendUpdate(signed, map[int]string{8: "<</T(order)/FT/Tx/Kids[9 0 R]/V(999)>>"}, 32, "1 0 R")
			p.wantCoverage(t, final, CoverageDisallowedChanges)
		})
	}
}

// A /V that leads to a value through another reference is the field's own, not
// one to give way to the field above.
func TestValueThroughTwoReferences(t *testing.T) {
	p := newTestPKI(t, false)
	const widget = "<</Type/Annot/Subtype/Widget/Parent 8 0 R/Rect[10 10 90 30]/P 3 0 R"
	signed := p.formPDF(t, "", "", map[int]string{
		8: "<</T(order)/FT/Tx/Kids[9 0 R]/V()>>", 9: widget + "/V 30 0 R>>",
		30: "31 0 R", 31: "(100)",
	})
	p.wantCoverage(t, appendUpdate(signed, map[int]string{9: widget + "/V(999)>>"}, 32, "1 0 R"), CoverageUncheckedContent)
}
