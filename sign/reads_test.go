package sign

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/internal/hook"
)

// TestSharedAppearanceReadOnce: many widgets that share an appearance, or a
// form it draws, cost one reading of each.
func TestSharedAppearanceReadOnce(t *testing.T) {
	const widgets = 50
	objs := []string{"<</Type/Catalog/Pages 2 0 R>>", "<</Type/Pages/Kids[]/Count 0>>",
		"<</Type/XObject/Subtype/Form/BBox[0 0 9 9]/Resources<</XObject<</Fm 4 0 R>>>>/Length 13>>\nstream\n/Fm Do /Fm Do\nendstream",
		"<</Type/XObject/Subtype/Form/BBox[0 0 9 9]/Length 0>>\nstream\n\nendstream"}
	for range widgets {
		objs = append(objs, "<</Subtype/Widget/AP<</N 3 0 R>>>>")
	}
	var b strings.Builder
	b.WriteString("%PDF-1.7\n")
	offs := make([]int, len(objs))
	for i, o := range objs {
		offs[i] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	start := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, o := range offs {
		fmt.Fprintf(&b, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&b, "trailer\n<</Size %d/Root 1 0 R>>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, start)
	doc, err := onepdf.OpenBytes([]byte(b.String()))
	if err != nil {
		t.Fatal(err)
	}
	st := &stepper{v: &verifier{meter: hook.Meter{Left: 1 << 30}, cfg: &config{ctx: context.Background()}, doc: doc}, b: &view{doc: doc}}
	for i := range widgets {
		o, err := doc.Object(5 + i)
		if err != nil {
			t.Fatal(err)
		}
		if !st.appearances(o.(*onepdf.Dict), paintsNothing) {
			t.Fatal("the appearance paints nothing")
		}
	}
	if st.v.reads != 2 {
		t.Errorf("%d streams read, want 2", st.v.reads)
	}
}
