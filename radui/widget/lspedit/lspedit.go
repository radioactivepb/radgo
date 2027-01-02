package lspedit

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"git.radon.win/radon/radgo/internal/undojoin"
	"git.radon.win/radon/radgo/radlib/net/lsp"
	"git.radon.win/radon/radgo/radlib/text/buffer"
	"git.radon.win/radon/radgo/radlib/text/highlight"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/internal/treehook"
	"git.radon.win/radon/radgo/radui/widget/internal/viewhook"
	"git.radon.win/radon/radgo/radui/window"
)

// The names of the gutter marks, decorations and infos a Binding sets on
// its editor.
const (
	MarkSet     = "lsp"           // SetGutterMarks and SetDecorations
	HoverInfo   = "lsp.hover"     // ShowInfo for hover text and diagnostics
	SigInfo     = "lsp.signature" // ShowInfo for signature help
	maxInfoText = 64 << 10        // hover text past this is cut
)

// Options configures a Binding. The zero value (or nil) is valid.
type Options struct {
	// OnOpenLocation opens a location in another file, for Go to
	// Definition and Find References. Nil means locations in other
	// files are not opened.
	OnOpenLocation func(loc lsp.Location)
	// OnReferences shows a list of references. Nil means Find
	// References goes to the first one.
	OnReferences func(locs []lsp.Location)
	// EditFolders are the folders in which rename and code actions may
	// change files that no editor holds (lsp.ApplyFile). A workspace
	// edit that touches any other file is refused as a whole, with a
	// toast, and so is one that touches a file in a .git, .hg, .svn or
	// .jj folder, wherever it is. Nil refuses every file that is not open.
	EditFolders []string
	// NoHover turns off hover text; diagnostics still show when the
	// pointer rests on them. NoSignatureHelp turns off signature help.
	NoHover, NoSignatureHelp bool
	// NoSemanticTokens turns off colours from the server's semantic
	// tokens.
	//
	// Experimental: new in 0.4.
	NoSemanticTokens bool
	// SemanticStyle gives the look of a semantic token of a type, such
	// as "parameter", with modifiers, such as "readonly" (do not modify
	// mods). A zero field keeps the syntax highlighter's look; Bold and
	// Italic do nothing. It runs on the UI goroutine when a line is laid
	// out, so it should be quick; call the editor's Restyle when its
	// colours change. Nil means ThemeStyle with the theme of the
	// editor's styler when that is a syntax.Highlighter, or else with a
	// theme for the editor's light or dark colours, and leaves types
	// that a highlighter knows as well (keywords, strings, numbers,
	// operators) to the editor's styler if it has one.
	//
	// Experimental: new in 0.4.
	SemanticStyle func(typ string, mods []string) widget.TextStyle

	// NoFolding leaves the editor's fold ranges to the program. Otherwise
	// a server that has folding ranges sets them
	// (CodeEditor.SetFoldRanges), so that blocks, comments and imports
	// can be folded away in the gutter. The server's replace any the
	// program has set, and Detach removes them without putting those back.
	//
	// Experimental: new in 0.6.
	NoFolding bool
	// NoSnippets inserts a snippet completion as plain text, without its
	// tab stops. Snippets come from a server that was told the program
	// takes them (lsp.Options.Snippets), as a Workspace and Servers do.
	//
	// Experimental: new in 0.6.
	NoSnippets bool
	// InlayHints shows the server's inlay hints, such as the names of
	// arguments and inferred types (CodeEditor.SetInlayHints). Many
	// servers give none until a setting asks for them
	// (lsp.Options.Settings); gopls wants "hints".
	//
	// Experimental: new in 0.6.
	InlayHints bool
	// CodeLenses shows the server's code lenses, the commands above lines
	// of code, such as "run test" (CodeEditor.SetCodeLenses). A click runs
	// a command the server can run; its edits come back through
	// workspace/applyEdit, under the same limits as other edits.
	//
	// Experimental: new in 0.6.
	CodeLenses bool
	// OnCommand gets the command of a clicked code lens, or of a chosen
	// completion, that the server does not run itself (it is not in
	// lsp.ServerCapabilities.ExecuteCommands): one the program is expected
	// to know. Nil shows such a lens as plain text. It runs on the UI
	// goroutine.
	//
	// The name and the arguments are the server's choice, and can come
	// from the file that is open: do only commands you know, and check
	// their arguments, before running a program or changing a file.
	//
	// Experimental: new in 0.6.
	OnCommand func(cmd lsp.Command)
}

