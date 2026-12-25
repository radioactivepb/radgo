package widget

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// fakeDialogHost is a dialog window for tests: an offscreen host that
// records its title, size and minimum size requests and Close.
type fakeDialogHost struct {
	*testHost
	owner  Host
	title  string
	sheet  bool // asked to be a sheet
	closed bool
	sizes  [][2]int
	mins   [][2]int
}

func (h *fakeDialogHost) SetSize(w, hh int) error {
	h.sizes = append(h.sizes, [2]int{w, hh})
	h.w, h.h = w, hh
	return nil
}
func (h *fakeDialogHost) SetMinSize(w, hh int) error {
	h.mins = append(h.mins, [2]int{w, hh})
	return nil
}

// monitorTestHost is a test host on a monitor with the given work
// area (monitorHost).
type monitorTestHost struct {
	*testHost
	work gfx.Rect
}

func (h *monitorTestHost) Monitor() (window.Monitor, bool) {
	return window.Monitor{Bounds: h.work, WorkArea: h.work, Scale: 1}, true
}
func (h *fakeDialogHost) Close()       { h.closed = true }
func (h *fakeDialogHost) Closed() bool { return h.closed }

// dialogFactory returns a dialogWinFactory that makes fake dialog
// windows and the list it puts them in; fail makes it fail instead.
func dialogFactory(fail error) (dialogWinFactory, *[]*fakeDialogHost) {
	var made []*fakeDialogHost
	return func(owner Host, title string, w, h int, sheet bool) (dialogWinHost, error) {
		if fail != nil {
			return nil, fail
		}
		d := &fakeDialogHost{testHost: newTestHost(w, h), owner: owner, title: title, sheet: sheet}
		made = append(made, d)
		return d, nil
	}, &made
}

func TestShowDialogWindowNoWindowHost(t *testing.T) {
	r, _ := newTestRoot(t, 400, 300, NewLabel("main"))
	d := NewDialog("Title", NewLabel("Body"))
	if err := r.ShowDialogWindow(d); !errors.Is(err, ErrNoDialogWindow) {
		t.Errorf("ShowDialogWindow on an offscreen host: %v, want ErrNoDialogWindow", err)
	}
	r.DialogWindows = true
	r.ShowDialog(d) // falls back to a layer
	if d.layer == nil || d.child != nil {
		t.Error("ShowDialog with DialogWindows on an offscreen host did not show a layer")
	}
}

