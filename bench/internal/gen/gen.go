// Package gen writes the workload PDFs of the benchmark module. Every file is
// built from a fixed seed with a small writer of its own, so the inputs are
// byte-identical on every machine and do not depend on any library under test.
package gen

import (
	"bytes"
	"fmt"
	"strings"
)

// Builder collects indirect objects and writes a classic cross-reference file.
type Builder struct {
	objs [][]byte
	// Info, when non-zero, is the object number written as the trailer's /Info.
	Info int
}

// Reserve allocates an object number to fill in later with Set.
func (b *Builder) Reserve() int {
	b.objs = append(b.objs, nil)
	return len(b.objs)
}

// Set stores the body of a reserved object.
func (b *Builder) Set(n int, body string) { b.objs[n-1] = []byte(body) }

// Add stores a new object and returns its number.
func (b *Builder) Add(body string) int {
	n := b.Reserve()
	b.Set(n, body)
	return n
}

// Stream stores a stream object; dict holds the entries without the Length.
func (b *Builder) Stream(dict string, data []byte) int {
	var s bytes.Buffer
	fmt.Fprintf(&s, "<<%s/Length %d>>\nstream\n", dict, len(data))
	s.Write(data)
	s.WriteString("\nendstream")
	return b.Add(s.String())
}

// StreamZ stores a stream. Streams are written unfiltered here; the command
// that writes the inputs compresses them (see cmd/gen), so no deflate code of
// a library under test or of the standard library decides what the files hold.
func (b *Builder) StreamZ(data []byte) int { return b.Stream("", data) }

// Bytes writes the file with the given catalog object.
func (b *Builder) Bytes(root int) []byte {
	var out bytes.Buffer
	out.WriteString("%PDF-1.7\n%\xe2\xe3\xcf\xd3\n")
	offs := make([]int, len(b.objs))
	for i, o := range b.objs {
		offs[i] = out.Len()
		fmt.Fprintf(&out, "%d 0 obj\n", i+1)
		out.Write(o)
		out.WriteString("\nendobj\n")
	}
	xref := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(b.objs)+1)
	for _, o := range offs {
		fmt.Fprintf(&out, "%010d 00000 n \n", o)
	}
	info := ""
	if b.Info != 0 {
		info = fmt.Sprintf("/Info %d 0 R", b.Info)
	}
	fmt.Fprintf(&out, "trailer\n<</Size %d/Root %d 0 R%s>>\nstartxref\n%d\n%%%%EOF\n", len(b.objs)+1, root, info, xref)
	return out.Bytes()
}

// rng is a fixed linear congruential generator.
type rng uint32

func (r *rng) next() uint32 {
	*r = *r*1664525 + 1013904223
	return uint32(*r >> 8)
}

var vocabulary = strings.Fields(`able about above across after again against almost along already also always among
amount ancient animal another answer around artist author balance basic because before behind better between
border bridge bright broken budget button camera carbon castle center chance change charge choice circle
clever coffee column common copper corner country course create custom danger decade degree design detail
dinner doctor double dragon driven during eagle earth easily effort empire engine enough entire escape
evening exact fabric family famous farmer father figure finger flight flower forest friend future garden
gather gentle global golden ground guitar harbor health heavy hidden honest island jacket jungle kernel`)

// Text is a generated document together with the words it shows.
type Text struct {
	PDF   []byte
	Pages int
	// Words lists, per page, every word shown, in reading order.
	Words [][]string
}

func pageLines(r *rng, page, lines, perLine int) ([]string, []string) {
	var out, words []string
	for l := 0; l < lines; l++ {
		var ws []string
		if l == 0 {
			ws = append(ws, "page", fmt.Sprintf("p%d", page+1))
		}
		for len(ws) < perLine {
			ws = append(ws, vocabulary[int(r.next())%len(vocabulary)])
		}
		out = append(out, strings.Join(ws, " "))
		words = append(words, ws...)
	}
	return out, words
}

// Metadata strings that TextDocMeta writes, in the Info dictionary and the XMP packet.
const (
	MetaTitle  = "Benchmark Report 2026"
	MetaAuthor = "Ada Lovelace"
)

// TextDoc is a born-digital document: Helvetica text in lines of ten words.
func TextDoc(pages, lines int, seed uint32) Text { return textDoc(pages, lines, seed, false) }

// TextDocMeta is TextDoc with an Info dictionary (Title, Author, Subject,
// Keywords, Creator, Producer, dates) and an XMP packet that repeats the title
// and the author.
func TextDocMeta(pages, lines int, seed uint32) Text { return textDoc(pages, lines, seed, true) }

