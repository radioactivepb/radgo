package appctl_test

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/appctl"
	"git.radon.win/radon/radgo/radlib/sys/proc"
	"git.radon.win/radon/radgo/radlib/sys/win32"
)

const (
	wmQueryEndSession = 0x0011
	wmEndSession      = 0x0016
)

// helper is the program that is asked: it makes the windows mode names,
// prints what they are told and ends itself after a minute.
//
//	quits    a hidden window; ends when told the session ends
//	visible  a window that is visible, off screen; ends when closed
//	no       two hidden windows, one of which refuses
//	hang     two hidden windows, one of which does not answer
//	none     no window
func helper(mode string) {
	time.AfterFunc(time.Minute, func() { os.Exit(2) })
	runtime.LockOSThread()
	inst := win32.GetModuleHandle()
	var first win32.HWND
	proc := func(h win32.HWND, msg uint32, wp, lp uintptr) uintptr {
		switch msg {
		case wmQueryEndSession:
			if h != first && mode == "no" {
				return 0
			}
			if h != first && mode == "hang" {
				time.Sleep(time.Hour)
			}
		case wmEndSession:
			fmt.Println("end", wp, lp)
			if wp == 1 && mode == "quits" {
				os.Exit(0)
			}
			return 0
		case win32.WM_CLOSE:
			fmt.Println("close")
			os.Exit(0)
		}
		return win32.DefWindowProc(h, msg, wp, lp)
	}
	wc := win32.WndClassEx{WndProc: win32.NewWndProc(proc), Instance: inst, ClassName: win32.UTF16Ptr("appctl-helper")}
	if _, err := win32.RegisterClassEx(&wc); err != nil {
		panic(err)
	}
	windows := map[string]int{"quits": 1, "visible": 1, "no": 2, "hang": 2}[mode]
	for i := range windows {
		style, x := uint32(win32.WS_POPUP), int32(0)
		if mode == "visible" {
			style, x = win32.WS_POPUP|win32.WS_VISIBLE, -32000
		}
		h, err := win32.CreateWindowEx(win32.WS_EX_TOOLWINDOW|win32.WS_EX_NOACTIVATE, "appctl-helper", "appctl helper",
			style, x, x, 10, 10, 0, 0, inst, 0)
		if err != nil {
			panic(err)
		}
		if i == 0 {
			first = h
		}
	}
	fmt.Println("ready")
	var m win32.Msg
	for {
		if ok, err := win32.GetMessage(&m, 0, 0, 0); !ok || err != nil {
			return
		}
		win32.DispatchMessage(&m)
	}
}

type asked struct {
	pid   int
	lines chan string
}

func startHelper(t *testing.T, mode string) asked {
	t.Helper()
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), "APPCTL_HELPER="+mode)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	a := asked{cmd.Process.Pid, make(chan string, 16)}
	go func() {
		buf := make([]byte, 256)
		var line string
		for {
			n, err := out.Read(buf)
			line += string(buf[:n])
			for {
				before, after, ok := strings.Cut(line, "\n")
				if !ok {
					break
				}
				a.lines <- strings.TrimSpace(before)
				line = after
			}
			if err != nil {
				close(a.lines)
				return
			}
		}
	}()
	if got := a.next(t); got != "ready" {
		t.Fatalf("helper said %q", got)
	}
	return a
}

func (a asked) next(t *testing.T) string {
	t.Helper()
	select {
	case l, ok := <-a.lines:
		if !ok {
			return "(ended)"
		}
		return l
	case <-time.After(10 * time.Second):
		t.Fatal("the helper is silent")
		return ""
	}
}

func TestAskQuitWindows(t *testing.T) {
	t.Run("hidden window", func(t *testing.T) {
		a := startHelper(t, "quits")
		if err := appctl.AskQuit(context.Background(), of(t, a.pid)); err != nil {
			t.Fatal(err)
		}
		if got := []string{a.next(t), a.next(t)}; !slices.Equal(got, []string{"end 1 1", "(ended)"}) {
			t.Errorf("helper: %q", got)
		}
	})
	t.Run("visible window", func(t *testing.T) {
		a := startHelper(t, "visible")
		if err := appctl.AskQuit(context.Background(), of(t, a.pid)); err != nil {
			t.Fatal(err)
		}
		if got := []string{a.next(t), a.next(t), a.next(t)}; !slices.Equal(got, []string{"end 1 1", "close", "(ended)"}) {
			t.Errorf("helper: %q", got)
		}
	})
	t.Run("refused", func(t *testing.T) {
		a := startHelper(t, "no")
		if err := appctl.AskQuit(context.Background(), of(t, a.pid)); !errors.Is(err, appctl.ErrRefused) {
			t.Fatal(err)
		}
		// Both windows are told the session goes on.
		if got := []string{a.next(t), a.next(t)}; !slices.Equal(got, []string{"end 0 1", "end 0 1"}) {
			t.Errorf("helper: %q", got)
		}
		if _, err := proc.Find(a.pid); err != nil {
			t.Error(err)
		}
	})
	t.Run("hung window", func(t *testing.T) {
		a := startHelper(t, "hang")
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		start := time.Now()
		err := appctl.AskQuit(ctx, of(t, a.pid))
		if !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, fs.ErrPermission) {
			t.Error(err)
		}
		if d := time.Since(start); d > 4*time.Second {
			t.Errorf("took %v", d)
		}
	})
	t.Run("no window", func(t *testing.T) {
		a := startHelper(t, "none")
		if err := appctl.AskQuit(context.Background(), of(t, a.pid)); !errors.Is(err, appctl.ErrNoApp) {
			t.Error(err)
		}
	})
}

// TestLiveApp asks the program named by APPCTL_PID to quit and reports
// what AskQuit said.
func TestLiveApp(t *testing.T) {
	pid, err := strconv.Atoi(os.Getenv("APPCTL_PID"))
	if err != nil {
		t.Skip("set APPCTL_PID")
	}
	t.Log("AskQuit:", appctl.AskQuit(context.Background(), of(t, pid)))
}