// Binding ties a CodeEditor to an lsp.Document. Its methods must be
// called on the UI goroutine.
type Binding struct {
	r    *widget.Root
	ed   *widget.CodeEditor
	c    *lsp.Client
	doc  *lsp.Document
	uri  lsp.URI
	lang string
	opt  Options
	ws   *Workspace // nil for Attach

	ctx    context.Context
	cancel context.CancelFunc

	diags   []lsp.Diagnostic // as the server sent them
	diagVer int32            // the version their Spans refer to

	compSeq, hoverSeq, sigSeq, fmtSeq int
	// The requests a newer one replaces, cancelled when it is made, so a
	// server that never answers cannot pile them up.
	compCancel, hoverCancel, sigCancel, fmtCancel func()
	incomplete                                    bool // the last list asked for more on typing
	lists                                         int  // completion answers shown, for tests

	sem     semantic            // semantic.go
	refresh atomic.Bool         // a refresh waits for the UI goroutine
	plain   [2]*highlight.Theme // semTheme's light and dark themes

	ext extras // refresh.go
	// The editor has fold ranges, inlay hints or code lenses of ours.
	foldsSet, hintsSet, lensesSet bool
	// A refresh of these waits for the UI goroutine.
	refreshDiag, refreshHints, refreshLens atomic.Bool

	symSeq     int                    // counts uses of Go to Symbol
	symPalette *widget.CommandPalette // its latest list
	symCancel  func()                 // cancels its request

	saved   savedHooks
	onView  func() // the hook for the lines in view before hook (viewhook)
	actions []*widget.Action
	closed  bool
}

// savedHooks are the editor's hooks before Attach, put back by Detach.
type savedHooks struct {
	onComplete   func(int) []widget.CompletionItem
	completeOn   string
	onCompleted  func(widget.CompletionItem)
	onRest       func(int)
	onTyped      func(string)
	onTextClick  func(int, window.Mods) bool
	onScroll     func(gfx.Point)
	autoComplete bool
}

// Attach opens uri, whose text is ed's buffer, with the server c, and
// binds them: diagnostics become ed's "lsp" gutter marks and wavy
// underlines, semantic tokens its tokens (CodeEditor.SetTokens), folding
// ranges its folds, and, where Options ask for them, inlay hints and code
// lenses show. Completion, hover and signature help work as the user types
// and points, and Actions offers the commands. Ctrl+click
// (Command+click on macOS) goes to a definition. languageID is the LSP
// language identifier, such as "go".
//
// For snippet completions and pulled diagnostics, set
// lsp.Options.Snippets and lsp.Options.PullDiagnostics when making c (a
// Workspace and Servers do). Without the latter only the diagnostics the
// server sends on its own show.
//
// Attach must be called on r's UI goroutine; answers from the server
// come back to it through Root.Post. Detach undoes it. Menus, dialogs
// and messages open in the window the editor is in (a dock's floating
// panel has its own), and in r's while it is in none.
func Attach(r *widget.Root, ed *widget.CodeEditor, c *lsp.Client, uri lsp.URI, languageID string, opt *Options) (*Binding, error) {
	b := newBinding(r, ed, uri, languageID, opt)
	if err := b.open(c); err != nil {
		b.cancel()
		return nil, err
	}
	shareServer(c, nil) // the program's own client: its folders are not known
	b.hook()
	return b, nil
}

func newBinding(r *widget.Root, ed *widget.CodeEditor, uri lsp.URI, languageID string, opt *Options) *Binding {
	b := &Binding{r: r, ed: ed, uri: uri, lang: languageID}
	if opt != nil {
		b.opt = *opt
	}
	b.ctx, b.cancel = context.WithCancel(context.Background())
	b.saved = savedHooks{ed.OnComplete, ed.CompleteOn, ed.OnCompleted, ed.OnRest, ed.OnTyped, ed.OnTextClick, ed.OnScroll, ed.AutoComplete}
	return b
}

