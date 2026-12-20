// Package lspedit gives a widget.CodeEditor the features of a language
// server, through radlib's net/lsp: diagnostics as gutter marks and wavy
// underlines, completion, hover text, signature help, go to definition,
// find references, rename, formatting and quick fixes.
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
// inside the folders the program lists (EditFolders). Semantic tokens are
// not supported yet.
//
// # Status
//
// Experimental: new in 0.3, checked against gopls and clangd only. The
// API may change in a minor release.
package lspedit
