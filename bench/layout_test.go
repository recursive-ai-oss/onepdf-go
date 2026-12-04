package bench

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/go-pdf/fpdf"
	"github.com/johnfercher/maroto/v2"
	"github.com/johnfercher/maroto/v2/pkg/components/col"
	"github.com/johnfercher/maroto/v2/pkg/components/row"
	"github.com/johnfercher/maroto/v2/pkg/components/text"
	"github.com/johnfercher/maroto/v2/pkg/config"
	"github.com/johnfercher/maroto/v2/pkg/consts/align"
	"github.com/johnfercher/maroto/v2/pkg/consts/border"
	"github.com/johnfercher/maroto/v2/pkg/consts/fontstyle"
	"github.com/johnfercher/maroto/v2/pkg/consts/pagesize"
	"github.com/johnfercher/maroto/v2/pkg/core/entity"
	"github.com/johnfercher/maroto/v2/pkg/props"
	"github.com/signintech/gopdf"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/device"
	"recursiveai.org/go/onepdf/layout"
	onetext "recursiveai.org/go/onepdf/text"
)

// A block is one piece of a layout workload. Every engine builds the same
// sequence of blocks with its own flow, fonts and page breaks.
type block struct {
	kind int // 0 heading, 1 paragraph, 2 table
	text string
	rows [][]string
}

var tableHead = []string{"No", "Name", "Note", "Total"}

func tableRows(n int) [][]string {
	rows := make([][]string, 0, n)
	for i := 0; i < n; i++ {
		rows = append(rows, []string{fmt.Sprint(i), "Item name number " + fmt.Sprint(i), "A note of a few words for row " + fmt.Sprint(i), fmt.Sprintf("%d.%02d", i, i%100)})
	}
	return rows
}

func words(n, seed int) string {
	w := make([]string, n)
	for i := range w {
		w[i] = fmt.Sprintf("word%d", (i*7+seed)%37)
	}
	return strings.Join(w, " ")
}

func invoiceBlocks() []block {
	return []block{
		{kind: 0, text: "Invoice 1042"},
		{kind: 1, text: "Bill to: Example Customer, 12 Sample Street, Springfield. " + words(30, 1)},
		{kind: 2, rows: tableRows(40)},
		{kind: 1, text: "Total due within thirty days. " + words(20, 2)},
	}
}

func reportBlocks() []block {
	var bs []block
	for i := 0; i < 74; i++ {
		bs = append(bs, block{kind: 0, text: fmt.Sprintf("Section %d", i)},
			block{kind: 1, text: words(90, i)}, block{kind: 1, text: words(90, i+11)},
			block{kind: 2, rows: tableRows(18)})
	}
	return bs
}

func tableBlocks() []block { return []block{{kind: 2, rows: tableRows(10000)}} }

func bookBlocks() []block {
	bs := make([]block, 0, 2600)
	for i := 0; i < 2600; i++ {
		bs = append(bs, block{kind: 1, text: words(90, 0)})
	}
	return bs
}

// The workloads, with their page sizes in points and margins.
type layoutDoc struct {
	name   string
	blocks []block
	w, h   float64
	margin float64
	marker string // text that must be on the last page
}

func layoutDocs() []layoutDoc {
	return []layoutDoc{
		{"invoice", invoiceBlocks(), 595.28, 841.89, 36, "Total due within thirty days"},
		{"report50", reportBlocks(), 595.28, 841.89, 36, "Item name number 17"},
		{"table10k", tableBlocks(), 595.28, 841.89, 36, "Item name number 9999"},
		{"book500", bookBlocks(), 419.53, 595.28, 40, "word"},
	}
}

// fontPath is the one font every layout row embeds: Liberation Sans Regular,
// the face onepdf's layout uses by default (SIL OFL 1.1, from the fonts module).
func fontPath() string {
	return envOr("BENCH_FONT", "../fonts/data/LiberationSans-Regular.ttf")
}

var (
	fontOnce sync.Once
	fontData []byte
	fontErr  error
)

// fontBytes reads the font once per process; every engine then parses, subsets
// and embeds it on each render, which is the work being timed.
func fontBytes() ([]byte, error) {
	fontOnce.Do(func() { fontData, fontErr = os.ReadFile(fontPath()) })
	return fontData, fontErr
}

