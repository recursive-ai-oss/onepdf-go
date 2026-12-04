package onepdf

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

// chainPDF builds a one-page file whose content stream lists n RunLengthDecode filters.
func chainPDF(n int) []byte {
	var b strings.Builder
	b.WriteString("%PDF-1.7\n")
	offs := map[int]int{}
	obj := func(num int, body string) {
		offs[num] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", num, body)
	}
	obj(1, "<</Type/Catalog/Pages 2 0 R>>")
	obj(2, "<</Type/Pages/Kids[3 0 R]/Count 1>>")
	obj(3, "<</Type/Page/Parent 2 0 R/MediaBox[0 0 10 10]/Contents 4 0 R>>")
	filters := strings.Repeat("/RunLengthDecode ", n)
	// One literal run of a space, then end of data, repeated through every stage.
	obj(4, fmt.Sprintf("<</Filter[%s]/Length 3>>\nstream\n\x00 \x80\nendstream", filters))
	x := b.Len()
	b.WriteString("xref\n0 5\n0000000000 65535 f \n")
	for i := 1; i <= 4; i++ {
		fmt.Fprintf(&b, "%010d 00000 n \n", offs[i])
	}
	fmt.Fprintf(&b, "trailer\n<</Size 5/Root 1 0 R>>\nstartxref\n%d\n%%%%EOF\n", x)
	return []byte(b.String())
}

func TestFilterChainLimit(t *testing.T) {
	cases := []struct {
		name    string
		n       int
		lim     Limits
		wantErr bool
	}{
		{"default allows 32", 32, Limits{}, false},
		{"default refuses 33", 33, Limits{}, true},
		{"explicit 4 refuses 5", 5, Limits{MaxFilterChain: 4}, true},
		{"explicit 4 allows 4", 4, Limits{MaxFilterChain: 4}, false},
		{"unbounded allows 33", 33, Limits{MaxFilterChain: -1}, false},
	}
	for _, c := range cases {
		doc, err := OpenBytes(chainPDF(c.n), WithLimits(c.lim))
		if err != nil {
			t.Fatalf("%s: open: %v", c.name, err)
		}
		st, ok := doc.Resolve(Ref{Number: 4}).(*Stream)
		if !ok {
			t.Fatalf("%s: object 4 is not a stream", c.name)
		}
		_, err = st.Decode()
		var le *LimitError
		if c.wantErr != errors.As(err, &le) {
			t.Errorf("%s: decode error %v, want limit error %v", c.name, err, c.wantErr)
		} else if c.wantErr && le.Limit != "MaxFilterChain" {
			t.Errorf("%s: limit %q", c.name, le.Limit)
		}
	}
	if got := DefaultLimits().MaxFilterChain; got != 32 {
		t.Errorf("default %d", got)
	}
}

// A membership dictionary that lists itself, or a group list that loops, must
// end the name walk instead of the stack.
func TestOCGroupNamesLoop(t *testing.T) {
	doc, err := OpenBytes(ocLoopPDF())
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []int{10, 12, 13} {
		d, _ := doc.Resolve(Ref{Number: n}).(*Dict)
		if d == nil {
			t.Fatalf("object %d", n)
		}
		_ = ocGroupNames(d)
	}
	if got := ocGroupNames(doc.Resolve(Ref{Number: 10})); got != "a" {
		t.Errorf("names %q, want a", got)
	}
}

func ocLoopPDF() []byte {
	var b strings.Builder
	b.WriteString("%PDF-1.7\n")
	offs := map[int]int{}
	obj := func(num int, body string) {
		offs[num] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", num, body)
	}
	obj(1, "<</Type/Catalog/Pages 2 0 R>>")
	obj(2, "<</Type/Pages/Kids[3 0 R]/Count 1>>")
	obj(3, "<</Type/Page/Parent 2 0 R/MediaBox[0 0 10 10]>>")
	obj(10, "<</Type/OCMD/OCGs[10 0 R 11 0 R 13 0 R]>>")
	obj(11, "<</Type/OCG/Name(a)>>")
	obj(12, "<</Type/OCMD/OCGs 12 0 R>>")
	obj(13, "<</Type/OCMD/OCGs[10 0 R 12 0 R]>>")
	x := b.Len()
	b.WriteString("xref\n0 14\n0000000000 65535 f \n")
	for i := 1; i < 14; i++ {
		if o, ok := offs[i]; ok {
			fmt.Fprintf(&b, "%010d 00000 n \n", o)
		} else {
			b.WriteString("0000000000 00000 f \n")
		}
	}
	fmt.Fprintf(&b, "trailer\n<</Size 14/Root 1 0 R>>\nstartxref\n%d\n%%%%EOF\n", x)
	return []byte(b.String())
}
