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
// edit); nothing in the client waits for the UI otherwise.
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
// # Outline, hints and pulled diagnostics
//
// Document.Symbols and Client.WorkspaceSymbols find names,
// Document.FoldingRanges what can be folded, Document.InlayHints the
// short texts to show inside the code and Document.CodeLenses the
// commands to show above it. Document.PullDiagnostics asks for
// diagnostics, which the server otherwise sends on its own; set
// Options.PullDiagnostics for it. Which of these a server answers, its
// Capabilities say, and some need a setting: gopls wants
// Options.InitializationOptions with "pullDiagnostics": true, and
// "hints" for the inlay hints it should give.
//
// # Limits
//
// The server is untrusted, but what it runs is not held back: a language
// server may run code that the project chooses (build scripts, plugins), so
// ask the user before ServerConfig.Start for a folder from a stranger.
// Incoming messages are bounded
// (Options.MaxMessageSize), as are the items of one answer
// (Options.MaxItems, Options.MaxSemanticTokens) and the kept standard error
// (Options.MaxStderrBytes). Positions out of range are clamped to the
// text, as the protocol says. A server cannot write files unless the
// program answers workspace/applyEdit (Options.OnApplyEdit), and
// window/showDocument is refused.
//
// Positions are UTF-16 only: the client offers no other encoding, and
// every server supports it.
//
// Not supported: document links and highlights, call and type hierarchy,
// workspace and related-document diagnostics, inline values, on-type
// formatting, notebooks, watching files (FilesChanged tells the server
// of the program's own changes), dynamic registration (requests for it
// are accepted and ignored), snippets in completions, and resource
// operations in workspace edits (create, rename and delete files).
// Client.Call and Client.Notify send any request with the program's own
// types. A server
// run through "flatpak-spawn --host" works, but stopping it cannot reach
// what it starts on the host.
//
// # Status
//
// Experimental: checked against an in-process fake server only; gopls
// and clangd interop tests run where they are installed.
package lsp
