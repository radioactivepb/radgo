package lsp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
	"git.radon.win/radon/radgo/radlib/net/jsonrpc"
	"git.radon.win/radon/radgo/radlib/net/lsp/internal/fakeserver"
)

const helperEnv = "RADLIB_LSP_TEST_SERVER"

// TestMain runs the test binary as a fake language server when asked, so
// that Start can be tested with a real process and no outside tool.
func TestMain(m *testing.M) {
	if mode := os.Getenv(helperEnv); mode != "" {
		helperServer(mode)
		return
	}
	// The package reaches sys/dbus through sys/shellenv.
	testutil.IsolatedMain(m)
}

func helperServer(mode string) {
	s := fakeserver.New(stdrw{}, testCaps)
	s.OnExit = func() { os.Exit(0) }
	s.Handle("crash", func(ctx context.Context, _ json.RawMessage) (any, error) {
		s.Conn.Notify(ctx, "window/showMessage", Message{Type: MessageError, Message: "dying"})
		fmt.Fprintln(os.Stderr, "fake server: crashing as asked")
		os.Exit(3)
		return nil, nil
	})
	if mode == "child" {
		// Start a child that would outlive the server if nobody stopped
		// the process group.
		cmd := exec.Command(os.Args[0], "-test.run=^$")
		cmd.Env = append(os.Environ(), helperEnv+"=sleep")
		cmd.Start()
		fmt.Fprintf(os.Stderr, "child %d\n", cmd.Process.Pid)
	}
	if mode == "sleep" {
		time.Sleep(time.Minute)
		return
	}
	<-s.Conn.Done()
	os.Exit(1)
}

type stdrw struct{}

func (stdrw) Read(p []byte) (int, error)  { return os.Stdin.Read(p) }
func (stdrw) Write(p []byte) (int, error) { return os.Stdout.Write(p) }
func (stdrw) Close() error                { os.Stdin.Close(); return os.Stdout.Close() }

const testCaps = `{
 "textDocumentSync": {"openClose": true, "change": 2, "save": {"includeText": true}},
 "completionProvider": {"triggerCharacters": ["."], "resolveProvider": true},
 "hoverProvider": true,
 "signatureHelpProvider": {"triggerCharacters": ["("], "retriggerCharacters": [","]},
 "definitionProvider": {},
 "declarationProvider": false,
 "referencesProvider": true,
 "renameProvider": {"prepareProvider": true},
 "documentFormattingProvider": true,
 "documentRangeFormattingProvider": true,
 "codeActionProvider": {"codeActionKinds": ["quickfix"], "resolveProvider": true},
 "executeCommandProvider": {"commands": ["fake.cmd"]},
 "semanticTokensProvider": {"legend": {"tokenTypes": ["function"], "tokenModifiers": []}, "full": true}
}`

func testCtx(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	return ctx
}

// testPair returns a Client connected to a fake server over net.Pipe.
func testPair(t *testing.T, caps string, opt *Options) (*Client, *fakeserver.Server) {
	t.Helper()
	p1, p2 := net.Pipe()
	s := fakeserver.New(p2, caps)
	c, err := NewClient(testCtx(t), p1, opt)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c.Close()
		s.Conn.Close()
		<-s.Conn.Done()
	})
	return c, s
}

