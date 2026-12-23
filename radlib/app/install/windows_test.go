//go:build windows

package install

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"testing/fstest"
	"time"
	"unicode"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/internal/wincom"
	"git.radon.win/radon/radgo/radlib/sys/assoc"
	"git.radon.win/radon/radgo/radlib/sys/dirs"
	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// Every test here works in t.TempDir and under a registry key of its
// own (HKCU\Software\radlib-test-install-<pid>); none touches the
// user's Start Menu, Desktop, program folder, records or file types.

const testID = "org.example.Pad"

type wfix struct {
	root, home, programs, startMenu, desktop, temp, src string
	registered, unregistered                            int
}

func winSetup(t *testing.T) *wfix {
	t.Helper()
	root := t.TempDir()
	f := &wfix{root: root, home: filepath.Join(root, "home")}
	f.programs = filepath.Join(f.home, "AppData", "Local", "Programs")
	f.startMenu = filepath.Join(f.home, "AppData", "Roaming", "Microsoft", "Windows", "Start Menu", "Programs")
	f.desktop = filepath.Join(f.home, "Desktop")
	f.temp = filepath.Join(root, "Temp")
	f.src = filepath.Join(f.home, "Downloads", "Pad-1.0-arm64.exe")
	for _, d := range []string{f.startMenu, f.desktop, f.temp, filepath.Dir(f.src)} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(f.src, []byte("MZ pad v1"), 0o755); err != nil {
		t.Fatal(err)
	}
	oldSys, oldWin, oldAssoc, oldBase := sys, winSys, assocSys, uninstallBase
	t.Cleanup(func() { sys, winSys, assocSys, uninstallBase = oldSys, oldWin, oldAssoc, oldBase })
	base := fmt.Sprintf(`Software\radlib-test-install-%d`, os.Getpid())
	uninstallBase = base + `\`
	t.Cleanup(func() { win32.RegDeleteTree(win32.HKEY_CURRENT_USER, base) })
	d := dirs.New("windows", nil, f.home, nil, -1)
	sys.dirs = func() *dirs.Dirs { return d }
	sys.elevated = func() bool { return false }
	sys.managed = func() string { return "" }
	sys.source = func() (string, bool, error) { return f.src, false, nil }
	winSys.folders = func() (string, string, string, error) { return f.programs, f.startMenu, f.desktop, nil }
	winSys.tempDir = func() string { return f.temp }
	assocSys.register = func(ctx context.Context, app assoc.App, ty assoc.Types) error {
		f.registered++
		if len(app.Exec) != 1 || app.Exec[0] != filepath.Join(f.programs, "Pad", "Pad.exe") {
			t.Errorf("assoc Exec = %q", app.Exec)
		}
		return nil
	}
	assocSys.unregister = func(context.Context, assoc.App) error { f.unregistered++; return nil }
	return f
}

func exists(p string) bool { _, err := os.Lstat(p); return err == nil }

func testApp() App {
	return App{ID: testID, Name: "Pad", Version: "1.0", Publisher: "Example", Summary: "Edits text",
		Types: assoc.Types{Schemes: []string{"pad"}}}
}

func TestWindowsInstallUninstall(t *testing.T) {
	f := winSetup(t)
	ctx := context.Background()
	inst, err := Install(ctx, &Options{App: testApp(), DesktopShortcut: true})
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(f.programs, "Pad")
	target := filepath.Join(dir, "Pad.exe")
	if inst.Dir != dir || inst.Target != target {
		t.Errorf("Installation = %+v", inst)
	}
	if b, _ := os.ReadFile(target); string(b) != "MZ pad v1" {
		t.Errorf("program = %q", b)
	}
	if !exists(f.src) {
		t.Error("Windows moved the downloaded program; it should copy")
	}
	start := filepath.Join(f.startMenu, "Pad.lnk")
	desk := filepath.Join(f.desktop, "Pad.lnk")
	for _, p := range []string{start, desk} {
		got, err := readShortcut(p)
		if err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		// The runner's Temp may be an 8.3 short path; compare files.
		gi, err1 := os.Stat(got.Target)
		ti, err2 := os.Stat(target)
		if err1 != nil || err2 != nil || !os.SameFile(gi, ti) || got.AUMID != testID {
			t.Errorf("%s = %+v", p, got)
		}
	}
	key := uninstallKey(testID)
	for name, want := range map[string]string{"DisplayName": "Pad", "DisplayVersion": "1.0", "Publisher": "Example",
		"UninstallString": `"` + target + `" --radlib-uninstall`, "InstallLocation": dir} {
		if v, err := win32.RegString(win32.HKEY_CURRENT_USER, key, name); err != nil || v != want {
			t.Errorf("%s = %q, %v; want %q", name, v, err, want)
		}
	}
	if v, err := win32.RegDWORD(win32.HKEY_CURRENT_USER, key, "NoModify"); err != nil || v != 1 {
		t.Errorf("NoModify = %d, %v", v, err)
	}
	if f.registered != 1 {
		t.Errorf("assoc registered %d times", f.registered)
	}

	// A reinstall without a Desktop shortcut removes the old one and
	// registers no types again (the same set).
	if _, err := Install(ctx, &Options{App: testApp()}); err != nil {
		t.Fatalf("reinstall: %v", err)
	}
	if exists(desk) {
		t.Error("Desktop shortcut left after a reinstall without one")
	}
	// Windows registers again (a repair; UserChoice keeps the user's
	// default), but never unregisters the same set.
	if f.registered != 2 || f.unregistered != 0 {
		t.Errorf("reinstall with the same types: %d registers, %d unregisters", f.registered, f.unregistered)
	}

	found, err := Find(testID)
	if err != nil || found == nil || found.Target != target || found.Partial {
		t.Fatalf("Find = %+v, %v", found, err)
	}
	if err := Uninstall(ctx, testID, nil); err != nil {
		t.Fatalf("Uninstall: %v", err)
	}
	for _, p := range []string{target, dir, start, desk} {
		if exists(p) {
			t.Errorf("%s left", p)
		}
	}
	if _, err := win32.RegString(win32.HKEY_CURRENT_USER, key, "DisplayName"); err == nil {
		t.Error("uninstall entry left")
	}
	if f.unregistered != 1 {
		t.Errorf("Uninstall unregistered %d times", f.unregistered)
	}
	if found, err := Find(testID); found != nil || err != nil {
		t.Errorf("Find after Uninstall = %+v, %v", found, err)
	}
}

// TestWindowsShortcutRewritten: shortcuts the shell wrote again since
// Install, with the same target, do not stop a reinstall or stay behind
// after Uninstall, also when a program has one open for a moment (radgo
// #112).
func TestWindowsShortcutRewritten(t *testing.T) {
	f := winSetup(t)
	ctx := context.Background()
	inst, err := Install(ctx, &Options{App: testApp(), DesktopShortcut: true})
	if err != nil {
		t.Fatal(err)
	}
	links := []string{filepath.Join(f.startMenu, "Pad.lnk"), filepath.Join(f.desktop, "Pad.lnk")}
	rewrite := func() {
		t.Helper()
		b, err := shellLink(shortcut{Target: inst.Target, Dir: f.home, Description: "changed"})
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range links {
			if old, _ := os.ReadFile(p); slices.Equal(old, b) {
				t.Fatal("the shortcut did not change")
			}
			if err := os.WriteFile(p, b, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	rewrite()
	if _, err := Install(ctx, &Options{App: testApp(), DesktopShortcut: true}); err != nil {
		t.Fatalf("reinstall: %v", err)
	}
	rewrite()
	// Open without FILE_SHARE_DELETE, as many programs do.
	p, _ := syscall.UTF16PtrFromString(links[1])
	h, err := syscall.CreateFile(p, syscall.GENERIC_READ, syscall.FILE_SHARE_READ, nil, syscall.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(300*time.Millisecond, func() { syscall.CloseHandle(h) })
	if err := Uninstall(ctx, testID, nil); err != nil {
		t.Errorf("Uninstall: %v", err)
	}
	for _, p := range links {
		if exists(p) {
			t.Errorf("%s left", p)
		}
	}
}

func TestWindowsCodePage(t *testing.T) {
	if got := decodeCodePage(1252, []byte("C:\\Users\\Jos\xe9")); got != `C:\Users\José` {
		t.Errorf("1252: %q", got)
	}
	if got := fromANSI([]byte(`C:\Users\Pad`)); got != `C:\Users\Pad` {
		t.Errorf("ASCII: %q", got)
	}
}

// TestWindowsShortcutInTheWay: a shortcut of another program with the
// same name is never replaced.
func TestWindowsShortcutInTheWay(t *testing.T) {
	f := winSetup(t)
	start := filepath.Join(f.startMenu, "Pad.lnk")
	os.WriteFile(start, []byte("someone else's"), 0o644)
	if _, err := Install(context.Background(), &Options{App: testApp()}); !errors.Is(err, ErrExists) {
		t.Fatalf("Install = %v", err)
	}
	if b, _ := os.ReadFile(start); string(b) != "someone else's" {
		t.Error("shortcut replaced")
	}
	if exists(filepath.Join(f.programs, "Pad")) {
		t.Error("install folder made before the refusal")
	}
}

// TestWindowsTamperedRegistry: the record's registry list adds nothing
// to what Uninstall deletes (SR0 I9).
func TestWindowsTamperedRegistry(t *testing.T) {
	f := winSetup(t)
	_ = f
	ctx := context.Background()
	if _, err := Install(ctx, &Options{App: testApp()}); err != nil {
		t.Fatal(err)
	}
	other := uninstallBase + "org.example.Other"
	if err := win32.RegSetString(win32.HKEY_CURRENT_USER, other, "DisplayName", "Other"); err != nil {
		t.Fatal(err)
	}
	d := sys.dirs()
	r, err := readRecord(d, testID)
	if err != nil {
		t.Fatal(err)
	}
	r.Registry = append(r.Registry, other)
	if err := r.save(d); err != nil {
		t.Fatal(err)
	}
	if err := Uninstall(ctx, testID, nil); err != nil {
		t.Fatal(err)
	}
	if v, err := win32.RegString(win32.HKEY_CURRENT_USER, other, "DisplayName"); err != nil || v != "Other" {
		t.Errorf("another app's entry was touched: %q, %v", v, err)
	}
}

// TestWindowsReplaceRunning: Install over a running program and the
// uninstall of a running program, with a copy of the test binary that
// sleeps.
func TestWindowsReplaceRunning(t *testing.T) {
	f := winSetup(t)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(f.src, b, 0o755)
	ctx := context.Background()
	inst, err := Install(ctx, &Options{App: App{ID: testID, Name: "Pad"}})
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(inst.Target, "-test.run=^TestHelperSleep$")
	cmd.Env = append(os.Environ(), "RADLIB_INSTALL_SLEEP=1")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	time.Sleep(500 * time.Millisecond)

	// A reinstall of a new build while the old one runs.
	os.WriteFile(f.src, append(b, "v2"...), 0o755)
	if _, err := Install(ctx, &Options{App: App{ID: testID, Name: "Pad"}}); err != nil {
		t.Fatalf("Install over a running program: %v", err)
	}
	if got, _ := os.ReadFile(inst.Target); !strings.HasSuffix(string(got), "v2") {
		t.Error("program not replaced")
	}
	// Uninstall with the moved-aside old build still running: the new
	// build is removed (not running), the aside copy is reported.
	err = Uninstall(ctx, testID, nil)
	var le *LeftoverError
	if err != nil && !errors.As(err, &le) {
		t.Fatalf("Uninstall: %v", err)
	}
	if exists(inst.Target) {
		t.Error("program left")
	}
	cmd.Process.Kill()
	cmd.Wait()
}

// TestWindowsMoveRunning: the running program goes to Temp on uninstall.
func TestWindowsMoveRunning(t *testing.T) {
	f := winSetup(t)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(self)
	os.WriteFile(f.src, b, 0o755)
	ctx := context.Background()
	inst, err := Install(ctx, &Options{App: App{ID: testID, Name: "Pad"}})
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(inst.Target, "-test.run=^TestHelperSleep$")
	cmd.Env = append(os.Environ(), "RADLIB_INSTALL_SLEEP=1")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	time.Sleep(500 * time.Millisecond)
	if err := Uninstall(ctx, testID, nil); err != nil {
		t.Fatalf("Uninstall of a running program: %v", err)
	}
	if exists(inst.Target) || exists(inst.Dir) {
		t.Error("program or folder left")
	}
	ents, _ := os.ReadDir(f.temp)
	if !slices.ContainsFunc(ents, func(e os.DirEntry) bool { return strings.HasPrefix(e.Name(), "radlib-uninstall-") }) {
		t.Errorf("program not in Temp: %v", ents)
	}
	cmd.Process.Kill()
	cmd.Wait()
}

// setupFiles is what a setup program carries: the program and an
// uninstaller, both with the content b.
func setupFiles(b []byte) fstest.MapFS {
	return fstest.MapFS{
		"app.exe":       &fstest.MapFile{Data: b},
		"uninstall.exe": &fstest.MapFile{Data: b},
		"data/a.txt":    &fstest.MapFile{Data: []byte("a")},
	}
}

// TestWindowsProgramFromFiles: a setup program installs the program it
// carries, wherever it runs from itself.
func TestWindowsProgramFromFiles(t *testing.T) {
	f := winSetup(t)
	ctx := context.Background()
	sys.managed = func() string { return "flatpak" }
	sys.source = func() (string, bool, error) { return "", false, errors.New("not asked for") }
	opt := &Options{App: testApp(), Files: setupFiles([]byte("MZ v1")), Program: "app.exe", Uninstaller: "uninstall.exe"}
	inst, err := Install(ctx, opt)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(f.programs, "Pad")
	un := filepath.Join(dir, "uninstall.exe")
	if b, _ := os.ReadFile(inst.Target); string(b) != "MZ v1" || inst.Target != filepath.Join(dir, "Pad.exe") {
		t.Errorf("%s = %q", inst.Target, b)
	}
	if exists(filepath.Join(dir, "app.exe")) || !exists(un) || !exists(filepath.Join(dir, "data", "a.txt")) {
		t.Error("the program copied under its own name, or a file missing")
	}
	key := uninstallKey(testID)
	for name, want := range map[string]string{
		"UninstallString":      `"` + un + `" --radlib-uninstall`,
		"QuietUninstallString": `"` + un + `" --radlib-uninstall --silent`,
	} {
		if v, err := win32.RegString(win32.HKEY_CURRENT_USER, key, name); err != nil || v != want {
			t.Errorf("%s = %q, %v; want %q", name, v, err, want)
		}
	}
	opt.Files = setupFiles([]byte("MZ v2"))
	if _, err := Install(ctx, opt); err != nil {
		t.Fatalf("upgrade: %v", err)
	}
	if b, _ := os.ReadFile(inst.Target); string(b) != "MZ v2" {
		t.Errorf("program after the upgrade = %q", b)
	}
	if err := Uninstall(ctx, testID, nil); err != nil {
		t.Fatal(err)
	}
	if exists(dir) {
		t.Error("install folder left")
	}
}

// TestWindowsUninstallerRunning: Uninstall run by the installed
// uninstaller moves it to Temp, but only with its recorded content.
func TestWindowsUninstallerRunning(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	for _, tampered := range []bool{false, true} {
		t.Run(fmt.Sprintf("tampered=%v", tampered), func(t *testing.T) {
			f := winSetup(t)
			ctx := context.Background()
			inst, err := Install(ctx, &Options{App: App{ID: testID, Name: "Pad"}, Files: setupFiles(b), Program: "app.exe", Uninstaller: "uninstall.exe"})
			if err != nil {
				t.Fatal(err)
			}
			un := filepath.Join(inst.Dir, "uninstall.exe")
			cmd := exec.Command(un, "-test.run=^TestHelperSleep$")
			cmd.Env = append(os.Environ(), "RADLIB_INSTALL_SLEEP=1")
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
			time.Sleep(500 * time.Millisecond)
			old := runningExe
			t.Cleanup(func() { runningExe = old })
			runningExe = func() (string, error) { return un, nil }
			if tampered {
				d := sys.dirs()
				r, err := readRecord(d, testID)
				if err != nil {
					t.Fatal(err)
				}
				r.setEntry(entry{Path: un, SHA256: strings.Repeat("0", 64)})
				if err := r.save(d); err != nil {
					t.Fatal(err)
				}
			}
			err = Uninstall(ctx, testID, nil)
			ents, _ := os.ReadDir(f.temp)
			var le *LeftoverError
			switch {
			case tampered:
				if !errors.As(err, &le) || !exists(un) || len(ents) != 0 {
					t.Errorf("Uninstall = %v, %v in Temp; want the uninstaller left", err, ents)
				}
			case err != nil || exists(inst.Dir) || len(ents) != 1:
				t.Errorf("Uninstall = %v, %v in Temp", err, ents)
			}
			cmd.Process.Kill()
			cmd.Wait()
		})
	}
}

func TestHelperSleep(t *testing.T) {
	if os.Getenv("RADLIB_INSTALL_SLEEP") != "1" {
		t.Skip("helper process only")
	}
	time.Sleep(time.Minute)
}

// TestEscapeArgWindows: escapeArg matches syscall.EscapeArg and survives
// CommandLineToArgvW.
func TestEscapeArgWindows(t *testing.T) {
	for _, c := range escapeCases {
		if got := syscall.EscapeArg(c.in); got != c.want {
			t.Errorf("syscall.EscapeArg(%q) = %q, table says %q", c.in, got, c.want)
		}
		if strings.IndexFunc(c.in, unicode.IsControl) >= 0 {
			continue // commandLine refuses these
		}
		line, err := commandLine(`C:\a b\x.exe`, []string{c.in, "z"})
		if err != nil {
			t.Fatal(err)
		}
		u, _ := syscall.UTF16PtrFromString(line)
		var n int32
		argv, err := syscall.CommandLineToArgv(u, &n)
		if err != nil {
			t.Fatal(err)
		}
		var args []string
		for i := 0; i < int(n); i++ {
			args = append(args, syscall.UTF16ToString(argv[i][:]))
		}
		syscall.LocalFree(syscall.Handle(uintptr(unsafe.Pointer(argv))))
		if want := []string{`C:\a b\x.exe`, c.in, "z"}; !slices.Equal(args, want) {
			t.Errorf("%q parsed as %q", line, args)
		}
	}
}

func FuzzEscapeArg(f *testing.F) {
	for _, c := range escapeCases {
		f.Add(c.in)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if strings.IndexByte(s, 0) >= 0 {
			return
		}
		if got, want := escapeArg(s), syscall.EscapeArg(s); got != want {
			t.Errorf("escapeArg(%q) = %q, syscall.EscapeArg = %q", s, got, want)
		}
	})
}

// readShortcut reads a .lnk back through IShellLinkW.
func readShortcut(path string) (shortcut, error) {
	var s shortcut
	pp, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return s, err
	}
	err = withShellLink(func(link uintptr) error {
		pf, err := wincom.QueryInterface(link, &iidIPersistFile)
		if err != nil {
			return err
		}
		defer wincom.Release(pf)
		if err := hr("Load", wincom.Call(pf, pfLoad, uintptr(unsafe.Pointer(pp)), 0)); err != nil {
			return err
		}
		buf := make([]uint16, 1024)
		if err := hr("GetPath", wincom.Call(link, slGetPath, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0, 0)); err != nil {
			return err
		}
		s.Target = syscall.UTF16ToString(buf)
		buf = make([]uint16, 1024)
		if err := hr("GetArguments", wincom.Call(link, slGetArguments, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))); err != nil {
			return err
		}
		s.Args = syscall.UTF16ToString(buf)
		ps, err := wincom.QueryInterface(link, &iidIPropertyStore)
		if err != nil {
			return err
		}
		defer wincom.Release(ps)
		var pv propVariant
		if err := hr("GetValue", wincom.Call(ps, psGetValue, uintptr(unsafe.Pointer(&pkeyAppUserModelID)), uintptr(unsafe.Pointer(&pv)))); err != nil {
			return err
		}
		if pv.vt == vtLPWSTR && pv.ptr != 0 {
			p := win32.FromLParam[uint16](pv.ptr)
			n := 0
			for *(*uint16)(unsafe.Add(unsafe.Pointer(p), 2*n)) != 0 {
				n++
			}
			s.AUMID = syscall.UTF16ToString(unsafe.Slice(p, n))
		}
		propVariantClear.Call(uintptr(unsafe.Pointer(&pv)))
		return nil
	})
	return s, err
}

var propVariantClear = win32.NewDLL("ole32.dll").Proc("PropVariantClear")

// TestWindowsCustomDirCase: a standard folder spelled in other case is
// still refused as Options.Dir.
func TestWindowsCustomDirCase(t *testing.T) {
	f := winSetup(t)
	for _, dir := range []string{strings.ToLower(f.desktop), strings.ToUpper(filepath.Join(f.home, "Documents"))} {
		if _, err := Install(context.Background(), &Options{App: testApp(), Dir: dir}); err == nil || !strings.Contains(err.Error(), "standard folder") {
			t.Errorf("Install into %s: %v", dir, err)
		}
	}
}

// TestWindowsUNCRecord: a record naming a network path is refused
// before anything is opened there.
func TestWindowsUNCRecord(t *testing.T) {
	winSetup(t)
	d := sys.dirs()
	r := &record{Format: recordFormat, State: stateInstalled, ID: testID, Name: "Pad", Dir: `\\host.invalid\share\Pad`, CustomDir: true}
	if err := r.save(d); err != nil {
		t.Fatal(err)
	}
	if err := Uninstall(context.Background(), testID, nil); err == nil {
		t.Error("Uninstall accepted a UNC folder")
	}
}

func TestLocalPath(t *testing.T) {
	for p, want := range map[string]bool{`C:\Users\a`: true, `c:/x`: true, `\\host\share\x`: false, `\\?\C:\x`: false, `\\.\pipe\x`: false, `C:`: false, `C:x`: false} {
		if got := localPath(p); got != want {
			t.Errorf("localPath(%q) = %v", p, got)
		}
	}
}

// TestWindowsOldFilesGo: an update drops what the new version does not
// have, but for a file the user changed; the versions moved aside go at
// the next install; and a Temp on another volume does not keep the
// uninstaller in place.
func TestWindowsOldFilesGo(t *testing.T) {
	f := winSetup(t)
	ctx := context.Background()
	files := func(names ...string) fstest.MapFS {
		m := fstest.MapFS{"app.exe": {Data: []byte("MZ")}}
		for _, n := range names {
			m[n] = &fstest.MapFile{Data: []byte(n)}
		}
		return m
	}
	opt := &Options{App: App{ID: testID, Name: "Pad"}, Files: files("old.dll", "sub/changed.txt", "both.txt"), Program: "app.exe"}
	inst, err := Install(ctx, opt)
	if err != nil {
		t.Fatal(err)
	}
	at := func(n string) string { return filepath.Join(inst.Dir, filepath.FromSlash(n)) }
	os.WriteFile(at("sub/changed.txt"), []byte("mine"), 0o600)
	aside := at(".Pad.exe.old-0123456789ab")
	os.WriteFile(aside, []byte("MZ"), 0o600)
	other := at(".Pad.exe.old-notours")
	os.WriteFile(other, nil, 0o600)
	stale := filepath.Join(f.temp, "radlib-uninstall-0123456789abcdef.exe")
	os.WriteFile(stale, nil, 0o600)
	foreign := filepath.Join(f.temp, "radlib-uninstall-setup.exe")
	os.WriteFile(foreign, nil, 0o600)
	opt.Files = files("both.txt")
	if _, err := Install(ctx, opt); err != nil {
		t.Fatal(err)
	}
	for p, want := range map[string]bool{at("old.dll"): false, at("sub/changed.txt"): true, at("both.txt"): true,
		aside: false, other: true, stale: false, foreign: true} {
		if exists(p) != want {
			t.Errorf("%s: there %v, want %v", p, exists(p), want)
		}
	}
	var le *LeftoverError
	if err := Uninstall(ctx, testID, nil); !errors.As(err, &le) || !slices.Contains(le.Paths, at("sub/changed.txt")) {
		t.Errorf("Uninstall: %v", err)
	}
}

func TestWindowsMoveWithoutTemp(t *testing.T) {
	f := winSetup(t)
	winSys.tempDir = func() string { return filepath.Join(f.root, "no such folder") }
	inst, err := Install(context.Background(), &Options{App: App{ID: testID, Name: "Pad"}})
	if err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(inst.Dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := moveToTemp(root, inst.Dir, "Pad.exe"); err != nil {
		t.Fatal(err)
	}
	away, _ := filepath.Glob(filepath.Join(recordDir(sys.dirs()), "radlib-uninstall-*.exe"))
	if len(away) != 1 || exists(inst.Target) {
		t.Fatalf("moved to %q", away)
	}
	sweepTemp(sys.dirs())
	if exists(away[0]) {
		t.Error("not swept")
	}
}

// TestWindowsCaseRename: a file or folder whose name changes only in
// case between versions stays.
func TestWindowsCaseRename(t *testing.T) {
	winSetup(t)
	ctx := context.Background()
	for i, c := range []struct{ file, lib, text string }{{"Readme.txt", "Lib/a.dll", "1"}, {"README.txt", "lib/a.dll", "1"}, {"readme.TXT", "LIB/A.dll", "2"}} {
		files := fstest.MapFS{"app.exe": {Data: []byte("MZ")}, c.file: {Data: []byte(c.text)}, c.lib: {Data: []byte(c.text)}}
		inst, err := Install(ctx, &Options{App: App{ID: testID, Name: "Pad"}, Files: files, Program: "app.exe"})
		if err != nil {
			t.Fatalf("version %d: %v", i, err)
		}
		for _, n := range []string{c.file, c.lib} {
			if b, err := os.ReadFile(filepath.Join(inst.Dir, filepath.FromSlash(n))); err != nil || string(b) != c.text {
				t.Errorf("version %d: %s: %q, %v", i, n, b, err)
			}
		}
	}
	if err := Uninstall(ctx, testID, nil); err != nil {
		t.Error(err)
	}
}
