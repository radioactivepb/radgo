// Package lspedit gives a widget.CodeEditor the features of a language
// server, through radlib's net/lsp: diagnostics as gutter marks and wavy
// underlines, colours by meaning (semantic tokens), completion, hover
// text, signature help, go to definition, find references, rename,
// formatting and quick fixes.
//
// A Workspace runs one server for many editors and starts it again after
// a crash:
//
//	ws := lspedit.NewWorkspace(root, func(ctx context.Context, opt *lsp.Options) (*lsp.Client, error) {
//		opt.RootURI = lsp.FileURI(dir)
//		return lsp.Start(ctx, exec.Command(goplsPath), opt)
//	}, &lspedit.WorkspaceOptions{OnStatus: showStatus})
//	b, err := ws.Attach(editor, lsp.FileURI(path), "go", nil)
//	if err != nil { ... }
//	root.AddActions(b.Actions()...)
//
// A program that supports several languages gives Servers a table of
// lsp.ServerConfig instead. It picks the server by file name, finds the
// program and the project root, and runs one Workspace for each:
//
//	servers := lspedit.NewServers(root, []lsp.ServerConfig{
//		{Command: "gopls", Languages: map[string]string{".go": "go"}, RootMarkers: []string{"go.work", "go.mod", ".git"}},
//		{Command: "clangd", Languages: map[string]string{".c": "c", ".h": "c", ".cpp": "cpp"}, RootMarkers: []string{"compile_commands.json", ".git"}},
//	}, &lspedit.ServersOptions{OnStatus: showStatus})
//	b, err := servers.Open(editor, path, nil)
//	if errors.Is(err, lspedit.ErrNoServer) { ... } // the editor works without
//	defer servers.Close(ctx)
//
// A language server runs code that the project chooses, such as build
// scripts and plugins. A program that opens folders from strangers should
// set ServersOptions.Allow and ask the user before a project's server
// starts; with Allow nil every project's server is started.
//
// Syntax colours come from the editor's styler (widget/syntax), so they are
// there with no server.
//
// Attach binds one editor to a Client the program runs itself.
//
// Everything runs on the UI goroutine: a Binding asks the server from
// there and gets the answers back through Root.Post, dropping answers
// that a newer request or an edit made stale. Hover text and diagnostics
// show together in one box when the pointer rests on the text; signature
// help shows above the caret as the server's trigger characters are
// typed. Ctrl+click (Command+click on macOS) goes to a definition.
//
// Edits from the server (rename, quick fixes, workspace/applyEdit) change
// open documents through lsp.Document.Apply, and change other files only
// inside the folders the program lists (EditFolders). No file that an
// editor bound by this package holds is written, whichever server it is
// bound to: an edit that would is refused as a whole. So Detach a binding,
// or close its Workspace or Servers, when the program is done with the
// editor, also when its window closes. Every running server whose
// workspace has a written file, or whose folders are not known (Attach),
// is told (lsp.Client.FilesChanged).
//
// Many servers, clangd among them, do not say which version of a document
// their edits are for, and may read the other open documents at any time
// before they answer. So a rename, quick fix or server command is refused
// as a whole, with a toast, when a document it changes, other than the one
// it was asked from, was typed in while the server worked, and when one
// was opened or closed since the server was asked.
//
// # Semantic tokens
//
// Names get the colour of what the server says they are (a parameter, a
// constant, a type) over the syntax highlighter's colours, which show at
// once and stay where the server says nothing. The Binding asks when the
// document opens, a quarter of a second after the last edit and when the
// server wants it, one request at a time; it gets only what changed from
// servers that can give that, and only the lines in view from those that
// give no more, when the server refuses the whole (gopls does for files
// over 100,000 bytes) or takes too long over it, or when that is over
// lsp.Options.MaxSemanticTokens.
// Until the answer the colours move along with the text. They come from
// the highlighter's theme; when that changes, call the editor's Restyle,
// as for the highlighter. Options.SemanticStyle gives other looks, and
// Options.NoSemanticTokens turns this off. Older versions of gopls give
// tokens only with lsp.Options.InitializationOptions set to
// map[string]any{"semanticTokens": true}.
//
// # Status
//
// Experimental: new in 0.3, checked against gopls and clangd only. The
// API may change in a minor release.
package lspedit
