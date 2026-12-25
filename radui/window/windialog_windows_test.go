//go:build windows

package window

import (
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
	"git.radon.win/radon/radgo/radui/gfx"
)

// File dialogs on a real desktop: the app goes on while one is up, and
// may close the window or itself. RADUI_E2E=1, as popup_e2e_windows_test.go.

var (
	procFindWindowE2E = user32e2e.Proc("FindWindowW")
	procGetDlgItemE2E = user32e2e.Proc("GetDlgItem")
	procIsWindowE2E   = user32e2e.Proc("IsWindow")
)

type tickEvent struct{ at time.Time }

func (tickEvent) Target() *Window { return nil }

// findDialog returns the visible dialog titled title, or 0.
func findDialog(title string) win32.HWND {
	c, _ := syscall.UTF16PtrFromString("#32770")
	n, _ := syscall.UTF16PtrFromString(title)
	h, _, _ := procFindWindowE2E.Call(uintptr(unsafe.Pointer(c)), uintptr(unsafe.Pointer(n)))
	if h == 0 || !win32.IsWindowVisible(win32.HWND(h)) {
		return 0
	}
	return win32.HWND(h)
}

func isWindow(h win32.HWND) bool {
	r, _, _ := procIsWindowE2E.Call(uintptr(h))
	return r != 0
}

// dialogUp runs the loop until the dialog titled title is up. A
// dialog that is still up when the test ends is closed.
func (e *winE2E) dialogUp(title string) win32.HWND {
	e.t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); {
		e.pump(20 * time.Millisecond)
		if h := findDialog(title); h != 0 {
			return h
		}
	}
	e.t.Fatalf("no dialog %q while the app runs", title)
	return 0
}

// unstick closes the dialogs titled so when the app has been blocked for
// far too long, so that a broken build fails instead of hanging.
func unstick(t *testing.T, titles ...string) {
	done := make(chan struct{})
	t.Cleanup(func() { close(done) })
	go func() {
		select {
		case <-done:
			return
		case <-time.After(20 * time.Second):
		}
		for {
			for _, s := range titles {
				if h := findDialog(s); h != 0 {
					t.Errorf("dialog %q was still up after 20 s", s)
					_ = win32.PostMessage(h, win32.WM_COMMAND, idCancel, 0)
				}
			}
			select {
			case <-done:
				return
			case <-time.After(200 * time.Millisecond):
			}
		}
	}()
}

// answers runs the loop for d and returns the dialog answers.
func (e *winE2E) answers(d time.Duration) (evs []FileDialogEvent) {
	for end := time.Now().Add(d); time.Now().Before(end); {
		for ev := range e.a.PollTimeout(20 * time.Millisecond) {
			if f, ok := ev.(FileDialogEvent); ok {
				evs = append(evs, f)
			}
		}
	}
	return evs
}

// TestWinFileDialogAppGoesOnE2E: ShowFileDialog returns at once, and
// posted events and frames come while the dialog is up.
func TestWinFileDialogAppGoesOnE2E(t *testing.T) {
	for _, mode := range []FileDialogMode{OpenFile, OpenFolder, SaveFile} {
		e := newWinE2E(t)
		title := "radui goes on"
		if mode == OpenFolder {
			title = "" // SHBrowseForFolder shows it inside, not as the title
		}
		stop, returned := make(chan struct{}), make(chan struct{})
		var blocked atomic.Bool
		release := sync.OnceFunc(func() { close(stop) })
		t.Cleanup(release) // also when the test ends early
		go func() {        // answers it even if the app is blocked
			select {
			case <-returned:
				<-stop
			case <-time.After(10 * time.Second):
				blocked.Store(true)
			}
			for i := 0; i < 100; i++ {
				own := win32.HWND(e.w.Native())
				for _, h := range ownedDialogs(threadOf(own), own) {
					_ = win32.PostMessage(h, win32.WM_COMMAND, idCancel, 0)
				}
				time.Sleep(50 * time.Millisecond)
				if i > 3 && win32.IsWindowEnabled(win32.HWND(e.w.Native())) {
					return
				}
			}
		}()
		id := e.w.ShowFileDialog(FileDialog{Mode: mode, Title: title})
		close(returned)
		if blocked.Load() {
			t.Errorf("mode %d: ShowFileDialog returned only once the dialog was answered", mode)
		}
		// The first dialog of a process can take many seconds to load.
		for end := time.Now().Add(time.Minute); time.Now().Before(end) && win32.IsWindowEnabled(win32.HWND(e.w.Native())); {
			e.pump(20 * time.Millisecond)
		}
		e.pump(500 * time.Millisecond) // the dialog loads its folder
		if win32.IsWindowEnabled(win32.HWND(e.w.Native())) {
			t.Fatalf("mode %d: no dialog holds the window while the app runs", mode)
		}
		frames, ticks, worst := 0, 0, time.Duration(0)
		go func() {
			for range 10 {
				e.a.Post(tickEvent{time.Now()})
				time.Sleep(50 * time.Millisecond)
			}
		}()
		for end := time.Now().Add(3 * time.Second); time.Now().Before(end) && ticks < 10; {
			for ev := range e.a.PollTimeout(-1) {
				if p, ok := ev.(tickEvent); ok {
					ticks++
					worst = max(worst, time.Since(p.at))
				}
			}
			if !e.w.FramePending() {
				e.paint(e.w, gfx.RGB(uint8(frames), 0, 0))
				frames++
			}
		}
		if ticks != 10 || worst > 500*time.Millisecond || frames < 5 {
			t.Errorf("mode %d: %d of 10 posts, the slowest after %v, and %d frames while the dialog was up", mode, ticks, worst, frames)
		}
		release()
		evs := e.answersUntil(1)
		if len(evs) != 1 || evs[0].ID != id || evs[0].Err != ErrDialogCancelled || evs[0].Window != e.w {
			t.Errorf("mode %d: answers %+v, want one ErrDialogCancelled for %d", mode, evs, id)
		}
		if !win32.IsWindowEnabled(win32.HWND(e.w.Native())) {
			t.Errorf("mode %d: the window is still disabled", mode)
		}
		e.a.Close()
	}
}

