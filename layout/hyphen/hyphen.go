// Package hyphen finds hyphenation points with Liang's algorithm, the method
// of TeX. It bundles the public hyph-utf8 pattern and exception files of 26
// languages (see data/NOTICES.txt for each file's copyright and licence) and
// builds hyphenators from the caller's own patterns.
//
// A [Hyphenator] and an [Auto] satisfy the layout engine's hyphenation hook
// (layout.Hyphenator) without this package importing it:
//
//	h := hyphen.For("de-DE")                // nil when no patterns are bundled
//	para.Hyphenator = h
//
// [Auto] picks patterns per word from the language of the text's style.
//
// # Rules
//
// A word is lower-cased letter by letter (the folding is Unicode's simple
// lower-casing), padded with the "." word boundary and matched against the
// patterns; the highest number between two letters wins and an odd number
// allows a break. A break is a point only if at least LeftMin letters stay
// before it and RightMin after it, and only in words of at least MinWordLength
// letters and at most 255. An exception word replaces the patterns for that
// word (an entry without hyphens forbids every break) and is held to the same
// minimums.
//
// Defaults: words under 5 letters are not hyphenated; LeftMin and RightMin
// are the language's own typesetting minimums from its pattern file (2 and 3
// for American and British English, Portuguese, Slovak, Estonian, Welsh and
// Irish; 1 and 1 for monotonic Greek; 2 and 2 for the rest, and for patterns
// supplied by the caller).
package hyphen

import (
	"errors"
	"fmt"
	"unicode"
	"unicode/utf8"
)

// ErrPattern is wrapped by errors for a pattern or exception that cannot be
// used: empty, or holding a digit that is not a single decimal digit between
// letters.
var ErrPattern = errors.New("hyphen: invalid pattern")

// MaxWordLetters is the longest word that is hyphenated; longer words are
// left alone.
const MaxWordLetters = 255

const (
	// DefaultMinWordLength is the shortest word, in letters, that is
	// hyphenated unless an option says otherwise.
	DefaultMinWordLength = 5
	defaultMin           = 2
	// maxPatternLetters bounds one pattern so a hostile file cannot make
	// matching quadratic in its length.
	maxPatternLetters = 64
)

// Option adjusts a hyphenator.
type Option func(*settings)

type settings struct {
	minWord, left, right int
	setMinWord           bool
	setLeft, setRight    bool
}

// WithMinWordLength sets the shortest word, in letters, that is hyphenated.
// Values below 1 are taken as 1.
func WithMinWordLength(n int) Option {
	return func(s *settings) { s.minWord, s.setMinWord = max(n, 1), true }
}

// WithLeftMin sets how many letters must stay before a hyphen. Values below 1
// are taken as 1.
func WithLeftMin(n int) Option { return func(s *settings) { s.left, s.setLeft = max(n, 1), true } }

// WithRightMin sets how many letters must stay after a hyphen. Values below 1
// are taken as 1.
func WithRightMin(n int) Option { return func(s *settings) { s.right, s.setRight = max(n, 1), true } }

type trieNode struct {
	next  map[rune]*trieNode
	votes []uint8 // gap values for the pattern ending here (len = letters+1), or nil
}

// Hyphenator finds hyphenation points in single words. It is immutable and
// safe for concurrent use.
type Hyphenator struct {
	root     *trieNode
	except   map[string][]int // lower-cased word to hyphen positions in letters
	minWord  int
	left     int
	right    int
	language string
}

// Language is the bundled language id of the hyphenator, or "" for one built
// from the caller's patterns.
func (h *Hyphenator) Language() string { return h.language }

// MinWordLength, LeftMin and RightMin report the settings in force.
func (h *Hyphenator) MinWordLength() int { return h.minWord }

// LeftMin reports how many letters stay before a hyphen.
func (h *Hyphenator) LeftMin() int { return h.left }

// RightMin reports how many letters stay after a hyphen.
func (h *Hyphenator) RightMin() int { return h.right }

func lowerRunes(word string) []rune {
	rs := make([]rune, 0, len(word))
	for _, r := range word {
		rs = append(rs, unicode.ToLower(r))
	}
	return rs
}

// New builds a hyphenator from TeX-style patterns ("hy3ph", ".ach4", "n2at":
// letters with single digits between them, "." for the word boundary) and
// exceptions (words with hyphens at the allowed breaks, "as-so-ciate"). Letters
// are folded to lower case. A pattern that repeats an earlier one's letters
// replaces it. Without options the minimums are 5 letters per word and 2 and 2.
// A bad pattern or exception returns an error wrapping [ErrPattern].
func New(patterns, exceptions []string, opts ...Option) (*Hyphenator, error) {
	var st settings
	for _, o := range opts {
		o(&st)
	}
	h := &Hyphenator{root: &trieNode{}, except: map[string][]int{}, minWord: DefaultMinWordLength, left: defaultMin, right: defaultMin}
	if st.setMinWord {
		h.minWord = st.minWord
	}
	if st.setLeft {
		h.left = st.left
	}
	if st.setRight {
		h.right = st.right
	}
	for _, p := range patterns {
		if err := h.addPattern(p); err != nil {
			return nil, err
		}
	}
	for _, e := range exceptions {
		if err := h.addException(e); err != nil {
			return nil, err
		}
	}
	return h, nil
}