func TestClientInitialize(t *testing.T) {
	root := URI("file:///src/proj")
	c, s := testPair(t, testCaps, &Options{ClientName: "radtest", ClientVersion: "0.3", RootURI: root, Locale: "en-US",
		InitializationOptions: map[string]bool{"x": true}})
	m, _ := s.Wait("initialize", 1, time.Second)
	var p struct {
		ProcessID    int               `json:"processId"`
		ClientInfo   ServerInfo        `json:"clientInfo"`
		RootURI      URI               `json:"rootUri"`
		Locale       string            `json:"locale"`
		Folders      []WorkspaceFolder `json:"workspaceFolders"`
		InitOptions  map[string]bool   `json:"initializationOptions"`
		Capabilities struct {
			General struct {
				PositionEncodings []string `json:"positionEncodings"`
			} `json:"general"`
		} `json:"capabilities"`
	}
	if err := json.Unmarshal(m.Params, &p); err != nil {
		t.Fatal(err)
	}
	if p.ProcessID != os.Getpid() || p.ClientInfo.Name != "radtest" || p.RootURI != root || p.Locale != "en-US" ||
		len(p.Folders) != 1 || p.Folders[0].Name != "proj" || !p.InitOptions["x"] ||
		fmt.Sprint(p.Capabilities.General.PositionEncodings) != "[utf-16]" {
		t.Errorf("initialize params: %s", m.Params)
	}
	if _, ok := s.Wait("initialized", 1, 5*time.Second); !ok {
		t.Fatal("no initialized")
	}
	if c.Server().Name != "fake" {
		t.Errorf("Server = %+v", c.Server())
	}
	k := c.Capabilities()
	if !k.OpenClose || k.Change != SyncIncremental || !k.Save || !k.SaveText || !k.Completion || !k.CompletionResolve ||
		fmt.Sprint(k.CompletionTriggers) != "[.]" || !k.Hover || !k.SignatureHelp || fmt.Sprint(k.SignatureRetriggers) != "[,]" ||
		!k.Definition || k.Declaration || !k.References || !k.Rename || !k.PrepareRename || !k.Formatting ||
		!k.RangeFormatting || !k.CodeAction || !k.CodeActionResolve || fmt.Sprint(k.ExecuteCommands) != "[fake.cmd]" ||
		k.PositionEncoding != "utf-16" {
		t.Errorf("capabilities: %+v", k)
	}
	if c.Err() != nil {
		t.Errorf("Err while running = %v", c.Err())
	}
}

func TestCapabilitiesForms(t *testing.T) {
	k := decodeCapabilities(json.RawMessage(`{"textDocumentSync": 1, "hoverProvider": {"workDoneProgress": true}, "renameProvider": true, "definitionProvider": null}`))
	if !k.OpenClose || k.Change != SyncFull || !k.Hover || !k.Rename || k.PrepareRename || k.Definition || k.Save {
		t.Errorf("%+v", k)
	}
	k = decodeCapabilities(json.RawMessage(`{"textDocumentSync": {"change": 7}, "completionProvider": "bad"}`))
	if k.Change != SyncFull || k.OpenClose || k.Completion {
		t.Errorf("odd values: %+v", k)
	}
}

func TestClientInitError(t *testing.T) {
	p1, p2 := net.Pipe()
	s := fakeserver.New(p2, "{}")
	defer s.Conn.Close()
	s.Handle("initialize", func(context.Context, json.RawMessage) (any, error) {
		return nil, &jsonrpc.Error{Code: 1, Message: "unknown protocol version", Data: json.RawMessage(`{"retry": true}`)}
	})
	_, err := NewClient(testCtx(t), p1, nil)
	var ie *InitError
	if !errors.As(err, &ie) || !ie.Retry {
		t.Fatalf("err = %#v", err)
	}
	var je *jsonrpc.Error
	if !errors.As(err, &je) || je.Code != 1 {
		t.Errorf("no *jsonrpc.Error in %v", err)
	}
}

