package updateprompt

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/app/update"
	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
	"git.radon.win/radon/radgo/radui/window"
)

// promptRelease returns a release to offer, without any network.
func promptRelease() *update.Release {
	return &update.Release{Manifest: update.Manifest{Version: "1.4.0", Notes: "Faster start.\nFixes a crash."}}
}

// promptInstall is a stand-in for Release.Install that reports what
// the test sends on progress and returns what it sends on result.
type promptInstall struct {
	progress chan [2]int64
	result   chan error
	calls    atomic.Int32
}

func newPromptInstall() *promptInstall {
	return &promptInstall{progress: make(chan [2]int64), result: make(chan error)}
}

func (p *promptInstall) install(ctx context.Context, progress func(done, total int64)) error {
	for {
		select {
		case pr := <-p.progress:
			progress(pr[0], pr[1])
		case err := <-p.result:
			return err
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// promptSetup makes a harness with a flow over a stub install, with
// its banner in the layout when banner is true.
func promptSetup(t *testing.T, banner bool, opt *Options) (*widgettest.Harness, *Flow, *promptInstall, *[]State) {
	t.Helper()
	inst := newPromptInstall()
	var states []State
	if opt == nil {
		opt = &Options{}
	}
	opt.Install = func(ctx context.Context, progress func(done, total int64)) error {
		inst.calls.Add(1)
		return inst.install(ctx, progress)
	}
	opt.OnState = func(s State) { states = append(states, s) }
	content := widget.Column()
	h := widgettest.New(t, content, nil)
	f := New(h.Root(), promptRelease(), opt)
	content.Add(widget.NewLabel("content"))
	if banner {
		content.Add(f.Banner())
	}
	h.Frame()
	return h, f, inst, &states
}

// promptWait runs frames until the flow reaches s.
func promptWait(t *testing.T, h *widgettest.Harness, f *Flow, s State) {
	t.Helper()
	for i := 0; i < 2000 && f.State() != s; i++ {
		h.Frame()
		if f.State() != s {
			time.Sleep(time.Millisecond) // let the install goroutine run
		}
	}
	if f.State() != s {
		t.Fatalf("state %v, want %v", f.State(), s)
	}
}

// promptDialogShowing reports whether a dialog is the top layer.
func promptDialogShowing(h *widgettest.Harness) bool {
	ls := h.Root().Layers()
	if len(ls) == 0 {
		return false
	}
	_, ok := ls[len(ls)-1].Widget.(*widget.Dialog)
	return ok
}

func TestPromptDialogInstallRestart(t *testing.T) {
	restarts := 0
	h, f, inst, states := promptSetup(t, false, &Options{Restart: func() error { restarts++; return errors.New("exec failed") }})
	f.ShowDialog()
	h.Frame()
	if !h.Find(a11y.RoleLabel, "Version 1.4.0 is available.").Exists() {
		t.Fatal("offer text not shown")
	}
	if !h.Find(a11y.RoleLabel, "Faster start.\nFixes a crash.").Exists() {
		t.Error("release notes not shown")
	}
	if !promptDialogShowing(h) {
		t.Fatal("no dialog showing")
	}
	h.Press(window.KeyEnter, 0) // Install is the default button
	if f.State() != Downloading {
		t.Fatalf("after Enter: %v, want downloading", f.State())
	}
	if !h.Find(a11y.RoleButton, "Cancel").Exists() {
		t.Fatal("no Cancel button while downloading")
	}
	inst.progress <- [2]int64{42, 100}
	promptWaitText(t, h, f, "Downloading version 1.4.0… 42%")
	if got := f.Banner().Text(); got != "Downloading version 1.4.0… 42%" {
		t.Errorf("banner text %q", got)
	}
	inst.result <- nil
	promptWait(t, h, f, Ready)
	h.Find(a11y.RoleButton, "Restart now").Click()
	if restarts != 1 || f.State() != Failed || !strings.Contains(f.Message(), "exec failed") {
		t.Fatalf("restart: %d calls, %v, %q", restarts, f.State(), f.Message())
	}
	// Retry after a failed Restart restarts again; the update is
	// installed already, so it does not download again.
	h.Find(a11y.RoleButton, "Retry").Click()
	if restarts != 2 || inst.calls.Load() != 1 || f.State() != Failed {
		t.Fatalf("retry: %d restarts, %d installs, %v", restarts, inst.calls.Load(), f.State())
	}
	h.Find(a11y.RoleButton, "Close").Click()
	if f.State() != Dismissed || promptDialogShowing(h) || !f.Banner().Hidden() {
		t.Fatalf("after Close: %v, dialog %v, banner hidden %v", f.State(), promptDialogShowing(h), f.Banner().Hidden())
	}
	want := []State{Downloading, Ready, Failed, Failed, Dismissed}
	if fmt.Sprint(*states) != fmt.Sprint(want) {
		t.Errorf("states %v, want %v", *states, want)
	}
}

func promptWaitText(t *testing.T, h *widgettest.Harness, f *Flow, s string) {
	t.Helper()
	for i := 0; i < 2000 && f.Message() != s; i++ {
		h.Frame()
		if f.Message() != s {
			time.Sleep(time.Millisecond)
		}
	}
	if f.Message() != s {
		t.Fatalf("message %q, want %q", f.Message(), s)
	}
}

func TestPromptSkipAndLater(t *testing.T) {
	var skipped string
	later := 0
	h, f, _, _ := promptSetup(t, false, &Options{OnSkip: func(v string) { skipped = v }, OnLater: func() { later++ }})
	f.ShowDialog()
	h.Frame()
	h.Find(a11y.RoleButton, "Skip this version").Click()
	if skipped != "1.4.0" || f.State() != Dismissed || promptDialogShowing(h) {
		t.Fatalf("skip: %q %v dialog %v", skipped, f.State(), promptDialogShowing(h))
	}
	f.ShowDialog() // does nothing once dismissed
	if promptDialogShowing(h) {
		t.Error("ShowDialog after Dismissed showed a dialog")
	}

	h, f, _, _ = promptSetup(t, false, &Options{OnLater: func() { later++ }})
	f.ShowDialog()
	h.Frame()
	h.Press(window.KeyEscape, 0)
	if later != 1 || f.State() != Dismissed || promptDialogShowing(h) {
		t.Fatalf("escape: later %d, %v, dialog %v", later, f.State(), promptDialogShowing(h))
	}
}

func TestPromptBannerFlow(t *testing.T) {
	h, f, inst, _ := promptSetup(t, true, nil)
	b := f.Banner()
	if b.Hidden() || b.Text() != "Version 1.4.0 is available." {
		t.Fatalf("banner %v %q", b.Hidden(), b.Text())
	}
	h.Find(a11y.RoleButton, "Install").Click()
	if f.State() != Downloading || promptDialogShowing(h) {
		t.Fatalf("banner install: %v, dialog %v", f.State(), promptDialogShowing(h))
	}
	// Cancel goes back to the offer.
	h.Find(a11y.RoleButton, "Cancel").Click()
	promptWait(t, h, f, Available)
	// A failure offers Retry, which installs again.
	h.Find(a11y.RoleButton, "Install").Click()
	inst.result <- errors.New("connection reset")
	promptWait(t, h, f, Failed)
	if b.Kind() != widget.BannerError || !strings.Contains(b.Text(), "connection reset") {
		t.Errorf("failed banner: %v %q", b.Kind(), b.Text())
	}
	h.Find(a11y.RoleButton, "Retry").Click()
	if f.State() != Downloading || f.Err() != nil {
		t.Fatalf("retry: %v err %v", f.State(), f.Err())
	}
	inst.result <- nil
	promptWait(t, h, f, Ready)
	if n := inst.calls.Load(); n != 3 {
		t.Errorf("%d installs, want 3", n)
	}
	if !h.Find(a11y.RoleButton, "Restart now").Exists() {
		t.Error("no Restart now in the ready banner")
	}
	b.Close() // the close button: Later
	if f.State() != Dismissed || !b.Hidden() {
		t.Fatalf("close: %v hidden %v", f.State(), b.Hidden())
	}
}

func TestPromptManagedAndLaterWhileDownloading(t *testing.T) {
	h, f, inst, _ := promptSetup(t, false, nil)
	f.ShowDialog()
	f.Install()
	inst.result <- fmt.Errorf("install: %w", update.ErrManaged)
	promptWait(t, h, f, Failed)
	if f.Message() != english.Managed || len(h.FindAll(a11y.RoleButton, "Retry")) > 0 {
		t.Errorf("managed: %q, retry shown %v", f.Message(), len(h.FindAll(a11y.RoleButton, "Retry")) > 0)
	}
	if !errors.Is(f.Err(), update.ErrManaged) {
		t.Errorf("Err %v", f.Err())
	}

	h, f, _, _ = promptSetup(t, true, nil)
	f.Install()
	f.Later()
	if f.State() != Dismissed {
		t.Fatalf("later while downloading: %v", f.State())
	}
	// The cancelled install returning must not bring the flow back.
	for i := 0; i < 50; i++ {
		h.Frame()
	}
	if f.State() != Dismissed || !f.Banner().Hidden() {
		t.Fatalf("after the install returned: %v hidden %v", f.State(), f.Banner().Hidden())
	}
}

func TestPromptStrings(t *testing.T) {
	h, f, _, _ := promptSetup(t, true, &Options{Strings: Strings{Available: "Versión %s disponible.", Install: "Instalar"}})
	if f.Message() != "Versión 1.4.0 disponible." || !h.Find(a11y.RoleButton, "Instalar").Exists() {
		t.Errorf("strings: %q", f.Message())
	}
	if !h.Find(a11y.RoleButton, "Skip this version").Exists() {
		t.Error("empty field did not fall back to English")
	}
	if Dismissed.String() != "dismissed" || State(9).String() != "State(9)" {
		t.Error("State.String")
	}
}

// Escape in the download's dialog is Cancel: the flow goes back to the
// offer once the install returns, and is not dismissed.
func TestPromptEscapeWhileDownloading(t *testing.T) {
	later := 0
	h, f, _, _ := promptSetup(t, false, &Options{OnLater: func() { later++ }})
	f.ShowDialog()
	f.Install()
	h.Frame()
	if !h.Find(a11y.RoleButton, "Cancel").Exists() {
		t.Fatal("no download dialog")
	}
	h.Press(window.KeyEscape, 0)
	promptWait(t, h, f, Available)
	if later != 0 || !promptDialogShowing(h) || !h.Find(a11y.RoleButton, "Install").Exists() {
		t.Fatalf("after Escape: OnLater %d, dialog %v", later, promptDialogShowing(h))
	}
}
