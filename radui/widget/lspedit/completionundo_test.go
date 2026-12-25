package lspedit

import (
	"encoding/json"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radui/window"
)

// A completion and the import it brings are one undo step, whether the
// import came with the list or from resolving the item.
func TestCompletionWithImportUndo(t *testing.T) {
	const src = "package a\n\nfunc f() {\n\tfmt\n}\n"
	const typed = "package a\n\nfunc f() {\n\tfmt.\n}\n"
	const want = "package a\nimport \"fmt\"\n\nfunc f() {\n\tfmt.Println\n}\n"
	imp := []any{map[string]any{"range": rng(1, 0, 1, 0), "newText": "import \"fmt\"\n"}}
	for _, listed := range []bool{true, false} {
		h, ed, b, f := setup(t, src)
		f.handle("textDocument/completion", func(json.RawMessage) (any, error) {
			it := map[string]any{"label": "Println"}
			if listed {
				it["additionalTextEdits"] = imp
			}
			return []any{it}, nil
		})
		f.handle("completionItem/resolve", func(p json.RawMessage) (any, error) {
			var it map[string]any
			if err := json.Unmarshal(p, &it); err != nil {
				return nil, err
			}
			it["additionalTextEdits"] = imp
			return it, nil
		})
		at := strings.Index(src, "fmt") + 3
		ed.Select(at, at)
		h.Type(".")
		until(t, h, "completion list", func() bool { return b.lists == 1 })
		h.Press(window.KeyEnter, 0)
		until(t, h, "the import", func() bool { return ed.Text() == want })
		ed.Undo()
		if got := ed.Text(); got != typed {
			t.Fatalf("listed %v: after one Undo: %q", listed, got)
		}
		if a, _ := ed.Selection(); ed.Buffer().LineOf(a) != 3 {
			t.Errorf("listed %v: after Undo the caret is on line %d", listed, ed.Buffer().LineOf(a))
		}
		ed.Redo()
		if got := ed.Text(); got != want {
			t.Errorf("listed %v: after Redo: %q", listed, got)
		}
	}
}

// What the user types between a completion and its late import keeps a
// step of its own.
func TestCompletionLateImportAfterTyping(t *testing.T) {
	h, ed, b, f := setup(t, "")
	release := make(chan struct{})
	f.handle("textDocument/completion", func(json.RawMessage) (any, error) {
		return []any{map[string]any{"label": "print"}}, nil
	})
	f.handle("completionItem/resolve", func(p json.RawMessage) (any, error) {
		<-release
		return map[string]any{"label": "print", "additionalTextEdits": []any{
			map[string]any{"range": rng(0, 0, 0, 0), "newText": "import\n"}}}, nil
	})
	h.Type("p")
	until(t, h, "completion list", func() bool { return b.lists > 0 && ed.CompletionsShown() })
	h.Press(window.KeyEnter, 0)
	if got := ed.Text(); got != "print" {
		t.Fatalf("accepted %q", got)
	}
	h.Type("()")
	close(release)
	until(t, h, "the import", func() bool { return strings.HasPrefix(ed.Text(), "import\n") })
	ed.Undo()
	if got := ed.Text(); got != "print()" {
		t.Errorf("Undo of the import left %q", got)
	}
}