// open opens the document with c.
func (b *Binding) open(c *lsp.Client) error {
	doc, err := c.Open(b.uri, b.lang, b.ed.Buffer(), &lsp.DocumentOptions{
		OnDiagnostics: func(v int32, ok bool, ds []lsp.Diagnostic) {
			b.r.Post(func() { b.setDiagnostics(v, ok, ds) })
		},
		OnSemanticTokensRefresh: b.semRefreshed,
		OnDiagnosticsRefresh:    b.refreshed(&b.refreshDiag, func() *puller { return &b.ext.diag }),
		OnInlayHintRefresh:      b.refreshed(&b.refreshHints, func() *puller { return &b.ext.hint }),
		OnCodeLensRefresh:       b.refreshed(&b.refreshLens, func() *puller { return &b.ext.lens }),
	})
	if err != nil {
		return err
	}
	b.c, b.doc = c, doc
	b.ed.AutoComplete = true
	b.ed.CompleteOn = b.saved.completeOn + strings.Join(c.Capabilities().CompletionTriggers, "")
	b.semOpen()
	b.extrasOpen()
	return nil
}

// hook sets the editor's hooks, keeping the old ones for Detach.
func (b *Binding) hook() {
	shareEditor(b)
	ed := b.ed
	ed.OnComplete = b.complete
	ed.OnCompleted = b.completed
	if b.doc != nil {
		ed.AutoComplete = true
	}
	ed.OnRest = b.rest
	ed.OnTyped = b.typed
	ed.OnTextClick = b.textClick
	ed.OnScroll = b.scrolled
	b.onView = viewhook.Swap(ed, b.viewChanged)
}

// Workspace returns the workspace the binding is in, or nil for one that
// Attach made.
//
// Experimental: new in 0.4.
func (b *Binding) Workspace() *Workspace { return b.ws }

// Document returns the bound document, or nil while its server is not
// running (in a Workspace).
func (b *Binding) Document() *lsp.Document { return b.doc }

// Editor returns the bound editor.
func (b *Binding) Editor() *widget.CodeEditor { return b.ed }

// Detach closes the document, clears the marks, infos, fold ranges, inlay
// hints and code lenses the binding set, and puts back the editor's hooks
// as they were before Attach.
func (b *Binding) Detach() {
	if b.closed {
		return
	}
	b.closed = true
	unshareEditor(b)
	b.cancel()
	b.semClose()
	b.extrasClose()
	b.clearFolds()
	if b.doc != nil {
		b.doc.Close()
	}
	b.doc = nil
	if b.ws != nil {
		b.ws.remove(b)
	}
	ed, s := b.ed, b.saved
	ed.OnComplete, ed.CompleteOn, ed.OnCompleted = s.onComplete, s.completeOn, s.onCompleted
	ed.OnRest, ed.OnTyped, ed.OnTextClick, ed.AutoComplete = s.onRest, s.onTyped, s.onTextClick, s.autoComplete
	ed.OnScroll = s.onScroll
	viewhook.Swap(ed, b.onView)
	ed.SetGutterMarks(MarkSet, nil)
	ed.SetDecorations(MarkSet, nil)
	ed.CloseInfo(HoverInfo)
	ed.CloseInfo(SigInfo)
	for _, a := range b.actions {
		a.SetEnabled(false)
	}
}

// lost forgets the document after its server stopped (Workspace).
func (b *Binding) lost() {
	b.semClose()
	b.extrasClose()
	if b.doc != nil {
		b.doc.Close() // stops following the buffer
	}
	b.doc, b.c = nil, nil
	b.ed.AutoComplete = b.saved.autoComplete
	b.diags = nil
	b.ed.SetGutterMarks(MarkSet, nil)
	b.ed.SetDecorations(MarkSet, nil)
	b.ed.CloseInfo(SigInfo)
}

// wait runs p.Wait off the UI goroutine and then done on it, unless the
// binding was detached or its document replaced by then.
func wait[T any](b *Binding, p *lsp.Pending[T], done func(T, error)) {
	doc := b.doc
	go func() {
		res, err := p.Wait(b.ctx)
		b.r.Post(func() {
			if b.closed || b.doc != doc {
				return
			}
			done(res, err)
		})
	}()
}

