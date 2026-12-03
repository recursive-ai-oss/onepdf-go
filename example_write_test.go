package onepdf_test

import (
	"bytes"
	"fmt"

	"recursiveai.org/go/onepdf"
)

func ExampleDocument_Save() {
	doc, err := onepdf.OpenBytes(examplePDF(), onepdf.WithEditing())
	if err != nil {
		fmt.Println(err)
		return
	}
	if err := doc.SetInfo("Title", "Quarterly report"); err != nil {
		fmt.Println(err)
		return
	}
	var out bytes.Buffer
	// A clean file with a cross-reference stream and object streams, Flate-compressing what is stored plain.
	if err := doc.Save(&out, onepdf.WithXRefFormat(onepdf.XRefStream), onepdf.WithCompressedStreams(true)); err != nil {
		fmt.Println(err)
		return
	}
	saved, _ := onepdf.OpenBytes(out.Bytes())
	fmt.Println("title:", saved.Trailer().Dict("Info").Get("Title").(onepdf.String).Text())
	fmt.Println("pages:", saved.PageCount(), "revisions:", saved.RevisionCount())
	// Output:
	// title: Quarterly report
	// pages: 2 revisions: 1
}

func ExampleDocument_SaveIncremental() {
	original := examplePDF()
	doc, _ := onepdf.OpenBytes(original, onepdf.WithEditing())
	if err := doc.Catalog().Put("Lang", onepdf.TextString("fr")); err != nil {
		fmt.Println(err)
		return
	}
	var out bytes.Buffer
	if err := doc.SaveIncremental(&out); err != nil {
		fmt.Println(err)
		return
	}
	updated, _ := onepdf.OpenBytes(out.Bytes())
	fmt.Println("starts with the original:", bytes.HasPrefix(out.Bytes(), original))
	fmt.Println("revisions:", updated.RevisionCount())
	fmt.Println("lang now:", updated.Catalog().Get("Lang").(onepdf.String))
	fmt.Println("lang before:", updated.Revision(updated.RevisionCount()-2).Catalog().Get("Lang").(onepdf.String))
	// Output:
	// starts with the original: true
	// revisions: 3
	// lang now: fr
	// lang before: en
}

func ExampleWithEncryption() {
	doc, _ := onepdf.OpenBytes(examplePDF(), onepdf.WithEditing())
	var out bytes.Buffer
	err := doc.Save(&out, onepdf.WithEncryption(onepdf.CipherAES256, "open sesame", "", onepdf.EncryptPermissions(onepdf.PermPrint)))
	if err != nil {
		fmt.Println(err)
		return
	}
	_, err = onepdf.OpenBytes(out.Bytes())
	fmt.Println("without the password:", err)
	enc, _ := onepdf.OpenBytes(out.Bytes(), onepdf.WithPassword("open sesame"))
	info, _ := enc.Encryption()
	fmt.Println("revision:", info.Revision, "cipher:", info.Cipher, "may copy:", enc.Permissions().Has(onepdf.PermCopy))
	// Output:
	// without the password: onepdf: the password does not open the document
	// revision: 6 cipher: aes256 may copy: false
}

func ExampleNew() {
	doc, _ := onepdf.New()
	_ = doc.InsertBlankPage(0, 595, 842)
	_ = doc.InsertBlankPage(1, 842, 595)
	_ = doc.SetInfo("Title", "Blank pages")
	var out bytes.Buffer
	_ = doc.Save(&out, onepdf.WithDocumentID([]byte("0123456789ABCDEF")))
	back, _ := onepdf.OpenBytes(out.Bytes())
	fmt.Println(back.Version(), back.PageCount())
	// Output: 1.7 2
}

func ExampleDocument_AttachFile() {
	doc, _ := onepdf.OpenBytes(examplePDF(), onepdf.WithEditing())
	_, err := doc.AttachFile(onepdf.Attachment{Name: "data.xml", Data: []byte("<a/>"), MIMEType: "text/xml", Relationship: onepdf.RelData})
	if err != nil {
		fmt.Println(err)
		return
	}
	names := doc.Catalog().Dict("Names").Dict("EmbeddedFiles").Array("Names")
	fmt.Println(names.Get(0).(onepdf.String))
	// Output: data.xml
}

func ExampleDict_Put() {
	doc, _ := onepdf.OpenBytes(examplePDF(), onepdf.WithEditing())
	page := doc.Catalog().Dict("Pages").Array("Kids").Get(0).(*onepdf.Dict)
	fmt.Println(page.Put("Rotate", onepdf.Int(90)))
	fmt.Println(page.Int("Rotate", 0))

	readOnly, _ := onepdf.OpenBytes(examplePDF())
	fmt.Println(readOnly.Catalog().Put("Lang", onepdf.TextString("de")))
	// Output:
	// <nil>
	// 90
	// onepdf: the document or object cannot be edited: the document was not opened with WithEditing
}
