package sign

import (
	"context"
	"crypto/x509"
	"crypto/x509/pkix"
	"fmt"
	"strings"
	"testing"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/internal/hook"
)

// Each walk whose length a file decides draws on the report's budget for what
// it goes through, also where it ends early.
func TestWalksArePaid(t *testing.T) {
	const n = 4000
	var items, keys, names strings.Builder
	for i := range n {
		items.WriteString(" 1")
		fmt.Fprintf(&keys, "/k%d 1", i)
		fmt.Fprintf(&names, "(f%d)", i)
	}
	long := "(" + strings.Repeat("a", 64*n) + ")"
	file := "%PDF-1.7\n1 0 obj\n<</Type/Catalog>>\nendobj\n" +
		"2 0 obj\n[" + items.String() + "]\nendobj\n" +
		"3 0 obj\n[" + items.String()[2:] + " 2]\nendobj\n" +
		"4 0 obj\n<<" + keys.String() + ">>\nendobj\n" +
		"5 0 obj\n" + long + "\nendobj\n" +
		"6 0 obj\n<</" + strings.Repeat("k", 64*n) + " 1>>\nendobj\n" +
		"trailer\n<</Root 1 0 R>>\n"
	doc, err := onepdf.OpenBytes([]byte(file))
	if err != nil {
		t.Fatal(err)
	}
	get := func(num int) onepdf.Object {
		o, err := doc.Object(num)
		if err != nil {
			t.Fatal(err)
		}
		return o
	}
	arr, other := get(2).(*onepdf.Array), get(3).(*onepdf.Array)
	dict, str := get(4).(*onepdf.Dict), get(5).(onepdf.String)
	w := &view{doc: doc, damage: func() int64 { return 0 }, bad: map[int]bool{}}
	lock := &FieldLock{Action: LockInclude, Fields: make([]string, n)}
	paid := func(name string, least int, walk func(st *stepper)) {
		st := &stepper{v: &verifier{meter: hook.Meter{Left: 1 << 30}, cfg: &config{ctx: context.Background()}, doc: doc}, suspect: map[int]bool{}}
		walk(st)
		if spent := 1<<30 - st.v.meter.Left; spent < least {
			t.Errorf("%s: %d steps, want at least %d", name, spent, least)
		}
	}
	paid("arrays that differ in the last item", n/4, func(st *stepper) { st.equal(arr, other) })
	paid("dictionaries", n/4, func(st *stepper) { st.equal(dict, dict) })
	keyed := get(6).(*onepdf.Dict)
	paid("a long key", n, func(st *stepper) { st.equal(keyed, keyed) })
	paid("long string", n, func(st *stepper) { st.equal(str, str) })
	paid("long name", n, func(st *stepper) { st.equal(onepdf.Name(str), onepdf.Name(str)) })
	paid("long spelling", n, func(st *stepper) { st.sameSpelling(string(str), string(str)) })
	paid("children", n/4, func(st *stepper) { st.children(arr, func(onepdf.Object) {}) })
	paid("keys of two", n/2, func(st *stepper) { st.unionKeys(dict, dict) })
	paid("form resources", n/4, func(st *stepper) { st.keepsResources(dict, onepdf.NewDict()) })
	paid("list", n, func(st *stepper) { st.listItems(arr) })
	paid("string loaded", n, func(st *stepper) { st.load(w, 5) })
	paid("default appearance", n, func(st *stepper) { st.leaves([]byte(str), nil, map[onepdf.Name]bool{}) })
	paid("lock list", n/16, func(st *stepper) {
		st.locks = []*FieldLock{lock}
		st.locked(&fieldName{part: "field", depth: 1})
	})

	// Certificates of one name are tried one after another.
	ca := newTestPKI(t, false)
	leaf := *ca.leaf
	leaf.RawIssuer = []byte("x")
	leaf.RawSubject = []byte("y")
	leaf.AuthorityKeyId, leaf.Signature = nil, []byte("none of them made this")
	pool := &certPool{}
	for i := range 50 {
		c := *ca.root
		c.Raw = []byte(fmt.Sprint(i))
		c.RawSubject, c.Subject = []byte("x"), pkix.Name{}
		c.SubjectKeyId = nil
		pool.others = append(pool.others, &c)
	}
	paid("certificates tried", 50*256, func(st *stepper) {
		st.v.buildChain(&leaf, pool, testEpoch, []*x509.Certificate{})
	})
}

// A change is listed only while there is budget for the entry.
func TestListingIsPaid(t *testing.T) {
	st := &stepper{v: meterOf(listedSteps + 1), out: &Verification{}}
	st.v.cfg.maxChanges = 10
	for range 3 {
		st.list(Change{}, false)
	}
	if len(st.out.Changes) != 1 {
		t.Errorf("%d changes listed with the budget for one", len(st.out.Changes))
	}
}

// The list of signatures is read for every signed revision: each field is paid
// for, and the list ends where the budget does.
func TestSignatureListIsPaid(t *testing.T) {
	const n = 50
	var refs, fields strings.Builder
	for i := range n {
		fmt.Fprintf(&refs, "%d 0 R ", 10+i)
		fmt.Fprintf(&fields, "%d 0 obj\n<</FT/Sig/T(s%d)/V 3 0 R>>\nendobj\n", 10+i, i)
	}
	file := "%PDF-1.7\n1 0 obj\n<</Type/Catalog/AcroForm 2 0 R>>\nendobj\n2 0 obj\n<</Fields[" + refs.String() + "]>>\nendobj\n" +
		"3 0 obj\n<</Type/Sig/Contents<" + strings.Repeat("00", 64<<10) + ">>>\nendobj\n" + fields.String() + "trailer\n<</Root 1 0 R>>\n"
	doc, err := onepdf.OpenBytes([]byte(file))
	if err != nil {
		t.Fatal(err)
	}
	paid := 0
	sigs := walkSignatures(doc, func(k int) bool { paid += k; return true })
	if len(sigs) != n || paid < 1024+n {
		t.Errorf("%d signatures, %d steps", len(sigs), paid)
	}
	// The value they share is read once.
	if &sigs[0].contents[0] != &sigs[n-1].contents[0] {
		t.Error("the signature value was copied for each field")
	}
	if sigs[0].FieldName() == sigs[n-1].FieldName() {
		t.Error("the fields lost their names")
	}
	if got := walkSignatures(doc, func(int) bool { return false }); len(got) != 1 {
		t.Errorf("%d signatures with no budget", len(got))
	}
}
