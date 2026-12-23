package sign

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"testing"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/internal/hook"
)

// A Type 3 font is walked once, however often an appearance uses it.
func TestType3FontWalkedOnce(t *testing.T) {
	const n = 4000
	var glyphs strings.Builder
	for i := range n {
		fmt.Fprintf(&glyphs, "/g%d 4 0 R", i)
	}
	stream := func(dict, data string) string {
		return fmt.Sprintf("<<%s/Length %d>>\nstream\n%s\nendstream", dict, len(data), data)
	}
	objs := []string{"<</Type/Catalog/W 2 0 R>>", "<</Subtype/Widget/AP<</N 3 0 R>>>>",
		stream("/Subtype/Form/Resources<</Font<</F 5 0 R>>>>", strings.Repeat("/F 1 Tf ", n)),
		stream("", "0 0 m"),
		"<</Type/Font/Subtype/Type3/CharProcs<<" + glyphs.String() + ">>>>"}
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
	st := &stepper{v: &verifier{meter: hook.Meter{Left: 1 << 30}, cfg: &config{ctx: context.Background()}, doc: doc}}
	w, err := doc.Object(2)
	if err != nil {
		t.Fatal(err)
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	if !st.selfContained(w.(*onepdf.Dict)) {
		t.Fatal("every name is in the resources")
	}
	runtime.ReadMemStats(&after)
	// Listing the glyphs at every use would take n lists of n names.
	if got := after.TotalAlloc - before.TotalAlloc; got > 32<<20 {
		t.Errorf("%d bytes allocated", got)
	}
	if spent := 1<<30 - st.v.meter.Left; spent < 2*n {
		t.Errorf("%d steps for %d uses of a font of %d glyphs", spent, n, n)
	}
}

// Revisions beyond the bound on their objects are let go, the oldest first.
func TestTrimLetsRevisionsGo(t *testing.T) {
	doc, err := onepdf.OpenBytes([]byte("%PDF-1.7\n1 0 obj\n<</Type/Catalog>>\nendobj\ntrailer\n<</Root 1 0 R>>\n"))
	if err != nil {
		t.Fatal(err)
	}
	old := &view{doc: doc, end: 1, used: 1, objects: maxViewObjects}
	newer := &view{doc: doc, end: 2, used: 2, objects: maxViewObjects}
	v := &verifier{views: map[int64]*view{1: old, 2: newer}}
	v.trim(newer)
	if len(v.views) != 1 || v.views[2] != newer {
		t.Errorf("%d revisions kept", len(v.views))
	}
}
