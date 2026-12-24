package sign_test

import (
	"testing"

	"recursiveai.org/go/onepdf/sign"
)

// The same for a member of an object stream.
func TestObjectStreamMemberNeedsRepair(t *testing.T) {
	p := newLaterPKI(t)
	for _, c := range []struct {
		name, tail string
		clean      bool
	}{{"clean", "", true}, {"word after", " junk", false}, {"brace after", " }", false}, {"second value", " (x)", false}} {
		members := map[int]string{1: catalogObj, 3: pageObj, 5: resourcesObj, 6: fontObj + c.tail, 10: annotObj}
		signed := p.sign(t, objStmBase(members, nil, true), 0)
		v := p.verify(t, update(t, signed, revision{objs: map[int]string{20: "(new)"}}))
		if c.clean && !v.IsValid || !c.clean && (v.IsValid || v.Coverage != sign.CoverageUnknown) {
			t.Errorf("%s: coverage %v, valid %v: %+v %q", c.name, v.Coverage, v.IsValid, v.Changes, v.Warnings)
		}
	}
}
