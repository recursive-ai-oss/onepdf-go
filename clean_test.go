package onepdf

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

// Checking the members of an object stream goes through each of its bytes at
// most once, whatever order the header gives the offsets in.
func TestMemberCheckWork(t *testing.T) {
	const members, gap = 200, 20000
	for name, offset := range map[string]func(i int) int{
		"in order":    func(i int) int { return 2 * i },
		"alternating": func(i int) int { return i % 2 * (2*members + gap + 4) },
		"all one":     func(int) int { return 0 },
		"backwards":   func(i int) int { return 2 * (members - i) },
	} {
		var head strings.Builder
		for i := range members {
			fmt.Fprintf(&head, "%d %d ", 10+i, offset(i))
		}
		data := head.String() + strings.Repeat("1 ", members+1) + "%" + strings.Repeat("x", gap) + "\n1"
		file := fmt.Sprintf("%%PDF-1.7\n1 0 obj\n<</Type/Catalog>>\nendobj\n")
		stm := len(file)
		file += fmt.Sprintf("2 0 obj\n<</Type/ObjStm/N %d/First %d/Length %d>>\nstream\n%s\nendstream\nendobj\n", members, head.Len(), len(data), data)
		xref := len(file)
		rows := []byte{0, 0, 0, 0, 0, 0, 1, 0, 0, 9, 0, 0, 1, byte(stm >> 16), byte(stm >> 8), byte(stm), 0, 0}
		for i := range members {
			rows = append(rows, 2, 0, 0, 2, byte(i>>8), byte(i))
		}
		file += fmt.Sprintf("3 0 obj\n<</Type/XRef/Size %d/W[1 3 2]/Index[0 3 10 %d]/Root 1 0 R/Length %d>>\nstream\n%s\nendstream\nendobj\nstartxref\n%d\n%%%%EOF\n",
			10+members, members, len(rows), rows, xref)
		doc, err := OpenBytes([]byte(file))
		if err != nil {
			t.Fatal(name, err)
		}
		p, _, err := openPrefix(context.Background(), doc, int64(len(file)), nil)
		if err != nil {
			t.Fatal(name, err)
		}
		v := p.(*Document)
		read := 0
		for i := range members {
			if o, err := v.Object(10 + i); err == nil && o != nil {
				read++
			}
		}
		if n := v.checked.Load(); read != members || n > int64(len(data)) || name == "in order" && n < gap {
			t.Errorf("%s: %d members read, %d bytes gone through of %d", name, read, n, len(data))
		}
	}
}
