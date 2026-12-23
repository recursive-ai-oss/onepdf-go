package onepdf

import (
	"bytes"
	"compress/zlib"
	"context"
	"fmt"
	"strings"
	"testing"
)

// rebuildFile is a small file with extra bytes between its objects and its table.
func rebuildFile(extra string) []byte {
	var b strings.Builder
	b.WriteString("%PDF-1.7\n")
	var offs []int
	for i, o := range []string{"<</Type/Catalog/Pages 2 0 R>>", "<</Type/Pages/Kids[]/Count 0>>"} {
		offs = append(offs, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	b.WriteString(extra + "\n")
	start := b.Len()
	fmt.Fprintf(&b, "xref\n0 3\n0000000000 65535 f \n%010d 00000 n \n%010d 00000 n \n", offs[0], offs[1])
	fmt.Fprintf(&b, "trailer\n<</Size 3/Root 1 0 R>>\nstartxref\n%d\n%%%%EOF\n", start)
	return []byte(b.String())
}

// TestRebuildSearchCost: the search stops at a bound where reading it all would
// not stay about linear in the file, and what it charges its caller stays under
// a figure for each shape of bytes. The charge counts bytes searched, headers
// and members, and what object streams store and decode to; it is not a measure
// of time.
func TestRebuildSearchCost(t *testing.T) {
	const n = 1 << 17
	nest := strings.Repeat("99 0 obj<</S(", n/8) + strings.Repeat(")>>", n/8)
	streams := func(count, size int) string {
		var z bytes.Buffer
		w := zlib.NewWriter(&z)
		w.Write([]byte("91 0 (x)" + strings.Repeat(" ", size)))
		w.Close()
		s := fmt.Sprintf("9 0 obj\n<</Type/ObjStm/N 1/First 5/Filter/FlateDecode/Length %d>>\nstream\n%s\nendstream\nendobj\n", z.Len(), z.String())
		return strings.Repeat(s, count)
	}
	for name, c := range map[string]struct {
		extra, want string
		most        int // steps charged
	}{
		"object-streams":         {streams(1<<13, 100), "", 70_000},
		"object-streams-decoded": {streams(150, 1<<20), rebuildTooLarge, 2_200_000},
		"digits":                 {strings.Repeat("1", 8*n), "", 25_000},
		"runs":                   {strings.Repeat("1 ", 4*n), "", 25_000},
		"comment-lines":          {strings.Repeat("%1\n", n/4), "", 2_300},
		"comment-chain":          {strings.Repeat("%1\n", n), rebuildTooLarge, 9_000},
		"percent":                {strings.Repeat("1 %", n), rebuildTooLarge, 9_000},
		"keywords":               {strings.Repeat("obj ", 2*n), "", 25_000},
		"headers":                {strings.Repeat("99 0 obj\n", n), "", 220_000},
		"headers-in-comment":     {"%" + strings.Repeat("99 0 obj%", n), rebuildTooLarge, 27_000},
		"catalog-names":          {"%" + strings.Repeat("/Root %", n) + "\n1 0 R", rebuildTooLarge, 21_000},
		"nested-strings":         {nest, rebuildTooLarge, 6_500},
		"open-arrays":            {strings.Repeat("9 0 obj [ stream endstream ", n/8), "", 35_000},
	} {
		t.Run(name, func(t *testing.T) {
			doc, err := OpenBytes(rebuildFile(c.extra))
			if err != nil {
				t.Fatal(err)
			}
			charged := 0
			_, why := checkRebuild(context.Background(), doc, nil, func(n int) bool { charged += n; return true })
			if charged > c.most {
				t.Errorf("%d steps charged for %d bytes, want at most %d", charged, len(rebuildFile(c.extra)), c.most)
			}
			if why != c.want {
				t.Errorf("%q, want %q", why, c.want)
			}
		})
	}
}

func unbounded(int) bool { return true }

// TestRebuildSearchStops: the search ends when the caller's budget does.
func TestRebuildSearchStops(t *testing.T) {
	doc, err := OpenBytes(rebuildFile("99 0 obj\n<<>>\nendobj"))
	if err != nil {
		t.Fatal(err)
	}
	for _, calls := range []int{0, 1} {
		left := calls
		_, why := checkRebuild(context.Background(), doc, nil, func(int) bool { left--; return left >= 0 })
		if why != rebuildStopped {
			t.Errorf("after %d calls: %q", calls, why)
		}
	}
}

func FuzzRebuildCheck(f *testing.F) {
	for _, extra := range []string{
		"", "1 0 obj\n<<>>\nendobj", "(1 0 obj) % 2 %c\n0 ob#6A", "+1 0 obj",
		"9 0 obj\n<</Type/ObjStm/N 2/First 8/Length 19>>\nstream\n1 0 9 4 (a) [9 0 R]\nendstream\nendobj",
		"9 0 obj\n<</Type/XRef/Root 1 0 R/W[1 1 1]/Length 0>>\nstream\n\nendstream\nendobj",
		"2 0 obj\n<</Type/Pages/Kids[]/Count 0>>\nendobj 1 0 R /R#6Fot 1 0 R /Encrypt trailer <</Root 1 0 R>>",
	} {
		f.Add(rebuildFile(extra))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		doc, err := OpenBytes(data, WithLimits(Limits{MaxDecodedStream: 1 << 20, MaxObjects: 1 << 12}))
		if err != nil {
			return
		}
		n1, w1 := checkRebuild(context.Background(), doc, nil, unbounded)
		if n2, w2 := checkRebuild(context.Background(), doc, nil, unbounded); n1 != n2 || w1 != w2 {
			t.Fatalf("%d %q then %d %q", n1, w1, n2, w2)
		}
	})
}
