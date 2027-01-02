package widget

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"sync"
	"time"

	"git.radon.win/radon/radgo/radlib/app/undo"
	"git.radon.win/radon/radgo/radlib/sys/assoc"
	"git.radon.win/radon/radgo/radlib/sys/recent"
	"git.radon.win/radon/radgo/radui/window"
)

// DocumentOptions configures a DocumentController. Load and Save are
// required; every other field's zero value is a default.
type DocumentOptions struct {
	// Load reads the file at path into the app's document, replacing
	// what it holds; Save writes the document to path. They run on the
	// UI goroutine, so the window waits for them. An error is shown to
	// the user and leaves the controller's path and modified state as
	// they were.
	Load func(path string) error
	Save func(path string) error
	// New, if set, empties the app's document for the New command.
	// Nil means New only forgets the path and the modified state.
	New func()

	// AppName follows the document's name in the window title
	// ("plan.md — Notes"). Empty means the title is the name alone.
	AppName string
	// Title, if set, makes the window title from the document's name
	// (Name) and modified state, replacing the default
	// "*plan.md — Notes" (the asterisk only while modified).
	Title func(name string, modified bool) string
	// NoTitle leaves the window title alone, for an app that shows
	// several documents (in a TabBar, with TabBar.SetModified) and
	// titles the window itself.
	NoTitle bool

	// Filters are the file types the Open and Save As dialogs offer.
	// Empty means all files.
	Filters []window.FileFilter
	// SaveName is the name Save As suggests for a document never
	// saved. Empty means the Root's Strings.Untitled.
	SaveName string

	// Recent, if set, is the app's own "Open Recent" list: each file
	// opened or saved is added to it, and a file that is gone when
	// opened from it is removed. Errors updating it are not reported.
	//
	// Experimental: its type is from radlib's sys/recent, which is
	// experimental.
	Recent *recent.MRU
	// NoSystemRecent keeps opened and saved files off the desktop's
	// recent-files list (recent.Add, run in the background, its errors
	// not reported). False means they are added.
	NoSystemRecent bool
	// SystemRecent is passed to recent.Add. Nil means its defaults.
	//
	// Experimental: its type is from radlib's sys/recent, which is
	// experimental.
	SystemRecent *recent.Options
}

// DocumentController runs the file side of a document-based app (an
// editor, a notes app, an image editor) for one document: its path and
// modified state, the window title, "Save changes?" before the document
// is replaced or the window closes, the Open and Save As file dialogs,
// the recent-files lists, and files opened from the OS or a second
// launch.
//
//	doc := widget.NewDocumentController(root, &widget.DocumentOptions{
//		Load: loadFile, Save: saveFile, AppName: "Notes", // the app's functions
//	})
//	doc.SetEditor(editor) // a CodeEditor, TextArea or RichEditor
//	root.OnClose = doc.MayClose
//	root.AddActions(doc.Actions()...)
//
// It learns of edits from the editor given to SetEditor, from an undo.Stack
// that the app keeps its own commands in (SetUndoStack), or from the app,
// with SetModified.
// Files reach it from AppOptions.OnOpen (a second launch,
// SingleInstance) and, on macOS, from an assoc.Receiver polled in
// AppOptions.OnTick: pass them to HandleArgs or OpenPath.
//
// The window shows the modified state only in its title; the macOS
// close button's edited dot is not set.
//
// Use it on the UI goroutine. Make one with NewDocumentController; the
// zero DocumentController is not usable.
type DocumentController struct {
	// OnChange, if set, is called after the path or the modified state
	// changes, however it changed (to update a TabBar or a status bar).
	OnChange func()

	root     *Root
	opt      DocumentOptions
	path     string
	modified bool
	// What tells the modified state, one of the two or neither, and the
	// function that ends its telling.
	undo    *undo.Stack
	editor  DocumentEditor
	unsub   func()
	confirm *Dialog // the "Save changes?" dialog while it shows
	// pending: a ConfirmClose is under way, from its question (or a
	// Save As it waits for) until its save ends; then is what runs at
	// the end, the latest request.
	pending  bool
	then     func()
	savingAs int  // SaveAs file dialogs open
	quiet    bool // ignore the undo stack's or the editor's changes, while a document is replaced
	actions  []*Action
}

