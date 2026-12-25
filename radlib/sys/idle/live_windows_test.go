package idle

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/internal/winshell"
)

// The live tests compare the package with their own call of
// GetLastInputInfo, one through PowerShell, and the input desktop on a
// real Windows. They need nobody to keep away from it:
//
//	RADLIB_IDLE_LIVE=1 go test ./radlib/sys/idle -run TestLive -v
func liveGate(t *testing.T) {
	t.Helper()
	if os.Getenv("RADLIB_IDLE_LIVE") != "1" {
		t.Skip("set RADLIB_IDLE_LIVE=1")
	}
}

var (
	liveUser32   = syscall.NewLazyDLL("user32.dll")
	liveKernel32 = syscall.NewLazyDLL("kernel32.dll")
)

// serviceSession reports whether the test runs in session 0, which has
// no user input and no desktop of the user's.
func serviceSession(t *testing.T) bool {
	t.Helper()
	var id uint32
	r, _, _ := liveKernel32.NewProc("ProcessIdToSessionId").Call(uintptr(os.Getpid()), uintptr(unsafe.Pointer(&id)))
	t.Logf("Windows session %d", id)
	return r != 0 && id == 0
}

// systemIdle asks GetLastInputInfo itself, with the 64-bit tick count.
func systemIdle(t *testing.T) (time.Duration, bool) {
	t.Helper()
	var info struct{ size, tick uint32 }
	info.size = uint32(unsafe.Sizeof(info))
	if r, _, err := liveUser32.NewProc("GetLastInputInfo").Call(uintptr(unsafe.Pointer(&info))); r == 0 {
		t.Logf("skipped: GetLastInputInfo: %v", err)
		return 0, false
	}
	now, _, _ := liveKernel32.NewProc("GetTickCount64").Call()
	ms := int32(uint32(now) - info.tick)
	return time.Duration(max(ms, 0)) * time.Millisecond, true
}

// psIdle is GetLastInputInfo as a C# class in PowerShell calls it. The
// command has no double quotes ([char]34 makes them): they do not
// survive every command line.
func psIdle(t *testing.T) (time.Duration, bool) {
	t.Helper()
	const script = `$ProgressPreference='SilentlyContinue'; $ErrorActionPreference='Stop'
$q=[string][char]34
$src='using System;using System.Runtime.InteropServices;public static class LiveIdle{[StructLayout(LayoutKind.Sequential)]struct L{public uint cb;public uint tick;}[DllImport(' + $q + 'user32.dll' + $q + ')]static extern bool GetLastInputInfo(ref L l);public static long Ms(){L l=new L();l.cb=8;if(!GetLastInputInfo(ref l))return -1;return Math.Max(0,unchecked((int)((uint)Environment.TickCount-l.tick)));}}'
Add-Type -TypeDefinition $src
[LiveIdle]::Ms()`
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", script).Output()
	if err != nil {
		t.Logf("skipped: PowerShell: %v", err)
		return 0, false
	}
	ms, err := strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64)
	if err != nil || ms < 0 {
		t.Logf("skipped: PowerShell answered %q", out)
		return 0, false
	}
	return time.Duration(ms) * time.Millisecond, true
}

// compareIdle brackets the other reading between two of Time's, and
// tries again when there was input in between.
func compareIdle(t *testing.T, name string, other func(*testing.T) (time.Duration, bool)) {
	t.Helper()
	const slack = time.Second
	ctx := context.Background()
	compared, bad := 0, 0
	for range 5 {
		before, err := Time(ctx)
		if err != nil {
			t.Fatal(err)
		}
		sys, ok := other(t)
		if !ok {
			return
		}
		after, err := Time(ctx)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("Time %v, %s %v, Time %v", before, name, sys, after)
		if after < before {
			continue // input in between
		}
		compared++
		if sys >= before-slack && sys <= after+slack {
			return
		}
		bad++
		time.Sleep(700 * time.Millisecond)
	}
	if bad > 0 {
		t.Errorf("Time never agreed with %s (%d of %d readings)", name, bad, compared)
	} else {
		t.Logf("skipped: %s: there was input during every reading", name)
	}
}

func TestLiveTime(t *testing.T) {
	liveGate(t)
	serviceSession(t)
	compareIdle(t, "GetLastInputInfo", systemIdle)
	compareIdle(t, "PowerShell", psIdle)
}

func TestLiveLocked(t *testing.T) {
	liveGate(t)
	if serviceSession(t) {
		t.Skip("run in the user's session, not as a service or over SSH")
	}
	l, err := Locked(context.Background())
	if errors.Is(err, ErrUnsupported) {
		t.Skip(err)
	}
	if err != nil {
		t.Fatal(err)
	}
	// A locked session's input desktop is Winlogon's, which a program
	// may not open.
	const desktopReadObjects = 0x1
	d, _, e := liveUser32.NewProc("OpenInputDesktop").Call(0, 0, desktopReadObjects)
	if d != 0 {
		liveUser32.NewProc("CloseDesktop").Call(d)
	}
	t.Logf("Locked %v; input desktop opened %v (%v)", l, d != 0, e)
	if l == (d != 0) {
		t.Errorf("Locked %v, but the input desktop opened: %v", l, d != 0)
	}
}

// Someone may be using the machine, so an idle event is only required
// when the system says nobody has for long enough. Lock and unlock
// cannot be made here: only the registration for them is checked.
func TestLiveWatch(t *testing.T) {
	liveGate(t)
	service := serviceSession(t)

	w, err := winshell.Start(0, func(uint32, uintptr, uintptr) (uintptr, bool) { return 0, false })
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close(nil)
	w.Call(context.Background(), func() error {
		r, _, e := procWTSRegisterSessionNotification.Call(uintptr(w.HWND()), notifyForThisSession)
		if r == 0 {
			t.Errorf("WTSRegisterSessionNotification: %v", e)
			return nil
		}
		procWTSUnRegisterSessionNotification.Call(uintptr(w.HWND()))
		return nil
	})

	const threshold = 2 * time.Second
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch, err := Watch(ctx, threshold)
	if err != nil {
		t.Fatal(err)
	}
	var last Event
	got := 0
	for end := time.After(10 * time.Second); ; {
		select {
		case ev := <-ch:
			t.Logf("event: %+v", ev)
			if ev.Idle != (ev.For >= threshold) {
				t.Errorf("Idle %v after %v with threshold %v", ev.Idle, ev.For, threshold)
			}
			last = ev
			got++
			continue
		case <-end:
		}
		break
	}
	if got == 0 {
		t.Fatal("no event, not even the current state")
	}
	if sys, ok := systemIdle(t); ok {
		t.Logf("GetLastInputInfo: idle for %v", sys)
		if !service && sys > threshold+4*time.Second && !last.Idle {
			t.Errorf("idle for %v, but the last event is %+v", sys, last)
		}
	}
	if l, err := Locked(context.Background()); err == nil && l != last.Locked {
		t.Errorf("Locked %v, last event %+v", l, last)
	}
	cancel()
	for range ch {
	}
}
