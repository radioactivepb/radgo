package service

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

func TestEscapeArgMatchesSyscall(t *testing.T) {
	for _, s := range []string{"", "a", "a b", `a"b`, `a\`, `a\"`, `\\x\`, "\t", `C:\my dir\`} {
		if got, want := escapeArg(s), syscall.EscapeArg(s); got != want {
			t.Errorf("escapeArg(%q) = %q, syscall.EscapeArg %q", s, got, want)
		}
	}
}

func TestWindowsTaskMissing(t *testing.T) {
	ctx := context.Background()
	info, err := Query(ctx, User, "org.radgo.does-not-exist")
	if err != nil || info.State != NotInstalled {
		t.Errorf("Query User = %+v, %v", info, err)
	}
	for op, f := range map[string]func(context.Context, Scope, string) error{"Start": Start, "Stop": Stop, "Reload": Reload, "Uninstall": Uninstall} {
		if err := f(ctx, User, "org.radgo.does-not-exist"); !errors.Is(err, ErrNotInstalled) {
			t.Errorf("%s of no task = %v", op, err)
		}
	}
	err = Install(ctx, Config{Name: "x", Exec: []string{`C:\x.exe`}, Env: []string{"A=1"}})
	if !errors.Is(err, ErrUnsupported) {
		t.Errorf("Install User with Env = %v", err)
	}
}

func TestWindowsQueryMissing(t *testing.T) {
	info, err := Query(context.Background(), System, "org.radgo.does-not-exist")
	if err != nil || info.State != NotInstalled {
		t.Errorf("Query = %+v, %v", info, err)
	}
}

func TestWindowsExecSafe(t *testing.T) {
	if err := checkWinExecSafe(`C:\Users\Public\x.exe`); !errors.Is(err, ErrUnsafeExec) {
		t.Errorf("checkWinExecSafe(Public) = %v", err)
	}
	pf, err := regString64(win32.HKEY_LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows\CurrentVersion`, "ProgramFilesDir")
	if err != nil {
		t.Skip("no ProgramFilesDir:", err)
	}
	// A missing program is refused; the e2e test installs a real one.
	if err := checkWinExecSafe(pf + `\radgo-does-not-exist\app.exe`); err == nil {
		t.Error("checkWinExecSafe(missing program) = nil")
	}
}

func TestReloadErr(t *testing.T) {
	for code, want := range map[syscall.Errno]error{1052: ErrNoReload, 1062: ErrNotRunning, 5: ErrNeedsElevation} {
		if err := reloadErr(code); !errors.Is(err, want) {
			t.Errorf("reloadErr(%d) = %v, want %v", code, err, want)
		}
	}
	if err := Reload(context.Background(), System, "org.radgo.none"); !errors.Is(err, ErrNotInstalled) {
		t.Errorf("Reload of no service = %v, want ErrNotInstalled", err)
	}
}

func TestE2EWindows(t *testing.T) {
	if os.Getenv("RADLIB_SERVICE_E2E") != "1" {
		t.Skip("set RADLIB_SERVICE_E2E=1 to run against the real SCM (as administrator)")
	}
	ctx := context.Background()
	if m, err := openSCM(scManagerConnect | scManagerCreateService); err != nil {
		t.Skip("needs an administrator:", err)
	} else {
		m.close()
	}
	pf, err := regString64(win32.HKEY_LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows\CurrentVersion`, "ProgramFilesDir")
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(pf, "radgo-service-e2e")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	prog := filepath.Join(dir, "e2e.exe")
	if err := os.WriteFile(prog, b, 0o755); err != nil {
		t.Fatal(err)
	}
	// With UAC off (as on the GitHub runners) new files belong to the
	// user, not to Administrators, and the inherited CREATOR OWNER entry
	// gives that user full access: hand both to Administrators, as an
	// elevated installer's files are.
	for _, args := range [][]string{{dir, "/setowner", "*S-1-5-32-544", "/T", "/C", "/Q"}, {dir, "/reset", "/T", "/C", "/Q"}} {
		if out, err := exec.Command("icacls", args...).CombinedOutput(); err != nil {
			t.Fatalf("icacls %v: %v\n%s", args, err, out)
		}
	}
	const name = "org.radgo.e2e"
	c := Config{Name: name, DisplayName: "radgo e2e", Description: "radgo sys/service end-to-end test",
		Exec: []string{prog, "-test.run=^$"}, Env: []string{"SERVICE_TEST_CHILD=service"}, Scope: System, Reload: true}
	if err := Install(ctx, c); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { Uninstall(ctx, System, name) })
	if err := Install(ctx, c); err != nil {
		t.Fatalf("second Install: %v", err)
	}
	if err := Start(ctx, System, name); err != nil {
		t.Fatal(err)
	}
	info := waitState(t, System, name, Running)
	if info.PID == 0 || !info.AutoStart {
		t.Errorf("Query = %+v", info)
	}
	found := false
	for i := 0; i < 50 && !found; i++ {
		out, _ := exec.Command("wevtutil", "qe", "Application", "/q:*[System[Provider[@Name='"+name+"']]]", "/c:5", "/rd:true", "/f:text").Output()
		found = strings.Contains(string(out), "e2e started") && strings.Contains(string(out), "tick=1")
		if !found {
			sleepCtx(ctx, 200e6)
		}
	}
	if !found {
		t.Error("no Event Log entry with tick=1")
	}
	checkReload(t, System, name, "Event Log", func() string {
		out, _ := exec.Command("wevtutil", "qe", "Application", "/q:*[System[Provider[@Name='"+name+"']]]", "/c:5", "/rd:true", "/f:text").Output()
		return string(out)
	})
	if err := Stop(ctx, System, name); err != nil {
		t.Fatal(err)
	}
	info = waitState(t, System, name, Stopped)
	if !info.ExitKnown || info.ExitCode != 0 {
		t.Errorf("Query after Stop = %+v", info)
	}
	if err := Reload(ctx, System, name); !errors.Is(err, ErrNotRunning) {
		t.Errorf("Reload when stopped = %v, want ErrNotRunning", err)
	}
	if err := Uninstall(ctx, System, name); err != nil {
		t.Fatal(err)
	}
	waitState(t, System, name, NotInstalled)
	if _, err := regString(win32.HKEY_LOCAL_MACHINE, eventLogKey+name, "EventMessageFile"); err == nil {
		t.Error("event source left behind")
	}
}
