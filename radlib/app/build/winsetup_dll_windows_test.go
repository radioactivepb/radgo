package build

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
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

// careless loads a DLL by its bare name, as many programs do.
const careless = `package main

import "syscall"

func main() { syscall.MustLoadDLL("version.dll") }
`

// TestWindowsSetupIgnoresPlantedDLLs runs the setup program and
// uninstall.exe from a folder that holds a DLL for every system DLL they
// load, as a web page could have put into the Downloads folder, and fails
// if Windows takes one from there. An elevated test run (GitHub's runners)
// checks the setup program's refusal only.
func TestWindowsSetupIgnoresPlantedDLLs(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the go command")
	}
	dir := radgoModule(t)
	writeFile(t, filepath.Join(dir, "cmd/hello/main.go"), setupProgram)
	writeFile(t, filepath.Join(dir, "cmd/careless/main.go"), careless)
	name := fmt.Sprintf("radlib dll test %d", os.Getpid())
	id := fmt.Sprintf("radlib.test.dll%d", os.Getpid())
	b, _ := newTest(t, dir, "setup", "careless")
	exe := b.Exe("hello", "./cmd/hello", &ExeOptions{Targets: []Target{Host()}})
	bad := b.Exe("careless", "./cmd/careless", &ExeOptions{Targets: []Target{Host()}})
	s := b.WindowsInstaller("setup", exe, &pack.App{ID: id, Name: name, Developer: "radgo tests", Summary: "a test"}, nil)
	if err := b.Run(context.Background()); err != nil {
		t.Fatal(err)
	}

	downloads := t.TempDir()
	put := func(from string) string {
		t.Helper()
		data, err := os.ReadFile(from)
		if err != nil {
			t.Fatal(err)
		}
		to := filepath.Join(downloads, filepath.Base(from))
		if err := os.WriteFile(to, data, 0o700); err != nil {
			t.Fatal(err)
		}
		return to
	}
	setup, control := put(s.OutputPaths()[0]), put(bad.OutputPaths()[0])

	system := filepath.Join(os.Getenv("SystemRoot"), "System32")
	// Real copies, so that a program that takes one goes on working and
	// shows all it would load.
	plant := func(folder string, loaded []string) {
		t.Helper()
		names := []string{
			"version.dll", "uxtheme.dll", "comctl32.dll", "dwmapi.dll", "cryptbase.dll", "bcryptprimitives.dll",
			"cryptsp.dll", "profapi.dll", "propsys.dll", "sspicli.dll", "userenv.dll", "windows.storage.dll",
			"wldp.dll", "winmm.dll", "ws2_32.dll", "mswsock.dll", "powrprof.dll", "textshaping.dll",
			"textinputframework.dll", "coremessaging.dll", "coreuicomponents.dll", "ntmarta.dll", "apphelp.dll",
			"linkinfo.dll", "ntshrui.dll", "srvcli.dll", "cscapi.dll", "netutils.dll", "edputil.dll",
			"urlmon.dll", "iertutil.dll", "secur32.dll", "winsta.dll", "dbghelp.dll", "oleacc.dll", "gdiplus.dll",
		}
		for _, p := range loaded {
			names = append(names, strings.ToLower(filepath.Base(p)))
		}
		slices.Sort(names)
		n := 0
		for _, name := range slices.Compact(names) {
			data, err := os.ReadFile(filepath.Join(system, name))
			if err != nil {
				continue // not on this Windows, or loaded from elsewhere
			}
			if err := os.WriteFile(filepath.Join(folder, name), data, 0o700); err != nil {
				t.Fatal(err)
			}
			n++
		}
		t.Logf("%d DLLs planted", n)
	}
	inside := func(paths []string, folder string) (in []string) {
		for _, p := range paths {
			if d, err := os.Stat(filepath.Dir(p)); err == nil {
				if f, err := os.Stat(folder); err == nil && os.SameFile(d, f) {
					in = append(in, filepath.Base(p))
				}
			}
		}
		return in
	}
	// check runs exe twice: to see what it loads, and with that planted.
	check := func(want int, exe, title string, args ...string) {
		t.Helper()
		for range 2 {
			code, loaded := loadedDLLs(t, exe, title, args...)
			if code != want {
				t.Errorf("%s %q: exit code %d, want %d", filepath.Base(exe), args, code, want)
			}
			if in := inside(loaded, filepath.Dir(exe)); len(in) > 0 {
				t.Errorf("%s %q loaded %q from its own folder", filepath.Base(exe), args, in)
			}
			t.Logf("%s %q loaded %q", filepath.Base(exe), args, loaded)
			plant(filepath.Dir(exe), loaded)
		}
	}

	plant(downloads, nil)
	if _, loaded := loadedDLLs(t, control, ""); !slices.Contains(inside(loaded, downloads), "version.dll") {
		t.Fatalf("the careless program did not load the planted version.dll, so this test shows nothing: %q", loaded)
	}

	if privilege.Elevated() {
		check(5, setup, "Setup")
		check(5, setup, "", "--silent")
		return
	}
	t.Cleanup(func() {
		if inst, err := install.Find(id); err == nil && inst != nil {
			t.Log("cleaning up:", install.Uninstall(context.Background(), id, nil))
		}
		for p := range tempUninstallers(t) {
			os.Remove(p)
		}
	})
	check(1602, setup, name+" Setup")
	check(0, setup, "", "--silent", "--desktop")
	inst, err := install.Find(id)
	if err != nil || inst == nil {
		t.Fatalf("Find: %+v, %v", inst, err)
	}
	un := filepath.Join(inst.Dir, "uninstall.exe")
	t.Cleanup(func() { os.RemoveAll(inst.Dir) }) // what was planted there
	key := `Software\Microsoft\Windows\CurrentVersion\Uninstall\` + id
	quiet, err := win32.RegString(win32.HKEY_CURRENT_USER, key, "QuietUninstallString")
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Fields(strings.TrimPrefix(quiet, `"`+un+`"`))
	plant(inst.Dir, nil)
	code, loaded := loadedDLLs(t, un, "", args...)
	if in := inside(loaded, inst.Dir); code != 0 || len(in) > 0 {
		t.Errorf("uninstall.exe: exit code %d, loaded %q from its own folder", code, in)
	}
	t.Logf("uninstall.exe loaded %q", loaded)
}

var (
	procGetWindowThreadProcessId  = win32.NewDLL("user32.dll").Proc("GetWindowThreadProcessId")
	dbgKernel32                   = win32.NewDLL("kernel32.dll")
	procWaitForDebugEvent         = dbgKernel32.Proc("WaitForDebugEvent")
	procContinueDebugEvent        = dbgKernel32.Proc("ContinueDebugEvent")
	procGetFinalPathNameByHandleW = dbgKernel32.Proc("GetFinalPathNameByHandleW")
)

// loadedDLLs runs exe in its own folder as a debugger does, which hears of
// each DLL that the program and the programs it starts load, also of those
// they drop again. It presses Cancel in the window called title, if one is
// named. It returns the exit code and the DLLs' paths.
func loadedDLLs(t *testing.T, exe, title string, args ...string) (int, []string) {
	t.Helper()
	const (
		debugProcess = 1 // DEBUG_PROCESS

		exceptionEvent     = 1
		createProcessEvent = 3
		exitProcessEvent   = 5
		loadDLLEvent       = 6

		breakpoint    = 0x80000003
		wowBreakpoint = 0x4000001F
		dbgContinue   = 0x00010002
		dbgNotHandled = 0x80010001
	)
	runtime.LockOSThread() // the thread that starts a program is its debugger
	defer runtime.UnlockOSThread()
	cmd := exec.Command(exe, args...)
	cmd.Dir = filepath.Dir(exe)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: debugProcess}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		limit := time.After(2 * time.Minute)
		for {
			select {
			case <-stop:
				return
			case <-limit:
				t.Errorf("%s did not end by itself", filepath.Base(exe))
				cmd.Process.Kill()
				return
			case <-time.After(300 * time.Millisecond):
				if title == "" {
					continue
				}
				h, _, _ := procFindWindowW.Call(uintptr(unsafe.Pointer(win32.UTF16Ptr("#32770"))), uintptr(unsafe.Pointer(win32.UTF16Ptr(title))))
				var pid uint32
				procGetWindowThreadProcessId.Call(h, uintptr(unsafe.Pointer(&pid)))
				if h != 0 && pid == uint32(cmd.Process.Pid) {
					win32.PostMessage(win32.HWND(h), tdmClickButton, 2, 0)
				}
			}
		}
	}()

	var loaded []string
	path := func(file syscall.Handle) string {
		if file == 0 {
			return "?"
		}
		defer syscall.CloseHandle(file)
		buf := make([]uint16, 4096)
		procGetFinalPathNameByHandleW.Call(uintptr(file), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0)
		return strings.TrimPrefix(syscall.UTF16ToString(buf), `\\?\`)
	}
	for running := 0; ; {
		var ev struct { // DEBUG_EVENT
			code, pid, tid uint32
			info           struct {
				first uintptr // EXCEPTION_RECORD.ExceptionCode, or a file handle
				rest  [22]uintptr
			}
		}
		if r, _, err := procWaitForDebugEvent.Call(uintptr(unsafe.Pointer(&ev)), 150_000); r == 0 {
			cmd.Process.Kill()
			t.Fatalf("WaitForDebugEvent: %v", err)
		}
		status := uintptr(dbgContinue)
		switch ev.code {
		case exceptionEvent:
			if c := uint32(ev.info.first); c != breakpoint && c != wowBreakpoint {
				status = dbgNotHandled
			}
		case createProcessEvent:
			running++
			path(syscall.Handle(ev.info.first))
		case exitProcessEvent:
			running--
		case loadDLLEvent:
			loaded = append(loaded, path(syscall.Handle(ev.info.first)))
		}
		procContinueDebugEvent.Call(uintptr(ev.pid), uintptr(ev.tid), status)
		if running == 0 {
			break
		}
	}
	cmd.Wait()
	return cmd.ProcessState.ExitCode(), loaded
}

// redirected loads two DLLs as the setup program does and ends with code 3
// when Windows says that the process was started with DLL redirection, else
// with 4. It reads that as app/install/setup does.
const redirected = `package main