// NewDocumentController returns a controller for an untitled,
// unmodified document in r's window, and sets the window title. It
// copies opt; it panics if opt, opt.Load or opt.Save is nil.
func NewDocumentController(r *Root, opt *DocumentOptions) *DocumentController {
	if opt == nil || opt.Load == nil || opt.Save == nil {
		panic("widget: NewDocumentController needs Load and Save")
	}
	c := &DocumentController{root: r, opt: *opt}
	c.opt.Filters = append([]window.FileFilter(nil), opt.Filters...)
	c.syncTitle()
	r.stringsHooks = append(r.stringsHooks, stringsHook{c, c.syncTitle}) // Strings.Untitled
	return c
}

// Close detaches the controller from its Root: the Root stops calling it
// when Strings change, so a controller made for a document that is gone
// (a closed tab) can be freed. It also unties the editor or undo stack. It
// may be called more than once; the controller is not used afterwards.
// Close does not ask to save changes and does not close the window: call
// ConfirmClose first when the document may be modified.
func (c *DocumentController) Close() {
	c.root.removeStringsHook(c)
	c.untie()
}

// untie ends the following of an editor or an undo stack.
func (c *DocumentController) untie() {
	if c.unsub != nil {
		c.unsub()
	}
	c.undo, c.editor, c.unsub = nil, nil, nil
}

// Path returns the document's file, or "" for a document never saved.
func (c *DocumentController) Path() string { return c.path }

// Name returns the document's file name, or the Root's
// Strings.Untitled for a document never saved.
func (c *DocumentController) Name() string {
	if c.path == "" {
		return c.root.Strings().Untitled
	}
	return filepath.Base(c.path)
}

// Modified reports whether the document has changes that are not
// saved.
func (c *DocumentController) Modified() bool { return c.modified }

// SetModified records whether the document has unsaved changes. With an
// editor (SetEditor) or an undo stack (SetUndoStack) its saved mark decides
// instead, and SetModified(true) only marks a change it does not hold.
func (c *DocumentController) SetModified(modified bool) { c.setState(c.path, modified) }

// DocumentEditor is an editor that knows whether its text is as last saved,
// for DocumentController.SetEditor. CodeEditor, TextArea and RichEditor are
// such editors; a widget of the app's own can be one too.
//
// Experimental: new in 1.4.
type DocumentEditor interface {
	// Modified reports whether the document differs from the state
	// MarkSaved marked last.
	Modified() bool
	// MarkSaved marks the current state as the saved one.
	MarkSaved()
	// WatchModified calls f with Modified's new value whenever it changes,
	// until cancel is called.
	WatchModified(f func(modified bool)) (cancel func())
}

// SetEditor ties the modified state to ed: the document is modified when
// ed is (DocumentEditor.Modified), so undoing back to the saved text makes
// it unmodified again. Opening a file, saving and New call ed.MarkSaved, so
// the app's Load and New only set the text. SetEditor itself does not: text
// put in before it counts as a change unless the app called MarkSaved. A
// Load that fails after it changed the text leaves the document modified.
// An editor takes the place of an undo stack set before. Nil unties it.
//
// Experimental: new in 1.4.
func (c *DocumentController) SetEditor(ed DocumentEditor) {
	c.untie()
	if ed == nil {
		return
	}
	c.editor = ed
	c.unsub = ed.WatchModified(func(modified bool) {
		if !c.quiet {
			c.setState(c.path, modified)
		}
	})
	c.setState(c.path, ed.Modified())
}

// SetUndoStack is for an app that keeps its edits as commands in an
// undo.Stack; for a CodeEditor, TextArea or RichEditor, which have an undo
// history of their own, use SetEditor. It ties the modified state to s: the document
// is modified whenever s is not at its clean mark (undo.Stack.IsClean),
// saving sets the mark, and opening a file or New clears s. Nil unties it,
// and a stack takes the place of an editor set before. s must be used on
// the UI goroutine. A document saved while s runs a command stays modified,
// also after undoing, until it is saved again, as s cannot mark that state.
// Opening a file or New from a running command panics before the document
// is touched.
func (c *DocumentController) SetUndoStack(s *undo.Stack) {
	c.untie()
	c.undo = s
	if s != nil {
		c.unsub = s.OnChange(func() {
			if !c.quiet {
				c.setState(c.path, !s.IsClean())
			}
		})
		c.setState(c.path, !s.IsClean())
	}
}