// classOf is h's window class.
func classOf(h win32.HWND) string {
	var buf [256]uint16
	n, _, _ := procClassName.Call(uintptr(h), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return syscall.UTF16ToString(buf[:min(int(n), len(buf))])
}

func threadOf(h win32.HWND) uint32 {
	r, _, _ := user32e2e.Proc("GetWindowThreadProcessId").Call(uintptr(h), 0)
	return uint32(r)
}

// TestWinFileDialogOwnerClosesE2E: closing the window closes its
// dialogs, the one that is up and the one that waits, and each answers
// once.
func TestWinFileDialogOwnerClosesE2E(t *testing.T) {
	e := newWinE2E(t)
	unstick(t, "radui one", "radui two")
	w, err := e.a.NewWindow(Options{Title: "dialog owner", Width: 300, Height: 200})
	if err != nil {
		t.Fatal(err)
	}
	owner := win32.HWND(w.Native())
	a := w.ShowFileDialog(FileDialog{Title: "radui one"})
	b := w.ShowFileDialog(FileDialog{Title: "radui two"})
	dlg := e.dialogUp("radui one")
	w.Close()
	if win32.IsWindowVisible(owner) {
		t.Error("the closed window still shows")
	}
	evs := e.answersUntil(2)
	if len(evs) != 2 || evs[0].ID != a || evs[1].ID != b || evs[0].Err != ErrDialogCancelled || evs[1].Err != ErrDialogCancelled {
		t.Errorf("answers %+v, want ErrDialogCancelled for %d and %d", evs, a, b)
	}
	if isWindow(dlg) || findDialog("radui two") != 0 {
		t.Error("a dialog is still there")
	}
	if isWindow(owner) {
		t.Error("the native window was never destroyed")
	}
	if e.w.Closed() || !win32.IsWindowEnabled(win32.HWND(e.w.Native())) {
		t.Error("the other window does not work any more")
	}
}

// TestWinFileDialogOwnersOwnerClosesE2E: the same when the window that
// closes owns the dialog's window.
func TestWinFileDialogOwnersOwnerClosesE2E(t *testing.T) {
	e := newWinE2E(t)
	unstick(t, "radui nested")
	top, err := e.a.NewWindow(Options{Title: "top", Width: 300, Height: 200})
	if err != nil {
		t.Fatal(err)
	}
	w, err := e.a.NewWindow(Options{Title: "modal", Width: 200, Height: 100, Owner: top, Modal: true})
	if err != nil {
		t.Fatal(err)
	}
	hs := []win32.HWND{win32.HWND(top.Native()), win32.HWND(w.Native())}
	id := w.ShowFileDialog(FileDialog{Title: "radui nested"})
	hs = append(hs, e.dialogUp("radui nested"))
	top.Close()
	evs := e.answersUntil(1)
	if len(evs) != 1 || evs[0].ID != id || evs[0].Err != ErrDialogCancelled {
		t.Errorf("answers %+v, want ErrDialogCancelled for %d", evs, id)
	}
	for i, h := range hs {
		if isWindow(h) {
			t.Errorf("window %d of top, modal and dialog is still there", i)
		}
	}
}

// TestWinFileDialogAppClosesE2E: App.Close with a dialog up returns, and
// the dialog and the windows go.
func TestWinFileDialogAppClosesE2E(t *testing.T) {
	e := newWinE2E(t)
	unstick(t, "radui app closes", "radui never")
	owner := win32.HWND(e.w.Native())
	msgWin := e.a.be.(winApp).b.msgWin
	e.w.ShowFileDialog(FileDialog{Title: "radui app closes"})
	e.w.ShowFileDialog(FileDialog{Title: "radui never"})
	dlg := e.dialogUp("radui app closes")
	start := time.Now()
	e.a.Close()
	if d := time.Since(start); d > 4*time.Second { // Wine without a window manager takes 2 to hide a window
		t.Errorf("Close took %v", d)
	}
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end) && isWindow(msgWin); {
		time.Sleep(20 * time.Millisecond)
	}
	if isWindow(dlg) || isWindow(owner) || isWindow(msgWin) {
		t.Errorf("still there: dialog %v, window %v, message window %v", isWindow(dlg), isWindow(owner), isWindow(msgWin))
	}
}

