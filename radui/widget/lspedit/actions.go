package lspedit

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"git.radon.win/radon/radgo/radlib/net/lsp"
	"git.radon.win/radon/radgo/radlib/text/buffer"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/window"
)

// Actions returns the binding's commands, made once: Go to Definition
// (F12), Find References (Shift+F12), Rename Symbol (F2), Format
// Document (Shift+Alt+F) and Quick Fix (Primary+.). Add them to a menu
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
	p := b.doc.Definition(off)
	wait(b, p, func(locs []lsp.Location, err error) {
		switch {
		case err != nil:
			b.toast("Go to Definition: " + errText(err))
		case len(locs) == 0:
			b.toast("No definition found.")
		default:
			b.goTo(locs[0], p.Version())
		}
	})
}

// references finds the references to the symbol at off.
func (b *Binding) references(off int) {
	p := b.doc.References(off, true)
	wait(b, p, func(locs []lsp.Location, err error) {
		switch {
		case err != nil:
			b.toast("Find References: " + errText(err))
		case len(locs) == 0:
			b.toast("No references found.")
		case b.opt.OnReferences != nil:
			b.opt.OnReferences(locs)
		default:
			b.goTo(locs[0], p.Version())
		}
	})
}

// rename asks for a new name for the symbol at off and renames it.
func (b *Binding) rename(off int) {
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
		snap := b.ed.Buffer().Snapshot()
		at, ok := b.doc.MapOffset(p.Version(), off, buffer.Before)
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
		v := b.doc.Version()
		b.r.Prompt("Rename Symbol", "New name:", name, "Rename", func(text string, ok bool) {
			if !ok || text == "" || text == name || b.doc == nil {
				return
			}
			at, ok := b.doc.MapOffset(v, at, buffer.Before)
			if !ok {
				return
			}
			pr := b.doc.Rename(at, text)
			wait(b, pr, func(we *lsp.WorkspaceEdit, err error) {
				if err != nil {
					b.toast("Rename: " + errText(err))
					return
				}
				b.applyWorkspaceEdit(we, pr.Version(), "Rename")
			})
		})
	})
}

// format formats the document.
func (b *Binding) format() {
	fo := lsp.FormattingOptions{TabSize: b.ed.TabWidth, InsertSpaces: !b.ed.UseTabs}
	if fo.TabSize <= 0 {
		fo.TabSize = widget.DefaultCodeTabWidth
	}
	p := b.doc.Format(fo)
	wait(b, p, func(es []lsp.TextEdit, err error) {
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
	p := b.doc.CodeActions(s, e, b.diagnosticsAt(s, e), nil)
	wait(b, p, func(as []lsp.CodeAction, err error) {
		if err != nil {
			b.toast("Quick Fix: " + errText(err))
			return
		}
		var items []*widget.MenuItem
		for i := range as {
			a := &as[i]
			label := a.Title
			if a.IsPreferred {
				label += " ★"
			}
			items = append(items, &widget.MenuItem{Label: label, Disabled: a.Disabled != "", Action: func() { b.runAction(a, p.Version()) }})
		}
		if len(items) == 0 {
			b.toast("No quick fixes here.")
			return
		}
		b.r.PopupMenuAt(items, b.ed.OffsetRect(caret), window.PopupBelow, nil)
	})
}

// runAction resolves a code action if needed, applies its edit, then
// runs its command.
func (b *Binding) runAction(a *lsp.CodeAction, v int32) {
	do := func(a *lsp.CodeAction, v int32) {
		if a.Edit != nil && !b.applyWorkspaceEdit(a.Edit, v, a.Title) {
			return
		}
		if a.Command != nil {
			b.runCommand(*a.Command)
		}
	}
	if a.Edit != nil || a.Command != nil {
		do(a, v)
		return
	}
	p := b.doc.ResolveCodeAction(a)
	wait(b, p, func(r *lsp.CodeAction, err error) {
		if err != nil {
			b.toast(a.Title + ": " + errText(err))
			return
		}
		do(r, p.Version())
	})
}

// applyWorkspaceEdit applies a workspace edit for this binding, with a
// toast when it fails, and reports whether it was all applied. Edits for
// this document without a version refer to version v.
func (b *Binding) applyWorkspaceEdit(we *lsp.WorkspaceEdit, v int32, what string) bool {
	folders := b.opt.EditFolders
	if b.ws != nil {
		folders = b.ws.opt.EditFolders
	}
	err := applyEdit(we, b, v, b.ws.binding, folders)
	if err != nil {
		b.toast(what + ": " + errText(err))
	}
	return err == nil
}

// applyEdit applies a workspace edit: to own's document (whose edits
// without a version refer to version v), to other open documents that
// lookup finds, and to files inside folders. It checks every file first
// and applies nothing when one is not allowed.
func applyEdit(we *lsp.WorkspaceEdit, own *Binding, v int32, lookup func(lsp.URI) *Binding, folders []string) error {
	type target struct {
		b    *Binding
		path string
		es   []lsp.TextEdit
		v    int32
	}
	var ts []target
	for u, es := range we.Changes {
		if len(es) == 0 {
			continue
		}
		key := u.Normalize()
		o := lookup(key)
		if own != nil && key == own.uri.Normalize() {
			o = own
		}
		if o != nil && o.doc != nil {
			fv, ok := we.Versions[u]
			switch {
			case ok:
			case o == own:
				fv = v
			default:
				fv = o.doc.ServerVersion()
			}
			ts = append(ts, target{b: o, es: es, v: fv})
			continue
		}
		path, err := u.Path()
		if err == nil {
			err = allowed(path, folders)
		}
		if err != nil {
			return fmt.Errorf("not applied, because it changes %s: %w", u, err)
		}
		ts = append(ts, target{path: path, es: es})
	}
	var failed []string
	for _, t := range ts {
		var err error
		if t.b != nil {
			err = t.b.doc.Apply(t.v, t.es)
		} else {
			err = lsp.ApplyFile(t.path, t.es)
		}
		if err != nil {
			failed = append(failed, errText(err))
		}
	}
	if failed != nil {
		return errors.New("some changes were not made: " + strings.Join(failed, "; "))
	}
	return nil
}

// errNotAllowed is a file outside Options.EditFolders.
var errNotAllowed = errors.New("the file is not open and not in a folder edits may change")

// allowed reports whether path is inside one of folders, after
// following symbolic links.
func allowed(path string, folders []string) error {
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	for _, dir := range folders {
		d, err := filepath.EvalSymlinks(dir)
		if err != nil {
			continue
		}
		rel, err := filepath.Rel(d, real)
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) && !filepath.IsAbs(rel) {
			return nil
		}
	}
	return fmt.Errorf("%w", errNotAllowed)
}