// stayed notes where the user is, for an answer that would move the
// caret or take the keyboard. The func it returns reports whether they
// are still there: the selection where it was in the text, its line not
// edited, and the keyboard not gone from the editor. A program's edit of
// other lines moves nothing.
func (b *Binding) stayed() func() bool {
	doc, v := b.doc, b.doc.Version()
	line := func(off int) string {
		s := b.ed.Buffer().Snapshot()
		return string(s.Line(s.LineOf(off)))
	}
	start, end := b.ed.Selection()
	text, focused := line(end), b.ed.Focused()
	return func() bool {
		s, ok1 := doc.MapOffset(v, start, buffer.Before)
		e, ok2 := doc.MapOffset(v, end, buffer.Before)
		now, to := b.ed.Selection()
		return ok1 && ok2 && s == now && e == to && line(to) == text && (!focused || b.ed.Focused())
	}
}

// span moves a span of version v to the current text; ok is false when
// it can no longer be placed.
func (b *Binding) span(v int32, s lsp.Span) (start, end int, ok bool) {
	if b.doc == nil {
		return 0, 0, false
	}
	start, ok1 := b.doc.MapOffset(v, s.Start, buffer.After)
	end, ok2 := b.doc.MapOffset(v, s.End, buffer.Before)
	if !ok1 || !ok2 {
		return 0, 0, false
	}
	return start, max(start, end), true
}

// setDiagnostics shows diagnostics as gutter marks and underlines.
func (b *Binding) setDiagnostics(v int32, ok bool, ds []lsp.Diagnostic) {
	if b.closed || b.doc == nil {
		return
	}
	if !ok {
		ds = nil // their text is gone; a newer set follows
	}
	b.diags, b.diagVer = ds, v
	th := b.ui().Theme()
	snap := b.ed.Buffer().Snapshot()
	var marks []widget.GutterMark
	var decos []widget.CodeDecoration
	for _, d := range ds {
		s, e, ok := b.span(v, d.Span)
		if !ok {
			continue
		}
		kind, color := widget.GutterInfo, th.Accent
		switch d.Severity {
		case lsp.SeverityError:
			kind, color = widget.GutterError, th.Danger
		case lsp.SeverityWarning:
			kind, color = widget.GutterWarning, th.Warning
		case lsp.SeverityHint:
			continue // hints show only in the hover box
		}
		marks = append(marks, widget.GutterMark{Line: snap.LineOf(s), Kind: kind, Tip: firstLine(d.Message)})
		if e == s {
			// An empty range underlines the character there, or the one
			// before it at the end of a line.
			if e < snap.Len() && snap.ByteAt(e) != '\n' {
				_, n := snap.RuneAt(e)
				e += max(n, 1)
			} else if s > 0 && snap.ByteAt(s-1) != '\n' {
				_, n := snap.RuneBefore(s)
				s -= max(n, 1)
			}
		}
		decos = append(decos, widget.CodeDecoration{Start: s, End: e, Style: widget.TextStyle{Wavy: color}})
	}
	b.ed.SetGutterMarks(MarkSet, marks)
	b.ed.SetDecorations(MarkSet, decos)
}

// diagnosticsAt returns the diagnostics whose range holds off, in the
// current text, with their ranges moved there.
func (b *Binding) diagnosticsAt(start, end int) []lsp.Diagnostic {
	var out []lsp.Diagnostic
	for _, d := range b.diags {
		s, e, ok := b.span(b.diagVer, d.Span)
		if ok && s <= end && start <= e {
			d.Span = lsp.Span{Start: s, End: e}
			out = append(out, d)
		}
	}
	return out
}

// listedItem is the Data of an item in the completion list. The text it
// is for goes with it, as the editor keeps the list it shows when a newer
// one does not fit.
type listedItem struct {
	it  *lsp.CompletionItem
	doc *lsp.Document
	v   int32 // that its edits are for
}

// CompletionPreselected tells the editor to select the item when
// nothing of the word is typed yet.
func (l *listedItem) CompletionPreselected() bool { return l.it.Preselect }