// ---- onepdf: the layout engine drawing into the streaming writer ----

type opTarget struct {
	w     *onepdf.DocumentWriter
	fonts map[*layout.FontFace]onepdf.CreatedFont
	page  *onepdf.StreamPage
	cv    opCanvas
	gl    []onepdf.ShapedGlyph
	u16   []int
}

type opCanvas struct {
	layout.CanvasBase
	t *opTarget
}

func (t *opTarget) BeginPage(p layout.PageInfo) layout.Canvas {
	pg, err := t.w.BeginPage(p.Width, p.Height, 0)
	if err != nil {
		panic(err)
	}
	t.page = pg
	t.cv = opCanvas{t: t}
	return &t.cv
}

func (t *opTarget) EndPage() error { return t.page.Commit() }

func (c *opCanvas) font(f *layout.FontFace) onepdf.CreatedFont {
	if cf, ok := c.t.fonts[f]; ok {
		return cf
	}
	ff, err := onepdf.OpenFontFile(f.Data, f.Index)
	if err != nil {
		panic(err)
	}
	cf, err := c.t.w.AddFont(ff)
	if err != nil {
		panic(err)
	}
	c.t.fonts[f] = cf
	return cf
}

func (c *opCanvas) GlyphRun(r *layout.GlyphRun) {
	if len(r.Glyphs) == 0 {
		return
	}
	pg := c.t.page
	pg.SetFont(c.font(r.Font), r.Size)
	pg.SetFillRGB(float64(r.Color.R)/255, float64(r.Color.G)/255, float64(r.Color.B)/255)
	// The writer keeps nothing of the glyph slice, so one buffer serves every run.
	gl := c.t.gl[:0]
	for range r.Glyphs {
		gl = append(gl, onepdf.ShapedGlyph{})
	}
	c.t.gl = gl
	pen := r.Glyphs[0].X
	for i, g := range r.Glyphs {
		gl[i] = onepdf.ShapedGlyph{GID: int(g.ID), DX: float64(g.X-pen) * 1000 / r.Size, DY: float64(-g.Y) * 1000 / r.Size, Advance: g.Advance * 1000 / r.Size}
		pen = g.X + g.Advance
	}
	ascii := true
	for i := 0; i < len(r.Text); i++ {
		if r.Text[i] >= 0x80 {
			ascii = false
			break
		}
	}
	if ascii {
		// A byte offset in ASCII text is already a UTF-16 offset.
		for _, cl := range r.Clusters {
			for i := cl.GlyphStart; i < cl.GlyphEnd && i < len(gl); i++ {
				gl[i].Cluster = cl.TextStart
			}
		}
	} else {
		// UTF-16 offset of every byte of the run's text, built once.
		u16 := c.t.u16[:0]
		for range len(r.Text) + 1 {
			u16 = append(u16, 0)
		}
		c.t.u16 = u16
		n := 0
		for i, ch := range r.Text {
			u16[i] = n
			n++
			if ch >= 0x10000 {
				n++ // a surrogate pair
			}
			for j := i + 1; j < len(r.Text) && !utf8.RuneStart(r.Text[j]); j++ {
				u16[j] = n
			}
		}
		u16[len(r.Text)] = n
		for _, cl := range r.Clusters {
			for i := cl.GlyphStart; i < cl.GlyphEnd && i < len(gl); i++ {
				gl[i].Cluster = u16[cl.TextStart]
			}
		}
	}
	pg.ShowGlyphRun(r.Glyphs[0].X, pg.Height()-r.Y, gl, r.Text)
}

func (c *opCanvas) FillRect(r layout.Frame, col layout.Color) {
	pg := c.t.page
	pg.SetFillRGB(float64(col.R)/255, float64(col.G)/255, float64(col.B)/255)
	pg.Rectangle(r.X, pg.Height()-r.Y-r.H, r.W, r.H)
	pg.Fill(device.NonZero)
}

func (c *opCanvas) Line(x0, y0, x1, y1, width float64, col layout.Color, _ layout.LineStyle) {
	pg := c.t.page
	pg.SetStrokeRGB(float64(col.R)/255, float64(col.G)/255, float64(col.B)/255)
	pg.SetLineWidth(width)
	pg.MoveTo(x0, pg.Height()-y0)
	pg.LineTo(x1, pg.Height()-y1)
	pg.Stroke()
}