func textDoc(pages, lines int, seed uint32, meta bool) Text {
	r := rng(seed)
	var b Builder
	cat, tree := b.Reserve(), b.Reserve()
	font := b.Add("<</Type/Font/Subtype/Type1/BaseFont/Helvetica/Encoding/WinAnsiEncoding>>")
	t := Text{Pages: pages}
	var kids []string
	for p := 0; p < pages; p++ {
		ls, ws := pageLines(&r, p, lines, 10)
		var c strings.Builder
		c.WriteString("BT /F1 10 Tf 12 TL 40 760 Td\n")
		for _, l := range ls {
			fmt.Fprintf(&c, "(%s) Tj T*\n", l)
		}
		c.WriteString("ET\n")
		content := b.StreamZ([]byte(c.String()))
		pg := b.Add(fmt.Sprintf("<</Type/Page/Parent %d 0 R/MediaBox[0 0 612 792]/Resources<</Font<</F1 %d 0 R>>>>/Contents %d 0 R>>", tree, font, content))
		kids = append(kids, fmt.Sprintf("%d 0 R", pg))
		t.Words = append(t.Words, ws)
	}
	b.Set(tree, fmt.Sprintf("<</Type/Pages/Kids[%s]/Count %d>>", strings.Join(kids, " "), pages))
	catExtra := ""
	if meta {
		b.Info = b.Add("<</Title(" + MetaTitle + ")/Author(" + MetaAuthor + ")/Subject(Generated workload)/Keywords(bench, text, metadata)/Creator(onepdf bench generator)/Producer(onepdf bench)/CreationDate(D:20260101120000Z)/ModDate(D:20260102120000Z)>>")
		xmp := `<?xpacket begin="" id="W5M0MpCehiHzreSzNTczkc9d"?><x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description rdf:about="" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:pdf="http://ns.adobe.com/pdf/1.3/" xmlns:xmp="http://ns.adobe.com/xap/1.0/"><dc:title><rdf:Alt><rdf:li xml:lang="x-default">` + MetaTitle + `</rdf:li></rdf:Alt></dc:title><dc:creator><rdf:Seq><rdf:li>` + MetaAuthor + `</rdf:li></rdf:Seq></dc:creator><pdf:Producer>onepdf bench</pdf:Producer><xmp:CreatorTool>onepdf bench generator</xmp:CreatorTool><xmp:CreateDate>2026-01-01T12:00:00Z</xmp:CreateDate></rdf:Description></rdf:RDF></x:xmpmeta><?xpacket end="w"?>`
		m := b.Stream("/Type/Metadata/Subtype/XML", []byte(xmp))
		catExtra = fmt.Sprintf("/Metadata %d 0 R", m)
	}
	b.Set(cat, fmt.Sprintf("<</Type/Catalog/Pages %d 0 R%s>>", tree, catExtra))
	t.PDF = b.Bytes(cat)
	return t
}

// CJK is a document of Han characters in a non-embedded Type 0 font with the
// UniGB-UCS2-H encoding and an identity /ToUnicode map.
func CJK(pages, lines int, seed uint32) (pdf []byte, text [][]string) {
	r := rng(seed)
	var b Builder
	cat, tree := b.Reserve(), b.Reserve()
	tu := b.Stream("", []byte("/CIDInit /ProcSet findresource begin 12 dict begin begincmap\n/CMapName /Adobe-Identity-UCS def /CMapType 2 def\n1 begincodespacerange <0000> <FFFF> endcodespacerange\n1 beginbfrange <0000> <FFFF> <0000> endbfrange\nendcmap CMapName currentdict /CMap defineresource pop end end\n"))
	cid := b.Add("<</Type/Font/Subtype/CIDFontType0/BaseFont/STSong-Light/CIDSystemInfo<</Registry(Adobe)/Ordering(GB1)/Supplement 2>>/DW 1000>>")
	font := b.Add(fmt.Sprintf("<</Type/Font/Subtype/Type0/BaseFont/STSong-Light/Encoding/UniGB-UCS2-H/DescendantFonts[%d 0 R]/ToUnicode %d 0 R>>", cid, tu))
	var kids []string
	for p := 0; p < pages; p++ {
		var c strings.Builder
		c.WriteString("BT /F1 12 Tf 14 TL 40 760 Td\n")
		var pl []string
		for l := 0; l < lines; l++ {
			var hex strings.Builder
			var plain strings.Builder
			for i := 0; i < 36; i++ {
				ch := rune(0x4E00 + int(r.next())%400)
				fmt.Fprintf(&hex, "%04X", ch)
				plain.WriteRune(ch)
			}
			fmt.Fprintf(&c, "<%s> Tj T*\n", hex.String())
			pl = append(pl, plain.String())
		}
		c.WriteString("ET\n")
		content := b.StreamZ([]byte(c.String()))
		pg := b.Add(fmt.Sprintf("<</Type/Page/Parent %d 0 R/MediaBox[0 0 612 792]/Resources<</Font<</F1 %d 0 R>>>>/Contents %d 0 R>>", tree, font, content))
		kids = append(kids, fmt.Sprintf("%d 0 R", pg))
		text = append(text, pl)
	}
	b.Set(tree, fmt.Sprintf("<</Type/Pages/Kids[%s]/Count %d>>", strings.Join(kids, " "), pages))
	b.Set(cat, fmt.Sprintf("<</Type/Catalog/Pages %d 0 R>>", tree))
	return b.Bytes(cat), text
}

