package widget

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strings"
	"testing"
)

// TestExportedFuncsDocumented fails when an exported function or method in
// the package has no doc comment, so the docs pass stays done.
func TestExportedFuncsDocumented(t *testing.T) {
	fs := token.NewFileSet()
	pkgs, err := parser.ParseDir(fs, ".", func(i os.FileInfo) bool { return !strings.HasSuffix(i.Name(), "_test.go") }, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range pkgs {
		for _, f := range p.Files {
			for _, d := range f.Decls {
				if g, ok := d.(*ast.FuncDecl); ok && g.Name.IsExported() && g.Doc == nil {
					t.Errorf("%s: exported %s has no doc comment", fs.Position(g.Pos()), g.Name.Name)
				}
			}
		}
	}
}
