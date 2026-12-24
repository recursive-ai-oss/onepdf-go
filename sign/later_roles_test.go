package sign_test

// An object is judged in every role it has, and the newest state is judged as
// well as each update. Each case appends one or more updates to a signed file
// and says whether the result is allowed.

import (
	"bytes"
	"fmt"
	"maps"
	"strings"
	"testing"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/sign"
)

const page20 = "<</Type/Page/Parent 2 0 R/MediaBox[0 0 200 200]/Contents 4 0 R/Resources 5 0 R"

// twoPageObjects is the base file with a second page that lists no annotations.
func twoPageObjects() map[int]string {
	o := baseObjects()
	o[2] = "<</Type/Pages/Kids[3 0 R 20 0 R]/Count 2>>"
	o[20] = page20 + ">>"
	return o
}

func covering() map[int]string {
	return map[int]string{
		100: "<</Type/Annot/Subtype/FreeText/Rect[0 0 200 200]/P 20 0 R/AP<</N 101 0 R>>/Contents(Pay 999)/DA(/F1 12 Tf 0 g)>>",
		101: stream("/Type/XObject/Subtype/Form/BBox[0 0 200 200]/Resources 5 0 R", "BT /F1 12 Tf 10 100 Td (Pay 999) Tj ET"),
	}
}

func with(objs map[int]string, n int, body string) map[int]string {
	out := maps.Clone(objs)
	out[n] = body
	return out
}

// formUpdate returns the objects that give the signed file's form the entries set.
func formUpdate(t *testing.T, file []byte, set func(map[string]string)) map[int]string {
	t.Helper()
	catalog := mustOpen(t, file).Catalog()
	m := entriesOf(catalog.Dict("AcroForm"))
	set(m)
	if r, ok := catalog.Raw("AcroForm").(onepdf.Ref); ok {
		return map[int]string{r.Number: dictString(m)}
	}
	return map[int]string{1: catalogWith(t, file, map[string]string{"AcroForm": dictString(m)})}
}

func withFields(t *testing.T, file []byte, more string) map[int]string {
	t.Helper()
	return formUpdate(t, file, func(m map[string]string) { m["Fields"] = strings.TrimSuffix(m["Fields"], "]") + " " + more + "]" })
}

func (p *laterPKI) allowed(t *testing.T, final []byte) {
	t.Helper()
	if v := p.verify(t, final); v.Coverage != sign.CoverageAllowedChanges || !v.IsValid {
		t.Errorf("coverage %v, valid %v: %+v", v.Coverage, v.IsValid, v.Changes)
	}
}

// A page's annotation list is judged whatever its entry names when it is
// changed, and whatever the object it names was before.
func TestAnnotationListThatIsNoList(t *testing.T) {
	p := newLaterPKI(t)
	base := twoPageObjects()
	base[1] = "<</Type/Catalog/Pages 2 0 R/Metadata 41 0 R/DSS 42 0 R>>"
	base[40] = stream("/Type/ObjStm/N 0/First 0", "")
	base[41] = stream("/Type/Metadata/Subtype/XML", "<x/>")
	base[42] = "<</VRI<<>>>>"
	base[43] = stream("/Type/XRef/W[1 2 1]/Size 1/Index[0 0]", "")
	base[44] = "<<>>"
	for _, level := range []int{0, 1, 2, 3} {
		signed := p.sign(t, buildBase(base, nil), level)
		for name, n := range map[string]int{
			"missing": 99, "object stream": 40, "metadata": 41, "validation data": 42,
			"cross-reference stream": 43, "unused dictionary": 44, "information": 7,
		} {
			t.Run(fmt.Sprintf("%s/P%d", name, level), func(t *testing.T) {
				first := update(t, signed, revision{objs: map[int]string{20: page20 + fmt.Sprintf("/Annots %d 0 R>>", n)}})
				p.notAllowed(t, first, "the entry names no list")
				p.notAllowed(t, update(t, first, revision{objs: with(covering(), n, "[100 0 R]")}), "the list appears later")
			})
		}
	}
}

