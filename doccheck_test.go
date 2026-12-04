package onepdf

import (
	"go/ast"
	goparser "go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

// Every exported identifier in every package of this module and of the fonts module has a doc comment.
func TestExportedHaveDocs(t *testing.T) {
	for _, root := range []string{".", "fonts"} {
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil || !d.IsDir() {
				return err
			}
			switch d.Name() {
			case "testdata", "internal", "bench", "tools", ".git":
				return filepath.SkipDir
			}
			if p != root && root == "." && d.Name() == "fonts" {
				return filepath.SkipDir // checked as its own root
			}
			for _, m := range missingDocs(t, p) {
				t.Errorf("%s", m)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

// missingDocs lists the exported declarations of the package in dir that have no doc comment, and the package
// itself when none of its files has one. A comment on a const or var group covers its members; a method on an
// unexported type is not part of the API.
func missingDocs(t testing.TB, dir string) []string {
	fset := token.NewFileSet()
	pkgs, err := goparser.ParseDir(fset, dir, func(fi fs.FileInfo) bool { return !strings.HasSuffix(fi.Name(), "_test.go") }, goparser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	at := func(p token.Pos, what string) {
		out = append(out, fset.Position(p).String()+": exported "+what+" has no doc comment")
	}
	for name, pkg := range pkgs {
		if strings.HasSuffix(name, "_test") || name == "main" {
			continue
		}
		hasPkgDoc := false
		for _, f := range pkg.Files {
			if f.Doc != nil {
				hasPkgDoc = true
			}
			for _, d := range f.Decls {
				switch d := d.(type) {
				case *ast.FuncDecl:
					if !d.Name.IsExported() || d.Doc != nil {
						continue
					}
					if d.Recv != nil && len(d.Recv.List) == 1 {
						type_ := d.Recv.List[0].Type
						if s, ok := type_.(*ast.StarExpr); ok {
							type_ = s.X
						}
						if ix, ok := type_.(*ast.IndexExpr); ok {
							type_ = ix.X
						}
						if id, ok := type_.(*ast.Ident); ok && !id.IsExported() {
							continue
						}
					}
					at(d.Pos(), "func "+d.Name.Name)
				case *ast.GenDecl:
					if d.Tok == token.IMPORT {
						continue
					}
					for _, s := range d.Specs {
						switch s := s.(type) {
						case *ast.TypeSpec:
							if s.Name.IsExported() && s.Doc == nil && d.Doc == nil {
								at(s.Pos(), "type "+s.Name.Name)
							}
						case *ast.ValueSpec:
							for _, n := range s.Names {
								if n.IsExported() && s.Doc == nil && s.Comment == nil && d.Doc == nil {
									at(n.Pos(), d.Tok.String()+" "+n.Name)
								}
							}
						}
					}
				}
			}
		}
		if !hasPkgDoc {
			out = append(out, dir+": package "+name+" has no package comment")
		}
	}
	return out
}
