package lspedit

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"git.radon.win/radon/radgo/radlib/net/lsp"
	"git.radon.win/radon/radgo/radlib/text/buffer"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/window"
)

// Actions returns the binding's commands, made once: Go to Definition
// (F12), Find References (Shift+F12), Rename Symbol (F2), Format
// Document (Shift+Alt+F), Quick Fix (Primary+.) and Go to Symbol in File
// (Primary+Shift+O, a list of the file's symbols to search). Add them to a menu
// or the Root's actions; they act at the editor's caret.
func (b *Binding) Actions() []*widget.Action {
	if b.actions != nil {
		return b.actions
	}
	caret := func() int { _, c := b.ed.Selection(); return c }
	mk := func(id, label, key string, run func()) *widget.Action {
		a := widget.NewAction(id, label, func() {
			if b.doc != nil && !b.closed {
				run()
			}
		})
		a.SetShortcuts(key)
		return a
	}
	b.actions = []*widget.Action{
		mk("lsp.definition", "Go to Definition", "F12", func() { b.definition(caret()) }),
		mk("lsp.references", "Find References", "Shift+F12", func() { b.references(caret()) }),
		mk("lsp.rename", "Rename Symbol", "F2", func() { b.rename(caret()) }),
		mk("lsp.format", "Format Document", "Shift+Alt+F", b.format),
		mk("lsp.quickfix", "Quick Fix", "Primary+.", b.quickFix),
		mk("lsp.symbols", "Go to Symbol in File", "Primary+Shift+O", b.showSymbols),
	}
	return b.actions
}

// goTo shows a location: in this editor when it is this document,
// otherwise through OnOpenLocation.
func (b *Binding) goTo(loc lsp.Location, v int32) {
	if loc.HasSpan {
		if s, e, ok := b.span(v, loc.Span); ok {
			b.ed.Select(e, s)
			b.ed.Focus()
			return
		}
	}
	if loc.URI.Normalize() == b.uri.Normalize() {
		return // our own text, but too old to place
	}
	if b.opt.OnOpenLocation != nil {
		b.opt.OnOpenLocation(loc)
	}
}

// definition goes to the definition of the symbol at off.
func (b *Binding) definition(off int) {
	stayed := b.stayed()
	p := b.doc.Definition(off)
	wait(b, p, func(locs []lsp.Location, err error) {
		switch {
		case err != nil:
			b.toast("Go to Definition: " + errText(err))
		case len(locs) == 0:
			b.toast("No definition found.")
		case stayed():
			b.goTo(locs[0], p.Version())
		}
	})
}

// references finds the references to the symbol at off.
func (b *Binding) references(off int) {
	stayed := b.stayed()
	p := b.doc.References(off, true)
	wait(b, p, func(locs []lsp.Location, err error) {
		switch {
		case err != nil:
			b.toast("Find References: " + errText(err))
		case len(locs) == 0:
			b.toast("No references found.")
		case !stayed():
		case b.opt.OnReferences != nil:
			b.opt.OnReferences(locs)
		default:
			b.goTo(locs[0], p.Version())
		}
	})
}

// rename asks for a new name for the symbol at off and renames it.
func (b *Binding) rename(off int) {
	// off is in this version's text; the answer's version may be newer
	// (Pending.Version), so off is mapped from this one.
	asked, stayed := b.doc.Version(), b.stayed()
	p := b.doc.PrepareRename(off)
	wait(b, p, func(pr *lsp.PrepareRename, err error) {
		if err != nil {
			b.toast("Rename: " + errText(err))
			return
		}
		if pr == nil {
			b.toast("This cannot be renamed.")
			return
		}
		if !stayed() {
			return // the prompt would take what the user is typing
		}
		snap := b.ed.Buffer().Snapshot()
		at, ok := b.doc.MapOffset(asked, off, buffer.Before)
		if !ok {
			return
		}
		name := pr.Placeholder
		if name == "" {
			s, e := snap.WordAt(at)
			if pr.HasSpan {
				if ps, pe, ok := b.span(p.Version(), pr.Span); ok {
					s, e = ps, pe
				}
			}
			name = string(snap.Slice(s, e))
		}
		doc, v := b.doc, b.doc.Version()
		b.ui().Prompt("Rename Symbol", "New name:", name, "Rename", func(text string, ok bool) {
			if !ok || text == "" || text == name || b.closed || b.doc != doc {
				return
			}
			at, ok := b.doc.MapOffset(v, at, buffer.Before)
			if !ok {
				return
			}
			asked := versions(b.c)
			pr := b.doc.Rename(at, text)
			wait(b, pr, func(we *lsp.WorkspaceEdit, err error) {
				if err != nil {
					b.toast("Rename: " + errText(err))
					return
				}
				b.applyWorkspaceEdit(we, pr.Version(), settle(asked), "Rename")
			})
		})
	})
}