// complete is the editor's OnComplete: it asks the server and shows the
// answer later.
func (b *Binding) complete(off int) []widget.CompletionItem {
	if b.doc == nil && b.saved.onComplete != nil {
		return b.saved.onComplete(off) // no server: the program's own list
	}
	if b.doc == nil || !b.c.Capabilities().Completion {
		return nil
	}
	cc := lsp.CompletionContext{TriggerKind: lsp.TriggerInvoked}
	snap := b.ed.Buffer().Snapshot()
	if r, n := snap.RuneBefore(off); n > 0 && slices.Contains(b.c.Capabilities().CompletionTriggers, string(r)) {
		cc = lsp.CompletionContext{TriggerKind: lsp.TriggerCharacter, TriggerCharacter: string(r)}
	} else if b.incomplete && b.ed.CompletionsShown() {
		cc.TriggerKind = lsp.TriggerIncomplete
	}
	b.compSeq++
	seq, asked := b.compSeq, b.doc.Version()
	p := b.doc.Completion(off, cc)
	replace(&b.compCancel, p.Cancel)
	wait(b, p, func(l *lsp.CompletionList, err error) {
		if seq != b.compSeq {
			return // a later ask replaced this one
		}
		b.compCancel = nil
		b.incomplete = false
		if err != nil || l == nil {
			return
		}
		b.incomplete = l.IsIncomplete
		// The client orders the items: by sortText, else the label.
		// Ties stay as the server sent them.
		slices.SortStableFunc(l.Items, func(x, y lsp.CompletionItem) int {
			return strings.Compare(cmp.Or(x.SortText, x.Label), cmp.Or(y.SortText, y.Label))
		})
		items := make([]widget.CompletionItem, 0, len(l.Items))
		var vars func(string) (string, bool)
		snippetRoom, snippetTime := maxSnippetText, time.Duration(0)
		for i := range l.Items {
			it := &l.Items[i]
			w := widget.CompletionItem{Label: it.Label, Detail: rowDetail(it.LabelDetail, it.Detail), Text: it.Text(), Filter: it.FilterText, Data: &listedItem{it, b.doc, p.Version()}}
			if it.HasSpan && p.Version() == asked {
				w.HasRange, w.Start, w.End = true, it.Span.Start, it.Span.End
			}
			if it.InsertTextFormat == lsp.InsertSnippet && !b.opt.NoSnippets && snippetRoom > 0 && snippetTime < maxSnippetTime {
				began := time.Now()
				if vars == nil {
					vars = b.snippetVars(off)
				}
				if sn, err := it.Snippet(vars); err == nil { // or too large: plain
					if snippetRoom -= len(sn.Text) + 1; snippetRoom >= 0 {
						w.Snippet, w.Text = widgetSnippet(sn), sn.Text
					}
				}
				snippetTime += time.Since(began)
			}
			items = append(items, w)
		}
		b.ed.ShowCompletions(off, items)
		b.lists++
	})
	return nil
}

// rowDetail is the text beside a completion's label, made from the
// server's labelDetails detail and its detail. gopls puts a function's
// signature in both ("(a int) error" and "func(a int) error"), with the
// import path it would add after detail ("(from \"fmt\")"), so a detail
// that starts with the first adds only what follows it. Others split the
// two, as clangd does with parameters and return type.
func rowDetail(labelDetail, detail string) string {
	l := strings.TrimSpace(labelDetail)
	if l == "" {
		return detail
	}
	d := strings.TrimSpace(detail)
	// "func(a int)" says no more than "(a int)", and gopls's bare
	// "func" before an import path says nothing.
	if rest, ok := strings.CutPrefix(d, "func"); ok && (strings.HasPrefix(rest, "(") || strings.HasPrefix(rest, " (from ")) {
		d = strings.TrimSpace(rest)
	}
	if rest, ok := strings.CutPrefix(d, l); ok && (rest == "" || rest[0] == ' ') {
		return l + rest
	}
	return strings.TrimSpace(l + " " + d)
}