func TestClientServerRequests(t *testing.T) {
	var edits []*WorkspaceEdit
	var mu sync.Mutex
	opt := &Options{
		RootURI: "file:///w",
		Settings: func(scope URI, section string) any {
			return map[string]string{"scope": string(scope), "section": section}
		},
	}
	c, s := testPair(t, testCaps, opt)
	ctx := testCtx(t)
	var cfg []map[string]string
	err := s.Conn.Call(ctx, "workspace/configuration", map[string]any{"items": []map[string]string{
		{"scopeUri": "file:///w/a.go", "section": "gopls"}, {}}}, &cfg)
	if err != nil || len(cfg) != 2 || cfg[0]["section"] != "gopls" || cfg[0]["scope"] != "file:///w/a.go" || cfg[1]["section"] != "" {
		t.Errorf("configuration = %v, %v", cfg, err)
	}
	var res applyResult
	edit := map[string]any{"label": "fix", "edit": map[string]any{"documentChanges": []any{
		map[string]any{"textDocument": map[string]any{"uri": "file:///w/a.go", "version": 4},
			"edits": []any{map[string]any{"range": Range{}, "newText": "x"}}}}}}
	if err := s.Conn.Call(ctx, "workspace/applyEdit", edit, &res); err != nil || res.Applied {
		t.Errorf("applyEdit without OnApplyEdit = %+v, %v", res, err)
	}
	c.opt.OnApplyEdit = func(ctx context.Context, label string, e *WorkspaceEdit) error {
		mu.Lock()
		defer mu.Unlock()
		edits = append(edits, e)
		if label != "fix" {
			return errors.New("bad label")
		}
		return nil
	}
	if err := s.Conn.Call(ctx, "workspace/applyEdit", edit, &res); err != nil || !res.Applied {
		t.Errorf("applyEdit = %+v, %v", res, err)
	}
	if len(edits) != 1 || edits[0].Versions["file:///w/a.go"] != 4 || edits[0].Changes["file:///w/a.go"][0].NewText != "x" {
		t.Errorf("edit = %+v", edits)
	}
	bad := map[string]any{"edit": map[string]any{"documentChanges": []any{map[string]any{"kind": "delete", "uri": "file:///w/a.go"}}}}
	if err := s.Conn.Call(ctx, "workspace/applyEdit", bad, &res); err != nil || res.Applied {
		t.Errorf("applyEdit with a delete = %+v, %v", res, err)
	}
	var doc map[string]bool
	if err := s.Conn.Call(ctx, "window/showDocument", map[string]string{"uri": "https://example.com"}, &doc); err != nil || doc["success"] {
		t.Errorf("showDocument = %v, %v", doc, err)
	}
	for _, m := range []string{"window/workDoneProgress/create", "client/registerCapability"} {
		if err := s.Conn.Call(ctx, m, map[string]string{}, nil); err != nil {
			t.Errorf("%s: %v", m, err)
		}
	}
	var folders []WorkspaceFolder
	if err := s.Conn.Call(ctx, "workspace/workspaceFolders", nil, &folders); err != nil || len(folders) != 1 || folders[0].URI != "file:///w" {
		t.Errorf("workspaceFolders = %v, %v", folders, err)
	}
	var je *jsonrpc.Error
	if err := s.Conn.Call(ctx, "x/unknown", nil, nil); !errors.As(err, &je) || je.Code != jsonrpc.CodeMethodNotFound {
		t.Errorf("unknown request: %v", err)
	}
}