// The same object may not gain the list's role after its own rule let it change.
func TestListMadeBeforeItIsNamed(t *testing.T) {
	p := newLaterPKI(t)
	signed := p.sign(t, buildBase(twoPageObjects(), nil), 0)
	first := update(t, signed, revision{objs: with(covering(), 7, "[100 0 R]")})
	p.notAllowed(t, update(t, first, revision{objs: map[int]string{20: page20 + "/Annots 7 0 R>>"}}), "information named as a list")
}

func TestFieldListThatIsNoList(t *testing.T) {
	p := newLaterPKI(t)
	signed := p.sign(t, buildBase(baseObjects(), nil), 0)
	fields := mustOpen(t, signed).Catalog().Dict("AcroForm").Array("Fields")
	if fields.Len() != 1 {
		t.Fatal("want the signature field alone")
	}
	list := "[" + pdfValue(fields.Raw(0)) + " 60 0 R]"
	for _, n := range []int{99, 7} {
		first := update(t, signed, revision{objs: formUpdate(t, signed, func(m map[string]string) { m["Fields"] = fmt.Sprintf("%d 0 R", n) })})
		// Without the list no reader finds the signature; a later update brings it back.
		second := update(t, first, revision{objs: map[int]string{n: list, 60: "<</FT/Tx/T(x)/V(Pay 999)>>"}})
		p.notAllowed(t, second, "the list appears later")
	}
}

// One array that serves two purposes is judged for both.
func TestSharedList(t *testing.T) {
	p := newLaterPKI(t)
	o := twoPageObjects()
	o[1] = "<</Type/Catalog/Pages 2 0 R/AcroForm<</Fields 30 0 R>>>>"
	o[20] = page20 + "/Annots 30 0 R>>"
	o[30] = "[]"
	for _, level := range []int{0, 1, 2, 3} {
		signed := p.sign(t, buildBase(o, nil), level)
		list, err := mustOpen(t, signed).Object(30)
		if err != nil {
			t.Fatal(err)
		}
		items := strings.TrimSuffix(pdfValue(list), "]")
		p.notAllowed(t, update(t, signed, revision{objs: with(covering(), 30, items+" 100 0 R]")}), "both a field list and an annotation list")
	}
}

// A list that something else refers to as well may not change.
func TestListUsedElsewhere(t *testing.T) {
	p := newLaterPKI(t)
	o := twoPageObjects()
	o[10] = "<</Type/Annot/Subtype/Link/Rect[150 150 160 160]/Border[0 0 0]/QuadPoints 30 0 R>>"
	o[20] = page20 + "/Annots 30 0 R>>"
	o[30] = "[]"
	signed := p.sign(t, buildBase(o, nil), 3)
	link := "<</Type/Annot/Subtype/Link/Rect[0 0 10 10]/Border[0 0 0]>>"
	p.notAllowed(t, update(t, signed, revision{objs: map[int]string{30: "[100 0 R]", 100: link}}), "a list used elsewhere")
}

// What a later annotation draws with stops being free to change, even if it
// was information or metadata when it was signed.
func TestValueThroughAnotherObject(t *testing.T) {
	p := newLaterPKI(t)
	signed := p.sign(t, buildBase(baseObjects(), nil), 3)
	annots := func(file []byte) string {
		return "[10 0 R " + widgetRef(t, file) + " 60 0 R]"
	}
	first := update(t, signed, revision{objs: map[int]string{7: "[0 0 0]"}})
	second := update(t, first, revision{objs: map[int]string{
		3: pageWith(annots(signed)), 60: "<</Type/Annot/Subtype/Link/Rect[0 0 200 200]/Border 7 0 R/C[0 0 0]>>",
	}})
	p.notAllowed(t, update(t, second, revision{objs: map[int]string{7: "[0 0 90]"}}), "a border given later")
}

// An object that an update refers to before it exists may not be supplied by a later one.
func TestSuppliedAfterwards(t *testing.T) {
	p := newLaterPKI(t)
	signed := p.sign(t, buildBase(baseObjects(), nil), 0)
	first := update(t, signed, revision{objs: formUpdate(t, signed, func(m map[string]string) { m["DR"] = "<</Font<</F9 99 0 R>>>>" })})
	p.notAllowed(t, update(t, first, revision{objs: map[int]string{99: fontObj}}), "a resource supplied later")
}