// completed applies a chosen item's additional edits (an import) and
// runs its command, after resolving it when the server wants that.
func (b *Binding) completed(w widget.CompletionItem) {
	li, ok := w.Data.(*listedItem)
	if !ok {
		if b.saved.onCompleted != nil {
			b.saved.onCompleted(w) // from the program's own list
		}
		return
	}
	if b.doc == nil {
		return
	}
	it := li.it
	// The other edits are one undo step with the item's own, unless the
	// text was edited between.
	buf := b.ed.Buffer()
	accepted := buf.Version()
	edit := func(v int32, es []lsp.TextEdit) {
		apply := func() {
			if err := b.doc.Apply(v, es); err != nil {
				b.toast("The completion's other edits were not made: " + errText(err))
			}
		}
		if buf.Version() == accepted {
			undojoin.Last(buf, apply)
		} else {
			apply()
		}
	}
	// Edits that came with the list are complete, and are for the text the
	// list was made for: resolving an item may give them again, which
	// would read as edits to the text with the item in it, or fail.
	listed := len(it.AdditionalTextEdits) > 0 && li.doc == b.doc
	if listed {
		edit(li.v, it.AdditionalTextEdits)
	}
	p := b.doc.ResolveCompletion(it)
	wait(b, p, func(r *lsp.CompletionItem, err error) {
		if err != nil || r == nil {
			r = it // without the rest: the list's command still runs
		} else if !listed {
			edit(p.Version(), r.AdditionalTextEdits)
		}
		if r.Command != nil {
			b.completionCommand(*r.Command)
		}
		// After the import, without which the server may not know the
		// call.
		if w.Snippet != nil {
			b.signatureInside()
		}
	})
}

// signatureInside shows signature help when a snippet has put the caret
// right inside a call, as typing its "(" would have.
func (b *Binding) signatureInside() {
	if b.doc == nil {
		return // Options.OnCommand or an edit's OnChange detached it
	}
	caps := b.c.Capabilities()
	if b.opt.NoSignatureHelp || !caps.SignatureHelp {
		return
	}
	at, _ := b.ed.Selection()
	if r, n := b.ed.Buffer().Snapshot().RuneBefore(at); n > 0 && slices.Contains(caps.SignatureTriggers, string(r)) {
		b.signature(lsp.SignatureHelpContext{TriggerKind: lsp.SignatureTriggerChar, TriggerCharacter: string(r)})
	}
}

// completionCommand runs what a chosen completion asks for: a command of
// the server's, or one of the editor's that servers name.
func (b *Binding) completionCommand(cmd lsp.Command) {
	switch {
	case cmd.Command == "" || b.doc == nil:
	case slices.Contains(b.c.Capabilities().ExecuteCommands, cmd.Command):
		b.runCommand(cmd)
	case cmd.Command == "editor.action.triggerParameterHints":
		if !b.opt.NoSignatureHelp && b.c.Capabilities().SignatureHelp {
			b.signature(lsp.SignatureHelpContext{TriggerKind: lsp.SignatureInvoked})
		}
	case cmd.Command == "editor.action.triggerSuggest":
		b.ed.Complete()
	case b.opt.OnCommand != nil:
		b.opt.OnCommand(cmd)
	}
}

// typed is the editor's OnTyped: signature help on its trigger
// characters, and a fresh list when the last one was incomplete.
func (b *Binding) typed(text string) {
	if b.doc == nil {
		return
	}
	if !b.ed.CompletionsShown() && b.compCancel == nil {
		// The list closed (Escape, or the caret left) and no ask waits.
		b.incomplete = false
	}
	if b.incomplete && text != "" && wordText(text) {
		b.ed.Complete()
	}
	caps := b.c.Capabilities()
	if b.opt.NoSignatureHelp || !caps.SignatureHelp {
		return
	}
	r, _ := utf8.DecodeLastRuneInString(text)
	ch := string(r)
	shown := b.ed.InfoShown(SigInfo) // the editor closes it on Escape and more
	switch {
	case slices.Contains(caps.SignatureTriggers, ch):
		b.signature(lsp.SignatureHelpContext{TriggerKind: lsp.SignatureTriggerChar, TriggerCharacter: ch, IsRetrigger: shown})
	case shown && slices.Contains(caps.SignatureRetriggers, ch):
		b.signature(lsp.SignatureHelpContext{TriggerKind: lsp.SignatureTriggerChar, TriggerCharacter: ch, IsRetrigger: true})
	case shown:
		b.signature(lsp.SignatureHelpContext{TriggerKind: lsp.SignatureContentChange, IsRetrigger: true})
	}
}

