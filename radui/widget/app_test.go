package widget

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/testutil"
	"git.radon.win/radon/radgo/radui/window"
)

func showing(r *Root, d *Dialog) bool {
	for _, l := range r.Layers() {
		if l.Widget == d {
			return true
		}
	}
	return false
}

// Buttons added with AddButton close the dialog when their function
// returns true (or is nil), and the dialog needs no variable declared
// before its buttons (issue #95).
func TestDialogAddButton(t *testing.T) {
	r, _ := newTestRoot(t, 600, 400, NewLabel(""))
	d := NewDialog("Title", NewLabel("Body"))
	valid := false
	tries := 0
	ok := d.AddButton("Save", ButtonPrimary, func() bool { tries++; return valid })
	if d.Default != ok || ok.Kind != ButtonPrimary {
		t.Fatalf("Default %p, want the primary button %p", d.Default, ok)
	}
	other := d.AddButton("Other", ButtonPrimary, nil)
	if d.Default != ok {
		t.Error("a second primary button replaced the Default")
	}
	r.ShowDialog(d)
	r.Layout()

	ok.Click()
	if tries != 1 || !showing(r, d) {
		t.Fatalf("returning false: %d tries, showing %v", tries, showing(r, d))
	}
	valid = true
	press(r, window.KeyEnter, 0) // Enter clicks the Default
	if tries != 2 || showing(r, d) {
		t.Fatalf("Enter with a valid form: %d tries, showing %v", tries, showing(r, d))
	}

	r.ShowDialog(d)
	other.Click() // nil fn just closes
	if showing(r, d) {
		t.Error("a button with a nil fn did not close the dialog")
	}
}

// AddCancelButton closes the dialog, then calls fn; Escape does the same
// unless OnCancel was set.
func TestDialogAddCancelButton(t *testing.T) {
	r, _ := newTestRoot(t, 600, 400, NewLabel(""))
	d := NewDialog("Title", NewLabel("Body"))
	cancels := 0
	wasShowing := true
	b := d.AddCancelButton("", func() { cancels++; wasShowing = showing(r, d) })
	if b.Text() != "Cancel" || b.Kind != ButtonNormal {
		t.Errorf("label %q kind %v", b.Text(), b.Kind)
	}
	r.ShowDialog(d)
	r.Layout()
	press(r, window.KeyEscape, 0)
	if cancels != 1 || wasShowing || showing(r, d) {
		t.Fatalf("Escape: %d cancels, showing during fn %v, after %v", cancels, wasShowing, showing(r, d))
	}
	r.ShowDialog(d)
	b.Click()
	if cancels != 2 || showing(r, d) {
		t.Fatalf("click: %d cancels, showing %v", cancels, showing(r, d))
	}

	// An OnCancel of the app's own is kept.
	d2 := NewDialog("Title", NewLabel("Body"))
	own := 0
	d2.OnCancel = func() { own++ }
	d2.AddCancelButton("Close", nil)
	r.ShowDialog(d2)
	r.Layout()
	press(r, window.KeyEscape, 0)
	if own != 1 || !showing(r, d2) {
		t.Errorf("own OnCancel: %d calls, showing %v", own, showing(r, d2))
	}
}

// AddButton and AddCancelButton on the zero Dialog return a button and
// do not panic (review N5).
func TestDialogAddButtonZero(t *testing.T) {
	var d Dialog
	if b := d.AddButton("OK", ButtonPrimary, nil); b == nil || d.Default != nil {
		t.Errorf("AddButton: %v, Default %v", b, d.Default)
	}
	if b := d.AddCancelButton("", nil); b == nil || d.OnCancel != nil {
		t.Errorf("AddCancelButton: %v, OnCancel set %v", b, d.OnCancel != nil)
	}
}

// closeHost is an offscreen host with a Close method.
type closeHost struct {
	*testHost
	closes int
}

func (h *closeHost) Close() { h.closes++ }