// format formats the document. Only the latest ask's answer is applied:
// two of them would each make the same insertions.
func (b *Binding) format() {
	fo := lsp.FormattingOptions{TabSize: b.ed.TabWidth, InsertSpaces: !b.ed.UseTabs}
	if fo.TabSize <= 0 {
		fo.TabSize = widget.DefaultCodeTabWidth
	}
	b.fmtSeq++
	seq := b.fmtSeq
	p := b.doc.Format(fo)
	replace(&b.fmtCancel, p.Cancel)
	wait(b, p, func(es []lsp.TextEdit, err error) {
		if seq != b.fmtSeq {
			return // a later ask replaced this one
		}
		b.fmtCancel = nil
		if err == nil {
			err = b.doc.Apply(p.Version(), es)
		}
		if err != nil {
			b.toast("Format Document: " + errText(err))
		}
	})
}

// quickFix offers the code actions at the selection in a menu at the
// caret.
func (b *Binding) quickFix() {
	s, e := b.ed.Selection()
	s, e = min(s, e), max(s, e)
	_, caret := b.ed.Selection()
	doc := b.doc
	stayed := b.stayed()
	asked := versions(b.c)
	p := doc.CodeActions(s, e, lsp.CodeActionContext{Diagnostics: b.diagnosticsAt(s, e)})
	wait(b, p, func(as []lsp.CodeAction, err error) {
		if err != nil {
			b.toast("Quick Fix: " + errText(err))
			return
		}
		if !stayed() {
			return // the menu would take the keys
		}
		settle(asked) // the actions' edits are made
		var items []*widget.MenuItem
		for i := range as {
			a := &as[i]
			label := a.Title
			if a.IsPreferred {
				label += " ★"
			}
			items = append(items, &widget.MenuItem{Label: label, Disabled: a.Disabled != "", Action: func() {
				if !b.closed && b.doc == doc {
					b.runAction(a, p.Version(), asked)
				}
			}})
		}
		if len(items) == 0 {
			b.toast("No quick fixes here.")
			return
		}
		b.ui().PopupMenuAt(items, b.ed.OffsetRect(caret), window.PopupBelow, nil)
	})
}

// runAction resolves a code action if needed, applies its edit, then
// runs its command.
func (b *Binding) runAction(a *lsp.CodeAction, v int32, asked map[*lsp.Document]int32) {
	do := func(a *lsp.CodeAction, v int32, asked map[*lsp.Document]int32) {
		// Resolving can disable it (net/lsp does when its edit creates,
		// renames or deletes files); then its command is not run either.
		if a.Disabled != "" {
			b.toast(a.Title + ": " + a.Disabled)
			return
		}
		if a.Edit != nil && !b.applyWorkspaceEdit(a.Edit, v, asked, a.Title) {
			return
		}
		if a.Command != nil {
			b.runCommand(*a.Command)
		}
	}
	if a.Edit != nil || a.Command != nil {
		do(a, v, asked)
		return
	}
	asked = versions(b.c) // the edit is made now, not with the list
	p := b.doc.ResolveCodeAction(a)
	wait(b, p, func(r *lsp.CodeAction, err error) {
		if err != nil {
			b.toast(a.Title + ": " + errText(err))
			return
		}
		if r == nil {
			b.toast(a.Title + ": the server made no change.")
			return
		}
		do(r, p.Version(), settle(asked))
	})
}

