package build

import (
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
