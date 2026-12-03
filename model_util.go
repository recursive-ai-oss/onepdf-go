package onepdf

import (
	"iter"
	"strconv"
)

// model_util.go in spirit: the small helpers the document-model files share.

// asciiEqualFold compares two strings, folding only the ASCII letters. The
// names and keywords PDF defines are ASCII; Unicode folding would also match
// characters the specification never meant.
func asciiEqualFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		x, y := a[i], b[i]
		if 'A' <= x && x <= 'Z' {
			x += 'a' - 'A'
		}
		if 'A' <= y && y <= 'Z' {
			y += 'a' - 'A'
		}
		if x != y {
			return false
		}
	}
	return true
}

// nodeID identifies a dictionary for cycle detection: its object number when
// it is indirect, otherwise the pointer.
func nodeID(d *Dict) any {
	if r := d.Ref(); !r.IsZero() {
		return r.Number
	}
	return d
}

// treeNodeLimit bounds how many nodes one name or number tree walk visits.
const treeNodeLimit = 1 << 22

// nameTree yields the entries of a name tree (ISO 32000-2 7.9.6) in tree
// order: the key as the file stores it and the value unresolved. The walk uses
// an explicit stack and visits each node once, so a cyclic or shared tree ends.
func nameTree(root *Dict) iter.Seq2[String, Object] {
	return func(yield func(String, Object) bool) {
		walkTree(root, "Names", func(arr *Array) bool {
			for i := 0; i+1 < arr.Len(); i += 2 {
				k, ok := arr.Get(i).(String)
				if !ok {
					continue
				}
				if !yield(k, arr.Raw(i+1)) {
					return false
				}
			}
			return true
		})
	}
}

// numberTree yields the entries of a number tree (ISO 32000-2 7.9.7), like nameTree.
func numberTree(root *Dict) iter.Seq2[int64, Object] {
	return func(yield func(int64, Object) bool) {
		walkTree(root, "Nums", func(arr *Array) bool {
			for i := 0; i+1 < arr.Len(); i += 2 {
				var k int64
				switch n := arr.Get(i).(type) {
				case Int:
					k = int64(n)
				case Real:
					k = toInt(n, 0)
				default:
					continue
				}
				if !yield(k, arr.Raw(i+1)) {
					return false
				}
			}
			return true
		})
	}
}

func walkTree(root *Dict, leafKey string, leaf func(*Array) bool) {
	if root == nil {
		return
	}
	visited := map[any]bool{nodeID(root): true}
	stack := []*Dict{root}
	for visits := 0; len(stack) > 0 && visits < treeNodeLimit; visits++ {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if arr := n.Array(leafKey); arr != nil {
			if !leaf(arr) {
				return
			}
		}
		if kids := n.Array("Kids"); kids != nil {
			for i := kids.Len() - 1; i >= 0; i-- {
				k, ok := kids.Get(i).(*Dict)
				if !ok || visited[nodeID(k)] {
					continue
				}
				visited[nodeID(k)] = true
				stack = append(stack, k)
			}
		}
	}
}

// textOf reads a string or name as text (ISO 32000-2 7.9.2.2).
func textOf(o Object) (string, bool) {
	switch v := o.(type) {
	case String:
		return v.Text(), true
	case Name:
		return string(v), true
	}
	return "", false
}

func itoa(n int) string { return strconv.Itoa(n) }