// applyWorkspaceEdit applies a workspace edit for this binding, with a
// toast when it fails, and reports whether it was all applied. Edits for
// this document without a version refer to version v, and for the others
// asked says what is known (asked.go).
func (b *Binding) applyWorkspaceEdit(we *lsp.WorkspaceEdit, v int32, asked map[*lsp.Document]int32, what string) bool {
	if we == nil {
		b.toast(what + ": the server made no change.")
		return false
	}
	folders := b.opt.EditFolders
	var others []*Binding
	if b.ws != nil {
		folders, others = b.ws.opt.EditFolders, b.ws.bindings
	}
	err := applyEdit(we, b.c, b, v, asked, others, folders)
	if err != nil {
		b.toast(what + ": " + errText(err))
	}
	return err == nil
}

// fileKey names the file a URI refers to, so that two spellings of one
// file compare equal: the path with symbolic links followed as allowed
// follows them (so ".." after a link leaves the folder that the link names),
// the cleaned path when there is no such file, or the normalized URI when
// it is not a file on this computer.
func fileKey(u lsp.URI) string {
	p, err := localPath(u)
	if err != nil {
		return string(u.Normalize())
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		p = r
	}
	return "file:" + filepath.Clean(p)
}

// errRemote is a URI that names another host or a network path.
var errRemote = errors.New("the file is not on this computer")

// localPath returns the path of a file URI on this computer. URIs that
// name a host or come out as a network (UNC) or device path are refused
// before anything touches the disk: on Windows, looking at such a path
// connects to the host.
func localPath(u lsp.URI) (string, error) {
	s := string(u)
	if len(s) >= 7 && strings.EqualFold(s[:7], "file://") && !strings.HasPrefix(s[7:], "/") {
		return "", errRemote
	}
	p, err := u.Path()
	if err != nil {
		return "", err
	}
	if !onThisComputer(p, runtime.GOOS == "windows") {
		return "", errRemote
	}
	return p, nil
}

