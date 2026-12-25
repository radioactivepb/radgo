package lspedit

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/net/jsonrpc"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
	"git.radon.win/radon/radgo/radui/window"
)

// settleFrames runs frames long enough for late answers and messages.
func settleFrames(h interface{ Frame() }) {
	for range 100 {
		h.Frame()
		time.Sleep(2 * time.Millisecond)
	}
}

// Format Document again before the answer formats once (#471).
func TestFormatAgainBeforeAnswer(t *testing.T) {
	h, ed, b, f := setup(t, "func f() {\nx()\n}\n")
	release := make(chan struct{})
	answers := 0
	var mu sync.Mutex
	f.handle("textDocument/formatting", func(json.RawMessage) (any, error) {
		<-release
		mu.Lock()
		answers++
		mu.Unlock()
		return []any{map[string]any{"range": rng(1, 0, 1, 0), "newText": "\t"}}, nil
	})
	for range 3 {
		b.Actions()[3].Run()
	}
	h.Frame()
	close(release)
	until(t, h, "format", func() bool { return strings.Contains(ed.Text(), "\t") })
	settleFrames(h)
	if want := "func f() {\n\tx()\n}\n"; ed.Text() != want {
		t.Errorf("text %q, want %q", ed.Text(), want)
	}
}

// completeWithImport accepts the only completion of a list whose item carries
// an import, with resolve answering as given.
func completeWithImport(t *testing.T, text string, item map[string]any, resolve func(json.RawMessage) (any, error), want string) {
	t.Helper()
	ed := widget.NewCodeEditor()
	ed.SetText(text)
	h := widgettest.New(t, ed, nil)
	ed.Focus()
	h.Frame()
	// The server says which commands it runs.
	caps := strings.Replace(testCaps, "{", `{"executeCommandProvider": {"commands": ["after"]},`, 1)
	c, f := newFakeConn(t, nil, caps, nil)
	b, err := Attach(h.Root(), ed, c, testURI, "go", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(b.Detach)
	f.handle("textDocument/completion", func(json.RawMessage) (any, error) {
		return []any{item}, nil
	})
	resolved := make(chan struct{}, 1)
	f.handle("completionItem/resolve", func(p json.RawMessage) (any, error) {
		defer func() { resolved <- struct{}{} }()
		return resolve(p)
	})
	ran := make(chan struct{}, 1)
	f.handle("workspace/executeCommand", func(json.RawMessage) (any, error) {
		ran <- struct{}{}
		return nil, nil
	})
	ed.Select(10, 10)
	ed.Complete()
	until(t, h, "list", func() bool { return b.lists == 1 })
	h.Press(window.KeyEnter, 0)
	wait470(t, "resolve", resolved)
	settleFrames(h)
	if ed.Text() != want {
		t.Errorf("text %q, want %q", ed.Text(), want)
	}
	if item["command"] != nil {
		wait470(t, "the item's command", ran)
	}
}

// A completion's import that came with the list is made though resolving
// the item gives it again, or fails (#471).
func TestCompletionImportWithResolve(t *testing.T) {
	const text = "package a\n\n\nfunc f() {}\n// end\n"
	item := func() map[string]any {
		return map[string]any{
			"label":    "main",
			"textEdit": map[string]any{"range": rng(1, 0, 1, 0), "newText": "func main() {\n}\n"},
			// Below the insertion, so that edits placed in the text with
			// the item in it go wrong.
			"additionalTextEdits": []any{map[string]any{"range": rng(4, 0, 4, 0), "newText": "// added\n"}},
			"command":             map[string]any{"title": "after", "command": "after"},
		}
	}
	const want = "package a\nfunc main() {\n}\n\n\nfunc f() {}\n// added\n// end\n"
	t.Run("echoed", func(t *testing.T) {
		completeWithImport(t, text, item(), func(p json.RawMessage) (any, error) {
			return p, nil
		}, want)
	})
	t.Run("failed", func(t *testing.T) {
		completeWithImport(t, text, item(), func(json.RawMessage) (any, error) {
			return nil, &jsonrpc.Error{Code: -32801, Message: "content modified"}
		}, want)
	})
}

// The editor keeps the list it shows when a newer answer no longer fits;
// the import of an item in it is for that list's text, not the newer one.
func TestCompletionImportOfKeptList(t *testing.T) {
	h, ed, b, f := setup(t, "package a\n\nfunc f() {\n\tpr\n}\n// end\n")
	asks := make(chan struct{}, 2)
	release := make(chan struct{})
	n := 0
	f.handle("textDocument/completion", func(json.RawMessage) (any, error) {
		asks <- struct{}{}
		if n++; n == 2 {
			<-release
		}
		return []any{map[string]any{"label": "print", "additionalTextEdits": []any{
			map[string]any{"range": rng(4+n, 0, 4+n, 0), "newText": "// added\n"}}}}, nil
	})
	f.handle("completionItem/resolve", func(p json.RawMessage) (any, error) { return p, nil })
	at := strings.Index(ed.Text(), "pr\n") + 2
	ed.Select(at, at)
	ed.Complete()
	until(t, h, "list", func() bool { return b.lists == 1 })
	<-asks
	ed.Buffer().Insert(0, []byte("// new\n"))
	h.Frame()
	ed.Complete()
	wait470(t, "the second ask", asks)
	h.Press(window.KeyLeft, 0)
	if !ed.CompletionsShown() {
		t.Fatal("the list closed")
	}
	close(release)
	until(t, h, "the second answer", func() bool { return b.lists == 2 })
	h.Press(window.KeyEnter, 0)
	settleFrames(h)
	if !strings.HasSuffix(ed.Text(), "}\n// added\n// end\n") {
		t.Errorf("text %q", ed.Text())
	}
}

// A code action that resolving disables does not run its command (#471).
func TestResolvedDisabledAction(t *testing.T) {
	for name, resolved := range map[string]map[string]any{
		"file operation": {"title": "Extract", "edit": map[string]any{"documentChanges": []any{
			map[string]any{"kind": "create", "uri": "file:///w/new.go"}}},
			"command": map[string]any{"title": "after", "command": "after"}},
		"disabled": {"title": "Extract", "disabled": map[string]any{"reason": "it creates, renames or deletes files"},
			"command": map[string]any{"title": "after", "command": "after"}},
	} {
		t.Run(name, func(t *testing.T) {
			h, ed, b, f := setup(t, "package a\n")
			f.handle("textDocument/codeAction", func(json.RawMessage) (any, error) {
				return []any{map[string]any{"title": "Extract", "data": 1}}, nil
			})
			f.handle("codeAction/resolve", func(json.RawMessage) (any, error) { return resolved, nil })
			ran := make(chan struct{}, 1)
			f.handle("workspace/executeCommand", func(json.RawMessage) (any, error) {
				ran <- struct{}{}
				return nil, nil
			})
			b.Actions()[4].Run()
			choose(t, h, "Extract")
			until(t, h, "toast", func() bool { return treeHas(h, "Extract: it creates, renames or deletes files") })
			settleFrames(h)
			if len(ran) != 0 || ed.Text() != "package a\n" {
				t.Errorf("command run %v, text %q", len(ran) != 0, ed.Text())
			}
		})
	}
}

// A snippet item's import that came with the list is made once, where it
// belongs, though resolving the item gives it again or fails, and the
// signature still shows in the call the snippet leaves the caret in.
func TestSnippetCompletionImport(t *testing.T) {
	for name, resolve := range map[string]func(json.RawMessage) (any, error){
		"echoed": func(p json.RawMessage) (any, error) { return p, nil },
		"failed": func(json.RawMessage) (any, error) {
			return nil, &jsonrpc.Error{Code: -32801, Message: "content modified"}
		},
	} {
		t.Run(name, func(t *testing.T) {
			item := snippetItem("g(${1:a}) {\n\t$0\n}")
			item[0].(map[string]any)["additionalTextEdits"] = []any{
				map[string]any{"range": rng(0, 0, 0, 0), "newText": "import \"x\"\n"},
				// Below the snippet, so that edits placed in the text with
				// it in go wrong.
				map[string]any{"range": rng(3, 0, 3, 0), "newText": "// added\n"},
			}
			h, ed, b, _ := viewSetup(t, "func f() {\n\t\n}\n// end\n", nil, &Options{NoFolding: true}, func(f *fake) {
				f.answer("textDocument/completion", item)
				f.handle("completionItem/resolve", resolve)
				f.answer("textDocument/signatureHelp", map[string]any{"signatures": []any{map[string]any{"label": "g(sig)"}}})
			})
			ed.UseTabs = true
			complete(t, h, ed, b, "fo")
			until(t, h, "signature help", func() bool { return ed.InfoShown(SigInfo) && treeHas(h, "sig") })
			settleFrames(h)
			if want := "import \"x\"\nfunc f() {\n\tg(a) {\n\t\t\n\t}\n}\n// added\n// end\n"; ed.Text() != want {
				t.Errorf("text %q, want %q", ed.Text(), want)
			}
			if !ed.SnippetActive() || ed.SelectedText() != "a" {
				t.Errorf("snippet %v, selected %q", ed.SnippetActive(), ed.SelectedText())
			}
		})
	}
}