func TestShowDialogWindow(t *testing.T) {
	r, _ := newTestRoot(t, 200, 100, NewLabel("main"))
	f, made := dialogFactory(nil)
	r.newDialogHost = f
	cancelled := 0
	d := NewDialog("Delete note?", NewParagraph("This cannot be undone. "+
		"A longer body so the dialog is wider and taller than the small main window."))
	d.AddCancelButton("", func() { cancelled++ })
	ok := d.AddButton("Delete", ButtonPrimary, nil)
	if err := r.ShowDialogWindow(d); err != nil {
		t.Fatal(err)
	}
	if len(*made) != 1 {
		t.Fatalf("%d windows made, want 1", len(*made))
	}
	h := (*made)[0]
	if h.title != "Delete note?" || h.owner != r.host {
		t.Errorf("window title %q owner %v", h.title, h.owner)
	}
	if w, hh := h.Size(); w < 320 || w <= 200 || hh <= 0 {
		t.Errorf("window size %dx%d, want at least 320 wide (bigger than the 200x100 owner)", w, hh)
	}
	c := d.child
	if c == nil || c.Content() != d || d.Root() != c || len(r.dialogRoots) != 1 {
		t.Fatal("the dialog has no Root of its own")
	}
	if d.layer != nil || len(r.layers) != 0 {
		t.Error("a dialog window also pushed a layer")
	}
	// Focus starts on the first focusable widget: the Cancel button.
	if c.Focus() == nil {
		t.Error("nothing focused in the dialog window")
	}
	// Showing it again in r does nothing.
	if err := r.ShowDialogWindow(d); err != nil || len(*made) != 1 {
		t.Errorf("showing again: %v, %d windows", err, len(*made))
	}
	r.ShowDialog(d)
	if len(*made) != 1 || d.layer != nil {
		t.Error("ShowDialog of a dialog showing in a window opened another")
	}

	// Escape cancels; the cancel button closes the window.
	c.Handle(window.KeyEvent{Key: window.KeyEscape, Pressed: true})
	if cancelled != 1 || d.child != nil || !h.closed || len(r.dialogRoots) != 0 {
		t.Errorf("Escape: cancelled %d, child %v, closed %v, roots %d", cancelled, d.child, h.closed, len(r.dialogRoots))
	}

	// The close button runs OnCancel too, and is refused without one.
	if err := r.ShowDialogWindow(d); err != nil {
		t.Fatal(err)
	}
	if d.child.OnClose() {
		t.Error("the window's close request was allowed: OnCancel closes it")
	}
	if cancelled != 2 || d.child != nil {
		t.Errorf("close button: cancelled %d, still showing %v", cancelled, d.child != nil)
	}
	d.OnCancel = nil
	if err := r.ShowDialogWindow(d); err != nil {
		t.Fatal(err)
	}
	if d.child.OnClose() || d.child == nil {
		t.Error("a close request with no OnCancel closed the dialog")
	}
	ok.Click()
	if d.child != nil || len(r.dialogRoots) != 0 {
		t.Error("the primary button did not close the dialog window")
	}
}

func TestDialogWindowsSwitch(t *testing.T) {
	r, _ := newTestRoot(t, 400, 300, NewLabel("main"))
	f, made := dialogFactory(nil)
	r.newDialogHost = f
	r.DialogWindows = true
	var got []bool
	cd := r.Confirm("Quit?", "Unsaved changes.", "", "", func(ok bool) { got = append(got, ok) })
	if len(*made) != 1 || cd.child == nil || cd.layer != nil {
		t.Fatalf("Confirm with DialogWindows: %d windows, layer %v", len(*made), cd.layer != nil)
	}
	cd.Default.Click()
	if len(got) != 1 || !got[0] || cd.child != nil {
		t.Errorf("confirm result %v, still showing %v", got, cd.child != nil)
	}

	// A window that does not open falls back to a layer.
	r.newDialogHost, _ = dialogFactory(errors.New("no window"))
	d := NewDialog("T", NewLabel("B"))
	r.ShowDialog(d)
	if d.layer == nil || d.child != nil {
		t.Error("a failed dialog window did not fall back to a layer")
	}
	if err := r.ShowDialogWindow(NewDialog("T", NewLabel("B"))); err == nil || err.Error() != "no window" {
		t.Errorf("ShowDialogWindow's error %v, want the factory's", err)
	}
}

