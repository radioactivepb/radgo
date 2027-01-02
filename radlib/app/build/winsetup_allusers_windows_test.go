package build

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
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
	"git.radon.win/radon/radgo/radlib/internal/setuppack"
	"git.radon.win/radon/radgo/radlib/sys/assoc"
	"git.radon.win/radon/radgo/radlib/sys/elevate"
	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// TestWindowsSetupAllUsersRuns builds setup programs for all users and
// runs them: install, update over the running program, a refused
// downgrade, uninstall, and what somebody without administrator rights may
// have changed around them. It writes to Program Files, the common Start
// menu and HKEY_LOCAL_MACHINE, so it runs only where it is asked for
// (GitHub's runners) and with administrator rights.
func TestWindowsSetupAllUsersRuns(t *testing.T) {
	if os.Getenv("RADGO_TEST_ALL_USERS") == "" {
		t.Skip("installs for all users: set RADGO_TEST_ALL_USERS to run it")
	}
	if !privilege.Elevated() {
		t.Skip("needs administrator rights")
	}
	dir := radgoModule(t)
	writeFile(t, filepath.Join(dir, "cmd/hello/main.go"), setupProgram)
	writeFile(t, filepath.Join(dir, "assets/a.txt"), "a")
	name := fmt.Sprintf("radgo all users test %d", os.Getpid())
	id := fmt.Sprintf("radgo.test.allusers%d", os.Getpid())
	scheme := fmt.Sprintf("radgo-all-users-%d", os.Getpid())
	setups := map[string]string{}
	for _, v := range []string{"1.0", "1.1"} {
		files := map[string]string{"data": "assets"}
		if v == "1.0" {
			files["old/only.txt"] = "README"
		}
		b, _ := newTest(t, dir, "-Dversion="+v, "setup")
		exe := b.Exe("hello", "./cmd/hello", &ExeOptions{Targets: []Target{Host()}, LDFlags: []string{"-X main.version=" + v}})
		s := b.WindowsInstaller("setup", exe, &pack.App{ID: id, Name: name, Developer: "radgo tests", Summary: "a test",
			Types: assoc.Types{Schemes: []string{scheme}}}, &WindowsInstallerOptions{Files: files, AllUsers: true})
		if err := b.Run(context.Background()); err != nil {
			t.Fatal(err)
		}
		setups[v] = s.OutputPaths()[0]
	}
	// The environment is the caller's, so it is a hostile one: what a user
	// can set before the prompt must not steer the program.
	trap := t.TempDir()
	run := func(want int, exe string, args ...string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, exe, args...)
		cmd.Dir = trap
		cmd.Env = append(os.Environ(), "TEMP="+trap, "TMP="+trap, "ProgramFiles="+trap, "ProgramW6432="+trap, "ProgramData="+trap, "ALLUSERSPROFILE="+trap, "SystemRoot="+trap, "windir="+trap)
		out, err := cmd.CombinedOutput()
		if cmd.ProcessState == nil {
			t.Fatal(err)
		}
		if got := cmd.ProcessState.ExitCode(); got != want {
			t.Fatalf("%s %q: exit code %d, want %d\n%s", filepath.Base(exe), args, got, want, out)
		}
		if ents, _ := os.ReadDir(trap); len(ents) != 0 {
			t.Errorf("%s %q wrote %v where its environment pointed", filepath.Base(exe), args, ents)
		}
	}

	programs, err := win32.SHGetKnownFolderPath(&win32.FOLDERID_ProgramFiles, win32.KF_FLAG_DONT_VERIFY)
	if err != nil {
		t.Fatal(err)
	}
	menu, err := win32.SHGetKnownFolderPath(&win32.FOLDERID_CommonPrograms, win32.KF_FLAG_DONT_VERIFY)
	if err != nil {
		t.Fatal(err)
	}
	if err := elevate.CheckFolder(programs); err != nil {
		t.Errorf("CheckFolder: %v", err)
	}
	folder := filepath.Join(programs, name)
	target, un := filepath.Join(folder, name+".exe"), filepath.Join(folder, "uninstall.exe")
	lnk := filepath.Join(menu, name+".lnk")
	key := `Software\Microsoft\Windows\CurrentVersion\Uninstall\` + id
	t.Cleanup(func() { // for a test that failed half way
		if inst, err := install.FindAllUsers(id, name); err == nil && inst != nil {
			t.Log("cleaning up:", install.UninstallAllUsers(context.Background(), id, name, nil))
		}
	})
	t.Cleanup(func() { // before the clean-up above: what a failure left
		if !t.Failed() {
			return
		}
		inst, err := install.FindAllUsers(id, name)
		t.Logf("installed: %+v, %v", inst, err)
		_ = filepath.WalkDir(folder, func(p string, _ fs.DirEntry, err error) error {
			t.Logf("left: %s %v", p, err)
			return nil
		})
		away, _ := filepath.Glob(filepath.Join(programs, ".radgo-*"))
		t.Logf("moved away: %q", away)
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
		if b, err := exec.Command(target, out).CombinedOutput(); err != nil {
			t.Fatalf("the installed program: %v\n%s", err, b)
		}
		if b, _ := os.ReadFile(out); string(b) != want {
			t.Errorf("the installed program is version %q, want %q", b, want)
		}
		if v, err := win32.RegString(win32.HKEY_LOCAL_MACHINE, key, "DisplayVersion"); err != nil || v != want {
			t.Errorf("DisplayVersion %q, %v, want %q", v, err, want)
		}
	}
	nothing := func() {
		t.Helper()
		there(false, folder, lnk)
		if _, err := win32.RegString(win32.HKEY_LOCAL_MACHINE, key, "DisplayName"); !errors.Is(err, syscall.ERROR_FILE_NOT_FOUND) {
			t.Errorf("an Installed apps entry: %v", err)
		}
		if _, err := win32.RegString(win32.HKEY_LOCAL_MACHINE, `Software\Classes\`+scheme, "URL Protocol"); !errors.Is(err, syscall.ERROR_FILE_NOT_FOUND) {
			t.Errorf("the scheme is registered: %v", err)
		}
	}

	// A setup program with one byte of the payload changed installs
	// nothing, and one with another payload behind it installs its own.
	good, err := os.ReadFile(setups["1.0"])
	if err != nil {
		t.Fatal(err)
	}
	start, size := innerZip(t, good)
	bad := bytes.Clone(good)
	bad[start+size/2] ^= 1
	p := filepath.Join(t.TempDir(), "bad.exe")
	if err := os.WriteFile(p, bad, 0o755); err != nil {
		t.Fatal(err)
	}
	run(1, p, "--silent")
	nothing()
	run(87, setups["1.0"], "--silent", "--desktop")
	run(87, setups["1.0"], "--silent", "--id", id)
	run(87, setups["1.0"], "--silent", "--uninstall")
	nothing()

	other := filepath.Join(t.TempDir(), "other.exe")
	evil := filepath.Join(t.TempDir(), "evil.txt")
	writeFile(t, evil, "evil")
	if err := setuppack.Append(other, setups["1.0"], &setuppack.Manifest{Format: 1, ID: id, Name: name, Version: "6.6", Program: "a.exe"},
		[]setuppack.File{{Name: "a.exe", Path: evil}}, time.Unix(1e9, 0)); err != nil {
		t.Fatal(err)
	}
	run(0, other, "--silent")
	version("1.0")
	there(true, target, un, filepath.Join(folder, "data", "a.txt"), filepath.Join(folder, "old", "only.txt"), lnk)
	for _, p := range []string{folder, filepath.Join(folder, "data")} {
		if err := elevate.CheckFolder(p); err != nil {
			t.Errorf("CheckFolder: %v", err)
		}
	}
	// Everybody can run the program and read its files.
	for _, p := range []string{target, un, filepath.Join(folder, "data", "a.txt"), lnk} {
		out, err := exec.Command("icacls", p).CombinedOutput()
		if err != nil || !regexp.MustCompile(`(?i)Users:(\(I\))?\(RX\)`).Match(out) || strings.Contains(string(out), "Users:(I)(F)") {
			t.Errorf("access to %s: %v\n%s", p, err, out)
		}
	}
	if cmd, err := win32.RegString(win32.HKEY_LOCAL_MACHINE, `Software\Classes\`+scheme+`\shell\open\command`, ""); err != nil || !strings.Contains(cmd, target) {
		t.Errorf("the scheme's command: %q, %v", cmd, err)
	}

	// The program runs: an update works.
	start1 := func() (stop func()) {
		app := exec.Command(target)
		app.Dir = t.TempDir()
		if err := app.Start(); err != nil {
			t.Fatal(err)
		}
		return func() { app.Process.Kill(); app.Wait() }
	}
	stop := start1()
	defer stop()
	run(0, setups["1.1"], "--silent")
	version("1.1")
	there(false, filepath.Join(folder, "old"))
	run(1638, setups["1.0"], "--silent")
	version("1.1")
	run(0, setups["1.0"], "--silent", "--allow-downgrade")
	version("1.0")
	stop()

	// uninstall.exe in another folder, beside a record of the user's own,
	// does not look at that one.
	fake := filepath.Join(t.TempDir(), name)
	victim := filepath.Join(fake, "victim.txt")
	writeFile(t, victim, "v")
	record, err := os.ReadFile(filepath.Join(folder, ".radgo-setup.json"))
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(fake, ".radgo-setup.json"), strings.Replace(string(record), `"uninstall.exe"`, `"uninstall.exe", "victim.txt"`, 1))
	b, err := os.ReadFile(un)
	if err != nil {
		t.Fatal(err)
	}
	copied := filepath.Join(fake, "uninstall.exe")
	if err := os.WriteFile(copied, b, 0o755); err != nil {
		t.Fatal(err)
	}
	run(1, copied, "--silent")
	there(true, victim, target, lnk)
	version("1.0")

	// The entry's own command line, while a user reads a file of the program
	// and lets nobody move it: it can be tried again.
	quiet, err := win32.RegString(win32.HKEY_LOCAL_MACHINE, key, "QuietUninstallString")
	if err != nil {
		t.Fatal(err)
	}
	args, ok := strings.CutPrefix(quiet, `"`+un+`" `)
	if !ok {
		t.Fatalf("QuietUninstallString %s", quiet)
	}
	held, err := syscall.CreateFile(win32.UTF16Ptr(filepath.Join(folder, "data", "a.txt")), syscall.GENERIC_READ, syscall.FILE_SHARE_READ, nil, syscall.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	run(32, un, strings.Fields(args)...)
	syscall.CloseHandle(held)
	there(false, target, lnk)
	there(true, un, filepath.Join(folder, "data", "a.txt"))
	run(0, setups["1.0"], "--silent") // repairs it
	version("1.0")
	run(0, un, strings.Fields(args)...)
	nothing()

	// Again, over whatever is left, and with the window.
	window(t, 0, setups["1.1"], name+" Setup", []step{{tdmClickButton, 100, func() bool {
		inst, err := install.FindAllUsers(id, name)
		return err == nil && inst != nil && !inst.Partial && inst.Version == "1.1"
	}}})
	version("1.1")
	stop = start1()
	run(32, un, strings.Fields(args)...)
	version("1.1")
	stop()
	run(0, un, strings.Fields(args)...)
	nothing()

	// The only thing that is left is the last uninstall.exe, until the
	// next restart or setup program: its own process ran from it.
	left, err := filepath.Glob(filepath.Join(programs, ".radgo-*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 1 {
		t.Errorf("left in Program Files: %q, want one file", left)
	}
	for _, p := range left {
		if err := os.Remove(p); err != nil {
			t.Error(err)
		}
	}
}
