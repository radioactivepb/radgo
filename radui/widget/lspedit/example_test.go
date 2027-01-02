package lspedit_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/net/jsonrpc"
	"git.radon.win/radon/radgo/radlib/net/lsp"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/lspedit"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
)

// A program that runs its own lsp.Client binds an editor to it with
// Attach. The Binding then offers its commands as Actions, and the file's
// symbols.
func ExampleAttach() {
	// A program has its window's Root, and a client from lsp.Start. This
	// example runs with no display and no server installed: widgettest
	// stands in for the window, and exampleClient for the server.
	editor := widget.NewCodeEditor()
	editor.SetText("package main\n\nfunc greet() {}\n\nfunc main() { greet() }\n")
	h := widgettest.New(t, editor, nil)
	client, err := exampleClient(context.Background(), nil)
	if err != nil {
		log.Fatal(err)
	}
	defer client.Close()

	b, err := lspedit.Attach(h.Root(), editor, client, "file:///src/main.go", "go", nil)
	if err != nil {
		log.Fatal(err)
	}
	defer b.Detach()
	h.Root().AddActions(b.Actions()...) // their shortcuts work from here on
	for _, a := range b.Actions()[:2] {
		fmt.Println(a.Label(), a.Shortcuts())
	}

	// The answer comes back on the UI goroutine.
	var symbols []lspedit.Symbol
	b.Symbols(func(list []lspedit.Symbol, err error) {
		if err != nil {
			log.Fatal(err)
		}
		symbols = list
	})
	runUntil(h, func() bool { return symbols != nil })
	for _, s := range symbols {
		fmt.Println("symbol:", s.Name)
	}
	b.GoToSymbol(symbols[1])
	start, end := editor.Selection()
	fmt.Printf("selected: %s\n", editor.Buffer().Slice(start, end))
	// Output:
	// Go to Definition [F12]
	// Find References [Shift+F12]
	// symbol: greet
	// symbol: main
	// selected: main
}

// Servers picks the language server by file name. A server runs code that
// the project chooses, so a program that opens folders from strangers asks
// the user first: here Allow says no, and nothing starts.
func ExampleServers_Open() {
	editor := widget.NewCodeEditor()
	h := widgettest.New(t, editor, nil)
	servers := lspedit.NewServers(h.Root(), []lsp.ServerConfig{
		{Command: "gopls", Languages: map[string]string{".go": "go"}, RootMarkers: []string{"go.mod", ".git"}},
	}, &lspedit.ServersOptions{
		Allow: func(cfg *lsp.ServerConfig, root string) bool { return false },
	})
	defer servers.Close(context.Background())

	// The editor works without a server in both cases.
	_, err := servers.Open(editor, "notes.txt", nil)
	fmt.Println(errors.Is(err, lspedit.ErrNoServer), err)
	_, err = servers.Open(editor, "main.go", nil)
	fmt.Println(errors.Is(err, lspedit.ErrNotAllowed), err)
	// Output:
	// true lspedit: no language server for this file
	// true lspedit: the language server was not allowed to start
}

// A Workspace runs one server for many editors, starts it again after a
// crash and says what state it is in. An editor can be attached before the
// server is ready.
func ExampleNewWorkspace() {
	h := widgettest.New(t, nil, nil)
	ready := false
	ws := lspedit.NewWorkspace(h.Root(), func(ctx context.Context, opt *lsp.Options) (*lsp.Client, error) {
		// A program sets opt.RootURI and returns lsp.Start's client. Pass
		// opt on: the Workspace has set it up.
		return exampleClient(ctx, opt)
	}, &lspedit.WorkspaceOptions{
		OnStatus: func(s lspedit.Status, detail string) {
			fmt.Println("server:", s)
			ready = s == lspedit.StatusReady
		},
	})
	for _, uri := range []lsp.URI{"file:///src/main.go", "file:///src/util.go"} {
		editor := widget.NewCodeEditor()
		if _, err := ws.Attach(editor, uri, "go", nil); err != nil {
			log.Fatal(err)
		}
	}
	runUntil(h, func() bool { return ready })

	// Close detaches the editors and stops the server. A program calls it
	// before it ends.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := ws.Close(ctx); err != nil {
		log.Fatal(err)
	}
	// Output:
	// server: starting
	// server: ready
	// server: stopped
}

// exampleClient returns a client of a small language server in this
// process. It knows the two symbols of ExampleAttach's text.
func exampleClient(ctx context.Context, opt *lsp.Options) (*lsp.Client, error) {
	mine, theirs := net.Pipe()
	symbol := func(name string, line, char int) map[string]any {
		r := map[string]any{
			"start": map[string]int{"line": line, "character": char},
			"end":   map[string]int{"line": line, "character": char + len(name)},
		}
		return map[string]any{"name": name, "kind": 12, "range": r, "selectionRange": r}
	}
	var server *jsonrpc.Conn
	server = jsonrpc.New(theirs, &jsonrpc.Options{CancelMethod: "$/cancelRequest",
		Handler: jsonrpc.HandlerFunc(func(_ context.Context, req *jsonrpc.Request) (any, error) {
			switch {
			case req.Method == "exit":
				go server.Close() // hang up, as a server process ends
				return nil, nil
			case req.Method == "initialize":
				return map[string]any{"capabilities": json.RawMessage(`{
					"textDocumentSync": {"openClose": true, "change": 2},
					"documentSymbolProvider": true}`)}, nil
			case req.Method == "textDocument/documentSymbol":
				return []any{symbol("greet", 2, 5), symbol("main", 4, 5)}, nil
			case req.IsNotification(), req.Method == "shutdown":
				return nil, nil
			}
			return nil, &jsonrpc.Error{Code: jsonrpc.CodeMethodNotFound, Message: req.Method}
		})})
	return lsp.NewClient(ctx, mine, opt)
}

// runUntil stands in for the window's event loop: it runs frames, which
// run what was posted to the UI goroutine, until done reports true.
func runUntil(h *widgettest.Harness, done func() bool) {
	for end := time.Now().Add(5 * time.Second); !done(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			log.Fatal("no answer from the server")
		}
		h.Frame()
	}
}

// exampleT stands in for the *testing.T a test passes to widgettest.New;
// examples have none.
type exampleT struct{ testing.TB }

func (exampleT) Helper()                   {}
func (exampleT) Fatalf(f string, a ...any) { panic(fmt.Sprintf(f, a...)) }

var t = exampleT{}