// A field or widget put in the form is allowed only if it shows nothing,
// whether or not a page lists it.
func TestNewFieldOnNoPage(t *testing.T) {
	p := newLaterPKI(t)
	ap := stream("/Type/XObject/Subtype/Form/BBox[0 0 200 200]", "0 0 200 200 re f")
	for _, level := range []int{0, 2, 3} {
		signed := p.sign(t, buildBase(baseObjects(), nil), level)
		for name, body := range map[string]string{
			"value":                     "<</FT/Tx/T(x)/V(Pay 999)>>",
			"signature box":             "<</Type/Annot/Subtype/Widget/FT/Sig/T(x)/Rect[0 0 200 200]>>",
			"appearance":                "<</Type/Annot/Subtype/Widget/FT/Tx/T(x)/Rect[0 0 200 200]/AP<</N 61 0 R>>>>",
			"value on a kid":            "<</FT/Tx/T(x)/Kids[62 0 R]>>",
			"inherited by a kid's kind": "<</FT/Sig/T(x)/Kids[63 0 R]>>",
		} {
			t.Run(fmt.Sprintf("%s/P%d", name, level), func(t *testing.T) {
				objs := withFields(t, signed, "60 0 R")
				objs[60], objs[61] = body, ap
				if strings.Contains(body, "62 0 R") {
					objs[62] = "<</Parent 60 0 R/V(Pay 999)>>"
				}
				if strings.Contains(body, "63 0 R") {
					objs[63] = "<</Type/Annot/Subtype/Widget/Parent 60 0 R/Rect[0 0 200 200]>>"
				}
				p.notAllowed(t, update(t, signed, revision{objs: objs}), name)
			})
		}
	}
	signed := p.sign(t, buildBase(baseObjects(), nil), 0)
	objs := withFields(t, signed, "60 0 R")
	objs[60] = "<</FT/Tx/T(x)>>"
	p.allowed(t, update(t, signed, revision{objs: objs}))
}

func TestNewKidOnNoPage(t *testing.T) {
	p := newLaterPKI(t)
	o := baseObjects()
	o[1] = "<</Type/Catalog/Pages 2 0 R/AcroForm<</Fields[40 0 R]>>>>"
	o[40] = "<</FT/Tx/T(f)/Kids[]>>"
	signed := p.sign(t, buildBase(o, nil), 0)
	for _, kids := range []string{"[81 0 R]", "99 0 R"} {
		final := update(t, signed, revision{objs: map[int]string{
			40: "<</FT/Tx/T(f)/Kids" + kids + ">>",
			81: "<</Type/Annot/Subtype/Widget/Parent 40 0 R/Rect[0 0 200 200]>>",
		}})
		p.notAllowed(t, final, "a kid that shows")
	}
}

// A name that a signed appearance uses without defining it for that use, in
// itself or in what it draws, may not be added to the form's resources.
func TestLeftNamesInNestedDrawing(t *testing.T) {
	p := newLaterPKI(t)
	form := func(resources, data string) string {
		return stream("/Type/XObject/Subtype/Form/BBox[0 0 100 100]"+resources, data)
	}
	const text = "BT /F9 12 Tf (a) Tj ET"
	for name, objs := range map[string]map[int]string{
		"in a form drawn":        {60: form("/Resources<</XObject<</Y 61 0 R>>>>", "/Y Do"), 61: form("", text)},
		"under another category": {60: form("/Resources<</XObject<</F9 61 0 R>>>>", text), 61: form("", "")},
		"in a pattern":           {60: form("/Resources<</Pattern<</P 61 0 R>>>>", "/Pattern cs /P scn 0 0 9 9 re f"), 61: form("/PatternType 1", text)},
		"in a soft mask":         {60: form("/Resources<</ExtGState<</G<</SMask<</G 61 0 R>>>>>>>>", "/G gs"), 61: form("", text)},
		"in a glyph": {
			60: form("/Resources<</Font<</T 62 0 R>>>>", "BT /T 12 Tf (a) Tj ET"), 61: stream("", text),
			62: "<</Type/Font/Subtype/Type3/CharProcs<</a 61 0 R>>>>",
		},
	} {
		t.Run(name, func(t *testing.T) {
			o := baseObjects()
			o[10] = "<</Type/Annot/Subtype/Stamp/Rect[100 100 200 200]/AP<</N 60 0 R>>>>"
			maps.Copy(o, objs)
			signed := p.sign(t, buildBase(o, nil), 0)
			final := update(t, signed, revision{objs: formUpdate(t, signed, func(m map[string]string) { m["DR"] = "<</Font<</F9 6 0 R>>>>" })})
			p.notAllowed(t, final, name)
		})
	}
}