func (c *DocumentController) setState(path string, modified bool) {
	if path == c.path && modified == c.modified {
		return
	}
	c.path, c.modified = path, modified
	c.syncTitle()
	if c.OnChange != nil {
		c.OnChange()
	}
}

// saved records a load or a save of path: not modified, the editor's or
// the undo stack's mark (the stack cleared first after a load), and the
// recent lists. The new path and state are set once, so OnChange does not
// see the old path flash modified while the stack is cleared.
func (c *DocumentController) saved(path string, loaded bool) {
	c.setState(path, !c.mark(loaded))
	c.addRecent(path)
}

// mark marks the state of the editor or the undo stack as the saved one,
// clearing the stack first if clear is set, without their changes reaching
// setState. It reports whether the mark was set: not while the stack runs a
// command, when the old mark is dropped. Callers that clear call
// checkReplace first.
func (c *DocumentController) mark(clear bool) bool {
	if c.editor != nil {
		c.quiet = true
		defer func() { c.quiet = false }()
		c.editor.MarkSaved()
		return !c.editor.Modified()
	}
	if c.undo == nil {
		return true
	}
	c.quiet = true
	defer func() { c.quiet = false }()
	if clear {
		c.undo.Clear()
	}
	return c.undo.SetClean() == nil
}

// replace runs f, which is to replace the document in the app's editor. The
// editor's changes do not reach setState then, as for a moment the new text
// would count as changes to the old path; only what f changed before an
// error does, at the end.
func (c *DocumentController) replace(f func() error) error {
	if c.editor == nil {
		return f()
	}
	ed, was := c.editor, c.editor.Modified()
	c.quiet = true
	err := func() error {
		defer func() { c.quiet = false }()
		return f()
	}()
	if err != nil && ed.Modified() != was {
		c.setState(c.path, !was)
	}
	return err
}

// checkReplace panics if the undo stack runs a command: its history could
// not be cleared, and would then apply to another document. It is called
// before the app's document is replaced.
func (c *DocumentController) checkReplace() {
	if c.undo != nil && c.undo.Busy() {
		panic("widget: document replaced from a running undo command")
	}
}

// documentRecentAdd is recent.Add; tests replace it so they never
// touch the desktop's list.
var documentRecentAdd = recent.Add

// titler is a host whose title can be set: a window.Window.
type titler interface{ SetTitle(string) }

func (c *DocumentController) syncTitle() {
	if c.opt.NoTitle {
		return
	}
	w, ok := c.root.Host().(titler)
	if !ok {
		return
	}
	name := c.Name()
	var t string
	switch {
	case c.opt.Title != nil:
		t = c.opt.Title(name, c.modified)
	default:
		t = name
		if c.modified {
			t = "*" + t
		}
		if c.opt.AppName != "" {
			t += " — " + c.opt.AppName
		}
	}
	w.SetTitle(t)
}

// addRecent puts path on the app's and the desktop's recent lists.
func (c *DocumentController) addRecent(path string) {
	if c.opt.Recent != nil {
		_ = c.opt.Recent.Add(path) // a stale menu entry is not worth an alert
	}
	if !c.opt.NoSystemRecent {
		documentRecent.add(path, c.opt.SystemRecent)
	}
}

// documentRecent adds files to the desktop's recent list from one
// goroutine at a time, in order, however fast files are saved; the
// goroutine ends when the queue is empty.
var documentRecent recentQueue

type recentQueue struct {
	mu      sync.Mutex
	queue   []recentJob
	running bool
}

type recentJob struct {
	path string
	opt  *recent.Options
}

func (q *recentQueue) add(path string, opt *recent.Options) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.queue = append(q.queue, recentJob{path, opt})
	if !q.running {
		q.running = true
		go q.run()
	}
}

