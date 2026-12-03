package cmap

import "sort"

// EachUnicode calls fn for every code the CMap gives text, in ascending code
// order, expanding ranges, for at most limit codes. It reports false when the
// limit cut the walk short.
func (c *CMap) EachUnicode(limit int, fn func(code uint32, text string)) bool {
	type ent struct {
		code uint32
		text string
	}
	var all []ent
	seen := map[uint32]bool{}
	complete := true
	for x, d := c, 0; x != nil && d <= maxUseDepth; x, d = x.Use, d+1 {
		for code, s := range x.bfChars {
			if !seen[code] {
				seen[code] = true
				all = append(all, ent{code, s})
			}
		}
		for _, r := range x.bfRanges {
			rs := []rune(r.base)
			if len(rs) == 0 || len(rs) > maxTextLen {
				continue
			}
			for code := r.lo; code <= r.hi && code >= r.lo; code++ {
				if len(all) >= limit {
					complete = false
					break
				}
				if seen[code] {
					continue
				}
				seen[code] = true
				t := append([]rune(nil), rs...)
				t[len(t)-1] += rune(code - r.lo)
				all = append(all, ent{code, string(t)})
			}
		}
	}
	sort.Slice(all, func(i, j int) bool { return all[i].code < all[j].code })
	for i, e := range all {
		if i >= limit {
			return false
		}
		fn(e.code, e.text)
	}
	return complete
}

// HasCrossingRange reports a bfrange whose codes run across a boundary of the
// last code byte, which ISO 32000-2 9.10.3 does not allow: only the last
// byte of a range's destination is incremented, so readers that follow the
// rule read such a range correctly only up to the boundary.
func (c *CMap) HasCrossingRange() bool {
	for x, d := c, 0; x != nil && d <= maxUseDepth; x, d = x.Use, d+1 {
		for _, r := range x.bfRanges {
			if r.lo>>8 != r.hi>>8 {
				return true
			}
		}
	}
	return false
}
