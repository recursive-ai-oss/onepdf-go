package hyphen_test

import (
	"fmt"

	"recursiveai.org/go/onepdf/layout/hyphen"
)

func ExampleFor() {
	h := hyphen.For("en-US")
	word := "hyphenation"
	prev := 0
	for _, i := range h.Hyphenate(word, "en") {
		fmt.Print(word[prev:i], "-")
		prev = i
	}
	fmt.Println(word[prev:])
	// Output: hy-phen-ation
}

func ExampleResolve() {
	id, ok := hyphen.Resolve("en-GB")
	fmt.Println(id, ok)
	_, ok = hyphen.Resolve("tlh")
	fmt.Println(ok)
	// Output:
	// en-gb true
	// false
}

func ExampleNew() {
	h, err := hyphen.New([]string{"a1b"}, nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(h.Breaks("xxxabxxx"))
	// Output: [4]
}

func ExampleAuto() {
	a := hyphen.NewAuto("en")
	fmt.Println(len(a.Hyphenate("hyphenation", "en")), len(a.Hyphenate("hyphenation", "")), len(a.Hyphenate("hyphenation", "xx")))
	// Output: 2 2 0
}

func ExampleLanguages() {
	fmt.Println(len(hyphen.Languages()) > 20)
	// Output: true
}
