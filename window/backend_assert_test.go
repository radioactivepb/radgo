package window

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"testing"
)

// TestNoBareWinBackendAssert guards, on every platform, against
// asserting a Windows Window's or App's backend to the UI-thread-owned
// type. Window.be and App.be hold the winWin and winApp handles
// (winapp_windows.go); x.be.(*winWindow) or x.be.(*winBackend) compiles
// but never matches, which once made every NewPopup on Windows fall back
// to ErrNoPopups without a word. Unwrap the handle instead.
func TestNoBareWinBackendAssert(t *testing.T) {
	files, err := filepath.Glob("*_windows.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("no Windows sources found: %v", err)
	}
	fset := token.NewFileSet()
	for _, f := range files {
		file, err := parser.ParseFile(fset, f, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			ta, ok := n.(*ast.TypeAssertExpr)
			if !ok || ta.Type == nil {
				return true
			}
			sel, ok := ta.X.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "be" {
				return true
			}
			star, ok := ta.Type.(*ast.StarExpr)
			if !ok {
				return true
			}
			if id, ok := star.X.(*ast.Ident); ok && (id.Name == "winWindow" || id.Name == "winBackend") {
				t.Errorf("%s: .be.(*%s) never matches; unwrap winWin/winApp", fset.Position(ta.Pos()), id.Name)
			}
			return true
		})
	}
}