// signature asks for signature help at the caret.
func (b *Binding) signature(sc lsp.SignatureHelpContext) {
	_, caret := b.ed.Selection()
	b.sigSeq++
	seq := b.sigSeq
	p := b.doc.SignatureHelp(caret, sc)
	replace(&b.sigCancel, p.Cancel)
	wait(b, p, func(h *lsp.SignatureHelp, err error) {
		if seq != b.sigSeq {
			return
		}
		// The keyboard may have left while the server worked.
		if err != nil || h == nil || !b.ed.Focused() {
			b.ed.CloseInfo(SigInfo)
			return
		}
		_, now := b.ed.Selection()
		b.ed.ShowInfo(SigInfo, now, newInfo(signatureMarkdown(h)), &widget.InfoOptions{Above: true})
	})
}

// rest is the editor's OnRest: hover text and the diagnostics there.
func (b *Binding) rest(off int) {
	if b.doc == nil {
		return
	}
	b.hoverSeq++
	seq := b.hoverSeq
	diags := b.diagnosticsAt(off, off)
	show := func(h *lsp.Hover) {
		var parts []string
		for _, d := range diags {
			parts = append(parts, diagnosticMarkdown(d))
		}
		if h != nil {
			parts = append(parts, markupMarkdown(h.Contents))
		}
		if len(parts) == 0 {
			return
		}
		b.ed.ShowInfo(HoverInfo, off, newInfo(strings.Join(parts, "\n\n---\n\n")), &widget.InfoOptions{Above: true, Hover: true})
	}
	if b.opt.NoHover || !b.c.Capabilities().Hover {
		show(nil)
		return
	}
	ph := b.doc.Hover(off)
	replace(&b.hoverCancel, ph.Cancel)
	wait(b, ph, func(h *lsp.Hover, err error) {
		if seq != b.hoverSeq {
			return // the pointer rested somewhere else since
		}
		if err != nil {
			h = nil
		}
		show(h)
	})
}

// textClick is the editor's OnTextClick: Primary+click goes to the
// definition.
func (b *Binding) textClick(off int, mods window.Mods) bool {
	if b.doc == nil || mods&(window.ModPrimary|window.ModShift|window.ModAlt) != window.ModPrimary {
		return false
	}
	b.definition(off)
	return true
}

// replace cancels the request in *slot and keeps cancel in its place.
func replace(slot *func(), cancel func()) {
	if *slot != nil {
		(*slot)()
	}
	*slot = cancel
}

// ui is the Root of the window the editor is in, where its menus,
// dialogs and messages belong: a dock's floating panel has a window of
// its own, also while another tab there is in front. It is the Root
// Attach was given while the editor is in none.
func (b *Binding) ui() *widget.Root {
	if r, _ := treehook.WorkRoot(b.ed).(*widget.Root); r != nil {
		return r
	}
	return b.r
}

// toast shows a short message.
func (b *Binding) toast(text string) {
	b.ui().ShowToast(widget.Toast{Text: text})
}

// runCommand runs a server command off the UI goroutine.
func (b *Binding) runCommand(cmd lsp.Command) {
	c := b.c
	if c == nil {
		return
	}
	ws := b.ws
	var x *runningCommand
	if ws != nil {
		x = ws.commands.add(c) // for the edits it sends
	}
	go func() {
		_, err := c.ExecuteCommand(b.ctx, cmd)
		if ws != nil {
			ws.commands.answered(x)
		}
		if err != nil && !errors.Is(err, context.Canceled) {
			b.r.Post(func() {
				if !b.closed {
					b.toast(firstLine(cmd.Title) + ": " + errText(err))
				}
			})
		}
	}()
}

// errText is an error for a toast.
func errText(err error) string {
	s := err.Error()
	s = strings.TrimPrefix(s, "lsp: ")
	return firstLine(s)
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(s, "\n")
	return cutText(s, 300)
}

// cutText cuts s to at most n bytes and adds "…" when it was longer.
// The cut is at a rune start, so no UTF-8 character is split.
func cutText(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "…"
}

func wordText(s string) bool {
	for _, r := range s {
		if r != '_' && !('a' <= r && r <= 'z' || 'A' <= r && r <= 'Z' || '0' <= r && r <= '9' || r > 127) {
			return false
		}
	}
	return true
}
