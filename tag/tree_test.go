package tag_test

import (
	"bytes"
	"fmt"
	"sort"
	"strings"
	"testing"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/tag"
)

// objectsPDF writes the numbered objects with a classic xref table.
func objectsPDF(objs map[int]string) []byte {
	var b bytes.Buffer
	b.WriteString("%PDF-1.7\n")
	var nums []int
	for n := range objs {
		nums = append(nums, n)
	}
	sort.Ints(nums)
	max := nums[len(nums)-1]
	offs := make([]int, max+1)
	for _, n := range nums {
		offs[n] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", n, objs[n])
	}
	x := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", max+1)
	for n := 1; n <= max; n++ {
		if objs[n] == "" {
			b.WriteString("0000000000 65535 f \n")
			continue
		}
		fmt.Fprintf(&b, "%010d 00000 n \n", offs[n])
	}
	fmt.Fprintf(&b, "trailer\n<</Size %d/Root 1 0 R>>\nstartxref\n%d\n%%%%EOF\n", max+1, x)
	return b.Bytes()
}

// The reader copes with a role map that loops, an element listed twice, a cycle, a wrong /P and
// numbers that are not integers, and says what it found.
func TestTreeReaderSurvivesBrokenTrees(t *testing.T) {
	doc, err := onepdf.OpenBytes(objectsPDF(map[int]string{
		1:  "<</Type /Catalog/Pages 2 0 R/StructTreeRoot 40 0 R/MarkInfo <</Marked true>>>>",
		2:  "<</Type /Pages/Kids [3 0 R]/Count 1>>",
		3:  "<</Type /Page>>",
		40: "<</Type /StructTreeRoot/RoleMap <</Heading /H1/Loop /Loop2/Loop2 /Loop>>/K [41 0 R 41 0 R]>>",
		41: "<</Type /StructElem/S /Heading/P 40 0 R/Pg 3 0 R/K [0 <</Type /MCR/MCID 0/Pg 3 0 R>> 42 0 R 5.5]>>",
		42: "<</S /Loop/P 41 0 R/Alt (a)/K [41 0 R 43 0 R]>>",
		43: "<</S /Span/P 99 0 R/K <</Type /OBJR/Obj 3 0 R>>>>",
	}))
	if err != nil {
		t.Fatal(err)
	}
	st := tag.Structure(doc)
	if st == nil {
		t.Fatal("no tree")
	}
	var types []string
	for e := range st.Elements() {
		types = append(types, e.Type+"/"+e.StandardType)
	}
	if strings.Join(types, ",") != "Heading/H1,Loop/,Span/Span" {
		t.Errorf("elements: %v", types)
	}
	if st.ElementCount() != 3 {
		t.Errorf("ElementCount = %d", st.ElementCount())
	}
	if len(st.Diagnostics) < 4 {
		t.Errorf("want diagnostics for the repeat, the cycle, the wrong /P, the duplicate MCID and the real number: %+v", st.Diagnostics)
	}
	if tag.Structure(doc) != st {
		t.Error("the tree is read once and kept")
	}
	if again := tag.Refresh(doc); again == st || !st.IsStale() || again.IsStale() {
		t.Error("Refresh gives a new tree and makes the old one stale")
	}
	if _, err := st.Items(); err == nil {
		t.Error("Items on a stale tree")
	}
}

func TestUntaggedHasNoTree(t *testing.T) {
	doc, _ := onepdf.OpenBytes(tagSample())
	if tag.Structure(doc) != nil || tag.Refresh(doc) != nil || tag.Structure(nil) != nil {
		t.Error("an untagged document has no tree")
	}
}
