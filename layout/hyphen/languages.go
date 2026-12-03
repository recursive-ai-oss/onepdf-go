package hyphen

import (
	"embed"
	"slices"
	"strings"
	"sync"
)

//go:embed data/hyph-*.txt
var dataFS embed.FS

type langInfo struct {
	id          string
	pat, hyp    string // file stems
	left, right int
}

// The bundled languages, sorted by id. nb, nn and no share the Norwegian
// (Bokmål) patterns and differ in their exception lists. The minimums are the
// typesetting values each pattern file states (monotonic Greek 1 and 1,
// Lithuanian states none: 2 and 2).
var langs = []langInfo{
	{"bg", "bg", "", 2, 2},
	{"cy", "cy", "", 2, 3},
	{"da", "da", "", 2, 2},
	{"de-1901", "de-1901", "", 2, 2},
	{"de-1996", "de-1996", "", 2, 2},
	{"de-ch-1901", "de-ch-1901", "", 2, 2},
	{"el-monoton", "el-monoton", "", 1, 1},
	{"en-gb", "en-gb", "en-gb", 2, 3},
	{"en-us", "en-us", "en-us", 2, 3},
	{"es", "es", "", 2, 2},
	{"et", "et", "", 2, 3},
	{"fr", "fr", "", 2, 2},
	{"ga", "ga", "ga", 2, 3},
	{"gl", "gl", "", 2, 2},
	{"it", "it", "", 2, 2},
	{"la", "la", "", 2, 2},
	{"lt", "lt", "", 2, 2},
	{"nb", "nb", "nb", 2, 2},
	{"nl", "nl", "nl", 2, 2},
	{"nn", "nb", "nn", 2, 2},
	{"no", "nb", "no", 2, 2},
	{"pl", "pl", "pl", 2, 2},
	{"pt", "pt", "pt", 2, 3},
	{"sk", "sk", "sk", 2, 3},
	{"sl", "sl", "", 2, 2},
	{"uk", "uk", "", 2, 2},
}

// Languages lists the ids of the bundled languages, sorted: bg, cy, da,
// de-1901, de-1996, de-ch-1901, el-monoton, en-gb, en-us, es, et, fr, ga, gl,
// it, la, lt, nb, nl, nn, no, pl, pt, sk, sl, uk. Not bundled, for licence
// reasons: Swedish, Finnish, Icelandic, Catalan, Croatian, Russian, Turkish,
// Esperanto, Czech, Hungarian, Latvian and Romanian.
func Languages() []string {
	out := make([]string, len(langs))
	for i, l := range langs {
		out[i] = l.id
	}
	return out
}

// foldTag lower-cases ASCII letters and turns '_' into '-'.
func foldTag(tag string) string {
	b := []byte(tag)
	for i, c := range b {
		switch {
		case 'A' <= c && c <= 'Z':
			b[i] = c + 'a' - 'A'
		case c == '_':
			b[i] = '-'
		}
	}
	return string(b)
}

// Resolve maps a BCP 47 tag to the id of the bundled patterns that serve it:
// the match ignores case and treats '_' as '-'. A bundled id resolves to
// itself; "en" is American English unless the region is GB, AU, NZ, IE, ZA,
// IN, SG or HK; "de" is the 1996 spelling unless the tag says 1901, and a
// Swiss tag (CH) without 1996 gets the Swiss traditional patterns; "pt-BR"
// is "pt"; "el" is monotonic Greek; any other tag whose language subtag is a
// bundled id gets that id. ok is false when no patterns are bundled.
func Resolve(tag string) (id string, ok bool) {
	parts := strings.Split(foldTag(tag), "-")
	lang := parts[0]
	has := func(s string) bool { return slices.Contains(parts[1:], s) }
	switch lang {
	case "":
		return "", false
	case "en":
		for _, r := range []string{"gb", "au", "nz", "ie", "za", "in", "sg", "hk"} {
			if has(r) {
				return "en-gb", true
			}
		}
		return "en-us", true
	case "de":
		switch {
		case has("1996"):
			return "de-1996", true
		case has("1901"):
			if has("ch") {
				return "de-ch-1901", true
			}
			return "de-1901", true
		case has("ch"):
			return "de-ch-1901", true
		}
		return "de-1996", true
	case "el":
		return "el-monoton", true
	}
	if i := findLang(lang); i >= 0 {
		return langs[i].id, true
	}
	return "", false
}

