package sign

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// membersFile holds objects 10 to 19 in an object stream, each referring to a
// number of its own, with the header in the order of the numbers or with the
// offsets the other way round.
func membersFile(reversed bool) []byte {
	var head, body strings.Builder
	for i := range 10 {
		at := i
		if reversed {
			at = 9 - i
		}
		fmt.Fprintf(&head, "%d %d ", 10+i, 10*at)
		fmt.Fprintf(&body, "[%d 0 R] \n", 90+i)
	}
	var b bytes.Buffer
	b.WriteString("%PDF-1.7\n")
	offs := map[int]int{}
	for n, o := range []string{"<</Type/Catalog/Pages 2 0 R>>", "<</Type/Pages/Kids[]/Count 0>>",
		fmt.Sprintf("<</Type/ObjStm/N 10/First %d/Length %d>>\nstream\n%s%s\nendstream", head.Len(), head.Len()+body.Len(), head.String(), body.String())} {
		offs[n+1] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", n+1, o)
	}
	offs[4] = b.Len()
	var rows []byte
	for n := range 20 {
		typ, a, c := byte(0), 0, 0
		if off, ok := offs[n]; ok {
			typ, a = 1, off
		} else if n >= 10 {
			typ, a, c = 2, 3, n-10
		}
		rows = binary.BigEndian.AppendUint32(append(rows, typ), uint32(a))
		rows = binary.BigEndian.AppendUint16(rows, uint16(c))
	}
	fmt.Fprintf(&b, "4 0 obj\n<</Type/XRef/Size 20/W[1 4 2]/Root 1 0 R/Length %d>>\nstream\n%s\nendstream\nendobj\nstartxref\n%d\n%%%%EOF\n", len(rows), rows, offs[4])
	return b.Bytes()
}

// Looking for a reference among the signed objects stops once one needed a
// repair: nothing can be judged then, and members whose offsets are out of
// order can overlap, so that reading each goes through the same bytes again.
func TestNoFurtherReadingAfterRepair(t *testing.T) {
	for _, reversed := range []bool{false, true} {
		file := membersFile(reversed)
		st := &stepper{v: newVerifier(newConfig(nil), openPDF(t, file))}
		if st.signed = st.open(int64(len(file)), 1); st.signed == nil {
			t.Fatal("cannot open")
		}
		nums := []int{10, 11, 12, 13, 14, 15, 16, 17, 18, 19}
		st.inS, st.referenced = map[int]bool{}, map[int]bool{}
		for _, n := range nums {
			st.inS[n] = true
		}
		st.mentioned(0)
		var read []int
		for _, n := range nums {
			if st.loose[80+n] {
				read = append(read, n)
			}
		}
		switch {
		case !reversed && !slices.Equal(read, nums):
			t.Errorf("in order: read %v", read)
		case reversed && len(read) > 1:
			t.Errorf("out of order: read %v", read)
		}
	}
}

// Fields far below one another that all change are compared within the report's
// budget of work: what takes a value is judged once, not once for each field
// above it.
func TestLongFieldChainAllChanged(t *testing.T) {
	p := newTestPKI(t, false)
	const levels = 3000
	field := func(i int, value string) string {
		up, down := fmt.Sprintf("/Parent %d 0 R", 19+i), fmt.Sprintf("/Kids[%d 0 R]", 21+i)
		if i == 0 {
			up = "/FT/Tx/T(a)"
		}
		if i == levels-1 {
			down = "/Type/Annot/Subtype/Widget/Rect[10 10 90 30]"
		}
		return "<<" + up + down + "/V(" + value + ")>>"
	}
	objs := map[int]string{4: "<</Fields[5 0 R 20 0 R]/SigFlags 3>>"}
	for i := range levels {
		objs[20+i] = field(i, "1")
	}
	signed := p.formPDF(t, "", "", objs)
	update := map[int]string{}
	for i := range levels {
		update[20+i] = field(i, "2")
	}
	p.wantCoverage(t, appendUpdate(signed, update, 20+levels, "1 0 R"), CoverageUncheckedContent)
}
