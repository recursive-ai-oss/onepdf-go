package sign

// Where something changed after signing, what the comparison relies on has to
// be readable without repair; where it is not, nothing can be judged.

import "testing"

func TestSignedObjectNeedsRepair(t *testing.T) {
	p := newTestPKI(t, false)
	const pages = "<</Type/Pages/Kids[3 0 R]/Count 1"
	for _, c := range []struct {
		name, body string
		want       Coverage
	}{
		{"clean", pages + ">>", CoverageAllowedChanges},
		{"comment", pages + ">> % note", CoverageAllowedChanges},
		{"same entry twice", pages + "/Count 1>>", CoverageAllowedChanges},
		{"comment of other bytes", pages + ">> %\x01", CoverageUnknown},
		{"word after the value", pages + ">> junk", CoverageUnknown},
		{"second value", pages + ">> (x)", CoverageUnknown},
		{"stray closer before", "] " + pages + ">>", CoverageUnknown},
		{"stray closer after", pages + ">> ]", CoverageUnknown},
		{"word inside", pages + " /X junk>>", CoverageUnknown},
		{"end keyword inside", pages + " /X endobj>>", CoverageUnknown},
		{"brace inside", pages + " /X {>>", CoverageUnknown},
		{"unclosed", pages, CoverageUnknown},
		{"key without value", pages + "/X>>", CoverageUnknown},
		{"key twice", pages + "/Count 2>>", CoverageUnknown},
		{"key twice, once null", pages + "/Count null>>", CoverageUnknown},
		{"bad number", pages + "/X 1-0>>", CoverageUnknown},
		{"bad hex string", pages + "/X <3z>>>", CoverageUnknown},
		{"bad name", pages + "/X /a#zz>>", CoverageUnknown},
		{"second header inside", "2 0 obj " + pages + ">>", CoverageUnknown},
	} {
		t.Run(c.name, func(t *testing.T) {
			signed := p.formPDF(t, "", "", map[int]string{2: c.body, 9: kidWidget + ">>"})
			p.wantCoverage(t, appendUpdate(signed, map[int]string{9: kidWidget + "/V(999)>>"}, 10, "1 0 R"), c.want)
		})
	}
}

// An answer that nothing refers to an added object rests on every signed object,
// those nothing reaches included.
func TestUnreachedObjectNeedsRepair(t *testing.T) {
	p := newTestPKI(t, false)
	for _, c := range []struct {
		name, body string
		want       Coverage
	}{
		{"clean", "<</Q 1>>", CoverageAllowedChanges},
		{"broken", "<</Q x/Parent 31 0 R>>", CoverageUnknown},
	} {
		t.Run(c.name, func(t *testing.T) {
			signed := p.formPDF(t, "", "", map[int]string{30: c.body})
			p.wantCoverage(t, appendUpdate(signed, map[int]string{31: "(new)"}, 32, "1 0 R"), c.want)
		})
	}
}