// The other places a page's look comes from, changed in two updates.
func TestLookChangedInTwoUpdates(t *testing.T) {
	p := newLaterPKI(t)
	o := baseObjects()
	o[10] = "<</Type/Annot/Subtype/Stamp/Rect[100 100 200 200]/AP<</N 60 0 R>>>>"
	o[60] = stream("/Type/XObject/Subtype/Form/BBox[0 0 100 100]", "")
	signed := p.sign(t, buildBase(o, nil), 3)
	paint := stream("/Type/XObject/Subtype/Form/BBox[0 0 100 100]", "0 0 100 100 re f")
	for name, c := range map[string][2]revision{
		"contents":          {{objs: map[int]string{3: strings.Replace(pageObj, "/Contents 4 0 R", "/Contents 99 0 R", 1)}}, {objs: map[int]string{99: newContent}}},
		"resources":         {{objs: map[int]string{3: strings.Replace(pageObj, "/Resources 5 0 R", "/Resources 99 0 R", 1)}}, {objs: map[int]string{99: resourcesObj}}},
		"page tree":         {{objs: map[int]string{2: "<</Type/Pages/Kids[3 0 R 99 0 R]/Count 2>>"}}, {objs: map[int]string{99: page20 + ">>"}}},
		"appearance":        {{objs: map[int]string{10: "<</Type/Annot/Subtype/Stamp/Rect[100 100 200 200]/AP<</N 99 0 R>>>>"}}, {objs: map[int]string{99: paint}}},
		"appearance stream": {{objs: map[int]string{7: paint}}, {objs: map[int]string{10: "<</Type/Annot/Subtype/Stamp/Rect[100 100 200 200]/AP<</N 7 0 R>>>>"}}},
		"default resources": {{objs: formUpdate(t, signed, func(m map[string]string) { m["DR"] = "99 0 R" })}, {objs: map[int]string{99: "<</Font<</F1 6 0 R>>>>"}}},
	} {
		t.Run(name, func(t *testing.T) {
			first := update(t, signed, c[0])
			p.notAllowed(t, update(t, first, c[1]), name)
		})
	}
}

// Harmless updates stay allowed when there are several, also after a trusted
// signature that shows something.
func TestSeveralHarmlessUpdates(t *testing.T) {
	p := newLaterPKI(t)
	signed := p.sign(t, buildBase(twoPageObjects(), nil), 0)
	first := update(t, signed, revision{objs: map[int]string{7: "<</Title(Invoice, paid)>>"}})
	p.allowed(t, update(t, first, revision{objs: map[int]string{7: "<</Title(Invoice, filed)>>"}}))

	doc, err := onepdf.OpenBytes(signed, onepdf.WithEditing())
	if err != nil {
		t.Fatal(err)
	}
	var second bytes.Buffer
	if _, err := sign.Sign(doc, &second, p.cred, sign.WithSigningTime(laterEpoch), sign.WithPage(1), sign.WithRect(onepdf.NewRect(10, 10, 100, 40))); err != nil {
		t.Fatal(err)
	}
	p.allowed(t, second.Bytes())
	info := 7
	if r, ok := mustOpen(t, second.Bytes()).Trailer().Raw("Info").(onepdf.Ref); ok {
		info = r.Number
	}
	p.allowed(t, update(t, second.Bytes(), revision{objs: map[int]string{info: "<</Title(Invoice, paid)>>"}}))
}
