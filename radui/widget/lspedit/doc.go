// Package lspedit gives a widget.CodeEditor the features of a language
// server, through radlib's net/lsp: diagnostics as gutter marks and wavy
// underlines, colours by meaning (semantic tokens), completion with
// snippets, hover text, signature help, go to definition, find references,
// rename, formatting, quick fixes, folding, inlay hints, code lenses and a
// list of the file's symbols.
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
// that a newer request or an edit made stale. An answer that would move
// the caret or take the keyboard (Go to Definition, Find References, the
// Rename prompt, the Quick Fix menu, the symbol list) is dropped when the
// user has typed, moved the caret or left the editor since asking, and so
// are a completion list and signature help that the keyboard has left.
// Completions are listed in the order of their sortText (the label when
// they have none), and the one the server preselects is selected while
// nothing of the word is typed. Hover text and diagnostics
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
// No rename, quick fix or other workspace edit from a server changes what
// is in the folder of a version control system (.git, .hg, .svn or .jj,
// and a git repository under any name, told by the HEAD, objects and refs
// in it), whose hooks and settings can name commands to run: one that names such a file,
// open or not, is refused as a whole, also for a file the user opened
// there. The name is matched in any case, in the path as the server writes
// it and where its links lead; on Windows also with dots or spaces after
// it, with a stream (".git::$INDEX_ALLOCATION") or as a short name such as
// GIT~1. Only these names are matched: a bare repository under another name,
// such as .bare or repo.git, is not recognised. Format Document and
// completion, which change only the text of the editor they were asked
// from, work there. This does not make server edits
// safe to take from a server that is not trusted: it can still change a
// build script or another file of the project that something will run.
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
// # Folding, hints, lenses and symbols
//
// These are asked for as semantic tokens are: when the document opens, a
// quarter of a second after the last edit and when the server wants it,
// and an answer about a text that has changed since is dropped. A server
// that cannot give one of them is not asked, and nothing is said.
//
// Folding ranges are on unless Options.NoFolding is set. A closed fold
// hides whole lines, so a range's last line stays in view when it has more
// than the server folded, such as "} else {" or a closing brace.
//
// The ranges come some time after Attach, and nothing says when. To open
// a file again as it was left, give the editor the lines its Folded
// returned (SetFolded) as soon as its text is set: it holds them until
// the first ranges arrive and closes those folds then.
//
// Inlay hints and code lenses change what the editor looks like, so a
// program asks for them with Options.InlayHints and Options.CodeLenses.
// Hints are asked for the lines in view and some around them. A click on
// a lens has the server run its command; a command that the server does
// not run goes to Options.OnCommand. gopls gives hints and most lenses
// only when its settings ask for them (lsp.Options.Settings, section
// "gopls"), such as
//
//	map[string]any{
//		"hints":      map[string]bool{"parameterNames": true, "assignVariableTypes": true},
//		"codelenses": map[string]bool{"test": true},
//	}
//
// The Go to Symbol action (Primary+Shift+O) lists the file's symbols;
// Binding.Symbols and Binding.GoToSymbol are for a program's own list.
//
// # Snippets and pulled diagnostics
//
// A Workspace, and so Servers, tells its server that snippets are taken
// (lsp.Options.Snippets), and a snippet completion then has places to fill
// in with Tab (CodeEditor.InsertSnippet); Options.NoSnippets inserts it as
// plain text instead. It also says that diagnostics are pulled
// (lsp.Options.PullDiagnostics), so that a server that offers that is
// asked after each pause in typing; diagnostics the server sends on its
// own show as before. gopls offers it with the setting "pullDiagnostics".
// To turn either off, clear the field in ServersOptions.Configure or in
// NewWorkspace's start. A program that makes its own Client for Attach
// sets the two fields itself.
//
// # Status
//
// Experimental: its API was read for the compatibility promise in 1.5, and
// what had to change has changed. It stays Experimental until programs have
// used that form for a release, as package lsp does. Tested with gopls 0.25
// and clangd 18 on Linux, and with no other server.
package lspedit
