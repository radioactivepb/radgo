package lspedit

import (
	"encoding/json"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/net/lsp"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
)

// The editor moved to another window, as a dock's floating panel is: the
// quick fix menu opens there.
func TestQuickFixInTheEditorsWindow(t *testing.T) {
	h, ed, b, f := setup(t, "package a\n\nfunc g() { f }\n")
	f.handle("textDocument/codeAction", func(json.RawMessage) (any, error) {
		return []any{map[string]any{"title": "Add a comment", "kind": "quickfix", "edit": map[string]any{
			"changes": map[lsp.URI]any{testURI: []any{map[string]any{"range": rng(0, 0, 0, 0), "newText": "// c\n"}}}}}}, nil
	})
	h.Root().SetContent(nil)
	float := widgettest.New(t, ed, nil)
	ed.Focus()
	float.Frame()
	ed.Select(strings.Index(ed.Text(), "f }"), strings.Index(ed.Text(), "f }"))
	b.Actions()[4].Run() // Quick Fix
	until(t, h, "quick fix menu", func() bool {
		float.Frame()
		return treeHas(h, "Add a comment") || treeHas(float, "Add a comment")
	})
	if !treeHas(float, "Add a comment") {
		t.Errorf("the quick fix menu opened in the main window, not in the editor's")
	}
}