func TestClientCallbacks(t *testing.T) {
	got := make(chan string, 10)
	opt := &Options{
		OnMessage:  func(m Message) { got <- fmt.Sprintf("msg %d %v %s", m.Type, m.Show, m.Message) },
		OnProgress: func(p Progress) { got <- fmt.Sprintf("progress %s %s %s", p.Token, p.Kind, p.Title) },
		OnDiagnostics: func(uri URI, v int32, ok bool, d []Diagnostic) {
			got <- fmt.Sprintf("diag %s %d %v %d %s", uri, v, ok, len(d), d[0].Message)
		},
		MaxItems: 2,
	}
	_, s := testPair(t, testCaps, opt)
	ctx := testCtx(t)
	s.Conn.Notify(ctx, "window/logMessage", Message{Type: MessageLog, Message: "hello"})
	s.Conn.Notify(ctx, "window/showMessage", Message{Type: MessageError, Message: "oops"})
	s.Conn.Notify(ctx, "$/progress", map[string]any{"token": "t1", "value": map[string]string{"kind": "begin", "title": "Loading"}})
	d := map[string]any{"message": "bad", "range": Range{}}
	s.Conn.Notify(ctx, "textDocument/publishDiagnostics", map[string]any{"uri": "file:///a.go", "version": 3, "diagnostics": []any{d, d, d}})
	s.Conn.Notify(ctx, "telemetry/event", map[string]int{"x": 1})
	want := []string{"msg 4 false hello", "msg 1 true oops", `progress "t1" begin Loading`, "diag file:///a.go 3 true 2 bad"}
	for _, w := range want {
		select {
		case g := <-got:
			if g != w {
				t.Errorf("got %q, want %q", g, w)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("no %q", w)
		}
	}
}

func TestClientCallOrderAndCancel(t *testing.T) {
	c, s := testPair(t, testCaps, nil)
	ctx := testCtx(t)
	release, cancelled := make(chan struct{}), make(chan struct{})
	s.Handle("slow", func(ctx context.Context, _ json.RawMessage) (any, error) {
		select {
		case <-ctx.Done():
			close(cancelled)
			return nil, &jsonrpc.Error{Code: codeRequestCancelled, Message: "cancelled"}
		case <-release:
			return 1, nil
		}
	})
	s.Handle("workspace/executeCommand", func(_ context.Context, p json.RawMessage) (any, error) {
		return p, nil
	})
	s.Handle("modified", func(context.Context, json.RawMessage) (any, error) {
		return nil, &jsonrpc.Error{Code: codeContentModified, Message: "modified"}
	})
	for i := range 3 {
		if err := c.Notify(ctx, "note", i); err == nil {
			t.Fatal("non-object params accepted")
		}
		if err := c.Notify(ctx, "note", []int{i}); err != nil {
			t.Fatal(err)
		}
	}
	res, err := c.ExecuteCommand(ctx, Command{Command: "fake.cmd", Arguments: []json.RawMessage{json.RawMessage(`1`)}})
	if err != nil || string(res) != `{"arguments":[1],"command":"fake.cmd"}` {
		t.Errorf("ExecuteCommand = %s, %v", res, err)
	}
	if err := c.Call(ctx, "modified", nil, nil); !errors.Is(err, ErrContentModified) {
		t.Errorf("content modified: %v", err)
	}
	cctx, cancel := context.WithCancel(ctx)
	errc := make(chan error, 1)
	go func() { errc <- c.Call(cctx, "slow", nil, nil) }()
	s.Wait("slow", 1, 5*time.Second)
	cancel()
	if err := <-errc; !errors.Is(err, ErrCancelled) || !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled call: %v", err)
	}
	select {
	case <-cancelled:
	case <-time.After(10 * time.Second):
		t.Error("server request not cancelled ($/cancelRequest)")
	}
	close(release)
	var methods []string
	for _, m := range s.Methods() {
		if m == "note" || m == "workspace/executeCommand" || m == "slow" {
			methods = append(methods, m)
		}
	}
	if fmt.Sprint(methods) != "[note note note workspace/executeCommand slow]" {
		t.Errorf("order: %v", methods)
	}
}

func TestClientShutdown(t *testing.T) {
	c, s := testPair(t, testCaps, nil)
	if err := c.Shutdown(testCtx(t)); err != nil {
		t.Fatal(err)
	}
	s.Wait("exit", 1, 5*time.Second)
	ms := s.Methods()
	if len(ms) < 2 || ms[len(ms)-2] != "shutdown" || ms[len(ms)-1] != "exit" {
		t.Errorf("methods %v", ms)
	}
	<-c.Done()
	if !errors.Is(c.Err(), ErrClosed) {
		t.Errorf("Err = %v", c.Err())
	}
	if err := c.Notify(testCtx(t), "x", nil); !errors.Is(err, ErrClosed) {
		t.Errorf("Notify after Shutdown = %v", err)
	}
	if err := c.Call(testCtx(t), "x", nil, nil); !errors.Is(err, ErrClosed) {
		t.Errorf("Call after Shutdown = %v", err)
	}
	if err := c.Shutdown(testCtx(t)); err != nil {
		t.Errorf("second Shutdown = %v", err)
	}
}

