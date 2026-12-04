package text

import (
	"bytes"
	"fmt"
	"sort"
	"testing"

	"recursiveai.org/go/onepdf"
)

const runFont = "/Font<</F1<</Type/Font/Subtype/Type1/BaseFont/Helvetica>>>>"

// build writes a classic PDF from numbered object bodies (a stream body is
// "stream:<extra dict entries>\n<data>").
func build(objs map[int]string) []byte {
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.7\n")
	nums := make([]int, 0, len(objs))
	for n := range objs {
		nums = append(nums, n)
	}
	sort.Ints(nums)
	offs := map[int]int{}
	for _, n := range nums {
		offs[n] = buf.Len()
		body := objs[n]
		if len(body) > 7 && body[:7] == "stream:" {
			var extra, data string
			for i := 7; i < len(body); i++ {
				if body[i] == '\n' {
					extra, data = body[7:i], body[i+1:]
					break
				}
			}
			fmt.Fprintf(&buf, "%d 0 obj\n<<%s/Length %d>>\nstream\n%s\nendstream\nendobj\n", n, extra, len(data), data)
			continue
		}
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", n, body)
	}
	size := nums[len(nums)-1] + 1
	xref := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n0000000000 65535 f \n", size)
	for n := 1; n < size; n++ {
		if o, ok := offs[n]; ok {
			fmt.Fprintf(&buf, "%010d 00000 n \n", o)
		} else {
			buf.WriteString("0000000000 65535 f \n")
		}
	}
	fmt.Fprintf(&buf, "trailer\n<</Size %d/Root 1 0 R>>\nstartxref\n%d\n%%%%EOF\n", size, xref)
	return buf.Bytes()
}

// onePage is a document whose only page, 100 by 100 points, draws content.
func onePage(content, resources string, extra map[int]string) []byte {
	objs := map[int]string{
		1: "<</Type/Catalog/Pages 2 0 R" + extra[1] + ">>",
		2: "<</Type/Pages/Kids[3 0 R]/Count 1>>",
		3: "<</Type/Page/Parent 2 0 R/MediaBox[0 0 100 100]/Contents 4 0 R/Resources<<" + resources + ">>>>",
		4: "stream:\n" + content,
	}
	for k, v := range extra {
		if k > 4 {
			objs[k] = v
		}
	}
	return build(objs)
}

func open(tb testing.TB, data []byte, opts ...onepdf.Option) *onepdf.Document {
	tb.Helper()
	d, err := onepdf.OpenBytes(data, opts...)
	if err != nil {
		tb.Fatal(err)
	}
	return d
}