func opElement(bs []block) layout.Element {
	col := &layout.Column{Spacing: 4}
	for _, b := range bs {
		switch b.kind {
		case 0:
			col.Items = append(col.Items, layout.Heading{Level: 1, Child: &layout.TextBlock{Paragraph: layout.Paragraph{Spans: []layout.Span{{Text: b.text, Style: layout.TextStyle{Size: 14}}}}}})
		case 1:
			col.Items = append(col.Items, &layout.TextBlock{Paragraph: layout.Paragraph{Spans: []layout.Span{{Text: b.text}}, Align: layout.AlignJustify}})
		case 2:
			t := &layout.Table{
				Columns:     []layout.TableColumn{{Kind: layout.WidthConstant, Width: 50}, {Kind: layout.WidthRelative}, {Kind: layout.WidthRelative}, {Kind: layout.WidthConstant, Width: 60}},
				CellPadding: layout.All(2),
				CellBorder:  layout.AllBorders(0.5, layout.Black),
			}
			var h []*layout.TableCell
			for _, s := range tableHead {
				h = append(h, &layout.TableCell{Content: layout.Text(s)})
			}
			t.Header = []*layout.TableRow{{Cells: h}}
			for _, r := range b.rows {
				var cells []*layout.TableCell
				for _, s := range r {
					cells = append(cells, &layout.TableCell{Content: layout.Text(s)})
				}
				t.Rows = append(t.Rows, &layout.TableRow{Cells: cells})
			}
			col.Items = append(col.Items, t)
		}
	}
	return col
}

func renderOnepdf(d layoutDoc, w io.Writer) (int, error) { return renderOnepdfWith(d, w, false) }

// renderOnepdfUntagged is the information row: the same document with the structure tree
// turned off.
func renderOnepdfUntagged(d layoutDoc, w io.Writer) (int, error) { return renderOnepdfWith(d, w, true) }

func renderOnepdfWith(d layoutDoc, w io.Writer, untagged bool) (int, error) {
	data, err := fontBytes()
	if err != nil {
		return 0, err
	}
	fonts := layout.NewFonts()
	if _, err := fonts.Add(data, layout.FontSpec{Family: "Sans"}); err != nil {
		return 0, err
	}
	fonts.Default = "Sans"
	doc := &layout.Document{Fonts: fonts, Options: layout.Options{Untagged: untagged}, DefaultStyle: layout.TextStyle{Size: 10, LineHeight: 1.2},
		Sections: []*layout.Section{{Size: layout.Size{W: d.w, H: d.h}, Margin: layout.All(d.margin), Content: opElement(d.blocks)}}}
	pw := onepdf.NewDocumentWriter(w, onepdf.WithDocumentID(fixedID))
	t := &opTarget{w: pw, fonts: map[*layout.FontFace]onepdf.CreatedFont{}}
	if _, err := doc.Render(t); err != nil {
		return 0, err
	}
	if err := pw.Finish(); err != nil {
		return 0, err
	}
	return pw.PageCount(), nil
}

// ---- fpdf ----

func renderFpdf(d layoutDoc, w io.Writer) (int, error) {
	p := fpdf.NewCustom(&fpdf.InitType{UnitStr: "pt", Size: fpdf.SizeType{Wd: d.w, Ht: d.h}})
	p.SetMargins(d.margin, d.margin, d.margin)
	p.SetAutoPageBreak(true, d.margin)
	data, err := fontBytes()
	if err != nil {
		return 0, err
	}
	p.AddUTF8FontFromBytes("lib", "", data)
	p.AddPage()
	p.SetFont("lib", "", 10)
	cw := d.w - 2*d.margin
	widths := []float64{50, (cw - 110) / 2, (cw - 110) / 2, 60}
	for _, b := range d.blocks {
		switch b.kind {
		case 0:
			p.SetFont("lib", "", 14)
			p.CellFormat(0, 18, b.text, "", 1, "L", false, 0, "")
			p.SetFont("lib", "", 10)
		case 1:
			p.MultiCell(0, 12, b.text, "", "J", false)
			p.Ln(4)
		case 2:
			for _, r := range append([][]string{tableHead}, b.rows...) {
				if p.GetY()+14 > d.h-d.margin {
					p.AddPage()
				}
				for i, s := range r {
					p.CellFormat(widths[i], 14, s, "1", 0, "L", false, 0, "")
				}
				p.Ln(-1)
			}
			p.Ln(4)
		}
	}
	if err := p.Error(); err != nil {
		return 0, err
	}
	n := p.PageCount()
	return n, p.Output(w)
}