// Root.Close asks OnClose and closes the host when it allows (issue #96).
func TestRootClose(t *testing.T) {
	h := &closeHost{testHost: newTestHost(100, 100)}
	r := NewRoot(h, testTheme(t, Light))
	if r.Window() != nil {
		t.Error("Window of an offscreen host is not nil")
	}
	allow := false
	asked := 0
	r.OnClose = func() bool { asked++; return allow }
	r.Close()
	if asked != 1 || h.closes != 0 {
		t.Fatalf("OnClose false: asked %d, closes %d", asked, h.closes)
	}
	allow = true
	r.Close()
	if asked != 2 || h.closes != 1 {
		t.Fatalf("OnClose true: asked %d, closes %d", asked, h.closes)
	}
	r.OnClose = nil
	r.Close()
	if h.closes != 2 {
		t.Fatalf("nil OnClose: closes %d", h.closes)
	}

	// A host without Close: nothing to close, and no panic.
	r2, _ := newTestRoot(t, 100, 100, nil)
	r2.Close()
}

// SetFollowSystem(true) applies the desktop's appearance at once, with
// no Frame in between (issue #101); SetFollowSystem(false) keeps the
// theme.
func TestSetFollowSystem(t *testing.T) {
	r, _ := newTestRoot(t, 200, 100, NewLabel("x"))
	desk := gfx.RGB(200, 40, 120)
	r.Handle(window.AppearanceEvent{Scheme: window.PreferDark, Accent: desk, HasAccent: true})
	if r.Theme().Scheme != Dark {
		t.Fatal("not following at first")
	}
	r.SetFollowSystem(false)
	if r.FollowSystem || r.Theme().Scheme != Dark || r.Theme().Accent != desk {
		t.Fatalf("turning it off changed the theme: %v %v", r.Theme().Scheme, r.Theme().Accent)
	}
	r.SetTheme(testTheme(t, Light))
	r.Handle(window.AppearanceEvent{Scheme: window.PreferDark})
	if r.Theme().Scheme != Light {
		t.Fatal("followed while off")
	}
	changes := 0
	r.OnThemeChange = func(*Theme) { changes++ }
	r.SetFollowSystem(true)
	if !r.FollowSystem || r.Theme().Scheme != Dark || changes != 1 {
		t.Fatalf("SetFollowSystem(true): scheme %v, %d changes", r.Theme().Scheme, changes)
	}
	r.Frame()
	r.SetFollowSystem(true) // already on: nothing to do
	if changes != 1 {
		t.Errorf("applied again: %d changes", changes)
	}
}

// SetFollowSystem(true) applies the desktop's look even when
// FollowSystem is already on and the app called SetTheme meanwhile
// (review B1 on issue #101).
func TestSetFollowSystemAgain(t *testing.T) {
	r, _ := newTestRoot(t, 200, 100, NewLabel("x"))
	r.Handle(window.AppearanceEvent{Scheme: window.PreferDark})
	r.SetTheme(testTheme(t, Light))
	if !r.FollowSystem || r.Theme().Scheme != Light {
		t.Fatalf("setup: FollowSystem %v, scheme %v", r.FollowSystem, r.Theme().Scheme)
	}
	r.SetFollowSystem(true)
	if r.Theme().Scheme != Dark {
		t.Fatalf("SetFollowSystem(true) while on: scheme %v, want Dark", r.Theme().Scheme)
	}
}

func TestMustTheme(t *testing.T) {
	th := testTheme(t, Dark)
	if got := mustTheme(th, nil); got != th {
		t.Error("mustTheme did not return the theme")
	}
	want := errors.New("text: no fonts installed")
	func() {
		defer func() {
			if p := recover(); p != want {
				t.Errorf("panic %v, want %v", p, want)
			}
		}()
		mustTheme(nil, want)
	}()
	if testing.Short() {
		return // MustTheme scans the machine's fonts
	}
	_, err := NewTheme(Dark)
	func() {
		defer func() {
			if p := recover(); (p != nil) != (err != nil) {
				t.Errorf("MustTheme panic %v, NewTheme error %v", p, err)
			}
		}()
		if th := MustTheme(Dark); th == nil || th.Scheme != Dark {
			t.Errorf("MustTheme(Dark) = %v", th)
		}
	}()
}

