package onepdf

// The work budget of a caller that reads revisions of a file it does not trust.
// It is charged where bytes are read, parsed and decoded, so that nothing gets
// around it. A document opened in the ordinary way has none.

import (
	"errors"

	"recursiveai.org/go/onepdf/internal/hook"
)

// 1<<stepShift bytes read, decoded or passed over make one step.
const stepShift = 6

// parseSteps is what each token of a parsed object costs: it is boxed and kept.
const parseSteps = 2

var errSpent = errors.New("onepdf: the work budget is used up")

func (d *Document) meter() *hook.Meter {
	if d == nil || d.cfg.shared == nil {
		return nil
	}
	return d.cfg.shared.meter
}

// charge draws n steps from the budget, if there is one.
func (d *Document) charge(n int) error {
	if !d.meter().Spend(n) {
		return errSpent
	}
	return nil
}
