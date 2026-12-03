package onepdf_test

import (
	"bytes"
	"errors"
	"fmt"

	"recursiveai.org/go/onepdf"
)

// exampleFormPDF is a one-page form with a text field and a check box. The file has no
// cross-reference table: the reader rebuilds it.
const exampleFormPDF = `%PDF-1.7
1 0 obj
<</Type /Catalog/Pages 2 0 R/AcroForm <</Fields [5 0 R 6 0 R]/DA (/Helv 0 Tf 0 g)/NeedAppearances true>>>>
endobj
2 0 obj
<</Type /Pages/Kids [3 0 R]/Count 1>>
endobj
3 0 obj
<</Type /Page/Parent 2 0 R/MediaBox [0 0 200 100]/Annots [5 0 R 6 0 R]>>
endobj
5 0 obj
<</Type /Annot/Subtype /Widget/FT /Tx/T (name)/MaxLen 8/Rect [10 60 150 80]/F 4>>
endobj
6 0 obj
<</Type /Annot/Subtype /Widget/FT /Btn/T (agree)/Rect [10 20 30 40]/F 4/AS /Off/V /Off/AP <</N <</Yes 7 0 R/Off 7 0 R>>>>>>
endobj
7 0 obj
<</Type /XObject/Subtype /Form/BBox [0 0 20 20]/Length 14>>
stream
0 0 20 20 re S
endstream
endobj
trailer
<</Root 1 0 R>>
`

func ExampleAcroForm_Fill() {
	doc, err := onepdf.OpenBytes([]byte(exampleFormPDF), onepdf.WithEditing())
	if err != nil {
		fmt.Println(err)
		return
	}
	form := doc.Form()
	// Strings fill text and choice fields, bools check boxes; a refused field is reported and the rest are filled.
	err = form.Fill(map[string]any{"name": "Ada", "agree": true, "nobody": "x"})
	var fe *onepdf.FormError
	if errors.As(err, &fe) {
		fmt.Println("refused:", fe.Field, fe.Reason)
	}
	var out bytes.Buffer
	if err := doc.Save(&out); err != nil {
		fmt.Println(err)
		return
	}
	saved, _ := onepdf.OpenBytes(out.Bytes())
	name, _ := saved.Form().Find("name").Value()
	agree, _ := saved.Form().Find("agree").Value()
	fmt.Println(name, agree, saved.Form().NeedAppearances())
	// Output:
	// refused: nobody UnknownField
	// Ada Yes false
}

func ExampleField_SetValue_tooLong() {
	doc, _ := onepdf.OpenBytes([]byte(exampleFormPDF), onepdf.WithEditing())
	field := doc.Form().Find("name")
	err := field.SetValue("abcdefghijklmnop")
	fmt.Println(errors.Is(err, onepdf.ErrForm))
	// /MaxLen counts code points; WithFillTruncate cuts the value instead of refusing it.
	fmt.Println(field.SetValue("abcdefghijklmnop", onepdf.WithFillTruncate()))
	v, _ := field.Value()
	fmt.Println(v)
	// Output:
	// true
	// <nil>
	// abcdefgh
}

func ExampleDocument_Flatten() {
	doc, _ := onepdf.OpenBytes([]byte(exampleFormPDF), onepdf.WithEditing())
	doc.Form().SetValue("name", "Ada")
	res, err := doc.Flatten()
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println("drawn:", res.Drawn, "removed:", res.Removed, "fields:", res.FieldsRemoved, "form removed:", res.FormRemoved)
	// Output:
	// drawn: 2 removed: 2 fields: 2 form removed: true
}

func ExampleField_Rename() {
	doc, _ := onepdf.OpenBytes([]byte(exampleFormPDF), onepdf.WithEditing())
	form := doc.Form()
	fmt.Println(form.RenameField("name", "full.name"))
	fmt.Println(form.RenameField("name", "agree"))
	fmt.Println(form.RenameField("name", "fullName"), form.Find("fullName") != nil)
	// Output:
	// onepdf: form field "name": InvalidName: a partial name is not empty and has no period
	// onepdf: form field "name": NameInUse: the name "agree" is in use
	// <nil> true
}

func ExampleField_SetAppearance() {
	doc, _ := onepdf.OpenBytes([]byte(exampleFormPDF), onepdf.WithEditing())
	size := 14.0
	yellow := onepdf.FieldRGB(1, 1, 0.8)
	n, err := doc.Form().SetFieldAppearance("name", onepdf.FieldStyle{Background: &yellow, FontSize: &size})
	fmt.Println(n, err)
	da, _ := doc.Form().Find("name").Dict().Text("DA")
	fmt.Println(string(da))
	// Output:
	// 1 <nil>
	// /Helv 14 Tf 0 g
}