// A server that stops answering shutdown is cut off after ShutdownTimeout.
func TestClientShutdownTimeout(t *testing.T) {
	c, s := testPair(t, testCaps, &Options{ShutdownTimeout: 100 * time.Millisecond})
	s.Handle("shutdown", func(ctx context.Context, _ json.RawMessage) (any, error) {
		<-ctx.Done()
		return nil, nil
	})
	start := time.Now()
	if err := c.Shutdown(testCtx(t)); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("Shutdown took %v", d)
	}
}

func TestClientPeerGone(t *testing.T) {
	c, s := testPair(t, testCaps, nil)
	s.Conn.Close()
	select {
	case <-c.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("client did not end")
	}
	if err := c.Err(); err == nil || errors.Is(err, ErrClosed) {
		t.Errorf("Err = %v", err)
	}
	if err := c.Call(testCtx(t), "x", nil, nil); !errors.Is(err, ErrClosed) {
		t.Errorf("Call = %v", err)
	}
}

func TestTail(t *testing.T) {
	tl := newTail(5)
	tl.Write([]byte("abc"))
	tl.Write([]byte("def"))
	if string(tl.bytes()) != "bcdef" {
		t.Errorf("%q", tl.bytes())
	}
	tl.Write([]byte("0123456789"))
	if string(tl.bytes()) != "56789" {
		t.Errorf("%q", tl.bytes())
	}
}

func helperCmd(mode string) *exec.Cmd {
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	cmd.Env = append(os.Environ(), helperEnv+"="+mode)
	return cmd
}