func (q *recentQueue) run() {
	for {
		q.mu.Lock()
		if len(q.queue) == 0 {
			q.running = false
			q.mu.Unlock()
			return
		}
		j := q.queue[0]
		q.queue = q.queue[1:]
		q.mu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = documentRecentAdd(ctx, j.path, j.opt) // as recent's docs advise: not worth bothering the user
		cancel()
	}
}

// ConfirmClose runs then once the document may be replaced or closed:
// at once when it is not modified; otherwise after asking "Save
// changes?", when the user saves (and the save succeeds) or chooses
// Don't Save. When the user cancels, or the save fails or is
// cancelled, then is not called. While a ConfirmClose is under way,
// from its question until its save ends, another one does not ask
// again but replaces then: the latest request (closing the window
// after an Open, say) is the one that runs. A ConfirmClose that comes
// while a SaveAs's file dialog is open asks nothing and waits for that
// save instead, as if the user had chosen Save.
func (c *DocumentController) ConfirmClose(then func()) {
	if c.pending && c.confirm != nil && !c.confirm.showingIn(c.root) {
		// The question went away unanswered (Root.Pop, say): the
		// sequence it began is over, as if cancelled; ask again.
		c.endPending(false)
	}
	if c.pending {
		c.then = then
		return
	}
	if !c.modified {
		if then != nil {
			then()
		}
		return
	}
	c.then, c.pending = then, true
	if c.savingAs > 0 {
		return // that Save As ends it (endPending)
	}
	str := c.root.Strings()
	d := NewDialog(str.SaveChanges, NewParagraph(str.UnsavedChangesLost))
	c.confirm = d
	d.AddButton(str.DontSave, ButtonDanger, func() bool { d.Close(); c.endPending(true); return false })
	d.AddCancelButton("", func() { c.endPending(false) })
	d.AddButton(str.Save, ButtonPrimary, func() bool {
		c.confirm = nil // the question is gone; the sequence waits for the save
		d.Close()
		c.Save(c.endPending)
		return false
	})
	c.root.ShowDialog(d)
}

// endPending ends the ConfirmClose under way, running its latest then
// when ok.
func (c *DocumentController) endPending(ok bool) {
	if !c.pending {
		return
	}
	then := c.then
	c.confirm, c.then, c.pending = nil, nil, false
	if ok && then != nil {
		then()
	}
}

// MayClose is for Root.OnClose: it reports true when the document is
// not modified, and otherwise asks "Save changes?" (ConfirmClose) and
// reports false, closing the window itself once the user saves or
// chooses Don't Save.
//
//	root.OnClose = doc.MayClose
func (c *DocumentController) MayClose() bool {
	if !c.modified {
		return true
	}
	c.ConfirmClose(c.root.closeHost)
	return false
}

// New replaces the document with an empty, untitled one (calling
// DocumentOptions.New), after ConfirmClose.
func (c *DocumentController) New() {
	c.ConfirmClose(func() {
		c.checkReplace()
		if c.opt.New != nil {
			_ = c.replace(func() error { c.opt.New(); return nil })
		}
		c.mark(true)
		c.setState("", false)
	})
}

// Open asks for a file with the desktop's file dialog, after
// ConfirmClose, and opens it (OpenPath without asking again).
func (c *DocumentController) Open() {
	c.ConfirmClose(func() {
		fd := window.FileDialog{Mode: window.OpenFile, Filters: c.opt.Filters}
		if c.path != "" {
			fd.Folder = filepath.Dir(c.path)
		}
		c.root.ShowFileDialog(fd, func(e window.FileDialogEvent) {
			if e.Err != nil {
				c.dialogError(c.root.Strings().CouldNotOpen, e.Err)
				return
			}
			if len(e.Paths) > 0 {
				c.load(e.Paths[0])
			}
		})
	})
}

// OpenPath opens the file at path, after ConfirmClose. A file that
// cannot be loaded is reported to the user (and, if it no longer
// exists, taken off DocumentOptions.Recent); the document is then
// left as it was.
func (c *DocumentController) OpenPath(path string) {
	c.ConfirmClose(func() { c.load(path) })
}