import (
	"os"
	"syscall"
	"unsafe"
)

func main() {
	syscall.MustLoadDLL("comctl32.dll")
	syscall.MustLoadDLL("version.dll")
	peb, _, _ := syscall.NewLazyDLL("ntdll.dll").NewProc("RtlGetCurrentPeb").Call()
	params := *(*unsafe.Pointer)(unsafe.Add(*(*unsafe.Pointer)(unsafe.Pointer(&peb)), 4*unsafe.Sizeof(peb)))
	if *(*uint32)(unsafe.Add(params, 8))&0x1000 != 0 {
		os.Exit(3)
	}
	os.Exit(4)
}
`

// TestWindowsSetupAllUsersPlantedDLLs starts the setup program for all users
// from a folder of a user who wants administrator rights: with DLLs beside
// it, and with a folder "<setup program>.local", which redirects even the
// DLLs that Windows takes from WinSxS.
func TestWindowsSetupAllUsersPlantedDLLs(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the go command")
	}
	if !privilege.Elevated() {
		t.Skip("needs administrator rights")
	}
	dir := radgoModule(t)
	writeFile(t, filepath.Join(dir, "cmd/hello/main.go"), setupProgram)
	writeFile(t, filepath.Join(dir, "cmd/control/main.go"), redirected)
	name := fmt.Sprintf("radgo all users dll test %d", os.Getpid())
	b, _ := newTest(t, dir, "-Dversion=1.0", "setup", "control", "bare")
	exe := b.Exe("hello", "./cmd/hello", &ExeOptions{Targets: []Target{Host()}})
	other := b.Exe("control", "./cmd/control", &ExeOptions{Targets: []Target{Host()}, Windows: &WinResources{}})
	bare := b.Exe("bare", "./cmd/control", &ExeOptions{Targets: []Target{Host()}})
	s := b.WindowsInstaller("setup", exe, &pack.App{ID: "radgo.test.alldll", Name: name, Developer: "radgo tests"}, &WindowsInstallerOptions{AllUsers: true})
	if err := b.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	system := filepath.Join(os.Getenv("SystemRoot"), "System32")
	// put copies the program from into a folder of its own, with a real copy
	// of each of dlls in the folder at.
	put := func(from string, dlls []string, at func(exe string) string) string {
		t.Helper()
		to := filepath.Join(t.TempDir(), filepath.Base(from))
		copyTo := func(from, to string) error {
			data, err := os.ReadFile(from)
			if err != nil {
				return nil // not on this Windows
			}
			return os.WriteFile(to, data, 0o700)
		}
		if err := errors.Join(copyTo(from, to), os.MkdirAll(at(to), 0o755)); err != nil {
			t.Fatal(err)
		}
		for _, p := range dlls {
			dst := filepath.Join(at(to), filepath.Base(p))
			if d := filepath.Dir(p); strings.EqualFold(filepath.Base(filepath.Dir(d)), "WinSxS") { // in a folder with the assembly's name
				dst = filepath.Join(at(to), filepath.Base(d), filepath.Base(p))
				if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			if err := copyTo(p, dst); err != nil {
				t.Fatal(err)
			}
		}
		return to
	}
	beside := func(exe string) string { return filepath.Dir(exe) }
	local := func(exe string) string { return exe + ".local" }
	planted := func(loaded []string, exe string) (in []string) {
		for _, p := range loaded {
			if strings.HasPrefix(strings.ToLower(p), strings.ToLower(filepath.Dir(exe))+`\`) || strings.Contains(strings.ToLower(p), ".local") {
				in = append(in, p)
			}
		}
		return in
	}
	out := s.OutputPaths()[0]

	// What it loads, with its window and to the end of an install that is
	// cancelled, and more that Windows loads on other machines.
	plain := put(out, nil, beside)
	code, all := loadedDLLs(t, plain, name+" Setup")
	if code != 1602 {
		t.Fatalf("exit code %d", code)
	}
	t.Logf("loads %q", all)
	for _, n := range []string{"version.dll", "uxtheme.dll", "dwmapi.dll", "cryptbase.dll", "bcryptprimitives.dll", "powrprof.dll", "umpdc.dll",
		"winmm.dll", "ws2_32.dll", "mswsock.dll", "profapi.dll", "propsys.dll", "sspicli.dll", "userenv.dll", "wldp.dll", "ntmarta.dll", "apphelp.dll", "comctl32.dll"} {
		all = append(all, filepath.Join(system, n))
	}

	p := put(out, all, beside)
	code, loaded := loadedDLLs(t, p, name+" Setup")
	if in := planted(loaded, p); code != 1602 || len(in) > 0 {
		t.Errorf("DLLs beside it: exit code %d, loaded %q", code, in)
	}

	// Without a manifest the folder works, which shows that this test plants
	// the DLLs right and that the flag is where setup looks for it.
	// Few of them: a second kernel32.dll would end it at once.
	p = put(bare.OutputPaths()[0], []string{filepath.Join(system, "version.dll")}, local)
	code, loaded = loadedDLLs(t, p, "")
	if in := planted(loaded, p); runtime.GOARCH == "arm64" && code == 4 && len(in) == 0 {
		// Windows 11 for ARM took no notice of the folder on GitHub.
		t.Log("this Windows does not redirect even a program without a manifest")
	} else if code != 3 || len(in) == 0 {
		t.Fatalf("a program without a manifest beside a .local folder: code %d, want 3, and it loaded %q from there, so this test shows nothing", code, in)
	}
	// With a manifest it depends on the version of Windows.
	p = put(other.OutputPaths()[0], all, local)
	code, loaded = loadedDLLs(t, p, "")
	in, want := planted(loaded, p), 87
	if code == 3 {
		want = 1
	} else if len(in) > 0 {
		t.Errorf("redirected to %q without the flag", in)
	}
	t.Logf("a program with a manifest beside a .local folder: redirection %v, loads from there %q", code == 3, in)
	p = put(out, all, local)
	code, loaded = loadedDLLs(t, p, "Setup", "--what")
	if in := planted(loaded, p); code != want || len(in) > 0 {
		t.Errorf("with a .local folder: exit code %d, want %d, loaded %q", code, want, in)
	}
}
