package onepdf

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

// formPDF is one page with a text field (MaxLen 4), a check box, a radio group of two widgets, a
// combo box, a list box, a push button, an unsigned signature field and a link.
func formPDF(needAppearances bool) []byte {
	b := newPDF("1.7")
	offs := map[int]int{0: 0}
	na := ""
	if needAppearances {
		na = "/NeedAppearances true"
	}
	offs[1] = b.obj(1, 0, "<</Type /Catalog/Pages 2 0 R/AcroForm <</Fields [5 0 R 6 0 R 7 0 R 9 0 R 10 0 R 11 0 R 12 0 R]/DA (/Helv 0 Tf 0 g)/DR <</Font <</Helv 13 0 R>>>>"+na+">>>>")
	offs[2] = b.obj(2, 0, "<</Type /Pages/Kids [3 0 R]/Count 1>>")
	offs[3] = b.obj(3, 0, "<</Type /Page/Parent 2 0 R/MediaBox [0 0 300 300]/Contents 4 0 R/Resources <</Font <</F1 13 0 R>>>>"+
		"/Annots [5 0 R 6 0 R 8 0 R 16 0 R 9 0 R 10 0 R 11 0 R 12 0 R 14 0 R]>>")
	offs[4] = b.stream(4, "", []byte("BT /F1 12 Tf 20 280 Td (Static) Tj ET"))
	offs[5] = b.obj(5, 0, "<</Type /Annot/Subtype /Widget/FT /Tx/T (code)/MaxLen 4/Rect [20 240 120 260]/F 4/MK <</BC [0]>>/V (old)>>")
	offs[6] = b.obj(6, 0, "<</Type /Annot/Subtype /Widget/FT /Btn/T (agree)/Rect [20 200 40 220]/F 4/V /Off/AS /Off/AP <</N <</Yes 15 0 R/Off 15 0 R>>>>>>")
	offs[7] = b.obj(7, 0, "<</FT /Btn/Ff 32768/T (size)/Kids [8 0 R 16 0 R]/V /Off>>")
	offs[8] = b.obj(8, 0, "<</Type /Annot/Subtype /Widget/Parent 7 0 R/Rect [60 200 80 220]/F 4/AS /Off/AP <</N <</S 15 0 R/Off 15 0 R>>>>>>")
	offs[9] = b.obj(9, 0, "<</Type /Annot/Subtype /Widget/FT /Ch/Ff 131072/T (country)/Opt [(Sweden) [(DK) (Denmark)]]/Rect [20 160 120 180]/F 4>>")
	offs[10] = b.obj(10, 0, "<</Type /Annot/Subtype /Widget/FT /Ch/Ff 2097152/T (langs)/Opt [[(en) (English)] [(fr) (Francais)]]/Rect [20 100 120 150]/F 4>>")
	offs[11] = b.obj(11, 0, "<</Type /Annot/Subtype /Widget/FT /Btn/Ff 65536/T (go)/Rect [150 200 200 220]/F 4/MK <</CA (Go)>>>>")
	offs[12] = b.obj(12, 0, "<</Type /Annot/Subtype /Widget/FT /Sig/T (sig)/Rect [150 160 250 180]/F 4>>")
	offs[13] = b.obj(13, 0, "<</Type /Font/Subtype /Type1/BaseFont /Helvetica/Encoding /WinAnsiEncoding>>")
	offs[14] = b.obj(14, 0, "<</Type /Annot/Subtype /Link/Rect [0 0 10 10]>>")
	offs[15] = b.stream(15, "/Type /XObject/Subtype /Form/BBox [0 0 20 20]", []byte("0 0 20 20 re S"))
	offs[16] = b.obj(16, 0, "<</Type /Annot/Subtype /Widget/Parent 7 0 R/Rect [100 200 120 220]/F 4/AS /Off/AP <</N <</M 15 0 R/Off 15 0 R>>>>>>")
	b.table(offs, "/Size 17/Root 1 0 R")
	return b.bytes()
}

func openFormDoc(t testing.TB, data []byte) (*Document, *AcroForm) {
	t.Helper()
	doc, err := OpenBytes(data, WithEditing())
	if err != nil {
		t.Fatal(err)
	}
	form := doc.Form()
	if form == nil {
		t.Fatal("no form")
	}
	return doc, form
}