// Start runs a real process, and Shutdown ends it and its child.
func TestStartProcess(t *testing.T) {
	if testing.Short() {
		t.Skip("starts processes")
	}
	c, err := Start(testCtx(t), helperCmd("child"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if c.Server().Name != "fake" {
		t.Errorf("Server = %+v", c.Server())
	}
	var child int
	deadline := time.Now().Add(10 * time.Second)
	for child == 0 && time.Now().Before(deadline) {
		fmt.Sscanf(strings.TrimSpace(string(c.Stderr())), "child %d", &child)
		time.Sleep(10 * time.Millisecond)
	}
	if err := c.Shutdown(testCtx(t)); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(c.Err(), ErrClosed) {
		t.Errorf("Err = %v", c.Err())
	}
	if child == 0 {
		t.Fatalf("no child pid in stderr %q", c.Stderr())
	}
	if alive(child) {
		t.Errorf("child %d still running after Shutdown", child)
	}
}

// A server that exits on its own gives an *ExitError with its code and
// standard error.
func TestStartCrash(t *testing.T) {
	if testing.Short() {
		t.Skip("starts processes")
	}
	c, err := Start(testCtx(t), helperCmd("plain"), nil)
	if err != nil {
		t.Fatal(err)
	}
	c.Notify(testCtx(t), "crash", nil)
	select {
	case <-c.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("client did not end")
	}
	var ee *ExitError
	if !errors.As(c.Err(), &ee) || ee.Code != 3 || !strings.Contains(string(ee.Stderr), "crashing as asked") {
		t.Fatalf("Err = %#v", c.Err())
	}
	if err := c.Close(); err != nil {
		t.Error(err)
	}
}

func TestStartErrors(t *testing.T) {
	cmd := helperCmd("plain")
	cmd.Stdout = os.Stdout
	if _, err := Start(testCtx(t), cmd, nil); err == nil {
		t.Error("Start with Stdout set succeeded")
	}
	if _, err := Start(testCtx(t), exec.Command("/nonexistent/lsp-server"), nil); err == nil {
		t.Error("Start of a missing program succeeded")
	}
}

// documentChanges, when present, replaces changes.
func TestWorkspaceEditBothForms(t *testing.T) {
	var w WorkspaceEdit
	err := json.Unmarshal([]byte(`{"changes": {"file:///a": [{"range": {"start": {"line": 0, "character": 0}, "end": {"line": 0, "character": 0}}, "newText": "x"}]},
		"documentChanges": [{"textDocument": {"uri": "file:///a", "version": 3}, "edits": [{"range": {"start": {"line": 0, "character": 0}, "end": {"line": 0, "character": 0}}, "newText": "x"}]}]}`), &w)
	if err != nil || len(w.Changes["file:///a"]) != 1 || w.Versions["file:///a"] != 3 {
		t.Errorf("%+v %v", w, err)
	}
}

// Close started from a callback ends the client.
func TestClientCloseFromCallback(t *testing.T) {
	var c *Client
	ready := make(chan struct{})
	c, s := testPair(t, testCaps, &Options{OnMessage: func(Message) {
		<-ready
		go c.Close() // a callback must not wait for itself
	}})
	close(ready)
	s.Conn.Notify(testCtx(t), "window/logMessage", Message{Type: MessageLog, Message: "bye"})
	select {
	case <-c.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("client did not end")
	}
	if !errors.Is(c.Err(), ErrClosed) {
		t.Errorf("Err = %v", c.Err())
	}
}

// A Call whose ctx ends while it waits behind a blocked write returns
// without touching params or result afterwards.
func TestClientCallAbandoned(t *testing.T) {
	c, s := testPair(t, testCaps, nil)
	block := make(chan struct{})
	c.enqueue(func(*jsonrpc.Conn) { <-block }) // the writer is busy
	ctx, cancel := context.WithTimeout(testCtx(t), 50*time.Millisecond)
	defer cancel()
	var res json.RawMessage
	if err := c.Call(ctx, "late", map[string]int{}, &res); !errors.Is(err, ErrCancelled) {
		t.Errorf("Call = %v", err)
	}
	res = json.RawMessage("mine") // the caller owns res again
	close(block)
	if err := c.Notify(testCtx(t), "after", nil); err != nil {
		t.Fatal(err)
	}
	for _, m := range s.Methods() {
		if m == "late" {
			t.Error("abandoned request was sent")
		}
	}
	if string(res) != "mine" {
		t.Errorf("res = %s", res)
	}
}

// Unlike jsonrpc's, a negative MaxMessageSize keeps the default limit.
func TestClientNegativeMaxMessageSize(t *testing.T) {
	c, s := testPair(t, testCaps, &Options{MaxMessageSize: -1})
	// The client stops reading at the header, so Notify may fail.
	go s.Conn.Notify(testCtx(t), "window/logMessage", Message{Message: strings.Repeat("x", jsonrpc.DefaultMaxMessageSize)})
	select {
	case <-c.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("client did not end")
	}
	if !errors.Is(c.Err(), ErrTooLarge) {
		t.Errorf("Err = %v", c.Err())
	}
}

// A message over MaxMessageSize ends the client with ErrTooLarge.
func TestClientTooLarge(t *testing.T) {
	c, s := testPair(t, testCaps, &Options{MaxMessageSize: 4096})
	s.Conn.Notify(testCtx(t), "window/logMessage", Message{Message: strings.Repeat("x", 8192)})
	select {
	case <-c.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("client did not end")
	}
	if !errors.Is(c.Err(), ErrTooLarge) {
		t.Errorf("Err = %v", c.Err())
	}
	start := time.Now()
	if err := c.Shutdown(testCtx(t)); err != nil || time.Since(start) > 2*time.Second {
		t.Errorf("Shutdown after the end = %v after %v", err, time.Since(start))
	}
}