func (c *DocumentController) load(path string) {
	c.checkReplace()
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	if err := c.replace(func() error { return c.opt.Load(path) }); err != nil {
		if errors.Is(err, fs.ErrNotExist) && c.opt.Recent != nil {
			_ = c.opt.Recent.Remove(path)
		}
		str := c.root.Strings()
		c.root.Alert(str.CouldNotOpen, filepath.Base(path)+": "+err.Error(), nil)
		return
	}
	c.saved(path, true)
}

// HandleArgs opens the first file among command-line style arguments
// (assoc.Targets: absolute paths and file: URLs, relative paths taken
// against dir, flags and other URLs skipped), as a second launch sends
// them (instance.Message's Args and Dir). It reports whether there was
// a file to open; the opening itself waits for ConfirmClose.
func (c *DocumentController) HandleArgs(args []string, dir string) bool {
	_, files := assoc.Targets(args, dir)
	if len(files) == 0 {
		return false
	}
	c.OpenPath(files[0])
	return true
}

// Save writes the document to its file, or asks for one (SaveAs) when
// it was never saved, and then calls done, if set, with whether it was
// saved. A failure is reported to the user.
func (c *DocumentController) Save(done func(ok bool)) {
	if c.path == "" {
		c.SaveAs(done)
		return
	}
	c.save(c.path, done)
}

// SaveAs asks for a file with the desktop's file dialog, writes the
// document to it and makes it the document's file, then calls done, if
// set, with whether it was saved (false also when the user cancelled).
func (c *DocumentController) SaveAs(done func(ok bool)) {
	fd := window.FileDialog{Mode: window.SaveFile, Filters: c.opt.Filters, File: c.path}
	if c.path != "" {
		fd.Folder, fd.Name = filepath.Dir(c.path), filepath.Base(c.path)
	} else if fd.Name = c.opt.SaveName; fd.Name == "" {
		fd.Name = c.root.Strings().Untitled
	}
	c.savingAs++
	c.root.ShowFileDialog(fd, func(e window.FileDialogEvent) {
		c.savingAs--
		ok := false
		if e.Err != nil || len(e.Paths) == 0 {
			c.dialogError(c.root.Strings().CouldNotSave, e.Err)
			if done != nil {
				done(false)
			}
		} else {
			ok = c.save(e.Paths[0], done)
		}
		if c.pending && c.confirm == nil && c.savingAs == 0 {
			c.endPending(ok) // a ConfirmClose waited for this save
		}
	})
}

func (c *DocumentController) save(path string, done func(bool)) bool {
	err := c.opt.Save(path)
	if err != nil {
		str := c.root.Strings()
		c.root.Alert(str.CouldNotSave, filepath.Base(path)+": "+err.Error(), nil)
	} else {
		c.saved(path, false)
	}
	if done != nil {
		done(err == nil)
	}
	return err == nil
}

// dialogError reports a file dialog's failure other than the user
// cancelling it, under title.
func (c *DocumentController) dialogError(title string, err error) {
	if err == nil || errors.Is(err, window.ErrDialogCancelled) {
		return
	}
	c.root.Alert(title, err.Error(), nil)
}

// Actions returns the File commands, made once and then the same:
// New (Primary+N, only when DocumentOptions.New is set), Open
// (Primary+O), Save (Primary+S) and Save As (Primary+Shift+S), with ids
// "file.new", "file.open", "file.save" and "file.saveas" and labels
// from the Root's Strings at the first call. Add them to a menu and
// with Root.AddActions.
func (c *DocumentController) Actions() []*Action {
	if c.actions != nil {
		return append([]*Action(nil), c.actions...)
	}
	str := c.root.Strings()
	if c.opt.New != nil {
		a := NewAction("file.new", str.NewDocument, c.New)
		a.SetShortcuts("Primary+N")
		c.actions = append(c.actions, a)
	}
	open := NewAction("file.open", str.OpenDocument, c.Open)
	open.SetShortcuts("Primary+O")
	save := NewAction("file.save", str.Save, func() { c.Save(nil) })
	save.SetShortcuts("Primary+S")
	saveAs := NewAction("file.saveas", str.SaveAs, func() { c.SaveAs(nil) })
	saveAs.SetShortcuts("Primary+Shift+S")
	c.actions = append(c.actions, open, save, saveAs)
	return append([]*Action(nil), c.actions...)
}