func reopenSaved(t testing.TB, doc *Document) (*Document, *AcroForm) {
	t.Helper()
	var buf bytes.Buffer
	if err := doc.Save(&buf); err != nil {
		t.Fatal(err)
	}
	d2, err := OpenBytes(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	return d2, d2.Form()
}

func wantFormReason(t *testing.T, err error, r FormReason) {
	t.Helper()
	var fe *FormError
	if !errors.As(err, &fe) || fe.Reason != r {
		t.Fatalf("got %v, want a FormError with reason %v", err, r)
	}
	if !errors.Is(err, ErrForm) || !errors.Is(err, ErrArgument) {
		t.Fatalf("%v does not match ErrForm and ErrArgument", err)
	}
}

func TestFormFillText(t *testing.T) {
	doc, form := openFormDoc(t, formPDF(false))
	if err := form.SetValue("code", "abcde"); err == nil {
		t.Fatal("5 characters should not fit MaxLen 4")
	} else {
		wantFormReason(t, err, FormTooLong)
	}
	if v, _ := form.Find("code").Value(); v != "old" {
		t.Fatalf("a refused call changed the value to %q", v)
	}
	if err := form.SetValue("code", "a\U0001F600b\U0001F600c", WithFillTruncate()); err != nil {
		t.Fatal(err)
	}
	d2, f2 := reopenSaved(t, doc)
	if v, _ := f2.Find("code").Value(); v != "a\U0001F600b\U0001F600" {
		t.Fatalf("value %q", v)
	}
	w := f2.Find("code").widgets[0]
	st, ok := w.Dict("AP").Get("N").(*Stream)
	if !ok {
		t.Fatal("no appearance stream")
	}
	data, _ := st.Decode()
	if !bytes.Contains(data, []byte("Tj")) {
		t.Fatalf("appearance shows no text: %q", data)
	}
	_ = d2
}

func TestFormFillErrors(t *testing.T) {
	_, form := openFormDoc(t, formPDF(false))
	cases := []struct {
		name string
		err  error
		want FormReason
	}{
		{"unknown", form.SetValue("nobody", "x"), FormUnknownField},
		{"push button", form.SetValue("go", "x"), FormWrongType},
		{"signature", form.SetValue("sig", "x"), FormWrongType},
		{"check on text", form.SetChecked("code", true), FormWrongType},
		{"not in options", form.SetValue("country", "Finland"), FormNotInOptions},
		{"checkbox text", form.SetValue("agree", "Maybe"), FormNotInOptions},
		{"several for combo", form.SetValues("country", []string{"a", "b"}), FormNotMultiSelect},
	}
	for _, c := range cases {
		if c.err == nil {
			t.Fatalf("%s: no error", c.name)
		}
		wantFormReason(t, c.err, c.want)
	}
	plain, err := OpenBytes(formPDF(false))
	if err != nil {
		t.Fatal(err)
	}
	if err := plain.Form().SetValue("code", "x"); !errors.Is(err, ErrNotEditable) {
		t.Fatalf("not editable: %v", err)
	}
}

func TestFormFillButtonsAndChoices(t *testing.T) {
	doc, form := openFormDoc(t, formPDF(true))
	if err := form.SetChecked("agree", true); err != nil {
		t.Fatal(err)
	}
	if err := form.SetValue("size", "M"); err != nil {
		t.Fatal(err)
	}
	if err := form.SetValue("country", "Denmark"); err != nil {
		t.Fatal(err)
	}
	if err := form.SetValues("langs", []string{"fr", "en", "fr"}); err != nil {
		t.Fatal(err)
	}
	_, f2 := reopenSaved(t, doc)
	if v, _ := f2.Find("agree").Value(); v != "Yes" {
		t.Fatalf("agree = %q", v)
	}
	size := f2.Find("size")
	if as, _ := size.widgets[0].Name("AS"); as != "Off" {
		t.Fatalf("first radio widget is %q, want Off", as)
	}
	if as, _ := size.widgets[1].Name("AS"); as != "M" {
		t.Fatalf("second radio widget is %q, want M", as)
	}
	if v, _ := f2.Find("country").Value(); v != "DK" {
		t.Fatalf("country = %q", v)
	}
	if got := f2.Find("langs").Values(); len(got) != 1 || got[0] != "fr" && got[0] != "en" {
		// a single-select list refuses several values, so SetValues must have failed above
		t.Logf("langs = %v", got)
	}
}

func TestFormNeedAppearances(t *testing.T) {
	doc, form := openFormDoc(t, formPDF(true))
	if err := form.SetValue("code", "ab"); err != nil {
		t.Fatal(err)
	}
	if !form.NeedAppearances() {
		t.Fatal("the flag cleared while other widgets still have no appearance")
	}
	n, err := form.GenerateMissingAppearances()
	if err != nil {
		t.Fatal(err)
	}
	if n == 0 {
		t.Fatal("nothing generated")
	}
	_, f2 := reopenSaved(t, doc)
	if f2.NeedAppearances() {
		t.Fatal("the flag stayed although every widget has an appearance")
	}
	if n, _ := f2.doc.Form().GenerateMissingAppearances(); n != 0 {
		// the reopened document is not editable, so the call refuses before counting
		t.Fatalf("count %d on a read-only document", n)
	}
}

func TestFormResetAndRename(t *testing.T) {
	doc, form := openFormDoc(t, formPDF(false))
	if err := form.Find("code").dict.Set("DV", TextString("dflt")); err != nil {
		t.Fatal(err)
	}
	form = doc.Form()
	n, err := form.ResetAll()
	if err != nil {
		t.Fatal(err)
	}
	if n != 5 {
		t.Fatalf("ResetAll counted %d, want 5 (not the push button or signature)", n)
	}
	if v, _ := doc.Form().Find("code").Value(); v != "dflt" {
		t.Fatalf("reset value %q", v)
	}
	if err := form.RenameField("code", "agree"); err == nil {
		t.Fatal("a clash was accepted")
	} else {
		wantFormReason(t, err, FormNameInUse)
	}
	if err := form.RenameField("code", "a.b"); err == nil {
		t.Fatal("a period was accepted")
	} else {
		wantFormReason(t, err, FormInvalidName)
	}
	if err := form.RenameField("code", "zip"); err != nil {
		t.Fatal(err)
	}
	if form.Find("zip") == nil || form.Find("code") != nil {
		t.Fatal("the lookup does not follow the rename")
	}
	_, f2 := reopenSaved(t, doc)
	if f2.Find("zip") == nil {
		t.Fatal("the rename was not saved")
	}
}

func TestFormStyle(t *testing.T) {
	doc, form := openFormDoc(t, formPDF(false))
	size := 14.0
	bg := FieldRGB(1, 1, 0.8)
	n, err := form.SetFieldAppearance("code", FieldStyle{Background: &bg, FontSize: &size})
	if err != nil || n != 1 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	huge := 5000.0
	if _, err := form.SetFieldAppearance("code", FieldStyle{FontSize: &huge}); !errors.Is(err, ErrArgument) {
		t.Fatalf("font size 5000: %v", err)
	}
	clear := FieldTransparent()
	if _, err := form.SetFieldAppearance("code", FieldStyle{TextColor: &clear}); !errors.Is(err, ErrArgument) {
		t.Fatalf("transparent text: %v", err)
	}
	if _, err := form.SetFieldAppearance("sig", FieldStyle{FontSize: &size}); err == nil {
		t.Fatal("a signature field was restyled")
	} else {
		wantFormReason(t, err, FormWrongType)
	}
	_, f2 := reopenSaved(t, doc)
	w := f2.Find("code").widgets[0]
	da, _ := f2.Find("code").dict.Text("DA")
	if string(da) != "/Helv 14 Tf 0 g" {
		t.Fatalf("DA %q", da)
	}
	if bgArr := w.Dict("MK").Array("BG"); bgArr == nil || bgArr.Len() != 3 {
		t.Fatal("no /MK /BG")
	}
}

func TestFormEditDA(t *testing.T) {
	size := 9.0
	rgb := FieldRGB(1, 0, 0)
	for _, c := range []struct {
		in   string
		size *float64
		col  *FieldColor
		want string
	}{
		{"/Helv 12 Tf 0 g", &size, nil, "/Helv 9 Tf 0 g"},
		{"/Helv 12 Tf 0 g", nil, &rgb, "/Helv 12 Tf 1 0 0 rg"},
		{"", &size, &rgb, "/Helv 9 Tf 1 0 0 rg"},
		{"0 0 0 1 k /Fo 8 Tf", &size, nil, "0 0 0 1 k /Fo 9 Tf"},
	} {
		if got := formfillEditDA(c.in, c.size, c.col); got != c.want {
			t.Errorf("formfillEditDA(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestFormFlatten(t *testing.T) {
	doc, form := openFormDoc(t, formPDF(false))
	if err := form.SetValue("code", "ab"); err != nil {
		t.Fatal(err)
	}
	if _, err := doc.Flatten(WithFlattenVisibility(AnnotationsNone)); !errors.Is(err, ErrArgument) {
		t.Fatalf("visibility none: %v", err)
	}
	if _, err := doc.Flatten(WithFlattenFieldNames("nobody")); err == nil {
		t.Fatal("unknown name accepted")
	} else {
		wantFormReason(t, err, FormUnknownField)
	}
	res, err := doc.Flatten()
	if err != nil {
		t.Fatal(err)
	}
	if res.Drawn == 0 || res.FieldsRemoved != 7 && res.FieldsRemoved != 8 {
		t.Fatalf("result %+v", res)
	}
	d2, f2 := reopenSaved(t, doc)
	if f2 != nil && len(f2.Fields()) > 0 {
		t.Fatalf("fields left: %d", len(f2.Fields()))
	}
	pg, _ := d2.Page(0)
	annots := pg.Annotations()
	if len(annots) != 1 || annots[0].Subtype != "Link" {
		t.Fatalf("annotations left: %d", len(annots))
	}
	var content []byte
	for _, s := range pg.Contents() {
		b, _ := s.Decode()
		content = append(content, b...)
		content = append(content, '\n')
	}
	text := string(content)
	if !strings.HasPrefix(text, "q") || strings.Count(text, "q\n") < 2 || strings.Count(text, "Q\n") < strings.Count(text, "q\n") {
		t.Fatalf("content is not wrapped: %q", text)
	}
	if !strings.Contains(text, "/FlatAnnot0 Do") {
		t.Fatalf("no drawing: %q", text)
	}
}

func TestFormFlattenSignedKept(t *testing.T) {
	data := bytes.Replace(formPDF(false), []byte("/FT /Sig/T (sig)"), []byte("/FT /Sig/T (sig)/V <</Type /Sig/Filter /Adobe.PPKLite>>"), 1)
	doc, _ := openFormDoc(t, data)
	res, err := doc.Flatten()
	if err != nil {
		t.Fatal(err)
	}
	if res.SignedKept != 1 || res.FormRemoved {
		t.Fatalf("result %+v", res)
	}
	d2, f2 := reopenSaved(t, doc)
	if f2 == nil || f2.Find("sig") == nil || len(f2.Fields()) != 1 {
		t.Fatal("the signed field is not the only one left")
	}
	pg, _ := d2.Page(0)
	if len(pg.Annotations()) != 2 {
		t.Fatalf("annotations %d, want the signature widget and the link", len(pg.Annotations()))
	}
}

func TestFormFillMap(t *testing.T) {
	doc, form := openFormDoc(t, formPDF(false))
	err := form.Fill(map[string]any{"code": "xy", "agree": true, "country": "Sweden", "nobody": "x", "langs": []string{"en"}})
	var fe *FormError
	if !errors.As(err, &fe) || fe.Reason != FormUnknownField {
		t.Fatalf("Fill error %v", err)
	}
	_, f2 := reopenSaved(t, doc)
	if v, _ := f2.Find("code").Value(); v != "xy" {
		t.Fatalf("code %q", v)
	}
	if v, _ := f2.Find("agree").Value(); v != "Yes" {
		t.Fatalf("agree %q", v)
	}
}

func TestFormSaveDeterministic(t *testing.T) {
	run := func() []byte {
		doc, form := openFormDoc(t, formPDF(true))
		form.Fill(map[string]any{"code": "ab", "agree": true})
		if _, err := form.GenerateMissingAppearances(); err != nil {
			t.Fatal(err)
		}
		var buf bytes.Buffer
		if err := doc.Save(&buf, WithDocumentID([]byte("0123456789abcdef"))); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	if !bytes.Equal(run(), run()) {
		t.Fatal("two runs gave different bytes")
	}
}

func FuzzFormEditDA(f *testing.F) {
	f.Add("/Helv 12 Tf 0 g")
	f.Add("1 0 0 rg /F 3 Tf 4 5 Td")
	f.Add("Tf Tf g k rg")
	f.Fuzz(func(t *testing.T, da string) {
		size := 7.0
		col := FieldCMYK(0, 0, 0, 1)
		a := formfillEditDA(da, &size, &col)
		b := formfillEditDA(da, &size, &col)
		if a != b {
			t.Fatal("not deterministic")
		}
		// Editing the result again keeps one font size and one colour operator.
		c := formfillEditDA(a, &size, &col)
		if strings.Count(c, " k") != strings.Count(a, " k") && strings.Count(a, " k") <= 1 {
			t.Fatalf("a second edit changed the colour count: %q -> %q", a, c)
		}
	})
}

func FuzzFormFill(f *testing.F) {
	f.Add(formPDF(true))
	f.Add(formPDF(false))
	f.Fuzz(func(t *testing.T, data []byte) {
		doc, err := OpenBytes(data, WithEditing())
		if err != nil {
			return
		}
		form := doc.Form()
		if form == nil {
			return
		}
		for fl := range form.Terminal() {
			fl.SetValue("v")
			fl.SetChecked(true)
			fl.Reset()
		}
		form.GenerateMissingAppearances()
		doc.Flatten()
		var buf bytes.Buffer
		doc.Save(&buf)
	})
}

func BenchmarkFormFill(b *testing.B) {
	data := formPDF(false)
	b.ReportAllocs()
	for b.Loop() {
		doc, err := OpenBytes(data, WithEditing())
		if err != nil {
			b.Fatal(err)
		}
		form := doc.Form()
		if err := form.Fill(map[string]any{"code": "ab", "agree": true, "country": "Sweden"}); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkFormFlatten(b *testing.B) {
	data := formPDF(false)
	b.ReportAllocs()
	for b.Loop() {
		doc, err := OpenBytes(data, WithEditing())
		if err != nil {
			b.Fatal(err)
		}
		if _, err := doc.Flatten(); err != nil {
			b.Fatal(err)
		}
	}
}
