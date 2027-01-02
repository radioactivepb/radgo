package build

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/app/install"
	"git.radon.win/radon/radgo/radlib/app/pack"
	"git.radon.win/radon/radgo/radlib/internal/privilege"
	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// setupProgram is what TestWindowsSetupRuns installs: it writes its
// version to a file it is given, or runs until it is killed.
const setupProgram = `package main

import (
	"os"
	"time"
)

var version = "?"

func main() {
	if len(os.Args) > 1 {
		os.WriteFile(os.Args[1], []byte(version), 0o600)
		return
	}
	time.Sleep(2 * time.Minute)
}
`

// TestWindowsSetupRuns builds setup programs and runs them, silently, for
// the real user: install, update over the running program, a refused
// downgrade, uninstall. The app has a name of its own and nothing of it
// stays. An elevated test run (GitHub's runners) checks the refusal only.
func TestWindowsSetupRuns(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the go command")
	}
	dir := radgoModule(t)
	writeFile(t, filepath.Join(dir, "cmd/hello/main.go"), setupProgram)
	writeFile(t, filepath.Join(dir, "assets/a.txt"), "a")
	name := fmt.Sprintf("radlib setup test %d", os.Getpid())
	id := fmt.Sprintf("radlib.test.setup%d", os.Getpid())
	setups := map[string]string{}
	for _, v := range []string{"1.0", "1.1"} {
		b, _ := newTest(t, dir, "-Dversion="+v, "setup")
		exe := b.Exe("hello", "./cmd/hello", &ExeOptions{Targets: []Target{Host()}, LDFlags: []string{"-X main.version=" + v}})
		s := b.WindowsInstaller("setup", exe, &pack.App{ID: id, Name: name, Developer: "radgo tests", Summary: "a test"},
			&WindowsInstallerOptions{Files: map[string]string{"data": "assets"}})
		if err := b.Run(context.Background()); err != nil {
			t.Fatal(err)
		}
		setups[v] = s.OutputPaths()[0]
	}
	run := func(want int, exe string, args ...string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, exe, args...)
		cmd.Dir = t.TempDir()
		out, err := cmd.CombinedOutput()
		if cmd.ProcessState == nil {
			t.Fatal(err)
		}
		if got := cmd.ProcessState.ExitCode(); got != want {
			t.Fatalf("%s %q: exit code %d, want %d\n%s", filepath.Base(exe), args, got, want, out)
		}
	}
	if privilege.Elevated() {
		run(5, setups["1.0"], "--silent")
		window(t, 5, setups["1.0"], "Setup", nil)
		t.Skip("the rest needs a test run without administrator rights")
	}

	programs, err := win32.SHGetKnownFolderPath(&win32.FOLDERID_UserProgramFiles, win32.KF_FLAG_DONT_VERIFY)
	if err != nil {
		t.Fatal(err)
	}
	menu, err := win32.SHGetKnownFolderPath(&win32.FOLDERID_Programs, win32.KF_FLAG_DONT_VERIFY)
	if err != nil {
		t.Fatal(err)
	}
	desktop, err := win32.SHGetKnownFolderPath(&win32.FOLDERID_Desktop, win32.KF_FLAG_DONT_VERIFY)
	if err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(programs, name)
	target := filepath.Join(folder, name+".exe")
	menuLnk, deskLnk := filepath.Join(menu, name+".lnk"), filepath.Join(desktop, name+".lnk")
	key := `Software\Microsoft\Windows\CurrentVersion\Uninstall\` + id
	t.Cleanup(func() { // for a test that failed half way
		if inst, err := install.Find(id); err == nil && inst != nil {
			t.Log("cleaning up:", install.Uninstall(context.Background(), id, nil))
		}
	})
	there := func(want bool, paths ...string) {
		t.Helper()
		for _, p := range paths {
			if _, err := os.Lstat(p); (err == nil) != want {
				t.Errorf("%s: there %v, want %v", p, err == nil, want)
			}
		}
	}
	version := func(want string) {
		t.Helper()
		out := filepath.Join(t.TempDir(), "version")
		run(0, target, out)
		if b, _ := os.ReadFile(out); string(b) != want {
			t.Errorf("the installed program is version %q, want %q", b, want)
		}
		if v, err := win32.RegString(win32.HKEY_CURRENT_USER, key, "DisplayVersion"); err != nil || v != want {
			t.Errorf("DisplayVersion %q, %v, want %q", v, err, want)
		}
	}

	run(87, setups["1.0"], "--silent", "--what")
	there(false, folder)
	run(0, setups["1.0"], "--silent", "--desktop")
	there(true, target, filepath.Join(folder, "uninstall.exe"), filepath.Join(folder, "data", "a.txt"), menuLnk, deskLnk)
	version("1.0")

	// The program runs: an update works, an uninstall asks to close it.
	app := exec.Command(target)
	app.Dir = t.TempDir()
	if err := app.Start(); err != nil {
		t.Fatal(err)
	}
	stop := func() { app.Process.Kill(); app.Wait() }
	defer stop()
	run(0, setups["1.1"], "--silent")
	version("1.1")
	there(true, deskLnk) // an update keeps it
	run(1638, setups["1.0"], "--silent")
	version("1.1")
	stop()
	run(0, setups["1.0"], "--silent", "--allow-downgrade")
	version("1.0")

	// The same through the window: update, with the Desktop box cleared
	// and then set, and the warning about an older version.
	state := ""
	installed := func(v string, desk bool) func() bool {
		return func() bool {
			inst, err := install.Find(id)
			if now := fmt.Sprintf("%+v, %v", inst, err); now != state {
				state = now
				t.Log("installed:", now)
			}
			return err == nil && inst != nil && !inst.Partial && inst.Version == v && inst.DesktopShortcut == desk
		}
	}
	window(t, 0, setups["1.1"], name+" Setup", []step{{tdmClickVerification, 0, nil}, {tdmClickButton, 100, installed("1.1", false)}})
	there(false, deskLnk)
	window(t, 1602, setups["1.0"], name+" Setup", nil)
	version("1.1")
	window(t, 0, setups["1.0"], name+" Setup", []step{{tdmClickVerification, 1, nil}, {tdmClickButton, 100, installed("1.0", true)}})
	there(true, deskLnk)
	version("1.0")

	quiet, err := win32.RegString(win32.HKEY_CURRENT_USER, key, "QuietUninstallString")
	if err != nil {
		t.Fatal(err)
	}
	un := filepath.Join(folder, "uninstall.exe")
	args, ok := strings.CutPrefix(quiet, `"`+un+`" `)
	if !ok {
		t.Fatalf("QuietUninstallString %s", quiet)
	}
	app = exec.Command(target)
	app.Dir = t.TempDir()
	if err := app.Start(); err != nil {
		t.Fatal(err)
	}
	run(32, un, strings.Fields(args)...)
	there(true, target, menuLnk)
	stop()

	before := tempUninstallers(t)
	run(0, un, strings.Fields(args)...)
	there(false, folder, menuLnk, deskLnk)
	if _, err := win32.RegString(win32.HKEY_CURRENT_USER, key, "DisplayName"); !errors.Is(err, syscall.ERROR_FILE_NOT_FOUND) {
		t.Errorf("the Installed apps entry stayed: %v", err)
	}
	if inst, err := install.Find(id); inst != nil || err != nil {
		t.Errorf("Find after uninstall: %+v, %v", inst, err)
	}
	// uninstall.exe cannot delete itself. Its copy in Temp is the only
	// thing that stays, and the next setup program of any app removes it.
	copies := tempUninstallers(t)
	for p := range before {
		delete(copies, p)
	}
	if len(copies) != 1 {
		t.Errorf("uninstall.exe left %v in Temp, want one", copies)
	}
	run(0, setups["1.0"], "--silent")
	for p := range copies {
		there(false, p)
	}
	run(0, un, strings.Fields(args)...)
	there(false, folder, menuLnk)
	for p := range tempUninstallers(t) {
		if !before[p] {
			os.Remove(p)
		}
	}
}

func tempUninstallers(t *testing.T) map[string]bool {
	t.Helper()
	ents, err := os.ReadDir(os.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]bool{}
	for _, e := range ents {
		if regexp.MustCompile(`^radlib-uninstall-[0-9a-f]{16}\.exe$`).MatchString(e.Name()) {
			m[filepath.Join(os.TempDir(), e.Name())] = true
		}
	}
	return m
}

const (
	tdmClickButton       = 0x400 + 102
	tdmClickVerification = 0x400 + 113
)

// step is a message to the setup window, and what is true once the setup
// program has done what it asks for.
type step struct {
	msg   uint32
	wp    uintptr
	until func() bool
}

var procFindWindowW = win32.NewDLL("user32.dll").Proc("FindWindowW")

// window runs the setup program exe with its window, sends the steps to
// it as a user's clicks would, and then presses Cancel or Close until it
// ends with the exit code want. A page that does not come, or a message
// box in the way, runs into the time limit; the log then says what was
// on the screen.
func window(t *testing.T, want int, exe, title string, steps []step) {
	t.Helper()
	var stderr bytes.Buffer
	cmd := exec.Command(exe)
	cmd.Dir, cmd.Stderr = t.TempDir(), &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := uint32(cmd.Process.Pid)
	done := make(chan struct{})
	go func() { cmd.Wait(); close(done) }()
	defer func() { cmd.Process.Kill(); <-done }()
	timeout := time.After(time.Minute)
	wait := func(what string, every time.Duration, ok func() bool) {
		t.Helper()
		for !ok() {
			select {
			case <-done:
				if ok() {
					return
				}
				t.Fatalf("setup ended with code %d while waiting for %s: %s", cmd.ProcessState.ExitCode(), what, &stderr)
			case <-timeout:
				// A page's text is no window, but setup writes an error
				// to stderr before it shows it: with nothing there, it
				// is still at work.
				screen := onScreen(pid)
				cmd.Process.Kill()
				<-done
				t.Fatalf("time limit while waiting for %s; on the screen:%s\nsetup wrote: %q", what, screen, stderr.String())
			case <-time.After(every):
			}
		}
	}
	var h win32.HWND
	wait("its window", 50*time.Millisecond, func() bool {
		r, _, _ := procFindWindowW.Call(uintptr(unsafe.Pointer(win32.UTF16Ptr("#32770"))), uintptr(unsafe.Pointer(win32.UTF16Ptr(title))))
		h = win32.HWND(r)
		return h != 0
	})
	time.Sleep(300 * time.Millisecond) // until it takes clicks
	t.Logf("first page:%s", onScreen(pid))
	for i, s := range steps {
		win32.PostMessage(h, s.msg, s.wp, 0)
		if s.until != nil {
			wait(fmt.Sprintf("step %d", i), 50*time.Millisecond, s.until)
		} else {
			time.Sleep(300 * time.Millisecond)
		}
		t.Logf("after step %d:%s", i, onScreen(pid))
	}
	wait("its end", 200*time.Millisecond, func() bool {
		select {
		case <-done:
			return true
		default:
			win32.PostMessage(h, tdmClickButton, 2, 0)
			return false
		}
	})
	if got := cmd.ProcessState.ExitCode(); got != want {
		t.Fatalf("setup's window: exit code %d, want %d: %s", got, want, &stderr)
	}
}

// onScreen lists the visible windows of the process pid and the controls
// in them, with their text. The check box and the page's text are no
// windows, so they are not among them.
func onScreen(pid uint32) string {
	const wmGetText = 0x000D
	user32 := win32.NewDLL("user32.dll")
	send := func(h, msg, wp, lp uintptr) uintptr {
		var res uintptr
		user32.Proc("SendMessageTimeoutW").Call(h, msg, wp, lp, 2 /* SMTO_ABORTIFHUNG */, 1000, uintptr(unsafe.Pointer(&res)))
		return res
	}
	var out strings.Builder
	line := func(indent string, h uintptr) {
		if v, _, _ := user32.Proc("IsWindowVisible").Call(h); v == 0 {
			return
		}
		class, text := make([]uint16, 64), make([]uint16, 512)
		user32.Proc("GetClassNameW").Call(h, uintptr(unsafe.Pointer(&class[0])), uintptr(len(class)))
		send(h, wmGetText, uintptr(len(text)), uintptr(unsafe.Pointer(&text[0])))
		c, s := syscall.UTF16ToString(class), syscall.UTF16ToString(text)
		if indent != "" && s == "" {
			return
		}
		fmt.Fprintf(&out, "\n%s%s %q", indent, c, s)
	}
	child := syscall.NewCallback(func(h, _ uintptr) uintptr { line("    ", h); return 1 })
	top := syscall.NewCallback(func(h, _ uintptr) uintptr {
		var p uint32
		user32.Proc("GetWindowThreadProcessId").Call(h, uintptr(unsafe.Pointer(&p)))
		if p == pid {
			line("  ", h)
			user32.Proc("EnumChildWindows").Call(h, child, 0)
		}
		return 1
	})
	user32.Proc("EnumWindows").Call(top, 0)
	return out.String()
}
