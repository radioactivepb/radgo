package a11y

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strings"
	"testing"
)

func TestAccepts(t *testing.T) {
	text := &Text{Value: "x"}
	all := []RequestKind{DoAction, SetValue, SetText, InsertText, DeleteText, SetSelection, ScrollTo, ScrollBy, ScrollIntoView}
	if len(all) != int(endKinds)-1 {
		t.Fatalf("%d kinds listed of %d: a new kind needs a rule in accepts and a line here", len(all), endKinds-1)
	}
	edits := KindsOf(SetText, InsertText, DeleteText)
	for _, c := range []struct {
		name string
		n    *Node
		no   RequestKinds
	}{
		{"field", &Node{Role: RoleTextField, States: Editable, Text: text}, 0},
		{"read-only field", &Node{Role: RoleTextField, States: Editable | ReadOnly, Text: text}, edits | KindsOf(SetValue)},
		{"text", &Node{Role: RoleTextArea, Text: text}, edits},
		{"disabled", &Node{Role: RoleTextField, States: Editable | Disabled, Text: text}, KindsOf(all...)},
		{"progress bar", &Node{Role: RoleProgressBar, States: Editable, Value: &Value{}}, KindsOf(SetValue)},
		{"terminal", &Node{Role: RoleTerminal, States: Editable, Text: text, Refuses: edits | KindsOf(SetSelection)}, edits | KindsOf(SetSelection)},
		// Actions and Focusable say which actions a node has.
		{"refuses all", &Node{States: Editable, Refuses: KindsOf(all...)}, KindsOf(all[1:]...)},
		{"none", nil, KindsOf(all...)},
	} {
		for _, k := range all {
			if got := accepts(c.n, k); got == c.no.Has(k) {
				t.Errorf("%s: accepts(%d) = %v", c.name, k, got)
			}
		}
	}
	if k := KindsOf(); k != 0 || k.Has(SetText) || accepts(&Node{States: Editable}, endKinds) {
		t.Error("empty set or unknown kind")
	}
}

// Each adapter passes a request on in one place, which asks accepts
// first, so a node's refusal can't be missed on one platform.
func TestAcceptsGate(t *testing.T) {
	files, err := os.ReadDir(".")
	if err != nil {
		t.Skip(err)
	}
	// Where OnRequest is called, or on Windows a request is queued for
	// deliver, which calls it.
	want := map[string]bool{"atspi_linux.go serve": true, "nsax_darwin.go ask": true, "uiaprov.go request": true}
	for _, f := range files {
		if !strings.HasSuffix(f.Name(), ".go") || strings.HasSuffix(f.Name(), "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), f.Name(), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range file.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			passes, asks := false, false
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.CallExpr:
					switch f := n.Fun.(type) {
					case *ast.SelectorExpr:
						passes = passes || f.Sel.Name == "OnRequest"
					case *ast.Ident:
						asks = asks || f.Name == "accepts"
					}
				case *ast.CompositeLit: // uiaQueued{r: r}
					if id, ok := n.Type.(*ast.Ident); ok && id.Name == "uiaQueued" {
						for _, e := range n.Elts {
							kv, ok := e.(*ast.KeyValueExpr)
							passes = passes || !ok || kv.Key.(*ast.Ident).Name == "r"
						}
					}
				}
				return true
			})
			name := f.Name() + " " + fn.Name.Name
			if name == "uiaadapter.go deliver" || !passes {
				continue
			}
			if !want[name] || !asks {
				t.Errorf("%s passes a request on; asks accepts: %v", name, asks)
			}
			delete(want, name)
		}
	}
	for name := range want {
		t.Errorf("%s passes no request on", name)
	}
}

// A set holds every kind from 1 to 63, so a kind added later can be
// refused like the others.
func TestRequestKindsRoom(t *testing.T) {
	for k := RequestKind(1); k < 64; k++ {
		if !KindsOf(k).Has(k) {
			t.Error(k)
		}
	}
}