func TestDialogWindowOwnerAndNesting(t *testing.T) {
	r, host := newTestRoot(t, 400, 300, NewLabel("main"))
	f, made := dialogFactory(nil)
	r.newDialogHost = f
	r.DialogWindows = true
	outer := NewDialog("Outer", NewLabel("B"))
	cancels := 0
	outer.OnCancel = func() { cancels++; outer.Close() }
	r.ShowDialog(outer)
	inner := NewDialog("Inner", NewLabel("C"))
	inner.OnCancel = func() { cancels++ }
	outer.Root().ShowDialog(inner) // from the outer dialog's callbacks
	if len(*made) != 2 || (*made)[1].owner != (*made)[0] {
		t.Fatalf("nested dialog window not owned by the outer one (%d windows)", len(*made))
	}
	// Theme, Strings and UI scale reach the dialog Roots each frame.
	dark := testTheme(t, Dark)
	r.SetTheme(dark)
	r.SetStrings(Strings{OK: "Fine"})
	r.SetUIScale(1.5)
	if err := r.Step(nil); err != nil {
		t.Fatal(err)
	}
	ic := inner.Root()
	if ic.Theme() != dark || ic.Strings().OK != "Fine" || ic.UIScale() != 1.5 {
		t.Errorf("nested dialog Root: theme %v, OK %q, scale %v", ic.Theme() == dark, ic.Strings().OK, ic.UIScale())
	}
	// The owner's window closing closes both, without OnCancel, and
	// both Roots are retired: what is posted to them still runs.
	innerRan := false
	ic.Post(func() { innerRan = true })
	r.closeHost()
	_ = host
	if outer.child != nil || inner.child != nil || !(*made)[0].closed || !(*made)[1].closed || cancels != 0 {
		t.Errorf("owner closed: outer %v inner %v, closed %v %v, cancels %d",
			outer.child != nil, inner.child != nil, (*made)[0].closed, (*made)[1].closed, cancels)
	}
	if err := r.Step(nil); err != nil {
		t.Fatal(err)
	}
	if !innerRan || !ic.retired {
		t.Errorf("nested dialog's Root: posted ran %v, retired %v", innerRan, ic.retired)
	}
}

func TestDialogWindowGrowsAndAccess(t *testing.T) {
	r, _ := newTestRoot(t, 400, 300, NewLabel("main"))
	f, made := dialogFactory(nil)
	r.newDialogHost = f
	msg := NewLabel("")
	d := NewDialog("Name", Column(NewTextField(""), msg))
	d.AddCancelButton("", nil)
	if err := r.ShowDialogWindow(d); err != nil {
		t.Fatal(err)
	}
	h := (*made)[0]
	_, h0 := h.Size()
	msg.SetText("That name is taken.\nPick another one.\nA third line.")
	if err := r.Step(nil); err != nil {
		t.Fatal(err)
	}
	if _, h1 := h.Size(); h1 <= h0 {
		t.Errorf("window height %d after the content grew, was %d", h1, h0)
	}
	tr := d.Root().AccessTree("Name")
	if n := tr.Nodes[tr.Root]; n == nil || n.Role != a11y.RoleWindow || n.States&a11y.Modal == 0 {
		t.Errorf("dialog window's tree root %+v, want a modal RoleWindow", n)
	}
	if tr := r.AccessTree("Main"); tr.Nodes[tr.Root].States&a11y.Modal != 0 {
		t.Error("the owner's tree root is modal")
	}
}

// TestDialogWindowReviewCases: Escape still cancels with an overlay
// (a toast) in the dialog; SetFocus on the owner with a widget of the
// dialog focuses it in the dialog's Root and leaves the owner's focus;
// functions posted to the dialog's Root run when it closes; a dialog
// shown before its owner joined an Access joins it with the owner.
func TestDialogWindowReviewCases(t *testing.T) {
	field := NewTextField("")
	r, _ := newTestRoot(t, 400, 300, field)
	r.SetFocus(field)
	f, _ := dialogFactory(nil)
	r.newDialogHost = f
	cancelled := 0
	inner := NewTextField("")
	d := NewDialog("T", inner)
	d.AddCancelButton("", func() { cancelled++ })
	if err := r.ShowDialogWindow(d); err != nil {
		t.Fatal(err)
	}
	c := d.child

	r.SetFocus(inner)
	if c.Focus() != inner || r.Focus() != field {
		t.Errorf("SetFocus through the owner: dialog focus %v, owner focus %v", c.Focus() == inner, r.Focus() == field)
	}

	acc := newAccess(func(window.Event) {})
	acc.Add(r)
	if err := r.Step(nil); err != nil {
		t.Fatal(err)
	}
	if c.acc != acc {
		t.Error("the dialog's Root did not join the Access its owner joined")
	}

	ran := false
	c.Post(func() { ran = true })
	c.ShowToast(Toast{Text: "Copied"})
	c.Handle(window.KeyEvent{Key: window.KeyEscape, Pressed: true})
	if cancelled != 1 || d.child != nil {
		t.Errorf("Escape with a toast showing: cancelled %d, still showing %v", cancelled, d.child != nil)
	}
	if ran {
		t.Error("a function posted to the dialog's Root ran inside the handler that closed it")
	}
	if err := r.Step(nil); err != nil {
		t.Fatal(err)
	}
	if !ran {
		t.Error("a function posted to the dialog's Root did not run after it closed")
	}
	// Posted after it closed: a loop of the app's own hands the wake to
	// Step, which runs it.
	late := false
	c.Post(func() { late = true })
	r.Step(retiredWake{c})
	if !late {
		t.Error("a function posted to a closed dialog's Root did not run on its retiredWake")
	}
	if c.acc != nil {
		t.Error("the closed dialog's Root is still in the Access")
	}
}

