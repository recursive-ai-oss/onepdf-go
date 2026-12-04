package tag

import (
	"fmt"
	"iter"
	"strconv"

	"recursiveai.org/go/onepdf"
)

func argErr(format string, args ...any) error {
	return fmt.Errorf("%w: %s", onepdf.ErrArgument, fmt.Sprintf(format, args...))
}

func editErr(format string, args ...any) error {
	return fmt.Errorf("%w: %s", onepdf.ErrNotEditable, fmt.Sprintf(format, args...))
}

func sprintf(format string, a ...any) string { return fmt.Sprintf(format, a...) }

func itoa(n int) string { return strconv.Itoa(n) }

func limitErr(name string, max int64) error { return &onepdf.LimitError{Limit: name, Max: max} }

// nodeID identifies a dictionary for cycle detection: its object number when
// it is indirect, otherwise the pointer.
func nodeID(d *onepdf.Dict) any {
	if r := d.Ref(); !r.IsZero() {
		return r.Number
	}
	return d
}

// textOf reads a string or name as text (ISO 32000-2 7.9.2.2).
func textOf(o onepdf.Object) (string, bool) {
	switch v := o.(type) {
	case onepdf.String:
		return v.Text(), true
	case onepdf.Name:
		return string(v), true
	}
	return "", false
}

func toInt(v onepdf.Object, def int64) int64 {
	switch n := v.(type) {
	case onepdf.Int:
		return int64(n)
	case onepdf.Real:
		return int64(n)
	}
	return def
}

// numberTreeLimit bounds how many nodes one number tree walk visits.
const numberTreeLimit = 1 << 22

// numberTree yields the entries of a number tree (ISO 32000-2 7.9.7): the key and the value
// unresolved. The walk uses an explicit stack and visits each node once, so a cyclic or
// shared tree ends.
func numberTree(root *onepdf.Dict) iter.Seq2[int64, onepdf.Object] {
	return func(yield func(int64, onepdf.Object) bool) {
		if root == nil {
			return
		}
		visited := map[any]bool{nodeID(root): true}
		stack := []*onepdf.Dict{root}
		for visits := 0; len(stack) > 0 && visits < numberTreeLimit; visits++ {
			n := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if arr := n.Array("Nums"); arr != nil {
				for i := 0; i+1 < arr.Len(); i += 2 {
					var k int64
					switch x := arr.Get(i).(type) {
					case onepdf.Int:
						k = int64(x)
					case onepdf.Real:
						k = int64(x)
					default:
						continue
					}
					if !yield(k, arr.Raw(i+1)) {
						return
					}
				}
			}
			if kids := n.Array("Kids"); kids != nil {
				for i := kids.Len() - 1; i >= 0; i-- {
					k, ok := kids.Get(i).(*onepdf.Dict)
					if !ok || visited[nodeID(k)] {
						continue
					}
					visited[nodeID(k)] = true
					stack = append(stack, k)
				}
			}
		}
	}
}
