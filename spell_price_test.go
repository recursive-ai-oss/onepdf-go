package onepdf

import (
	"context"
	"strings"
	"testing"

	"recursiveai.org/go/onepdf/internal/hook"
)

// The comments and null entries of an object are sorted to compare them, and
// that is paid for by their number.
func TestSortingCommentsIsPaid(t *testing.T) {
	const n = 10_000
	file := []byte("%PDF-1.7\n1 0 obj\n<<" + strings.Repeat("%b\n%a\n", n/2) + "/Type/Catalog>>\nendobj\ntrailer\n<</Root 1 0 R>>\n")
	base, err := OpenBytes(file)
	if err != nil {
		t.Fatal(err)
	}
	spent := func(budget int) (int, bool) {
		meter := &hook.Meter{Left: 1 << 30}
		opened, _, err := openPrefix(context.Background(), base, int64(len(file)), newSharedDecodes(base, meter))
		if err != nil {
			t.Fatal(err)
		}
		if budget > 0 {
			meter.Left = budget
		}
		before := meter.Left
		_, unseen, ok := objectTokens(opened)(1)
		if ok && !strings.HasPrefix(unseen, "%a\n") {
			t.Errorf("comments not sorted: %.9q", unseen)
		}
		return before - meter.Left, ok
	}
	// 10,000 entries take some 14 comparisons each.
	if got, ok := spent(0); !ok || got < 5*n {
		t.Errorf("%d steps for %d comments (%v)", got, n, ok)
	}
	if _, ok := spent(n); ok {
		t.Error("sorted without the budget for it")
	}
}
