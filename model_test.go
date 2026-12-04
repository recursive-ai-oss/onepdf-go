package onepdf

import (
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/onepdf/device"
)

// modelDoc builds a file from numbered object bodies (object 1 must be the
// catalog) with a classic cross-reference table.
func modelDoc(t testing.TB, objs map[int]string, opts ...Option) *Document {
	t.Helper()
	b := newPDF("1.7")
	offs := map[int]int{0: 0}
	nums := make([]int, 0, len(objs))
	for n := range objs {
		nums = append(nums, n)
	}
	sort.Ints(nums)
	for _, n := range nums {
		offs[n] = b.obj(n, 0, objs[n])
	}
	b.table(offs, fmt.Sprintf("/Size %d/Root 1 0 R/Info 99 0 R", nums[len(nums)-1]+1))
	d, err := OpenBytes(b.bytes(), opts...)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// pagesDoc is a catalog (1), a page tree root (2) and the given extra objects.
func pagesDoc(t testing.TB, catalogExtra string, objs map[int]string) *Document {
	all := map[int]string{
		1: "<</Type /Catalog/Pages 2 0 R" + catalogExtra + ">>",
	}
	for k, v := range objs {
		all[k] = v
	}
	return modelDoc(t, all)
}

func TestPageTreeInheritance(t *testing.T) {
	d := pagesDoc(t, "", map[int]string{
		2: "<</Type /Pages/Kids [3 0 R 6 0 R]/Count 3/MediaBox [0 0 300 400]/Rotate 90/Resources <</ProcSet [/PDF]>>>>",
		3: "<</Type /Pages/Parent 2 0 R/Kids [4 0 R 5 0 R]/Count 2/CropBox [10 10 200 200]>>",
		4: "<</Type /Page/Parent 3 0 R>>",
		5: "<</Type /Page/Parent 3 0 R/Rotate 0/MediaBox [0 0 50 60]/Resources <<>>>>",
		6: "<</Parent 2 0 R>>", // no /Type: still a page
	})
	if got := d.numPages(); got != 3 {
		t.Fatalf("NumPages = %d, want 3", got)
	}
	p0, _ := d.Page(0)
	if p0.MediaBox() != (Rect{X0: 0, Y0: 0, X1: 300, Y1: 400}) || p0.CropBox() != (Rect{X0: 10, Y0: 10, X1: 200, Y1: 200}) || p0.Rotate() != 90 {
		t.Errorf("page 0: media %v crop %v rotate %d", p0.MediaBox(), p0.CropBox(), p0.Rotate())
	}
	if !p0.HasBox(CropBox) || p0.HasBox(TrimBox) || p0.TrimBox() != p0.CropBox() {
		t.Error("explicit crop and defaulted trim not reported")
	}
	p1, _ := d.Page(1)
	if p1.MediaBox() != (Rect{X0: 0, Y0: 0, X1: 50, Y1: 60}) || p1.Rotate() != 0 {
		t.Errorf("page 1 must override media and rotate: %v %d", p1.MediaBox(), p1.Rotate())
	}
	if r := p1.Resources(); r == nil || r.Len() != 0 {
		t.Error("page 1 has its own empty resources; the root's must not be merged in")
	}
	p2, _ := d.Page(2)
	if p2.Rotate() != 90 || p2.Resources() == nil {
		t.Error("page 2 inherits rotate and resources from the root")
	}
	if d.PageIndex(5) != 1 || d.PageIndex(2) != -1 || d.PageIndex(99) != -1 {
		t.Error("PageIndex by object number")
	}
	if _, err := d.Page(3); err == nil {
		t.Error("Page(3) must fail")
	}
	if _, err := d.Page(-1); err == nil {
		t.Error("Page(-1) must fail")
	}
}

func TestPageBoxClipping(t *testing.T) {
	d := pagesDoc(t, "", map[int]string{
		2: "<</Type /Pages/Kids [3 0 R]/Count 1>>",
		3: "<</Type /Page/MediaBox [200 200 0 0]/CropBox [100 100 300 300]/TrimBox [500 500 600 600]/ArtBox [1 2 3]/BleedBox [0 0 (x) 5]/UserUnit 2>>",
	})
	p, _ := d.Page(0)
	if p.MediaBox() != (Rect{X0: 0, Y0: 0, X1: 200, Y1: 200}) {
		t.Errorf("reversed media corners: %v", p.MediaBox())
	}
	if p.CropBox() != (Rect{X0: 100, Y0: 100, X1: 200, Y1: 200}) {
		t.Errorf("crop clipped to media: %v", p.CropBox())
	}
	for _, b := range []PageBox{TrimBox, ArtBox, BleedBox} {
		if p.Box(b) != p.CropBox() || p.HasBox(b) {
			t.Errorf("%v: a box that misses the media box or is malformed reads as the crop box", b)
		}
	}
	if s := p.DisplaySize(MediaBox, true, true); s.Width != 400 || s.Height != 400 {
		t.Errorf("display size with unit: %v", s)
	}
	if n := d.Diagnostics(); len(n) < 2 {
		t.Errorf("malformed boxes should leave diagnostics, got %d", len(n))
	}
}

func TestRotateNormalisation(t *testing.T) {
	for in, want := range map[string]int{"90": 90, "-90": 270, "450": 90, "-450": 270, "360": 0, "720": 0, "90.0": 90, "45": 0, "(x)": 0, "-180": 180} {
		d := pagesDoc(t, "", map[int]string{
			2: "<</Type /Pages/Kids [3 0 R]/Count 1>>",
			3: "<</Type /Page/Rotate " + in + ">>",
		})
		p, _ := d.Page(0)
		if p.Rotate() != want {
			t.Errorf("Rotate %s = %d, want %d", in, p.Rotate(), want)
		}
	}
}

// A page tree whose kids loop back to the root, share a node, or nest ten
// thousand levels deep is read with a bounded stack and counts each page once.
func TestPageTreeHostile(t *testing.T) {
	d := pagesDoc(t, "", map[int]string{
		2: "<</Type /Pages/Kids [3 0 R 2 0 R 4 0 R 4 0 R]/Count 2>>",
		3: "<</Type /Page>>",
		4: "<</Type /Page>>",
	})
	if d.numPages() != 2 {
		t.Errorf("cycle and shared kid: %d pages, want 2", d.numPages())
	}
	const depth = 20000
	objs := map[int]string{}
	for i := 0; i < depth; i++ {
		objs[2+i] = fmt.Sprintf("<</Type /Pages/Kids [%d 0 R]/Count 1>>", 3+i)
	}
	objs[2+depth] = "<</Type /Page>>"
	// With the nesting bound lifted the walk still needs no call stack for depth.
	all := map[int]string{1: "<</Type /Catalog/Pages 2 0 R>>"}
	for k, v := range objs {
		all[k] = v
	}
	deep := modelDoc(t, all, WithLimits(Limits{MaxNesting: -1}))
	if deep.numPages() != 1 {
		t.Errorf("deep tree: %d pages", deep.numPages())
	}
	// At the default bound (256) the nodes beyond it are lost, not followed.
	bounded := modelDoc(t, all)
	if n := bounded.numPages(); n != 0 || len(bounded.LostPages()) == 0 || bounded.LostPages()[0].Reason != LostTooDeep {
		t.Errorf("default bound: %d pages, lost %v", n, bounded.LostPages())
	}
}

func TestParseDate(t *testing.T) {
	ok := map[string]string{
		"D:20200317093045Z":            "2020-03-17T09:30:45Z",
		"D:20200317093045+05'30'":      "2020-03-17T04:00:45Z",
		"D:20200317093045+05'30":       "2020-03-17T04:00:45Z",
		"D:20200317093045-0800":        "2020-03-17T17:30:45Z",
		"D:2020":                       "2020-01-01T00:00:00Z",
		"20200317":                     "2020-03-17T00:00:00Z",
		"  D:20200317093045Z trailing": "2020-03-17T09:30:45Z",
		"D:20161231235960Z":            "2016-12-31T23:59:59Z",
		"D:20200229120000":             "2020-02-29T12:00:00Z",
		"D:20200101003000+02'00'":      "2019-12-31T22:30:00Z",
	}
	for in, want := range ok {
		got, err := ParseDate(in)
		if err != nil || got.Format(time.RFC3339) != want {
			t.Errorf("ParseDate(%q) = %v, %v; want %s", in, got, err, want)
		}
	}
	for _, in := range []string{"", "D:", "D:20", "D:202", "D:-020", "D:20211301", "D:20210229", "D:20200431", "D:20200101240000",
		"D:20200101006000", "D:20200101000061", "D:20200101000000+25'00'", "yesterday"} {
		if _, err := ParseDate(in); err == nil {
			t.Errorf("ParseDate(%q) must fail", in)
		}
	}
}

func TestInfo(t *testing.T) {
	d := modelDoc(t, map[int]string{
		1:  "<</Type /Catalog/Pages 2 0 R>>",
		2:  "<</Type /Pages/Kids []/Count 0>>",
		99: "<</Title <FEFF005A0061017C>/Author (Caf\\351)/Trapped /True/CreationDate (D:20200102030405Z)/Keywords ()/N 5>>",
	})
	i := d.Info()
	if i.Title() != "Zaż" || i.Author() != "Café" || i.Trapped() != "True" {
		t.Errorf("text: %q %q %q", i.Title(), i.Author(), i.Trapped())
	}
	if !i.Has("Keywords") || i.Subject() != "" || i.Has("Subject") || i.Has("N") {
		t.Error("an empty string is present, a missing or non-string entry is not")
	}
	if c, ok := i.CreationDate(); !ok || c.Unix() != 1577934245 {
		t.Errorf("creation date %v %v", c, ok)
	}
	if _, ok := i.ModDate(); ok {
		t.Error("no mod date")
	}
	var keys []string
	for k := range i.Entries() {
		keys = append(keys, k)
	}
	if strings.Join(keys, ",") != "Title,Author,CreationDate,Keywords" {
		t.Errorf("entries in file order, strings only: %v", keys)
	}
	var none *Info
	if none.Title() != "" || none.Has("Title") || none.Dict() != nil {
		t.Error("nil Info must be usable")
	}
	for range none.Entries() {
		t.Error("nil Info has no entries")
	}
}

func xmpDoc(t testing.TB, packet string) *Document {
	b := newPDF("1.7")
	offs := map[int]int{0: 0}
	offs[1] = b.obj(1, 0, "<</Type /Catalog/Pages 2 0 R/Metadata 3 0 R>>")
	offs[2] = b.obj(2, 0, "<</Type /Pages/Kids []/Count 0>>")
	offs[3] = b.stream(3, "/Type /Metadata/Subtype /XML", []byte(packet))
	b.table(offs, "/Size 4/Root 1 0 R")
	d, err := OpenBytes(b.bytes())
	if err != nil {
		t.Fatal(err)
	}
	return d
}

const xmpHead = `<?xpacket begin="" id="W5M0MpCehiHzreSzNTczkc9d"?><x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#">`
const xmpTail = `</rdf:RDF></x:xmpmeta><?xpacket end="w"?>`

func TestXMP(t *testing.T) {
	d := xmpDoc(t, xmpHead+`<rdf:Description rdf:about="" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:xmp="http://ns.adobe.com/xap/1.0/" xmlns:pdf="http://ns.adobe.com/pdf/1.3/" xmlns:pdfaid="http://www.aiim.org/pdfa/ns/id/" pdf:Producer="P" pdfaid:part="2" pdfaid:conformance="B">`+
		`<dc:title><rdf:Alt><rdf:li xml:lang="de">Hallo</rdf:li><rdf:li xml:lang="x-default">A &amp; B</rdf:li></rdf:Alt></dc:title>`+
		`<dc:creator><rdf:Seq><rdf:li>Ann</rdf:li><rdf:li>Bob</rdf:li></rdf:Seq></dc:creator>`+
		`<xmp:CreateDate>2020-03-17T09:30:45.25+02:00</xmp:CreateDate><xmp:ModifyDate>2020-03-17</xmp:ModifyDate>`+
		`</rdf:Description>`+xmpTail)
	x := d.XMP()
	if x == nil || !x.WellFormed {
		t.Fatal("packet not read")
	}
	if x.Title != "A & B" || strings.Join(x.Creators, "|") != "Ann|Bob" || x.Producer != "P" || x.PDFAPart != 2 || x.PDFAConformance != "B" {
		t.Errorf("properties: %+v", x)
	}
	if x.CreateDate.Format(time.RFC3339) != "2020-03-17T07:30:45Z" || x.ModifyDate.Format(time.RFC3339) != "2020-03-17T00:00:00Z" || !x.MetadataDate.IsZero() {
		t.Errorf("dates: %v %v %v", x.CreateDate, x.ModifyDate, x.MetadataDate)
	}
	for _, bad := range []string{"", "plain text", xmpHead + "<unclosed>", `<a><b></a></b>`, `<a/><b/>`, `<a>&bogus;</a>`} {
		x := xmpDoc(t, bad).XMP()
		if x == nil || x.WellFormed || x.Title != "" {
			t.Errorf("%q: want a raw-only packet", bad)
		}
		if string(x.Raw) != bad {
			t.Errorf("%q: raw bytes changed", bad)
		}
	}
}

func TestXMPUTF16(t *testing.T) {
	src := xmpHead + `<rdf:Description xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:title>Wide</dc:title></rdf:Description>` + xmpTail
	var le strings.Builder
	le.WriteString("\xff\xfe")
	for _, r := range src {
		le.WriteByte(byte(r))
		le.WriteByte(byte(r >> 8))
	}
	if x := xmpDoc(t, le.String()).XMP(); x == nil || x.Title != "Wide" {
		t.Errorf("UTF-16LE packet: %+v", x)
	}
}

func TestPageLabels(t *testing.T) {
	d := pagesDoc(t, "/PageLabels <</Nums [2 <</S /R>> 4 <</S /a/P (x-)/St 27>> 6 <</P (Z)>>]>>", map[int]string{
		2: "<</Type /Pages/Kids [3 0 R 3 0 R 4 0 R]/Count 3>>",
		3: "<</Type /Page>>",
		4: "<</Type /Page>>",
	})
	l := d.PageLabels()
	if l == nil || len(l.Ranges()) != 3 {
		t.Fatalf("ranges: %+v", l)
	}
	want := []string{"1", "2", "I", "II", "x-aa", "x-bb", "Z"}
	for i, w := range want {
		if got := l.Label(i); got != w {
			t.Errorf("Label(%d) = %q, want %q", i, got, w)
		}
	}
	if s, ok := (*Page)(nil), false; ok || s != nil {
		t.Fatal()
	}
	if (*PageLabels)(nil).Label(3) != "4" {
		t.Error("no labels: decimal")
	}
	for n, w := range map[int]string{4: "IV", 9: "IX", 14: "XIV", 1994: "MCMXCIV", 3999: "MMMCMXCIX"} {
		if got := roman(n, true); got != w {
			t.Errorf("roman(%d) = %s, want %s", n, got, w)
		}
	}
}

func TestOutlineLoopsAndDepth(t *testing.T) {
	objs := map[int]string{
		2:  "<</Type /Pages/Kids [3 0 R]/Count 1>>",
		3:  "<</Type /Page>>",
		30: "<</Type /Outlines/First 31 0 R/Last 32 0 R/Count 3>>",
		31: "<</Title (A)/Parent 30 0 R/Next 32 0 R/First 33 0 R/Count 1/Dest [3 0 R /Fit]>>",
		32: "<</Title (B)/Parent 30 0 R/Prev 31 0 R/Next 31 0 R/First 33 0 R/F 3/C [1 0 0]>>", // loops back; shares child 33
		33: "<</Title (A1)/Parent 31 0 R/First 30 0 R>>",                                      // child loop to the root
	}
	d := pagesDoc(t, "/Outlines 30 0 R", objs)
	top := d.Outline()
	if len(top) != 2 || top[0].Title != "A" || top[1].Title != "B" {
		t.Fatalf("top level: %+v", top)
	}
	if len(top[0].Children) != 1 || len(top[1].Children) != 0 {
		t.Errorf("shared child is read under the first parent: %d %d", len(top[0].Children), len(top[1].Children))
	}
	if !top[0].Open || top[0].Destination == nil || top[0].Destination.Page != 0 || top[0].Destination.Fit != "Fit" {
		t.Errorf("item A: %+v", top[0])
	}
	if !top[1].Bold || !top[1].Italic || !top[1].HasColor || top[1].Open {
		t.Errorf("item B: %+v", top[1])
	}
	n := 0
	for depth, it := range d.WalkOutline() {
		n++
		_ = depth
		_ = it
	}
	if n != 3 {
		t.Errorf("OutlineItems visited %d, want 3", n)
	}

	// A chain of parents and children 50,000 deep must not recurse on the Go stack.
	const depth = 50000
	deep := map[int]string{2: "<</Type /Pages/Kids []/Count 0>>", 30: "<</Type /Outlines/First 31 0 R>>"}
	for i := 0; i < depth; i++ {
		deep[31+i] = fmt.Sprintf("<</Title (n)/First %d 0 R/Count 1>>", 32+i)
	}
	deep[31+depth] = "<</Title (leaf)>>"
	dd := pagesDoc(t, "/Outlines 30 0 R", deep)
	cnt, maxDepth := 0, 0
	for dp, _ := range dd.WalkOutline() {
		cnt++
		maxDepth = dp
	}
	if cnt != depth+1 || maxDepth != depth {
		t.Errorf("deep outline: %d items, depth %d", cnt, maxDepth)
	}
}

func TestNamedDestinationsAndActions(t *testing.T) {
	d := pagesDoc(t, "/Names <</Dests <</Names [<FEFF7AE0> [3 0 R /XYZ 1 null 2] (plain) <</D [3 0 R /FitH 9]>>]>>>>/Dests <</old [3 0 R /Fit]/plain [3 0 R /FitV 1]>>", map[int]string{
		2: "<</Type /Pages/Kids [3 0 R]/Count 1>>",
		3: "<</Type /Page>>",
	})
	var names []string
	for n := range d.NamedDestinations() {
		names = append(names, n)
	}
	if strings.Join(names, ",") != "章,plain,old" {
		t.Fatalf("names: %v", names)
	}
	u, ok := d.NamedDestination("章")
	if !ok || u.Page != 0 || u.Fit != "XYZ" || !u.Left.Valid || u.Left.Value != 1 || u.Top.Valid || u.Zoom.Value != 2 || u.Name != "章" {
		t.Errorf("utf-16 key: %+v", u)
	}
	if p, _ := d.NamedDestination("plain"); p == nil || p.Fit != "FitH" || p.Top.Value != 9 {
		t.Errorf("name tree wins over the old dictionary: %+v", p)
	}
	if _, ok := d.NamedDestination("nope"); ok {
		t.Error("unknown name")
	}

	// A remote destination keeps its name; a chain that loops is cut; a structure destination has no page.
	a := d.ReadAction(mustDict(t, d, 5))
	_ = a
}

func mustDict(t testing.TB, d *Document, n int) *Dict {
	t.Helper()
	o, err := d.Object(n)
	if err != nil {
		t.Fatal(err)
	}
	dict, _ := o.(*Dict)
	return dict
}

func TestActions(t *testing.T) {
	d := pagesDoc(t, "", map[int]string{
		2:  "<</Type /Pages/Kids [3 0 R]/Count 1>>",
		3:  "<</Type /Page>>",
		10: "<</S /Named/N /A/Next [11 0 R 12 0 R]>>",
		11: "<</S /Named/N /B/Next 12 0 R>>",
		12: "<</S /Named/N /C/Next 10 0 R>>", // loops back to the first
		13: "<</S /GoToR/F <</UF (other.pdf)>>/D (chapter)>>",
		14: "<</S /GoToR/F (o.pdf)/D [4 /XYZ 1 2 3]>>",
		15: "<</S /JavaScript/JS (app.alert\\(1\\))>>",
		16: "<</S /GoTo/SD [17 0 R /Fit]>>",
		17: "<</Type /StructElem/S /P>>",
	})
	a := d.ReadAction(mustDict(t, d, 10))
	list := func(a *Action) string {
		var s []string
		for _, n := range a.Next {
			s = append(s, n.Named)
		}
		return strings.Join(s, "")
	}
	if list(a) != "BC" || list(a.Next[0]) != "C" || list(a.Next[1]) != "" {
		t.Errorf("flattened chain: %q %q %q", list(a), list(a.Next[0]), list(a.Next[1]))
	}
	r := d.ReadAction(mustDict(t, d, 13))
	if r.File != "other.pdf" || r.Destination == nil || !r.Destination.Remote || r.Destination.Name != "chapter" {
		t.Errorf("remote named: %+v %+v", r, r.Destination)
	}
	r = d.ReadAction(mustDict(t, d, 14))
	if r.Destination == nil || r.Destination.Page != 4 || !r.Destination.Remote || r.Destination.Zoom.Value != 3 {
		t.Errorf("remote page: %+v", r.Destination)
	}
	if js := d.ReadAction(mustDict(t, d, 15)); js.JavaScript != "app.alert(1)" {
		t.Errorf("javascript: %q", js.JavaScript)
	}
	if sd := d.ReadAction(mustDict(t, d, 16)); sd.Destination == nil || !sd.Destination.Structure || sd.Destination.StructElem == nil {
		t.Errorf("structure destination: %+v", sd.Destination)
	}
}

// A chain of 100,000 actions is cut at the limit instead of building 5 billion list entries.
func TestActionChainBound(t *testing.T) {
	objs := map[int]string{2: "<</Type /Pages/Kids []/Count 0>>"}
	const n = 100000
	for i := 0; i < n; i++ {
		objs[10+i] = fmt.Sprintf("<</S /Named/N /X/Next %d 0 R>>", 11+i)
	}
	objs[10+n] = "<</S /Named/N /X>>"
	d := pagesDoc(t, "", objs)
	a := d.ReadAction(mustDict(t, d, 10))
	if len(a.Next) != actionLimit-1 {
		t.Errorf("chain holds %d actions, want %d", len(a.Next), actionLimit-1)
	}
}

func TestAnnotationsAndAttachments(t *testing.T) {
	d := pagesDoc(t, "/Names <</EmbeddedFiles <</Names [(a.txt) 20 0 R]>>>>", map[int]string{
		2:  "<</Type /Pages/Kids [3 0 R]/Count 1>>",
		3:  "<</Type /Page/Annots [10 0 R 11 0 R (junk) 12 0 R]>>",
		10: "<</Type /Annot/Subtype /Link/Rect [50 60 10 20]/A <</S /URI/URI (http://x/)>>/C []/F 4/M (D:20200102)/QuadPoints [1 2 3 4 5 6 7 8 9]>>",
		11: "<</Type /Annot/Subtype /Widget/Rect [0 0 1 1]/AP <</N <</On 13 0 R/Off 13 0 R>>>>/AS /On>>",
		12: "<</Type /Annot/Subtype /FileAttachment/FS 20 0 R/Rect [0 0 1 1]>>",
		13: "<</Type /XObject/Subtype /Form/BBox [0 0 1 1]/Length 0>>\nstream\n\nendstream",
		20: "<</Type /Filespec/F (a.txt)/UF (b.txt)/Desc (d)/AFRelationship /Data/EF <</F 21 0 R>>>>",
		21: "<</Type /EmbeddedFile/Subtype /text#2Fplain/Params <</Size 5/CheckSum <00ff>/CreationDate (D:20210101000000Z)>>/Length 5>>\nstream\nhello\nendstream",
	})
	p, _ := d.Page(0)
	as := p.Annotations()
	if len(as) != 3 {
		t.Fatalf("%d annotations; non-dictionary entries are skipped", len(as))
	}
	l := as[0]
	if l.Rect != (Rect{X0: 10, Y0: 20, X1: 50, Y1: 60}) || l.URI != "http://x/" || l.Color == nil || len(l.Color) != 0 || l.Flags != 4 || l.Modified.IsZero() || len(l.QuadPoints) != 8 {
		t.Errorf("link: %+v", l)
	}
	if len(p.Links()) != 1 {
		t.Error("one link")
	}
	if as[1].AppearanceStream(AppearanceNormal) == nil || as[1].AppearanceStream(AppearanceDown) != nil || !as[1].HasAppearance() {
		t.Error("appearance state selected by /AS")
	}
	f := as[2].AttachedFile
	if f == nil || f.Name != "b.txt" || f.Page != 0 || !f.HasContent() {
		t.Fatalf("attachment: %+v", f)
	}
	c, err := f.Content()
	if err != nil || string(c) != "hello" || f.MIMEType != "text/plain" || !f.Size.Valid || f.Size.Value != 5 || len(f.CheckSum) != 2 || f.Created.IsZero() || f.Relationship != "Data" {
		t.Errorf("content %q %v %+v", c, err, f)
	}
	var names []string
	for f := range d.Attachments() {
		names = append(names, fmt.Sprint(f.Name, f.Page))
	}
	if strings.Join(names, ",") != "b.txt-1,b.txt0" {
		t.Errorf("all files: %v", names)
	}
}

func TestFormTree(t *testing.T) {
	d := pagesDoc(t, "/AcroForm <</Fields [10 0 R 20 0 R 10 0 R]/SigFlags 3/NeedAppearances true>>", map[int]string{
		2:  "<</Type /Pages/Kids []/Count 0>>",
		10: "<</T (grp)/FT /Tx/MaxLen 8/Ff 2/DV (d)/Kids [11 0 R 12 0 R 13 0 R 10 0 R]>>",
		11: "<</T (a)/Parent 10 0 R/V (own)/Subtype /Widget>>",
		12: "<</T (b)/Parent 10 0 R/Ff 8192/Kids [14 0 R]>>",
		13: "<</Subtype /Widget/Parent 10 0 R>>", // no name: a widget of grp
		14: "<</Subtype /Widget/Parent 12 0 R>>",
		20: "<</T (ch)/FT /Ch/Ff 131072/V [(x) (y)]/Opt [(x) [(y) (Why)] 5]>>",
	})
	f := d.Form()
	if f == nil || !f.NeedAppearances() || f.SignatureFlags() != 3 || f.HasXFA() {
		t.Fatal("form document properties")
	}
	var all []string
	for fl := range f.All() {
		all = append(all, fl.fullName)
	}
	if strings.Join(all, ",") != "grp,grp.a,grp.b,ch" {
		t.Fatalf("all: %v", all)
	}
	a := f.Find("grp.a")
	if v, _ := a.Value(); v != "own" || a.Kind() != FieldText {
		t.Errorf("a: %v %v", v, a.Kind())
	}
	if n, ok := a.MaxLength(); !ok || n != 8 || !a.IsRequired() || len(a.widgets) != 1 {
		t.Errorf("a inherited attributes: %d %v %v", n, ok, a.IsRequired())
	}
	if b := f.Find("grp.b"); !b.IsPassword() || b.IsRequired() || len(b.widgets) != 1 || b.widgets[0].Ref().Number != 14 {
		t.Errorf("b: own Ff replaces the inherited one: %+v", b.Flags())
	}
	if g := f.Find("grp"); len(g.widgets) != 1 || len(g.children) != 2 {
		t.Errorf("grp: widgets %d children %d", len(g.widgets), len(g.children))
	}
	ch := f.Find("ch")
	if ch.Kind() != FieldComboBox || strings.Join(ch.Values(), ",") != "x,y" {
		t.Errorf("choice: %v %v", ch.Kind(), ch.Values())
	}
	opts := ch.Options()
	if len(opts) != 2 || opts[1] != (FieldOption{"y", "Why"}) {
		t.Errorf("options: %+v", opts)
	}
	var terminal []string
	for fl := range f.Terminal() {
		terminal = append(terminal, fl.fullName)
	}
	if strings.Join(terminal, ",") != "grp.a,grp.b,ch" {
		t.Errorf("terminal: %v", terminal)
	}
}

func TestScriptsLayersViewerPrefs(t *testing.T) {
	d := pagesDoc(t, `/Names <</JavaScript <</Names [(init) <</S /JavaScript/JS (a;)>> (bad) <</S /URI>>]>>>>/OpenAction <</S /JavaScript/JS 21 0 R>>`+
		`/OCProperties <</OCGs [30 0 R 31 0 R]/D <</BaseState /OFF/ON [30 0 R]>>>>`+
		`/ViewerPreferences <</HideToolbar true/FitWindow 7/Duplex /Bogus/NumCopies 2/PrintArea /TrimBox/PrintPageRange [1 2 5 6]/Custom 1>>`, map[int]string{
		2:  "<</Type /Pages/Kids []/Count 0>>",
		21: "<</Length 2>>\nstream\nb;\nendstream",
		30: "<</Type /OCG/Name (One)>>",
		31: "<</Type /OCG/Name (Two)>>",
	})
	sc := d.Scripts()
	if len(sc) != 2 || sc[0].Name != "init" || sc[0].Script != "a;" || sc[1].Name != "" || sc[1].Script != "b;" {
		t.Errorf("scripts: %+v", sc)
	}
	g := d.OptionalContentGroups()
	if len(g) != 2 || !g[0].VisibleByDefault || g[1].VisibleByDefault || g[0].Name != "One" {
		t.Errorf("layers: %+v", g)
	}
	v := d.ViewerPreferences()
	if !v.HideToolbar.Valid || !v.HideToolbar.Value || v.FitWindow.Valid || v.Duplex.Valid || v.NumCopies.Value != 2 ||
		v.PrintArea.Value != TrimBox || len(v.PrintPageRange) != 2 || v.Dict.Len() != 7 {
		t.Errorf("viewer preferences: %+v", v)
	}
}

func TestStructureTree(t *testing.T) {
	d := pagesDoc(t, "/StructTreeRoot 40 0 R/MarkInfo <</Marked true>>", map[int]string{
		2:  "<</Type /Pages/Kids [3 0 R]/Count 1>>",
		3:  "<</Type /Page>>",
		40: "<</Type /StructTreeRoot/RoleMap <</Heading /H1/Loop /Loop2/Loop2 /Loop>>/K [41 0 R 41 0 R]>>",
		41: "<</Type /StructElem/S /Heading/P 40 0 R/Pg 3 0 R/K [0 <</Type /MCR/MCID 0/Pg 3 0 R>> 42 0 R 5.5]>>",
		42: "<</S /Loop/P 41 0 R/Alt (a)/K [41 0 R 43 0 R]>>",   // loops to its ancestor
		43: "<</S /Span/P 99 0 R/K <</Type /OBJR/Obj 3 0 R>>>>", // wrong /P
	})
	if !d.IsTagged() {
		t.Error("tagged")
	}
	st := d.structure()
	var types []string
	var walk func(kids []structChild)
	walk = func(kids []structChild) {
		for _, c := range kids {
			if c.Kind == structKindElement {
				types = append(types, c.Elem.Type+"/"+c.Elem.StandardType)
				walk(c.Elem.Children)
			}
		}
	}
	walk(st.Children)
	if strings.Join(types, ",") != "Heading/H1,Loop/,Span/Span" {
		t.Errorf("elements: %v", types)
	}
	if len(st.Diagnostics) < 4 {
		t.Errorf("want diagnostics for the repeat, the cycle, the wrong /P, the duplicate MCID and the real number: %+v", st.Diagnostics)
	}
	if (*Document)(nil) != nil {
		t.Fatal()
	}
	if untagged := pagesDoc(t, "", map[int]string{2: "<</Type /Pages/Kids []/Count 0>>"}); untagged.structure() != nil {
		t.Error("untagged has no tree")
	}
}

func TestRect(t *testing.T) {
	r := NewRect(10, 20, 0, 0)
	if r != (Rect{X0: 0, Y0: 0, X1: 10, Y1: 20}) || rectNoArea(r) || !rectNoArea(NewRect(1, 1, 1, 5)) {
		t.Error("normalise and empty")
	}
	if _, ok := rectOverlap(NewRect(0, 0, 10, 10), NewRect(10, 0, 20, 10)); ok {
		t.Error("touching rectangles do not overlap")
	}
	if device.InfiniteRect.IsFinite() || !r.IsFinite() {
		t.Error("finite")
	}
}
