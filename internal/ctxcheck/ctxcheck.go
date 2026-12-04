// Package ctxcheck backs the tests that every exported function taking a
// context.Context accepts a nil one. It lists such functions from the source,
// so a test table that misses a new one fails.
package ctxcheck

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"sort"
	"strings"
	"testing"
)

// Exported returns the exported functions and methods of the package in dir
// (non-test files only) that have a context.Context parameter, as "Name" or
// "Type.Name". Methods of unexported types are left out: callers cannot reach
// them except through an exported one.
func Exported(tb testing.TB, dir string) []string {
	tb.Helper()
	fset := token.NewFileSet()
	pkgs, err := parser.ParseDir(fset, dir, func(fi fs.FileInfo) bool {
		return !strings.HasSuffix(fi.Name(), "_test.go")
	}, 0)
	if err != nil {
		tb.Fatal(err)
	}
	var out []string
	for _, p := range pkgs {
		for _, f := range p.Files {
			for _, d := range f.Decls {
				fd, ok := d.(*ast.FuncDecl)
				if !ok || !fd.Name.IsExported() || !hasContext(fd.Type.Params) {
					continue
				}
				name := fd.Name.Name
				if fd.Recv != nil && len(fd.Recv.List) == 1 {
					t := fd.Recv.List[0].Type
					if s, ok := t.(*ast.StarExpr); ok {
						t = s.X
					}
					id, ok := t.(*ast.Ident)
					if !ok || !id.IsExported() {
						continue
					}
					name = id.Name + "." + name
				}
				out = append(out, name)
			}
		}
	}
	sort.Strings(out)
	return out
}

func hasContext(fl *ast.FieldList) bool {
	for _, f := range fl.List {
		if se, ok := f.Type.(*ast.SelectorExpr); ok && se.Sel.Name == "Context" {
			if x, ok := se.X.(*ast.Ident); ok && x.Name == "context" {
				return true
			}
		}
	}
	return false
}

// Complete fails the test unless covered is exactly the set Exported finds in
// dir.
func Complete(tb testing.TB, dir string, covered []string) {
	tb.Helper()
	have := map[string]bool{}
	for _, n := range Exported(tb, dir) {
		have[n] = true
	}
	got := map[string]bool{}
	for _, n := range covered {
		got[n] = true
		if !have[n] {
			tb.Errorf("%s is tested with a nil context but takes none", n)
		}
	}
	for n := range have {
		if !got[n] {
			tb.Errorf("%s takes a context and is not in the nil-context test", n)
		}
	}
}

// Case is one function under test: its key as Exported names it and a call
// that passes a nil context to it with otherwise valid arguments.
type Case struct {
	Name string
	Call func()
}

// Run calls every case and fails on a panic, then checks the cases cover the
// package in dir. The call's own result is irrelevant: a nil context is treated
// as context.Background, so most calls succeed and the rest fail with an
// ordinary error.
func Run(t *testing.T, dir string, cases []Case) {
	t.Helper()
	names := make([]string, 0, len(cases))
	for _, c := range cases {
		names = append(names, c.Name)
		t.Run(c.Name, func(t *testing.T) {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("panicked with a nil context: %v", r)
				}
			}()
			c.Call()
		})
	}
	Complete(t, dir, names)
}