// onThisComputer reports whether the absolute path p, as URI.Path gives it,
// has the form of a local one. On Windows only a path from the root of a
// drive (C:\x) has: all others are, or can name, network shares and devices
// (\\host\share, \\?\UNC\host\share, \??\UNC\host\share, \\.\pipe\x), or
// depend on the current drive or folder (\x, C:x).
func onThisComputer(p string, windows bool) bool {
	if windows {
		return len(p) >= 3 && ('A' <= p[0]&^0x20 && p[0]&^0x20 <= 'Z') && p[1] == ':' && p[2] == '\\'
	}
	return !strings.HasPrefix(p, "//") && !strings.HasPrefix(p, `/\`) && !strings.HasPrefix(p, `\`)
}

// applyEdit applies a workspace edit: to the documents open with c
// (own's edits without a version refer to version v; other documents'
// to asked's, nil for what the server has now), and to files inside
// folders. Every edit is checked before any is made: a file outside
// folders, a file that an editor holds while its server is not running,
// a file named twice, a file in a version control folder, open or not
// (vcsfiles.go), a document closed since the server was asked, or
// opened since unless the edit names its version, one whose text for the
// edit is unknown, or edits that no longer fit an open document refuse
// the whole edit. Files are written before documents change; a failure
// while writing files can still leave some of them changed.
func applyEdit(we *lsp.WorkspaceEdit, c *lsp.Client, own *Binding, v int32, asked map[*lsp.Document]int32, bound []*Binding, folders []string) error {
	if asked == nil {
		asked = serverVersions(c)
	}
	wasOpen := map[string]bool{}
	for d := range asked {
		wasOpen[fileKey(d.URI())] = true
	}
	type target struct {
		key  string
		uri  lsp.URI
		doc  *lsp.Document
		path string
		es   []lsp.TextEdit
		v    int32
	}
	docs := map[string]*lsp.Document{}
	twice := map[string]bool{} // files open in two documents under different URIs
	if c != nil {
		for _, d := range c.Documents() {
			k := fileKey(d.URI())
			twice[k] = docs[k] != nil
			docs[k] = d
		}
	}
	held := map[string]bool{} // files an editor of the workspace holds
	for _, o := range bound {
		held[fileKey(o.uri)] = true
	}
	anyHeld := heldFiles() // and of the whole program
	ownKey := ""
	if own != nil {
		ownKey = fileKey(own.uri)
	}
	var ts []target
	seen := map[string]bool{}
	for u, es := range we.Changes {
		if len(es) == 0 {
			continue
		}
		if underVersionControl(u) {
			return fmt.Errorf("not applied, because it changes %s: %w", u, errVersionControl)
		}
		key := fileKey(u)
		if seen[key] {
			return fmt.Errorf("not applied, because it names %s twice", u)
		}
		seen[key] = true
		if twice[key] {
			return fmt.Errorf("not applied, because %s is open twice", u)
		}
		if d := docs[key]; d != nil {
			// The server may have read nothing of a document opened
			// since. One it names a version of it has read, but versions
			// start again when a document is opened anew.
			av, then := asked[d]
			fv, ok := we.Versions[u]
			if !then && (!ok || wasOpen[key]) {
				return fmt.Errorf("not applied, because %s was opened after the server was asked", u)
			}
			switch {
			case ok:
			case key == ownKey:
				fv = v
			case av == unknown:
				return fmt.Errorf("not applied, because %s changed while the server worked; try again", u)
			default:
				fv = av
			}
			if err := d.CanApply(fv, es); err != nil {
				return fmt.Errorf("not applied to %s: %w", u, err)
			}
			ts = append(ts, target{key: key, uri: u, doc: d, es: es, v: fv})
			continue
		}
		if held[key] || key == ownKey {
			return fmt.Errorf("not applied, because %s is open but its server is not running", u)
		}
		if anyHeld[key] {
			return fmt.Errorf("not applied, because %s is open in an editor of another language server", u)
		}
		if wasOpen[key] {
			// Its edits are for the editor's text, which need not be
			// what is on the disk.
			return fmt.Errorf("not applied, because %s was closed after the server was asked", u)
		}
		path, err := localPath(u)
		if err == nil {
			path, err = allowed(path, folders)
		}
		if err != nil {
			return fmt.Errorf("not applied, because it changes %s: %w", u, err)
		}
		ts = append(ts, target{key: key, uri: u, path: path, es: es})
	}
	// Files first, in a fixed order, then the open documents.
	slices.SortFunc(ts, func(a, b target) int {
		if (a.doc == nil) != (b.doc == nil) {
			if a.doc == nil {
				return -1
			}
			return 1
		}
		return strings.Compare(a.key, b.key)
	})
	var written []lsp.URI
	tell := func() {
		tellServers(c, written)
		written = nil
	}
	defer tell()
	for _, t := range ts {
		var err error
		if t.doc != nil {
			tell() // before the documents' changes
			err = t.doc.Apply(t.v, t.es)
		} else {
			// Also after an error: the file may have been written.
			written = append(written, t.uri)
			err = lsp.ApplyFile(t.path, t.es)
		}
		if err != nil {
			return fmt.Errorf("some changes were not made: %w", err)
		}
	}
	return nil
}

// errNotAllowed is a file outside Options.EditFolders.
var errNotAllowed = errors.New("the file is not open and not in a folder edits may change")

// allowed checks that path is inside one of folders, after following
// symbolic links, and returns the real path, which is what gets written.
// A link changed between this check and the write can still redirect
// it; the server alone cannot do that, only a program that can change
// the workspace.
func allowed(path string, folders []string) (string, error) {
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	for _, dir := range folders {
		d, err := filepath.EvalSymlinks(dir)
		if err != nil {
			continue
		}
		rel, err := filepath.Rel(d, real)
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) && !filepath.IsAbs(rel) {
			return real, nil
		}
	}
	return "", errNotAllowed
}
