package proc

import (
	"bufio"
	"context"
	"fmt"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/internal/winshell"
	"git.radon.win/radon/radgo/radlib/sys/win32"
)

func procSetsid(*exec.Cmd) {}

func init() { procHelperModes["windows"] = procWindows }

// procWindows makes two windows that are visible, off screen, one of them
// of a console's class, and prints the class of each that is told to close.
// None closes.
func procWindows() {
	runtime.LockOSThread()
	inst := win32.GetModuleHandle()
	for _, class := range []string{"ConsoleWindowClass", "proc-helper"} {
		wc := win32.WndClassEx{Instance: inst, ClassName: win32.UTF16Ptr(class),
			WndProc: win32.NewWndProc(func(h win32.HWND, msg uint32, wp, lp uintptr) uintptr {
				if msg == win32.WM_CLOSE {
					fmt.Println("close", class)
					return 0
				}
				return win32.DefWindowProc(h, msg, wp, lp)
			})}
		if _, err := win32.RegisterClassEx(&wc); err != nil {
			panic(err)
		}
		if _, err := win32.CreateWindowEx(win32.WS_EX_TOOLWINDOW|win32.WS_EX_NOACTIVATE, class, class,
			win32.WS_POPUP|win32.WS_VISIBLE, -32000, -32000, 10, 10, 0, 0, inst, 0); err != nil {
			panic(err)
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

// End leaves a console's window alone, because closing it ends everything
// in the console. EndTree closes it.
func TestProcEndConsoleWindow(t *testing.T) {
	for _, c := range []struct {
		name string
		end  func(context.Context, Process) error
		want []string
	}{
		{"End", func(ctx context.Context, p Process) error { return End(ctx, p, time.Second) },
			[]string{"close proc-helper"}},
		{"EndTree", func(ctx context.Context, p Process) error { return EndTree(ctx, p.PID, time.Second) },
			[]string{"close ConsoleWindowClass", "close proc-helper"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			cmd := procHelperCmd("windows")
			out, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
			lines := bufio.NewScanner(out)
			if !lines.Scan() || lines.Text() != "ready" {
				t.Fatalf("helper said %q", lines.Text())
			}
			p, err := Find(cmd.Process.Pid)
			if err != nil {
				t.Fatal(err)
			}
			if err := c.end(procContext(t), p); err != nil {
				t.Fatal(err)
			}
			var told []string
			for lines.Scan() { // it has ended
				told = append(told, strings.TrimSpace(lines.Text()))
			}
			slices.Sort(told)
			if !slices.Equal(told, c.want) {
				t.Errorf("told %q, want %q", told, c.want)
			}
		})
	}
}

// What a program in a console of its own started goes on when End ends the
// program, although Windows names the program as the owner of the console's
// window.
func TestProcEndKeepsConsole(t *testing.T) {
	const createNewConsole = 0x00000010
	cmd := procHelperCmd("tree:1:sleep")
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNewConsole}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	kid, err := Find(procReadPIDs(t, out)[0])
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { End(context.Background(), kid, 0) })
	p, err := Find(cmd.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	for until := time.Now().Add(3 * time.Second); !ownsConsoleWindow(p.PID); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(until) {
			t.Skip("no visible console window here (Windows Terminal is the default, or no desktop)")
		}
	}
	if err := End(procContext(t), p, time.Second); err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond) // a closed console would take it along
	if now, err := Find(kid.PID); err != nil || !sameStart(now, kid) {
		t.Errorf("the child ended too: %v", err)
	}
}

// ownsConsoleWindow reports whether Windows names pid as the owner of a
// visible console window.
func ownsConsoleWindow(pid int) bool {
	class := win32.UTF16Ptr("ConsoleWindowClass")
	find := user32.Proc("FindWindowExW")
	for w := uintptr(0); ; {
		if w, _, _ = find.Call(0, w, uintptr(unsafe.Pointer(class)), 0); w == 0 {
			return false
		}
		var owner uint32
		procGetWindowThreadProcessId.Call(w, uintptr(unsafe.Pointer(&owner)))
		visible, _, _ := procIsWindowVisible.Call(w)
		if int(owner) == pid && visible != 0 && winshell.IsConsole(win32.HWND(w)) {
			return true
		}
	}
}