// TestWinFileDialogOverwriteClosesE2E: the window closes while the Save
// dialog asks whether to replace a file, or says that there is no such
// folder, which has only an OK button.
func TestWinFileDialogOverwriteClosesE2E(t *testing.T) {
	t.Run("replace", func(t *testing.T) { closeOverQuestion(t, "old.txt") })
	t.Run("no folder", func(t *testing.T) { closeOverQuestion(t, `none\new.txt`) })
}

func closeOverQuestion(t *testing.T, name string) {
	e := newWinE2E(t)
	unstick(t, "radui replace")
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "old.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	id := e.w.ShowFileDialog(FileDialog{Mode: SaveFile, Title: "radui replace", Folder: dir, Name: name})
	dlg := e.dialogUp("radui replace")
	e.pump(500 * time.Millisecond)
	_ = win32.PostMessage(dlg, win32.WM_COMMAND, 1, 0) // Save
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end) && win32.IsWindowEnabled(dlg); {
		e.pump(20 * time.Millisecond)
	}
	if !isWindow(dlg) || win32.IsWindowEnabled(dlg) {
		t.Skip("the Save dialog did not ask")
	}
	owner := win32.HWND(e.w.Native())
	thread := threadOf(owner)
	describe := func(when string) { // for the log of a failure
		for _, h := range ownedDialogs(thread, owner) {
			t.Logf("%s: dialog %#x, class %q, enabled %v, owner %#x (file dialog %#x, window %#x)",
				when, h, classOf(h), win32.IsWindowEnabled(h), win32.GetWindow(h, win32.GW_OWNER), dlg, owner)
		}
	}
	describe("before")
	start := time.Now()
	e.w.Close()
	evs := e.answersUntil(1)
	t.Logf("closed after %v", time.Since(start))
	describe("after")
	if len(evs) != 1 || evs[0].ID != id || evs[0].Err != ErrDialogCancelled {
		t.Errorf("answers %+v, want ErrDialogCancelled for %d", evs, id)
	}
	if isWindow(dlg) {
		t.Error("the dialog is still there")
	}
}

// TestWinFileDialogSecondE2E: a second dialog opens when the first is
// answered, and a modal window opened over the owner meanwhile keeps it
// disabled.
func TestWinFileDialogSecondE2E(t *testing.T) {
	e := newWinE2E(t)
	unstick(t, "radui first", "radui second")
	a := e.w.ShowFileDialog(FileDialog{Title: "radui first"})
	b := e.w.ShowFileDialog(FileDialog{Title: "radui second"})
	h := e.dialogUp("radui first")
	if findDialog("radui second") != 0 {
		t.Error("both dialogs are up")
	}
	_ = win32.PostMessage(h, win32.WM_COMMAND, idCancel, 0)
	if evs := e.answersUntil(1); len(evs) != 1 || evs[0].ID != a {
		t.Fatalf("answers %+v, want one for %d", evs, a)
	}
	h = e.dialogUp("radui second")
	m, err := e.a.NewWindow(Options{Title: "modal", Width: 200, Height: 100, Owner: e.w, Modal: true})
	if err != nil {
		t.Fatal(err)
	}
	_ = win32.PostMessage(h, win32.WM_COMMAND, idCancel, 0)
	if evs := e.answersUntil(1); len(evs) != 1 || evs[0].ID != b {
		t.Errorf("answers %+v, want one for %d", evs, b)
	}
	own := win32.HWND(e.w.Native())
	if win32.IsWindowEnabled(own) {
		t.Error("the dialog enabled a window that a modal window holds")
	}
	m.Close()
	if !win32.IsWindowEnabled(own) {
		t.Error("the window is still disabled")
	}
}

// answersUntil is answers until n came, for 10 seconds at most, and
// half a second more for one too many.
func (e *winE2E) answersUntil(n int) (evs []FileDialogEvent) {
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end) && len(evs) < n; {
		evs = append(evs, e.answers(20*time.Millisecond)...)
	}
	return append(evs, e.answers(500*time.Millisecond)...)
}
