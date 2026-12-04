package onepdf

import (
	"bytes"
	"compress/zlib"
	"context"
	"fmt"
	"recursiveai.org/go/onepdf/device"
	"recursiveai.org/go/onepdf/internal/pagetext"
	"recursiveai.org/go/onepdf/internal/textlayout"
	"strings"
)

// pdfBuilder writes small, well-formed PDFs for tests: classic tables, xref
// streams, object streams, incremental updates and hybrid files.
type pdfBuilder struct {
	buf bytes.Buffer
}

func newPDF(version string) *pdfBuilder {
	b := &pdfBuilder{}
	fmt.Fprintf(&b.buf, "%%PDF-%s\n", version)
	return b
}

// obj writes "n g obj body endobj" and returns its offset.
func (b *pdfBuilder) obj(num, gen int, body string) int {
	off := b.buf.Len()
	fmt.Fprintf(&b.buf, "%d %d obj\n%s\nendobj\n", num, gen, body)
	return off
}

// stream writes a stream object with the extra dictionary entries and data.
func (b *pdfBuilder) stream(num int, extra string, data []byte) int {
	off := b.buf.Len()
	fmt.Fprintf(&b.buf, "%d 0 obj\n<</Length %d%s>>\nstream\n", num, len(data), extra)
	b.buf.Write(data)
	b.buf.WriteString("\nendstream\nendobj\n")
	return off
}

// table writes a cross-reference table with one subsection per run of
// consecutive numbers in offs, a trailer and startxref, and returns the offset of the table.
func (b *pdfBuilder) table(offs map[int]int, trailer string) int {
	start := b.buf.Len()
	b.buf.WriteString("xref\n")
	nums := sortedKeys(offs)
	for i := 0; i < len(nums); {
		j := i
		for j+1 < len(nums) && nums[j+1] == nums[j]+1 {
			j++
		}
		fmt.Fprintf(&b.buf, "%d %d\n", nums[i], j-i+1)
		for k := i; k <= j; k++ {
			if nums[k] == 0 {
				b.buf.WriteString("0000000000 65535 f \n")
			} else {
				fmt.Fprintf(&b.buf, "%010d 00000 n \n", offs[nums[k]])
			}
		}
		i = j + 1
	}
	fmt.Fprintf(&b.buf, "trailer\n<<%s>>\nstartxref\n%d\n%%%%EOF\n", trailer, start)
	return start
}

func sortedKeys(m map[int]int) []int {
	out := make([]int, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

func (b *pdfBuilder) bytes() []byte { return b.buf.Bytes() }

// minimalPDF is one page: catalog 1, pages 2, page 3, contents 4.
func minimalPDF() []byte {
	b := newPDF("1.7")
	offs := map[int]int{0: 0}
	offs[1] = b.obj(1, 0, "<</Type /Catalog/Pages 2 0 R>>")
	offs[2] = b.obj(2, 0, "<</Type /Pages/Kids [3 0 R]/Count 1>>")
	offs[3] = b.obj(3, 0, "<</Type /Page/Parent 2 0 R/MediaBox [0 0 200 200]/Contents 4 0 R>>")
	offs[4] = b.stream(4, "", []byte("BT ET"))
	b.table(offs, "/Size 5/Root 1 0 R")
	return b.bytes()
}

func zlibBytes(data []byte) []byte {
	var buf bytes.Buffer
	w := zlib.NewWriter(&buf)
	w.Write(data)
	w.Close()
	return buf.Bytes()
}

// objStmPDF builds a PDF 1.5 file whose catalog, pages and page live in object
// stream 4 and whose cross-reference data is stream 5.
func objStmPDF(members []string, nums []int, compress bool) []byte {
	var hdr, body strings.Builder
	for i, m := range members {
		fmt.Fprintf(&hdr, "%d %d ", nums[i], body.Len())
		body.WriteString(m + "\n")
	}
	data := []byte(hdr.String() + body.String())
	extra := fmt.Sprintf("/Type /ObjStm/N %d/First %d", len(members), hdr.Len())
	if compress {
		data = zlibBytes(data)
		extra += "/Filter /FlateDecode"
	}
	b := newPDF("1.5")
	off4 := b.stream(4, extra, data)
	// xref stream: W [1 2 1], entries for 0..5
	var x bytes.Buffer
	put := func(t, a, c int) { x.Write([]byte{byte(t), byte(a >> 8), byte(a), byte(c)}) }
	put(0, 0, 255)
	for n := 1; n <= 3; n++ {
		idx := 0
		for i, m := range nums {
			if m == n {
				idx = i
			}
		}
		put(2, 4, idx)
	}
	put(1, off4, 0)
	off5 := b.buf.Len()
	put(1, off5, 0)
	xd := zlibBytes(x.Bytes())
	b.stream(5, "/Type /XRef/Size 6/W [1 2 1]/Root 1 0 R/Filter /FlateDecode", xd)
	fmt.Fprintf(&b.buf, "startxref\n%d\n%%%%EOF\n", off5)
	return b.bytes()
}

// rootPage is the text of a page read through the shared extraction device.
type rootPage struct{ text string }

func (r *rootPage) Text() string { return r.text }

// rootText extracts a page's text through the extraction device and layout engine, which the
// text package wraps (this package cannot import it).
func rootText(p *Page) (*rootPage, error) {
	dev := pagetext.NewDevice()
	if lim := p.doc.limits.MaxGlyphs; lim < 0 {
		dev.MaxGlyphs = 0
	} else if lim > 0 {
		dev.MaxGlyphs = lim
	}
	err := p.InterpretContext(context.Background(), dev, WithBox(device.CropBox), WithRotation(true), WithUserUnit(false), WithScale(1),
		WithAnnotations(AnnotationsNone), WithGlyphOutlines(false))
	if err != nil {
		return nil, err
	}
	glyphs, w, h, overflow := dev.Result()
	if overflow {
		return nil, limitErr("glyphs per page", int64(dev.MaxGlyphs))
	}
	o := textlayout.DefaultOptions()
	o.UseStructureTree, o.DetectHeadersAndFooters = false, false
	res := textlayout.Analyze(textlayout.Input{Index: p.index, Width: w, Height: h, Glyphs: glyphs}, o)
	return &rootPage{text: textlayout.ReadingText(res.Blocks, &o)}, nil
}
