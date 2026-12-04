package onepdf_test

import (
	"fmt"
	"log"

	"recursiveai.org/go/onepdf"
)

// An XMPPacket is built, or read from a document's metadata, changed and written again.
func ExampleXMPPacket() {
	p := onepdf.NewXMPPacket()
	p.Set(onepdf.XMPNSDublinCore, "title", onepdf.XMPLangAlt("x-default", "Annual report"))
	p.Set(onepdf.XMPNSPDFUA, "part", onepdf.XMPText("1"))
	back, err := onepdf.ParseXMPPacket(p.Bytes())
	if err != nil {
		log.Fatal(err)
	}
	back.Set(onepdf.XMPNSPDFUA, "part", onepdf.XMPText("2"))
	title, _ := back.Text(onepdf.XMPNSDublinCore, "title")
	part, _ := back.Text(onepdf.XMPNSPDFUA, "part")
	fmt.Println(title, part)
	// Output:
	// Annual report 2
}
