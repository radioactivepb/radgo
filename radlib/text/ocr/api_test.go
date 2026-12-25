package ocr

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strings"
	"testing"
)

// The pure-Go engine has no model, so a constructor for it could only
// fail. Neither it nor what only it uses is part of the API (0.7). When a
// trained model is added, export them again and drop this test.
func TestNoEngineWithoutModel(t *testing.T) {
	files, err := os.ReadDir(".")
	if err != nil {
		t.Skipf("no source files here: %v", err)
	}
	fset := token.NewFileSet()
	check := func(id *ast.Ident) {
		n := id.Name
		if ast.IsExported(n) && (strings.Contains(n, "Builtin") || n == "ErrModel" || n == "MinConfidence") {
			t.Errorf("%s: %s is exported", fset.Position(id.Pos()), n)
		}
	}
	for _, e := range files {
		name := e.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(node ast.Node) bool {
			switch d := node.(type) {
			case *ast.FuncDecl:
				check(d.Name)
				return false
			case *ast.TypeSpec:
				check(d.Name)
			case *ast.ValueSpec:
				for _, id := range d.Names {
					check(id)
				}
			case *ast.Field:
				for _, id := range d.Names {
					check(id)
				}
			}
			return true
		})
	}
}