// ---- gopdf ----

func renderGopdf(d layoutDoc, w io.Writer) (int, error) {
	var p gopdf.GoPdf
	p.Start(gopdf.Config{Unit: gopdf.UnitPT, PageSize: gopdf.Rect{W: d.w, H: d.h}})
	data, err := fontBytes()
	if err != nil {
		return 0, err
	}
	if err := p.AddTTFFontData("serif", data); err != nil {
		return 0, err
	}
	if err := p.SetFont("serif", "", 10); err != nil {
		return 0, err
	}
	pages := 1
	p.AddPage()
	p.SetXY(d.margin, d.margin)
	cw := d.w - 2*d.margin
	widths := []float64{50, (cw - 110) / 2, (cw - 110) / 2, 60}
	newPage := func() { p.AddPage(); pages++; p.SetXY(d.margin, d.margin) }
	for _, b := range d.blocks {
		switch b.kind {
		case 0:
			if p.GetY()+20 > d.h-d.margin {
				newPage()
			}
			_ = p.SetFont("serif", "", 14)
			if err := p.Cell(&gopdf.Rect{W: cw, H: 18}, b.text); err != nil {
				return 0, err
			}
			p.SetXY(d.margin, p.GetY()+18)
			_ = p.SetFont("serif", "", 10)
		case 1:
			lines, err := p.SplitTextWithWordWrap(b.text, cw)
			if err != nil {
				return 0, err
			}
			for _, l := range lines {
				if p.GetY()+12 > d.h-d.margin {
					newPage()
				}
				p.SetX(d.margin)
				if err := p.Cell(&gopdf.Rect{W: cw, H: 12}, l); err != nil {
					return 0, err
				}
				p.SetXY(d.margin, p.GetY()+12)
			}
			p.SetXY(d.margin, p.GetY()+4)
		case 2:
			for _, r := range append([][]string{tableHead}, b.rows...) {
				if p.GetY()+14 > d.h-d.margin {
					newPage()
				}
				x, y := d.margin, p.GetY()
				for i, s := range r {
					p.SetXY(x+2, y+2)
					if err := p.Cell(&gopdf.Rect{W: widths[i] - 4, H: 10}, s); err != nil {
						return 0, err
					}
					p.RectFromUpperLeftWithStyle(x, y, widths[i], 14, "D")
					x += widths[i]
				}
				p.SetXY(d.margin, y+14)
			}
			p.SetXY(d.margin, p.GetY()+4)
		}
	}
	_, err = p.WriteTo(w)
	return pages, err
}

// ---- maroto ----

// marotoFont is maroto's documented entity.CustomFont for the shared font.
type marotoFont struct{ data []byte }

func (marotoFont) GetFamily() string        { return "lib" }
func (marotoFont) GetStyle() fontstyle.Type { return fontstyle.Normal }
func (marotoFont) GetFile() string          { return "" }
func (f marotoFont) GetBytes() []byte       { return f.data }

func pageSizeFor(d layoutDoc) pagesize.Type {
	if d.w < 500 {
		return pagesize.A5
	}
	return pagesize.A4
}