// RunApp's roots set FollowSystem from NoFollowSystem and the content from
// build, which gets the Root (issue #100).
func TestNewAppRoot(t *testing.T) {
	for _, keep := range []bool{false, true} {
		lbl := NewLabel("x")
		var got *Root
		a := appWinTestApp(t, testTheme(t, Dark), keep)
		r, err := a.OpenWindow(window.Options{}, func(r *Root) Widget {
			got = r
			return lbl
		})
		if err != nil {
			t.Fatal(err)
		}
		if got != r || r.Content() != lbl {
			t.Errorf("keep %v: build got %p, root %p, content %v", keep, got, r, r.Content())
		}
		if r.FollowSystem == keep {
			t.Errorf("keep %v: FollowSystem %v", keep, r.FollowSystem)
		}
		r.Handle(window.AppearanceEvent{Scheme: window.PreferLight})
		if want := map[bool]Scheme{false: Light, true: Dark}[keep]; r.Theme().Scheme != want {
			t.Errorf("keep %v: scheme %v after the desktop's Light", keep, r.Theme().Scheme)
		}
	}
}

// RunApp returns the window system's error, or ctx's, without calling
// build.
func TestRunAppErrors(t *testing.T) {
	if err := RunApp(context.Background(), nil, nil); !errors.Is(err, errNilBuild) {
		t.Errorf("nil build: %v", err)
	}
	build := func(*Root) Widget { t.Error("build called"); return nil }
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := RunApp(ctx, nil, build); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
	if runtime.GOOS != "linux" || os.Getenv(testutil.E2EEnv) != "" {
		return // only Linux test runs are cut off from the display
	}
	if err := RunApp(context.Background(), nil, build); err == nil {
		t.Error("no display: nil error")
	}
}

// Alert and Confirm are built on AddButton and AddCancelButton (#121):
// their buttons close the dialog before the callback runs, the confirm
// button is the Default and Escape cancels, and each callback runs once.
func TestAlertConfirmButtons(t *testing.T) {
	r, _ := newTestRoot(t, 600, 400, NewLabel(""))
	var calls []string
	d := r.Alert("T", "msg", func() { calls = append(calls, "ok") })
	if d.Default == nil || d.Default.Text() != "OK" {
		t.Fatalf("Alert Default %v", d.Default)
	}
	press(r, window.KeyEscape, 0)
	if showing(r, d) || len(calls) != 1 {
		t.Fatalf("Alert Escape: showing %v, calls %v", showing(r, d), calls)
	}

	var results []bool
	var stillShowing []bool
	var c *Dialog
	c = r.Confirm("T", "msg", "Yes", "No", func(v bool) {
		results = append(results, v)
		stillShowing = append(stillShowing, showing(r, c))
	})
	if c.Default == nil || c.Default.Text() != "Yes" {
		t.Fatalf("Confirm Default %v", c.Default)
	}
	c.Default.Click()
	c = r.Confirm("T", "msg", "", "", func(v bool) {
		results = append(results, v)
		stillShowing = append(stillShowing, showing(r, c))
	})
	press(r, window.KeyEscape, 0)
	c = r.Confirm("T", "msg", "", "", func(v bool) {
		results = append(results, v)
		stillShowing = append(stillShowing, showing(r, c))
	})
	var cancel *Button
	for _, w := range c.row.Children() {
		if b, ok := w.(*Button); ok && b.Text() == "Cancel" {
			cancel = b
		}
	}
	if cancel == nil {
		t.Fatal("Confirm has no Cancel button")
	}
	cancel.Click()
	if fmt.Sprint(results) != "[true false false]" || fmt.Sprint(stillShowing) != "[false false false]" {
		t.Errorf("Confirm results %v, showing during callback %v", results, stillShowing)
	}
	if len(r.Layers()) != 0 {
		t.Errorf("%d layers left", len(r.Layers()))
	}
}

// TestStartTheme: an app's own Theme is used as it is, and the fonts of an
// app without one load while it does something else.
func TestStartTheme(t *testing.T) {
	own := &Theme{}
	if th, err := startTheme(&AppOptions{Theme: own})(); th != own || err != nil {
		t.Errorf("own theme: %p, %v", th, err)
	}
	th, err := startTheme(&AppOptions{Scheme: Dark})()
	want, wantErr := NewTheme(Dark)
	if (err == nil) != (wantErr == nil) || err == nil && (th.Scheme != Dark || len(th.regular) != len(want.regular)) {
		t.Errorf("theme %v, %v; NewTheme: %v, %v", th, err, want, wantErr)
	}
}
