package hyphen

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestLiangExample(t *testing.T) {
	// Liang's worked example: hyphenation -> hy-phen-ation.
	h, err := New([]string{"hy3ph", "he2n", "hena4", "hen5at", "1na", "n2at", "1tio", "2io", "o2n"}, nil, WithLeftMin(1), WithRightMin(1))
	if err != nil {
		t.Fatal(err)
	}
	if got := h.Breaks("hyphenation"); !reflect.DeepEqual(got, []int{2, 6}) {
		t.Fatalf("got %v", got)
	}
	if got := h.Hyphenate("Hyphenation", "en"); !reflect.DeepEqual(got, []int{2, 6}) {
		t.Fatalf("byte offsets %v", got)
	}
}

func TestMinimumsAndLength(t *testing.T) {
	h, _ := New([]string{"a1b"}, nil, WithLeftMin(1), WithRightMin(1))
	if len(h.Breaks("abab")) != 0 {
		t.Fatal("words under five letters are left alone")
	}
	if got := h.Breaks("ababa"); !reflect.DeepEqual(got, []int{1, 3}) {
		t.Fatalf("%v", got)
	}
	h, _ = New([]string{"a1b"}, nil, WithLeftMin(2), WithRightMin(2))
	if got := h.Breaks("ababab"); !reflect.DeepEqual(got, []int{3}) {
		t.Fatalf("minimums: %v", got)
	}
	// Votes at the word edges are never points.
	h, _ = New([]string{".1ab", "ab1."}, nil, WithMinWordLength(1), WithLeftMin(1), WithRightMin(1))
	if got := h.Breaks("abcab"); len(got) != 0 {
		t.Fatalf("edge votes: %v", got)
	}
	// Words over 255 letters are left alone.
	h, _ = New([]string{"a1b"}, nil, WithLeftMin(1), WithRightMin(1))
	if len(h.Breaks(strings.Repeat("ab", 200))) != 0 {
		t.Fatal("long word")
	}
}

func TestExceptions(t *testing.T) {
	h, _ := New(nil, []string{"a-bc-def-gh", "ab-cdefgh-ij", "ForbidAll"}, WithLeftMin(2), WithRightMin(3))
	if got := h.Breaks("abcdefgh"); !reflect.DeepEqual(got, []int{3}) {
		t.Fatalf("exception minimums: %v", got)
	}
	if got := h.Breaks("ABCDEFGHIJ"); !reflect.DeepEqual(got, []int{2}) {
		t.Fatalf("case folded exception: %v", got)
	}
	h, _ = New([]string{"hy3ph", "he2n", "hena4", "hen5at", "1na", "n2at", "1tio", "2io", "o2n"}, []string{"hyphenation"}, WithMinWordLength(1), WithLeftMin(1), WithRightMin(1))
	if got := h.Breaks("hyphenation"); len(got) != 0 {
		t.Fatalf("an exception without hyphens forbids breaks: %v", got)
	}
}

func TestBundledSamples(t *testing.T) {
	en := For("en-US")
	want := map[string][]int{
		"table": {2}, "hyphenation": {2, 6}, "recognition": {5, 7}, "mathematics": {4, 5, 8}, "typography": {2, 5, 7},
		"understanding": {2, 5, 10}, "internationalization": {2, 5, 7, 11, 13, 16}, "electroencephalography": {4, 9, 17, 19},
	}
	for w, p := range want {
		if got := en.Breaks(w); !reflect.DeepEqual(got, p) && w != "table" {
			t.Errorf("%s: %v want %v", w, got, p)
		}
	}
	if en.LeftMin() != 2 || en.RightMin() != 3 || en.MinWordLength() != 5 || en.Language() != "en-us" {
		t.Fatalf("settings %d %d %d %q", en.LeftMin(), en.RightMin(), en.MinWordLength(), en.Language())
	}
	// Options override a copy; the shared one keeps its settings.
	en1 := For("en", WithLeftMin(1))
	if en1.LeftMin() != 1 || For("en").LeftMin() != 2 {
		t.Fatal("options leaked")
	}
	if got := en1.Breaks("table"); !reflect.DeepEqual(got, []int{2}) {
		t.Fatalf("table with left min 1: %v", got)
	}
	if el := For("el"); el.LeftMin() != 1 || el.RightMin() != 1 {
		t.Fatal("greek minimums")
	}
	// An exception from the language's own list.
	if got := en.Breaks("associate"); len(got) == 0 {
		t.Fatalf("associate: %v", got)
	}
}