// TestDialogWindowWizardWork: a wizard whose first page has Work, shown
// in a dialog window, finishes that work in the dialog's Root (the
// Root it was measured in is the one that runs it).
func TestDialogWindowWizardWork(t *testing.T) {
	r, _ := newTestRoot(t, 400, 300, NewLabel("main"))
	f, _ := dialogFactory(nil)
	r.newDialogHost = f
	r.DialogWindows = true
	w := NewWizard(WizardPage{Title: "Scan", Content: NewLabel("Scanning"),
		Work: func(ctx context.Context, report func(TaskProgress)) error { return nil }})
	d := r.ShowWizard("Import", w)
	if d.child == nil {
		t.Fatal("the wizard did not open in a window")
	}
	for i := 0; i < 200 && w.Busy(); i++ {
		time.Sleep(5 * time.Millisecond)
		if err := r.Step(nil); err != nil {
			t.Fatal(err)
		}
	}
	if w.Busy() {
		t.Error("the first page's Work never finished in the dialog window")
	}
}

func TestDialogWindowFeatureReview(t *testing.T) {
	t.Run("modal for menus", func(t *testing.T) {
		r, _ := newTestRoot(t, 400, 300, NewLabel("main"))
		f, _ := dialogFactory(nil)
		r.newDialogHost = f
		d := NewDialog("D", NewLabel("B"))
		if err := r.ShowDialogWindow(d); err != nil {
			t.Fatal(err)
		}
		if !r.modalOpen() {
			t.Error("modalOpen false while a dialog window is open")
		}
		d.Close()
		if r.modalOpen() {
			t.Error("modalOpen true after the dialog window closed")
		}
	})
	t.Run("a11y requests on the owner ignored", func(t *testing.T) {
		clicked := 0
		btn := NewButton("Delete", func() { clicked++ })
		r, _ := newTestRoot(t, 400, 300, btn)
		f, _ := dialogFactory(nil)
		r.newDialogHost = f
		d := NewDialog("D", NewLabel("B"))
		if err := r.ShowDialogWindow(d); err != nil {
			t.Fatal(err)
		}
		b := find(r.AccessTree("Main"), a11y.RoleButton, "Delete")
		if b == nil {
			t.Fatal("no Delete button in the tree")
		}
		r.HandleAccess(a11y.Request{Node: b.ID, Kind: a11y.DoAction, Action: a11y.Click})
		d.Close()
		r.HandleAccess(a11y.Request{Node: b.ID, Kind: a11y.DoAction, Action: a11y.Click})
		if clicked != 1 {
			t.Errorf("clicked %d times, want once (after the dialog closed)", clicked)
		}
	})
	t.Run("tasks go to the owner", func(t *testing.T) {
		r, _ := newTestRoot(t, 400, 300, NewLabel("main"))
		f, _ := dialogFactory(nil)
		r.newDialogHost = f
		d := NewDialog("D", NewLabel("B"))
		if err := r.ShowDialogWindow(d); err != nil {
			t.Fatal(err)
		}
		release := make(chan struct{})
		task := d.Root().Go(context.Background(), func(ctx context.Context, _ func(TaskProgress)) error {
			select {
			case <-release:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}, nil)
		if len(r.Tasks()) != 1 || r.Tasks()[0] != task {
			t.Fatal("a task started in a dialog window is not among the owner's Tasks")
		}
		d.Close()
		if err := r.Step(nil); err != nil {
			t.Fatal(err)
		}
		close(release)
		<-task.Done()
		if task.Err() != nil {
			t.Errorf("closing the dialog cancelled its task: %v", task.Err())
		}
	})
	t.Run("wizard work after fallback", func(t *testing.T) {
		r, _ := newTestRoot(t, 400, 300, NewLabel("main"))
		f, _ := dialogFactory(errors.New("no window"))
		r.newDialogHost = f
		r.DialogWindows = true
		var worked atomic.Bool
		w := NewWizard(WizardPage{Title: "Scan", Content: NewLabel("Scanning"),
			Work: func(ctx context.Context, report func(TaskProgress)) error {
				time.Sleep(20 * time.Millisecond)
				if ctx.Err() == nil {
					worked.Store(true)
				}
				return ctx.Err()
			}})
		d := r.ShowWizard("Import", w)
		if d.child != nil || d.layer == nil {
			t.Fatal("the wizard did not fall back to a layer")
		}
		for i := 0; i < 200 && w.Busy(); i++ {
			time.Sleep(5 * time.Millisecond)
			if err := r.Step(nil); err != nil {
				t.Fatal(err)
			}
		}
		if w.Busy() || w.failed || !worked.Load() {
			t.Errorf("the first page's Work after the fallback: busy %v, failed %v, ran to the end %v", w.Busy(), w.failed, worked.Load())
		}
	})
	t.Run("no work when the window cannot open", func(t *testing.T) {
		r, _ := newTestRoot(t, 400, 300, NewLabel("main"))
		f, _ := dialogFactory(errors.New("no window"))
		r.newDialogHost = f
		w := NewWizard(WizardPage{Title: "Scan", Content: NewLabel("Scanning"),
			Work: func(ctx context.Context, report func(TaskProgress)) error { return nil }})
		d := NewDialog("Import", w)
		if err := r.ShowDialogWindow(d); err == nil {
			t.Fatal("ShowDialogWindow did not fail")
		}
		if len(r.Tasks()) != 0 {
			t.Errorf("%d tasks started for a dialog that is not shown", len(r.Tasks()))
		}
	})
	t.Run("dialog shown from a closing dialog stays", func(t *testing.T) {
		r, _ := newTestRoot(t, 400, 300, NewLabel("main"))
		f, made := dialogFactory(nil)
		r.newDialogHost = f
		r.DialogWindows = true
		d := NewDialog("Delete", NewLabel("Sure?"))
		var alert *Dialog
		del := d.AddButton("Delete", ButtonPrimary, func() bool {
			alert = d.Root().Alert("Deleted", "It is gone.", nil)
			return true
		})
		r.ShowDialog(d)
		del.Click()
		if d.child != nil {
			t.Error("the dialog did not close")
		}
		if alert == nil || alert.child == nil || alert.child.dlg.owner != r {
			t.Fatal("the alert shown by the button is not showing over the owner")
		}
		if got := (*made)[len(*made)-1]; got.owner != r.host || got.closed {
			t.Errorf("the alert's window: owner is the main window %v, closed %v", got.owner == r.host, got.closed)
		}
	})
	t.Run("ConfirmClose while asking", func(t *testing.T) {
		r, _ := newTestRoot(t, 400, 300, NewLabel("main"))
		f, made := dialogFactory(nil)
		r.newDialogHost = f
		r.DialogWindows = true
		c := NewDocumentController(r, &DocumentOptions{Load: func(string) error { return nil }, Save: func(string) error { return nil }})
		c.SetModified(true)
		ran := 0
		c.ConfirmClose(func() { ran++ })
		c.ConfirmClose(func() { ran += 10 })
		if len(*made) != 1 || (*made)[0].closed || ran != 0 {
			t.Errorf("a second ConfirmClose asked again: %d windows, first closed %v, ran %d", len(*made), len(*made) > 0 && (*made)[0].closed, ran)
		}
	})
}

// TestDialogWindowGrowCapped: content taller than the work area opens
// the window at the work area's height and never asks for more, and
// asks for nothing again frame after frame (hunt C-1).
func TestDialogWindowGrowCapped(t *testing.T) {
	owner := &monitorTestHost{testHost: newTestHost(400, 300), work: gfx.Rect{W: 1200, H: 400}}
	r := NewRoot(owner, testTheme(t, Light))
	r.SetContent(NewLabel("main"))
	f, made := dialogFactory(nil)
	r.newDialogHost = f
	long := strings.Repeat("A long line of release notes that wraps. ", 400)
	d := NewDialog("Notes", NewParagraph(long))
	d.AddButton("OK", ButtonPrimary, nil)
	if err := r.ShowDialogWindow(d); err != nil {
		t.Fatal(err)
	}
	h := (*made)[0]
	if _, hh := h.Size(); hh > 400 {
		t.Fatalf("opened %d high, over the 400 work area", hh)
	}
	for range 3 {
		if err := r.Step(nil); err != nil {
			t.Fatal(err)
		}
	}
	for _, s := range h.sizes {
		if s[1] > 400 {
			t.Errorf("SetSize %v, over the 400 work area", s)
		}
	}
	if len(h.sizes) > 0 {
		t.Errorf("SetSize calls %v, want none: the window already has the capped height", h.sizes)
	}
	if len(h.mins) != 1 || h.mins[0][1] != 400 || h.mins[0][0] != 320 {
		t.Errorf("SetMinSize calls %v, want one of [320 400]", h.mins)
	}
}

// TestDialogWindowUserResize: a resize by the user is not undone each
// frame; the window's minimum size keeps it tall enough, and the window
// still grows once when the content does (hunt C-1).
func TestDialogWindowUserResize(t *testing.T) {
	r, _ := newTestRoot(t, 400, 300, NewLabel("main"))
	f, made := dialogFactory(nil)
	r.newDialogHost = f
	extra := NewLabel("A validation message")
	extra.SetHidden(true)
	d := NewDialog("Name", Column(NewLabel("Enter a name"), extra))
	d.AddButton("OK", ButtonPrimary, nil)
	if err := r.ShowDialogWindow(d); err != nil {
		t.Fatal(err)
	}
	h := (*made)[0]
	w0, h0 := h.Size()
	if err := r.Step(nil); err != nil {
		t.Fatal(err)
	}
	if len(h.sizes) != 0 || len(h.mins) != 1 || h.mins[0][1] != h0 {
		t.Fatalf("first frame: SetSize %v, SetMinSize %v, want only a minimum of %d", h.sizes, h.mins, h0)
	}
	// The user makes it taller, then shorter (a window manager that
	// does not enforce the minimum): neither is undone.
	for _, uh := range []int{h0 + 100, h0 / 2} {
		h.w, h.h = w0, uh
		if err := r.Step(nil); err != nil {
			t.Fatal(err)
		}
		if len(h.sizes) != 0 || len(h.mins) != 1 {
			t.Fatalf("user resize to %d undone: SetSize %v, SetMinSize %v", uh, h.sizes, h.mins)
		}
	}
	// The content grows: the minimum follows and the window grows once.
	h.w, h.h = w0, h0
	extra.SetHidden(false)
	for range 3 {
		if err := r.Step(nil); err != nil {
			t.Fatal(err)
		}
	}
	if len(h.mins) != 2 || h.mins[1][1] <= h0 || len(h.sizes) != 1 || h.sizes[0] != [2]int{w0, h.mins[1][1]} {
		t.Errorf("content grew: SetSize %v, SetMinSize %v", h.sizes, h.mins)
	}
}
