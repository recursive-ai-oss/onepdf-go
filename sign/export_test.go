package sign

import (
	"crypto/x509"
	"fmt"
	"strings"
	"testing"

	"recursiveai.org/go/onepdf"
)

// Measured is a report's verdicts with what making them took.
type Measured struct {
	Signatures []*Verification
	Spent      int   // work charged to the report's budget
	Decoded    int64 // stream bytes decoded for the revisions read
	Parsed     int64 // object bytes parsed for them

	v *verifier // kept, so that what a report holds can be weighed
}

// VerifyMeasured is Verify with a budget of its own (0 keeps the usual one).
func VerifyMeasured(doc *onepdf.Document, budget int, opts ...VerifyOption) *Measured {
	cfg := newConfig(opts)
	if budget > 0 {
		cfg.maxCompares = budget
	}
	m := &Measured{}
	v := newVerifier(cfg, doc)
	v.sigs = Signatures(doc)
	for _, s := range v.sigs {
		m.Signatures = append(m.Signatures, v.verify(s))
	}
	m.Spent, m.Decoded, m.Parsed, m.v = cfg.maxCompares-v.meter.Left, v.meter.Decoded, v.meter.Parsed, v
	return m
}

// SignerForTest gives tests outside the package a CMS builder and its root, to
// write a signature update by hand.
func SignerForTest(tb testing.TB) (*x509.Certificate, func([]byte) []byte) {
	p := newTestPKI(tb, false)
	return p.root, func(data []byte) []byte { return p.buildCMS(tb, data, nil) }
}

// Kept says what a report held on to for later signatures: the
// comparisons, how many update checks that were stopped, how many digests, and
// for each revision still open the sizes of its field and role maps (-1: none).
func (m *Measured) Kept() (outcomes string, stopped, digests int, maps map[int64][2]int) {
	for _, r := range m.v.updates {
		if strings.Contains(r.why, "stopped before") {
			stopped++
		}
	}
	maps = map[int64][2]int{}
	for end, w := range m.v.views {
		n := [2]int{-1, -1}
		if w.fields != nil {
			n[0] = len(w.fields)
		}
		if w.roles != nil {
			n[1] = len(w.roles.roles)
		}
		maps[end] = n
	}
	if len(m.v.outcomes) > 0 {
		outcomes = fmt.Sprint(m.v.outcomes)
	}
	return outcomes, stopped, len(m.v.digests), maps
}

// VerifyNoted is VerifyMeasured with a note, left in advance, that nothing
// differs between the revisions that end at pair. notes is how many such notes
// the report holds afterwards.
func VerifyNoted(doc *onepdf.Document, pair *[2]int64, noted []int, opts ...VerifyOption) (out []*Verification, notes int) {
	cfg := newConfig(opts)
	v := newVerifier(cfg, doc)
	v.sigs = Signatures(doc)
	if pair != nil {
		v.changed, v.changedLen = map[[2]int64][]int{*pair: noted}, len(noted)
	}
	for _, s := range v.sigs {
		out = append(out, v.verify(s))
	}
	return out, len(v.changed)
}

// CompareAtMost lowers the bound on the objects compared until the test ends.
func CompareAtMost(tb testing.TB, n int) {
	old := maxObjectsCompared
	maxObjectsCompared = n
	tb.Cleanup(func() { maxObjectsCompared = old })
}

// MaxChangedKept is how many object numbers a report keeps in its notes.
const MaxChangedKept = maxChangedKept