func (h *Hyphenator) addPattern(p string) error {
	if !utf8.ValidString(p) {
		return fmt.Errorf("%w: %q is not UTF-8", ErrPattern, p)
	}
	var letters []rune
	votes := []uint8{0}
	seen := false // a digit was read in the current gap
	for _, r := range p {
		switch {
		case r >= '0' && r <= '9':
			if seen {
				return fmt.Errorf("%w: two digits in a row in %q", ErrPattern, p)
			}
			votes[len(letters)] = uint8(r - '0')
			seen = true
		case unicode.IsSpace(r) || r == '%':
			return fmt.Errorf("%w: unexpected %q in %q", ErrPattern, r, p)
		default:
			letters = append(letters, unicode.ToLower(r))
			votes = append(votes, 0)
			seen = false
		}
	}
	if len(letters) == 0 || len(letters) > maxPatternLetters {
		return fmt.Errorf("%w: %q has %d letters", ErrPattern, p, len(letters))
	}
	n := h.root
	for _, r := range letters {
		if n.next == nil {
			n.next = map[rune]*trieNode{}
		}
		c := n.next[r]
		if c == nil {
			c = &trieNode{}
			n.next[r] = c
		}
		n = c
	}
	n.votes = votes
	return nil
}

func (h *Hyphenator) addException(e string) error {
	if !utf8.ValidString(e) || e == "" {
		return fmt.Errorf("%w: exception %q", ErrPattern, e)
	}
	var key []rune
	var points []int
	for _, r := range e {
		if r == '-' {
			if len(key) == 0 {
				return fmt.Errorf("%w: exception %q starts with a hyphen", ErrPattern, e)
			}
			if len(points) == 0 || points[len(points)-1] != len(key) {
				points = append(points, len(key))
			}
			continue
		}
		if unicode.IsSpace(r) {
			return fmt.Errorf("%w: exception %q holds a space", ErrPattern, e)
		}
		key = append(key, unicode.ToLower(r))
	}
	if len(key) > MaxWordLetters {
		return nil
	}
	// A hyphen at the very end is not a point.
	for len(points) > 0 && points[len(points)-1] >= len(key) {
		points = points[:len(points)-1]
	}
	h.except[string(key)] = points
	return nil
}

// Breaks returns the hyphenation points of a word as offsets in letters (runes)
// from its start: a hyphen may go before the letter at each offset. The word
// is one run of letters; it is folded to lower case first. The result is empty
// for a word that is too short or too long and never nil.
func (h *Hyphenator) Breaks(word string) []int {
	rs := lowerRunes(word)
	n := len(rs)
	out := []int{}
	if n < h.minWord || n > MaxWordLetters || n < 2 {
		return out
	}
	lo, hi := max(h.left, 1), min(n-h.right, n-1)
	if pts, ok := h.except[string(rs)]; ok {
		for _, p := range pts {
			if p >= lo && p <= hi {
				out = append(out, p)
			}
		}
		return out
	}
	// w = "." + word + ".": gap g sits before w[g]; word offset i is gap i+1.
	w := make([]rune, 0, n+2)
	w = append(w, '.')
	w = append(w, rs...)
	w = append(w, '.')
	v := make([]uint8, len(w)+1)
	for s := 0; s < len(w); s++ {
		node := h.root
		for k := s; k < len(w); k++ {
			node = node.next[w[k]]
			if node == nil {
				break
			}
			if node.votes != nil {
				for g, val := range node.votes {
					if val > v[s+g] {
						v[s+g] = val
					}
				}
			}
		}
	}
	for i := lo; i <= hi; i++ {
		if v[i+1]&1 == 1 {
			out = append(out, i)
		}
	}
	return out
}

// Hyphenate implements the layout engine's hook: it returns the break points
// of a word as byte offsets into word. The language is ignored; use [Auto] to
// choose patterns by language.
func (h *Hyphenator) Hyphenate(word, language string) []int {
	return byteOffsets(word, h.Breaks(word))
}

func byteOffsets(word string, pts []int) []int {
	if len(pts) == 0 {
		return nil
	}
	out := make([]int, 0, len(pts))
	i, k := 0, 0
	for off := range word {
		for k < len(pts) && pts[k] == i {
			out = append(out, off)
			k++
		}
		i++
	}
	return out
}