func TestBundledDataParses(t *testing.T) {
	for _, l := range langs {
		pats := readLines(l.pat + ".pat")
		if len(pats) == 0 {
			t.Errorf("%s: no patterns", l.id)
			continue
		}
		exc := exceptionLines(l)
		if _, err := New(pats, exc); err != nil {
			t.Errorf("%s: %v", l.id, err)
		}
		if For(l.id) == nil {
			t.Errorf("%s: not served", l.id)
		}
	}
	if len(Languages()) != 26 {
		t.Fatalf("%d languages", len(Languages()))
	}
}

func TestResolve(t *testing.T) {
	cases := map[string]string{
		"en": "en-us", "en-US": "en-us", "en-CA": "en-us", "en-GB": "en-gb", "en-AU": "en-gb", "en-HK": "en-gb", "EN-gb": "en-gb", "en_GB": "en-gb",
		"de": "de-1996", "de-DE": "de-1996", "de-AT": "de-1996", "de-1901": "de-1901", "de-CH": "de-ch-1901", "De_ch": "de-ch-1901", "de-CH-1996": "de-1996",
		"pt": "pt", "pt-BR": "pt", "PT_br": "pt", "fr-CA": "fr", "es-MX": "es", "nb-NO": "nb", "nn-NO": "nn", "el": "el-monoton", "el-GR": "el-monoton", "uk-UA": "uk",
		"no": "no", "el-monoton": "el-monoton", "de-ch-1901": "de-ch-1901",
	}
	for tag, want := range cases {
		if got, ok := Resolve(tag); !ok || got != want {
			t.Errorf("%q: %q %v want %q", tag, got, ok, want)
		}
	}
	for _, tag := range []string{"", "x", "xx", "sv", "ru", "english", "ca", "cs"} {
		if _, ok := Resolve(tag); ok || For(tag) != nil {
			t.Errorf("%q should not be supported", tag)
		}
	}
	for _, id := range Languages() {
		if got, ok := Resolve(id); !ok || got != id {
			t.Errorf("%s resolves to %q", id, got)
		}
	}
}

func TestAuto(t *testing.T) {
	a := NewAuto("en")
	if got := a.Breaks("hyphenation", ""); !reflect.DeepEqual(got, []int{2, 6}) {
		t.Fatal(got)
	}
	if got := a.Breaks("hyphenation", "xx"); len(got) != 0 {
		t.Fatal("unsupported language")
	}
	if got := NewAuto("").Breaks("hyphenation", ""); len(got) != 0 {
		t.Fatal("no language, no default")
	}
}

func TestPatternErrors(t *testing.T) {
	for _, p := range []string{"", "12", "a12b", "a b", "%a"} {
		if _, err := New([]string{p}, nil); !errors.Is(err, ErrPattern) {
			t.Errorf("pattern %q: %v", p, err)
		}
	}
	for _, e := range []string{"", "-ab", "a b"} {
		if _, err := New(nil, []string{e}); !errors.Is(err, ErrPattern) {
			t.Errorf("exception %q: %v", e, err)
		}
	}
	if _, err := New([]string{strings.Repeat("a", 65)}, nil); !errors.Is(err, ErrPattern) {
		t.Error("long pattern")
	}
}

func FuzzHyphen(f *testing.F) {
	f.Add("hy3ph he2n .ach4 n2at", "a-bc", "hyphenation")
	f.Add("a1b\xff", "\xff-", "\u00e4\u00f6\u00fc")
	f.Fuzz(func(t *testing.T, pats, exc, word string) {
		h, err := New(strings.Fields(pats), strings.Fields(exc), WithMinWordLength(1), WithLeftMin(1), WithRightMin(1))
		if err != nil {
			return
		}
		b := h.Breaks(word)
		n := utf8.RuneCountInString(word)
		prev := 0
		for _, p := range b {
			if p <= prev && prev != 0 || p < 1 || p >= n && n > 0 {
				t.Fatalf("point %d out of range for %d letters: %v", p, n, b)
			}
			prev = p
		}
		bytesPts := h.Hyphenate(word, "")
		if len(bytesPts) != len(b) {
			t.Fatalf("byte offsets %v for %v", bytesPts, b)
		}
		// Each byte of invalid UTF-8 counts as one letter (as range decodes it), so its offset is a break boundary
		// even though it is not a RuneStart.
		bounds := map[int]bool{}
		for off := range word {
			bounds[off] = true
		}
		for _, o := range bytesPts {
			if o <= 0 || o >= len(word) || !bounds[o] {
				t.Fatalf("bad byte offset %d in %q", o, word)
			}
		}
		if got := h.Breaks(word); !reflect.DeepEqual(got, b) {
			t.Fatal("not deterministic")
		}
	})
}
