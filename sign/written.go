package sign

// A signed object, or an entry of one, is unchanged only if it is written as
// before: the same tokens, white space between them and the order of dictionary
// keys aside. Readers differ over too many spellings for equal values to be
// enough.

import (
	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/internal/hook"
)

// sameEntry reports that both dictionaries lack the entry, or have it with the
// same value written the same way.
func (st *stepper) sameEntry(a, b *onepdf.Dict, key string) bool {
	return a.Has(key) == b.Has(key) && st.equal(a.Raw(key), b.Raw(key)) &&
		st.sameSpelling(hook.Written(a, key, 0), hook.Written(b, key, 0))
}

// sameItem reports that the arrays' items at i are written the same way.
func (st *stepper) sameItem(a *onepdf.Array, i int, b *onepdf.Array, j int) bool {
	return st.sameSpelling(hook.Written(a, "", i), hook.Written(b, "", j))
}

// sameSpelling compares two spellings, paying for a long one: it can be gone
// through many times. Running out reads as different.
func (st *stepper) sameSpelling(x, y string) bool {
	if len(x) == len(y) && len(x) >= 64 && !st.spend(len(x)>>6) {
		return false
	}
	return x == y
}

// sameEntries reports that two dictionaries read from revisions have each entry
// written the same way, in whatever order. A dictionary that was not read so,
// such as the one a caller's document holds, has nothing to compare.
func sameEntries(a, b *onepdf.Dict) bool {
	for _, k := range a.Keys() {
		if x, y := hook.Written(a, k, 0), hook.Written(b, k, 0); x != y && x != "" && y != "" {
			return false
		}
	}
	return true
}

// rawArray is rawList for a caller that needs how the items are written.
func (st *stepper) rawArray(v *view, d *onepdf.Dict, key string) *onepdf.Array {
	if d == nil {
		return nil
	}
	a, _ := v.doc.Resolve(d.Raw(key)).(*onepdf.Array)
	return a
}

// written compares how object n is written in two revisions, as far as the
// values do not carry that themselves: the spelling of an object that is no
// dictionary, array or stream, which have it for each of their entries, and
// the comments and null entries of any. unseen is set where those last differ.
func (st *stepper) written(a, b *view, n int, value onepdf.Object) (same, unseen bool) {
	read := func(v *view) (string, string, bool) {
		if v.tokens == nil {
			v.tokens = hook.Tokens(v.doc)
		}
		tokens, unseen, ok := v.tokens(n)
		st.spend(1 + len(tokens)>>6)
		return tokens, unseen, ok
	}
	x, xu, ok1 := read(a)
	y, yu, ok2 := read(b)
	if !ok1 || !ok2 {
		return false, true
	}
	switch value.(type) {
	case *onepdf.Dict, *onepdf.Array, *onepdf.Stream:
		return xu == yu, xu != yu
	}
	return x == y && xu == yu, xu != yu
}
