// Package lsp is a Language Server Protocol 3.17 client: it starts a
// language server such as gopls or clangd, keeps it told about the open
// documents, and asks it for diagnostics, completion, hover text and the
// other features of a code editor. It knows text/buffer but no widgets,
// so a terminal editor or a test can use it as well as radui (whose
// widget/lspedit binds a Document to a CodeEditor).
//
// It is not for writing a server: use net/jsonrpc for that.
//
// A quick start with gopls (shellenv.LookPath finds it also when the
// program was started from the macOS Dock):
//
//	path, err := shellenv.LookPath(ctx, "gopls")
//	if err != nil { ... }
//	c, err := lsp.Start(ctx, exec.Command(path), &lsp.Options{
//		RootURI: lsp.FileURI(dir),
//		OnDiagnostics: func(uri lsp.URI, version int32, ok bool, d []lsp.Diagnostic) { ... },
//	})
//	if err != nil { ... }
//	defer c.Shutdown(context.Background())
//
// # Goroutines
//
// Client methods are safe for concurrent use. Every message to the server
// goes through one queue, in the order the calls were made, so a request
// never overtakes the document change made before it. Messages from the
// server are handled one at a time, in arrival order, on the client's
// dispatch goroutine: the Options callbacks run there and must not block
// for long. Only Options.OnApplyEdit may wait (for the UI to apply an
// edit); nothing in the client waits for the UI otherwise. The one
// exception to the dispatch goroutine is pulled diagnostics with
// Options.PullDiagnostics.
//
// # Edits
//
// Answers that change text (Rename, Format, FormatRange, code actions and
// the server's own workspace/applyEdit) give ranges in the text of one
// document version. Document.Apply moves them to the current text and
// makes them one undo step; it refuses, with ErrContentModified, when the
// text they replace changed in the meantime. ApplyFile edits a file that
// no Document holds.
//
// # Semantic tokens
//
// Document.SemanticTokens asks what each name in the text is (a type, a
// parameter, a constant), for colours over those of a syntax
// highlighter. After the first answer, SemanticTokensDelta gets only what
// changed from servers that can (Capabilities().SemanticTokensDelta).
// SemanticTokensRange asks for a part of the text, for the lines in view
// of a large file. Answers hold byte offsets in the text of the
// Pending's Version; Document.MapOffset moves them to the current text.
// Some servers want a setting before they give tokens: older versions of
// gopls need Options.InitializationOptions with "semanticTokens": true.
//
// # Outline, hints, folds and lenses
//
// Document.Symbols lists what a document declares, for an outline, and
// Client.WorkspaceSymbols finds a name in the whole workspace.
// Document.InlayHints gives the parameter names and types a server would
// show inside lines, Document.FoldingRanges what can be folded, and
// Document.CodeLenses the commands to show above declarations (run one
// with Client.ExecuteCommand). Servers say which they have
// (Client.Capabilities), and some give nothing until a setting asks
// (Options.Settings, Options.InitializationOptions): gopls wants "hints"
// for inlay hints.
//
// # Pull diagnostics
//
// Servers send diagnostics on their own (the OnDiagnostics callbacks).
// Some can also, or only, be asked: Document.PullDiagnostics. A program
// that asks sets Options.PullDiagnostics, and OnDiagnostics then receives
// both kinds together. gopls answers pulls only with the setting
// "pullDiagnostics": true in Options.InitializationOptions.
//
// # Snippets
//
// With Options.Snippets a server may answer completion with snippets:
// text with tab stops and placeholders. CompletionItem.Snippet and
// ParseSnippet turn one into the text and the places to visit.
//
// # Limits
//
// The server is untrusted, but what it runs is not held back: a language
// server may run code that the project chooses (build scripts, plugins), so
// ask the user before ServerConfig.Start for a folder from a stranger.
// Incoming messages are bounded
// (Options.MaxMessageSize), as are the items of one answer
// (Options.MaxItems, Options.MaxSemanticTokens) and the kept standard error
// (Options.MaxStderrBytes). A tree of symbols is at most 64 deep, and
// ParseSnippet bounds what a snippet can expand to. Positions out of range are clamped to the
// text, as the protocol says. A server cannot write files unless the
// program answers workspace/applyEdit (Options.OnApplyEdit), and
// window/showDocument is refused.
//
// Positions are UTF-16 only: the client offers no other encoding, and
// every server supports it.
//
// Not supported: diagnostics of the whole workspace (workspace/diagnostic),
// resolving workspace symbols, document links and highlights, call and
// type hierarchy, on-type formatting, notebooks, watching files
// (FilesChanged tells the server of the program's own changes), dynamic
// registration (requests for it are accepted and ignored), snippet
// variable transforms, and resource operations in workspace edits (create,
// rename and delete files). Client.Call and Client.Notify send any request with the program's own types. A server
// run through "flatpak-spawn --host" works, but stopping it cannot reach
// what it starts on the host.
//
// # Status
//
// Experimental: its API was read for the compatibility promise in 1.5, and
// what had to change has changed. It stays Experimental until programs have
// used that form for a release. Tested against a fake server in the
// process, and on Linux with gopls 0.25 and clangd 18, which the tests use
// where they are installed.
package lsp