// Broken is a copy of doc whose startxref points nowhere, so a reader has to
// rebuild the cross-reference data by scanning.
func Broken(doc []byte) []byte {
	i := bytes.LastIndex(doc, []byte("startxref"))
	out := append([]byte(nil), doc[:i]...)
	return append(out, []byte("startxref\n7\n%%EOF\n")...)
}

// onePage wraps one content stream and a font resource into a document.
func onePage(content string, fontDict string) []byte {
	var b Builder
	cat, tree := b.Reserve(), b.Reserve()
	cs := b.StreamZ([]byte(content))
	res := ""
	if fontDict != "" {
		res = "/Font<</F1" + fontDict + ">>"
	}
	pg := b.Add(fmt.Sprintf("<</Type/Page/Parent %d 0 R/MediaBox[0 0 612 792]/Resources<<%s>>/Contents %d 0 R>>", tree, res, cs))
	b.Set(tree, fmt.Sprintf("<</Type/Pages/Kids[%d 0 R]/Count 1>>", pg))
	b.Set(cat, fmt.Sprintf("<</Type/Catalog/Pages %d 0 R>>", tree))
	return b.Bytes(cat)
}

// VectorPage is a map-like page of n short curved and straight paths with
// changing colours.
func VectorPage(n int) []byte {
	r := rng(12345)
	f := func() float64 { return float64(r.next()&0xffff) / 655.35 }
	var s strings.Builder
	for i := 0; i < n; i++ {
		fmt.Fprintf(&s, "%.2f %.2f %.2f rg %.2f %.2f %.2f RG %.1f w\n", f()/100, f()/100, f()/100, f()/100, f()/100, f()/100, f()/50)
		fmt.Fprintf(&s, "%.2f %.2f m %.2f %.2f l %.2f %.2f %.2f %.2f %.2f %.2f c ", f(), f(), f(), f(), f(), f(), f(), f(), f(), f())
		if i%3 == 0 {
			s.WriteString("h b\n")
		} else {
			s.WriteString("S\n")
		}
	}
	return onePage(s.String(), "")
}

// TextPage is a dense text page: 70 lines of Courier with kerning arrays.
func TextPage() []byte {
	var s strings.Builder
	s.WriteString("BT /F1 9 Tf 10 TL 10 780 Td\n")
	for i := 0; i < 70; i++ {
		fmt.Fprintf(&s, "[(The quick brown fox) -20 ( jumps over the lazy dog, line %d of the page,) 15 ( again and again until the end.)] TJ T*\n", i)
	}
	s.WriteString("ET\n")
	return onePage(s.String(), "<</Type/Font/Subtype/Type1/BaseFont/Courier>>")
}

// Form is one page with n text fields without appearance streams.
func Form(n int) []byte {
	var b Builder
	cat, tree := b.Reserve(), b.Reserve()
	page := b.Reserve()
	helv := b.Add("<</Type/Font/Subtype/Type1/BaseFont/Helvetica/Encoding/WinAnsiEncoding>>")
	var fields, annots []string
	for i := 0; i < n; i++ {
		x, y := 40+(i%2)*270, 740-(i/2)*14
		w := b.Add(fmt.Sprintf("<</Type/Annot/Subtype/Widget/FT/Tx/T(f%d)/F 4/Rect[%d %d %d %d]/DA(/Helv 9 Tf 0 g)/P %d 0 R>>", i, x, y, x+250, y+12, page))
		fields = append(fields, fmt.Sprintf("%d 0 R", w))
		annots = append(annots, fmt.Sprintf("%d 0 R", w))
	}
	b.Set(page, fmt.Sprintf("<</Type/Page/Parent %d 0 R/MediaBox[0 0 612 792]/Annots[%s]>>", tree, strings.Join(annots, " ")))
	b.Set(tree, fmt.Sprintf("<</Type/Pages/Kids[%d 0 R]/Count 1>>", page))
	b.Set(cat, fmt.Sprintf("<</Type/Catalog/Pages %d 0 R/AcroForm<</Fields[%s]/DA(/Helv 9 Tf 0 g)/DR<</Font<</Helv %d 0 R>>>>>>>>", tree, strings.Join(fields, " "), helv))
	return b.Bytes(cat)
}
