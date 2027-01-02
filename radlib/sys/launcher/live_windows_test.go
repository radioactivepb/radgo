//go:build windows

package launcher

// The live test on Windows: a window of the test's own, shown minimized
// without being activated, gets a count, a progress bar and a short
// flash on its task bar button. Windows has no call that reads them
// back, so the test checks that the button exists (TaskbarButtonCreated),
// that the setters succeed and that the window never takes the focus,
// and logs what UI Automation says about the button. Run it with
// RADLIB_LAUNCHER_LIVE=1 and, if you like, watch the task bar.

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"os"
	"os/exec"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf16"

	"git.radon.win/radon/radgo/radlib/internal/winshell"
	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// liveButton logs the task bar's UI Automation elements named after the
// window.
func liveButton(t *testing.T, title string) {
	const script = `$ErrorActionPreference='Stop'; $ProgressPreference='SilentlyContinue'
try { [Console]::OutputEncoding = New-Object System.Text.UTF8Encoding $false } catch {}
Add-Type -AssemblyName UIAutomationClient, UIAutomationTypes
$a = [System.Windows.Automation.AutomationElement]
$cond = New-Object System.Windows.Automation.PropertyCondition($a::ClassNameProperty, 'Shell_TrayWnd')
$tray = $a::RootElement.FindFirst([System.Windows.Automation.TreeScope]::Children, $cond)
foreach ($e in $tray.FindAll([System.Windows.Automation.TreeScope]::Descendants, [System.Windows.Automation.Condition]::TrueCondition)) {
  $c = $e.Current
  if ($c.Name -like ('*' + $env:RADLIB_LIVE_TITLE + '*')) {
    'name="' + $c.Name + '" help="' + $c.HelpText + '" status="' + $c.ItemStatus + '" class=' + $c.ClassName
  }
}`
	var b []byte
	for _, u := range utf16.Encode([]rune(script)) {
		b = binary.LittleEndian.AppendUint16(b, u)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive",
		"-EncodedCommand", base64.StdEncoding.EncodeToString(b))
	cmd.Env = append(os.Environ(), "RADLIB_LIVE_TITLE="+title)
	out, err := cmd.Output()
	if err != nil {
		t.Logf("UI Automation: %v", err)
		return
	}
	t.Logf("task bar button (UI Automation): %s", out)
}

func TestLiveLauncherWindows(t *testing.T) {
	if os.Getenv("RADLIB_LAUNCHER_LIVE") != "1" {
		t.Skip("set RADLIB_LAUNCHER_LIVE=1 to show a task bar button")
	}
	created, err := win32.RegisterWindowMessage("TaskbarButtonCreated")
	if err != nil {
		t.Fatal(err)
	}
	var button atomic.Bool
	w, err := winshell.Start(0, func(msg uint32, _, _ uintptr) (uintptr, bool) {
		if msg == created {
			button.Store(true)
		}
		return 0, false
	})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close(nil)
	hwnd := w.HWND()
	var rnd [4]byte
	rand.Read(rnd[:])
	title := "radlib launcher live " + hex.EncodeToString(rnd[:])
	// Nothing else may happen to the window: the focus stays where it is.
	focus := func(when string) {
		if win32.GetForegroundWindow() == hwnd {
			t.Errorf("%s: the test window is in the foreground", when)
		}
	}
	if err := w.Call(context.Background(), func() error {
		err := win32.SetWindowText(hwnd, title)
		// A process's first ShowWindow can take the state its starter
		// asked for instead, so ask twice.
		win32.ShowWindow(hwnd, win32.SW_SHOWMINNOACTIVE)
		win32.ShowWindow(hwnd, win32.SW_SHOWMINNOACTIVE)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(10 * time.Second); !button.Load(); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			t.Skip("Explorer made no task bar button (no desktop session?)")
		}
	}
	focus("after showing")

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	e, err := New(ctx, &Options{Window: uintptr(hwnd)})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer e.Close()
	set := func(what string, wait time.Duration, err error) {
		if err != nil {
			t.Errorf("%s: %v", what, err)
		} else {
			t.Logf("%s: ok", what)
		}
		time.Sleep(wait)
	}
	set("SetCount(3)", time.Second, e.SetCount(3))
	set("SetProgress(0)", 200*time.Millisecond, e.SetProgress(0))
	set("SetProgress(0.4)", time.Second, e.SetProgress(0.4))
	liveButton(t, title)
	set("SetProgress(1)", 500*time.Millisecond, e.SetProgress(1))
	set("SetCount(150), shown as 99+", time.Second, e.SetCount(150))
	liveButton(t, title)
	set("SetUrgent(true)", time.Second, e.SetUrgent(true))
	focus("while flashing")
	set("SetUrgent(false)", 200*time.Millisecond, e.SetUrgent(false))

	// A window hidden and shown again gets a new button from Explorer,
	// and the Entry sends the count and the progress to it.
	redrawn := make(chan error, 10)
	tb := e.be.(*taskbar)
	tb.do(func() error {
		tb.redrawn = func(err error) { redrawn <- err }
		return nil
	})
	for _, show := range []int32{0, win32.SW_SHOWMINNOACTIVE} { // 0: SW_HIDE
		if err := w.Call(ctx, func() error { win32.ShowWindow(hwnd, show); return nil }); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Second)
	}
	select {
	case err := <-redrawn:
		set("sent to the new button", time.Second, err)
	case <-time.After(10 * time.Second):
		t.Error("shown again: nothing was sent to the new button")
	}
	liveButton(t, title)
	set("SetProgress(-1)", 200*time.Millisecond, e.SetProgress(-1))
	set("SetCount(0)", 200*time.Millisecond, e.SetCount(0))
	set("SetCount(5) before Close", 500*time.Millisecond, e.SetCount(5))
	set("Close", 500*time.Millisecond, e.Close())
	if err := e.SetCount(1); err != ErrClosed {
		t.Errorf("SetCount after Close = %v", err)
	}
	focus("at the end")
}