// Supported reports whether patterns are bundled for the tag, as [Resolve]
// reads it.
func Supported(tag string) bool { _, ok := Resolve(tag); return ok }

func findLang(id string) int {
	i, ok := slices.BinarySearchFunc(langs, id, func(l langInfo, id string) int { return strings.Compare(l.id, id) })
	if !ok {
		return -1
	}
	return i
}

var (
	loadMu sync.Mutex
	loaded = map[string]*Hyphenator{}
)

// For returns the hyphenator of a bundled language, resolving the tag as
// [Resolve] does, with the language's own minimums and the default minimum
// word length; options override them. It returns nil when no patterns are
// bundled. The patterns are read the first time a language is used and
// shared; with options a new hyphenator shares them.
func For(tag string, opts ...Option) *Hyphenator {
	id, ok := Resolve(tag)
	if !ok {
		return nil
	}
	loadMu.Lock()
	base := loaded[id]
	if base == nil {
		base = load(findLang(id))
		loaded[id] = base
	}
	loadMu.Unlock()
	if len(opts) == 0 {
		return base
	}
	var st settings
	for _, o := range opts {
		o(&st)
	}
	h := *base
	if st.setMinWord {
		h.minWord = st.minWord
	}
	if st.setLeft {
		h.left = st.left
	}
	if st.setRight {
		h.right = st.right
	}
	return &h
}

func readLines(name string) []string {
	b, err := dataFS.ReadFile("data/hyph-" + name + ".txt")
	if err != nil {
		return nil
	}
	var out []string
	for _, l := range strings.Split(string(b), "\n") {
		l = strings.TrimSpace(l)
		if l == "" || l[0] == '%' || l[0] == '#' {
			continue
		}
		out = append(out, l)
	}
	return out
}

// exceptionLines reads a language's exception lists. Bokmål and Nynorsk
// start from the shared Norwegian list; their own list replaces an entry.
func exceptionLines(l langInfo) []string {
	var exc []string
	if l.id == "nb" || l.id == "nn" {
		exc = readLines("no.hyp")
	}
	if l.hyp != "" {
		exc = append(exc, readLines(l.hyp+".hyp")...)
	}
	return exc
}

func load(i int) *Hyphenator {
	l := langs[i]
	pats := readLines(l.pat + ".pat")
	exc := exceptionLines(l)
	h, err := New(pats, exc, WithLeftMin(l.left), WithRightMin(l.right))
	if err != nil {
		// The bundled files are checked by the tests; a bad line is skipped
		// rather than losing the language.
		h = &Hyphenator{root: &trieNode{}, except: map[string][]int{}, minWord: DefaultMinWordLength, left: l.left, right: l.right}
		for _, p := range pats {
			_ = h.addPattern(p)
		}
		for _, e := range exc {
			_ = h.addException(e)
		}
	}
	h.language = l.id
	return h
}

// Auto hyphenates with the patterns of each word's language: it resolves the
// language it is given as [Resolve] does, and uses the language's own
// minimums unless options say otherwise. Words in an unsupported language, or
// with no language and no default, get no points.
type Auto struct {
	defaultLang string
	opts        []Option
}

// NewAuto returns an Auto hyphenator. defaultLanguage serves words whose
// language is empty; options apply to every language.
func NewAuto(defaultLanguage string, opts ...Option) *Auto {
	return &Auto{defaultLang: defaultLanguage, opts: opts}
}

// Breaks returns the points of a word in letters; see [Hyphenator.Breaks].
func (a *Auto) Breaks(word, language string) []int {
	if language == "" {
		language = a.defaultLang
	}
	h := For(language, a.opts...)
	if h == nil {
		return []int{}
	}
	return h.Breaks(word)
}

// Hyphenate implements the layout engine's hook with byte offsets.
func (a *Auto) Hyphenate(word, language string) []int {
	return byteOffsets(word, a.Breaks(word, language))
}