func renderMaroto(d layoutDoc, w io.Writer) (int, error) {
	data, err := fontBytes()
	if err != nil {
		return 0, err
	}
	custom := []entity.CustomFont{marotoFont{data}}
	mm := d.margin * 25.4 / 72
	cfg := config.NewBuilder().
		WithCustomFonts(custom).
		WithPageSize(pageSizeFor(d)).
		WithLeftMargin(mm).WithRightMargin(mm).WithTopMargin(mm).WithBottomMargin(mm).
		WithDefaultFont(&props.Font{Family: "lib", Size: 10}).
		Build()
	m := maroto.New(cfg)
	for _, b := range d.blocks {
		switch b.kind {
		case 0:
			m.AddRows(row.New(7).Add(col.New(12).Add(text.New(b.text, props.Text{Size: 14}))))
		case 1:
			m.AddAutoRow(col.New(12).Add(text.New(b.text, props.Text{Align: align.Justify})))
		case 2:
			for _, r := range append([][]string{tableHead}, b.rows...) {
				m.AddRow(5,
					col.New(1).Add(text.New(r[0], props.Text{})).WithStyle(&props.Cell{BorderType: border.Full}),
					col.New(5).Add(text.New(r[1], props.Text{})).WithStyle(&props.Cell{BorderType: border.Full}),
					col.New(5).Add(text.New(r[2], props.Text{})).WithStyle(&props.Cell{BorderType: border.Full}),
					col.New(1).Add(text.New(r[3], props.Text{})).WithStyle(&props.Cell{BorderType: border.Full}))
			}
		}
	}
	doc, err := m.Generate()
	if err != nil {
		return 0, err
	}
	_, err = w.Write(doc.GetBytes())
	return -1, err // maroto does not report a page count
}

var layoutEngines = []struct {
	name   string
	render func(layoutDoc, io.Writer) (int, error)
}{
	{"onepdf", renderOnepdf}, {"onepdf-untagged", renderOnepdfUntagged}, {"fpdf", renderFpdf}, {"gopdf", renderGopdf}, {"maroto", renderMaroto},
}

// checkLayoutOutput reads a rendered document back with onepdf: it must open,
// its last page must hold the marker text, and its page count must be within
// a factor of two of the reference's (engines flow text differently).
func checkLayoutOutput(out []byte, d layoutDoc, refPages int) (int, error) {
	doc, err := onepdf.OpenBytes(out)
	if err != nil {
		return 0, err
	}
	n := doc.PageCount()
	pg, err := doc.Page(n - 1)
	if err != nil {
		return n, err
	}
	pt, err := onetext.Page(pg)
	if err != nil {
		return n, err
	}
	if !strings.Contains(squash(pt.Text()), squash(d.marker)) {
		return n, fmt.Errorf("last page does not contain %q", d.marker)
	}
	if refPages > 0 && (n*2 < refPages || n > refPages*2) {
		return n, fmt.Errorf("%d pages against %d for onepdf", n, refPages)
	}
	return n, nil
}

func BenchmarkLayout(b *testing.B) {
	for _, d := range layoutDocs() {
		var ref int
		for _, e := range layoutEngines {
			b.Run(d.name+"/"+e.name, func(b *testing.B) {
				var buf bytes.Buffer
				if _, err := e.render(d, &buf); err != nil {
					if e.name == "onepdf" {
						b.Fatal(err)
					}
					na(b, "cannot build the document: "+err.Error())
				}
				n, err := checkLayoutOutput(buf.Bytes(), d, ref)
				if err != nil {
					if e.name == "onepdf" {
						b.Fatal(err)
					}
					na(b, "output does not match: "+err.Error())
				}
				if e.name == "onepdf" {
					ref = n
				}
				b.ReportAllocs()
				for b.Loop() {
					if _, err := e.render(d, &discard{}); err != nil {
						b.Fatal(err)
					}
				}
				b.ReportMetric(float64(n), "pages")
				b.ReportMetric(float64(buf.Len()), "pdf-bytes")
			})
		}
	}
}

// BenchmarkLayoutConcurrent builds 32 invoices at once, one goroutine each.
func BenchmarkLayoutConcurrent(b *testing.B) {
	d := layoutDocs()[0]
	for _, e := range layoutEngines {
		b.Run("invoice32/"+e.name, func(b *testing.B) {
			var buf bytes.Buffer
			if _, err := e.render(d, &buf); err != nil {
				na(b, "cannot build the document: "+err.Error())
			}
			if _, err := checkLayoutOutput(buf.Bytes(), d, 0); err != nil {
				na(b, "output does not match: "+err.Error())
			}
			b.ReportAllocs()
			for b.Loop() {
				var wg sync.WaitGroup
				errs := make(chan error, 32)
				for i := 0; i < 32; i++ {
					wg.Add(1)
					go func() {
						defer wg.Done()
						if _, err := e.render(d, &discard{}); err != nil {
							errs <- err
						}
					}()
				}
				wg.Wait()
				close(errs)
				if err := <-errs; err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
