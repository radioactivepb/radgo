//go:build unix

package shellenv

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func shellenvNoPasswd(dir string) { passwdFile = filepath.Join(dir, "no-passwd") }

// shellenvFake writes a stand-in login shell to a temporary directory and
// returns its path. It logs its arguments to <dir>/args (one per line,
// appending, so the number of runs can be counted), runs body as its
// start-up file would (with $d set to the directory), then runs its -c command with /bin/sh.
func shellenvFake(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	sh := filepath.Join(dir, "fakesh")
	script := "#!/bin/sh\n" +
		"for a in \"$@\"; do printf '%s\\n' \"$a\" >> '" + dir + "/args'; done\n" +
		"for a in \"$@\"; do c=$a; done\n" +
		"d='" + dir + "'\n" +
		body + "\n" +
		"exec /bin/sh -c \"$c\"\n"
	if err := os.WriteFile(sh, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return sh
}

// shellenvRuns reports how many times the stand-in shell at sh ran.
func shellenvRuns(t *testing.T, sh string) int {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(filepath.Dir(sh), "args"))
	if errors.Is(err, os.ErrNotExist) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Count("\n"+string(b), "\n-l\n")
}

func shellenvNeedEnv0(t *testing.T) {
	t.Helper()
	if err := exec.Command("env", "-0").Run(); err != nil {
		t.Skip("no env -0 on this system:", err)
	}
}

func TestShellenvLoad(t *testing.T) {
	shellenvNeedEnv0(t)
	sh := shellenvFake(t, `
echo "Welcome! motd noise on stdout"
echo "noise on stderr" >&2
PATH=/opt/shellenv-test/bin:$PATH
SHELLENV_MULTI='line one
line two=x'
export PATH SHELLENV_MULTI
`)
	env, err := Load(context.Background(), &Options{Shell: sh})
	if err != nil {
		t.Fatal(err)
	}
	if p := lookup(env, "PATH"); !strings.HasPrefix(p, "/opt/shellenv-test/bin:") {
		t.Errorf("PATH = %q, want the start-up file's addition first", p)
	}
	if v := lookup(env, "SHELLENV_MULTI"); v != "line one\nline two=x" {
		t.Errorf("SHELLENV_MULTI = %q", v)
	}
	if v := lookup(env, "HOME"); v != os.Getenv("HOME") {
		t.Errorf("HOME = %q, want the inherited %q", v, os.Getenv("HOME"))
	}
	for _, kv := range env {
		if strings.Contains(kv, "motd") || strings.Contains(kv, "_SHELLENV_") {
			t.Errorf("noise or marker in the environment: %q", kv)
		}
	}
	b, _ := os.ReadFile(filepath.Join(filepath.Dir(sh), "args"))
	args := strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
	if len(args) != 4 || !slices.Equal(args[:3], []string{"-l", "-i", "-c"}) {
		t.Errorf("shell args = %q, want -l -i -c <command>", args)
	}
}

func TestShellenvLoadDefaultShell(t *testing.T) {
	shellenvNeedEnv0(t)
	sh := shellenvFake(t, "SHELLENV_FROM=env; export SHELLENV_FROM")
	t.Setenv("SHELL", sh)
	env, err := Load(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if lookup(env, "SHELLENV_FROM") != "env" {
		t.Error("$SHELL was not used")
	}
}

func TestShellenvPasswdShell(t *testing.T) {
	p := filepath.Join(t.TempDir(), "passwd")
	data := "root:x:0:0:root:/root:/bin/bash\n" +
		"bad line\n" +
		"ann:x:1000:1000:Ann:/home/ann:/usr/bin/fish\n" +
		"rel:x:1001:1001::/home/rel:fish\n"
	if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	for uid, want := range map[int]string{0: "/bin/bash", 1000: "/usr/bin/fish", 1001: "", 5: ""} {
		if got := passwdShell(p, uid); got != want {
			t.Errorf("passwdShell(%d) = %q, want %q", uid, got, want)
		}
	}
	if got := passwdShell(filepath.Join(t.TempDir(), "none"), 0); got != "" {
		t.Errorf("missing file: %q", got)
	}

	t.Setenv("SHELL", "")
	old := passwdFile
	passwdFile = p
	defer func() { passwdFile = old }()
	want := "/bin/sh"
	if s := passwdShell(p, os.Getuid()); s != "" {
		want = s
	}
	if got := shellPath(Options{}); got != want {
		t.Errorf("shellPath with no $SHELL = %q, want %q", got, want)
	}
}

func TestShellenvTimeout(t *testing.T) {
	// The start-up file hangs, with a background child holding stdout:
	// the whole group must be killed in time.
	sh := shellenvFake(t, "sleep 60 & sleep 60")
	start := time.Now()
	_, err := Load(context.Background(), &Options{Shell: sh, Timeout: 200 * time.Millisecond})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want DeadlineExceeded", err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("Load took %v after a 200ms limit", d)
	}
}

// shellenvBackground returns the pid a stand-in shell's start-up file
// wrote to <dir>/bgpid, and kills that process when the test ends in
// case Load left it running.
func shellenvBackground(t *testing.T, sh string) int {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(filepath.Dir(sh), "bgpid"))
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || pid <= 1 {
		t.Fatalf("bgpid %q", b)
	}
	t.Cleanup(func() { syscall.Kill(pid, syscall.SIGKILL) })
	return pid
}

// shellenvGone reports whether process pid has exited (no such process,
// or on Linux a zombie not yet reaped by its new parent), waiting up to
// a few seconds for the kill to land.
func shellenvGone(pid int) bool {
	for range 50 {
		if err := syscall.Kill(pid, 0); errors.Is(err, syscall.ESRCH) {
			return true
		}
		if b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat"); err == nil {
			// pid (comm) state ...
			if i := bytes.LastIndexByte(b, ')'); i >= 0 && i+2 < len(b) && b[i+2] == 'Z' {
				return true
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	return false
}

// On a timeout the whole process group dies, not just the shell: a
// background job of a start-up file is killed too (Setsid and the group
// kill in Cancel).
func TestShellenvTimeoutKillsGroup(t *testing.T) {
	sh := shellenvFake(t, `sleep 60 & echo $! > "$d/bgpid"; sleep 60`)
	_, err := Load(context.Background(), &Options{Shell: sh, Timeout: 300 * time.Millisecond})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want DeadlineExceeded", err)
	}
	if pid := shellenvBackground(t, sh); !shellenvGone(pid) {
		t.Errorf("background child %d of the start-up file still runs after the timeout", pid)
	}
}

// A background job that a start-up file leaves running holds the output
// pipe open after the shell exits; Load still returns the environment
// about a second later (WaitDelay), not when the job ends or the time
// limit passes.
func TestShellenvBackgroundJob(t *testing.T) {
	shellenvNeedEnv0(t)
	sh := shellenvFake(t, `sleep 60 & echo $! > "$d/bgpid"; SHELLENV_BG=1; export SHELLENV_BG`)
	start := time.Now()
	env, err := Load(context.Background(), &Options{Shell: sh, Timeout: 30 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Errorf("Load took %v with a background job holding the output open", d)
	}
	if lookup(env, "SHELLENV_BG") != "1" {
		t.Error("environment not read")
	}
	shellenvBackground(t, sh)
}

func TestShellenvCancel(t *testing.T) {
	sh := shellenvFake(t, "sleep 60")
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, cancel)
	if _, err := Load(ctx, &Options{Shell: sh}); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want Canceled", err)
	}
}

func TestShellenvTooLarge(t *testing.T) {
	sh := shellenvFake(t, "i=0; while [ $i -lt 200 ]; do echo 'xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx'; i=$((i+1)); done")
	_, err := Load(context.Background(), &Options{Shell: sh, MaxBytes: 1000})
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("err = %v, want ErrTooLarge", err)
	}
}

func TestShellenvNoEnv(t *testing.T) {
	for name, body := range map[string]string{
		"exits":      "exit 3",
		"no command": "exit 0",
	} {
		t.Run(name, func(t *testing.T) {
			sh := shellenvFake(t, body)
			if _, err := Load(context.Background(), &Options{Shell: sh}); !errors.Is(err, ErrNoEnv) {
				t.Errorf("err = %v, want ErrNoEnv", err)
			}
		})
	}
	if _, err := Load(context.Background(), &Options{Shell: "relative/sh"}); err == nil {
		t.Error("relative shell path accepted")
	}
	missing := filepath.Join(t.TempDir(), "missing")
	if _, err := Load(context.Background(), &Options{Shell: missing}); !errors.Is(err, ErrNoEnv) {
		t.Errorf("missing shell: err = %v, want ErrNoEnv", err)
	}
}

func TestShellenvEnvironCache(t *testing.T) {
	shellenvNeedEnv0(t)
	sh := shellenvFake(t, "SHELLENV_CACHED=1; export SHELLENV_CACHED")
	t.Setenv("SHELL", sh)
	Reset()
	defer Reset()
	ctx := context.Background()
	for range 3 {
		env, err := Environ(ctx)
		if err != nil || lookup(env, "SHELLENV_CACHED") != "1" {
			t.Fatalf("Environ: %v, SHELLENV_CACHED=%q", err, lookup(env, "SHELLENV_CACHED"))
		}
		env[0] = "MUTATED=1" // must not reach the cache
	}
	if n := shellenvRuns(t, sh); n != 1 {
		t.Errorf("shell ran %d times, want 1", n)
	}
	if env, _ := Environ(ctx); slices.Contains(env, "MUTATED=1") {
		t.Error("caller's change reached the cache")
	}
	Reset()
	if Getenv(ctx, "SHELLENV_CACHED") != "1" || shellenvRuns(t, sh) != 2 {
		t.Error("Reset did not make Environ run the shell again")
	}
}

func TestShellenvEnvironFailure(t *testing.T) {
	sh := shellenvFake(t, "exit 1")
	t.Setenv("SHELL", sh)
	Reset()
	defer Reset()
	env, err := Environ(context.Background())
	if !errors.Is(err, ErrNoEnv) {
		t.Fatalf("err = %v, want ErrNoEnv", err)
	}
	if !slices.Equal(env, os.Environ()) {
		t.Error("failed Environ did not fall back to os.Environ")
	}
	Environ(context.Background())
	if n := shellenvRuns(t, sh); n != 1 {
		t.Errorf("failing shell ran %d times, want 1 (failure cached)", n)
	}

	// A cancelled caller's failure is not cached.
	Reset()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Environ(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want Canceled", err)
	}
	if _, err := Environ(context.Background()); !errors.Is(err, ErrNoEnv) {
		t.Errorf("after a cancelled call: err = %v, want ErrNoEnv (shell run again)", err)
	}
}

func TestShellenvLookPath(t *testing.T) {
	shellenvNeedEnv0(t)
	bin := t.TempDir()
	tool := filepath.Join(bin, "shellenv-tool")
	if err := os.WriteFile(tool, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "shellenv-noexec"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	sh := shellenvFake(t, "PATH=:relative/bin:"+bin+":$PATH; export PATH")
	t.Setenv("SHELL", sh)
	Reset()
	defer Reset()
	ctx := context.Background()

	got, err := LookPath(ctx, "shellenv-tool")
	if err != nil || got != tool {
		t.Errorf("LookPath = %q, %v; want %q", got, err, tool)
	}
	if _, err := exec.LookPath("shellenv-tool"); err == nil {
		t.Error("test is wrong: the tool is on the process's own PATH")
	}
	for _, name := range []string{"shellenv-noexec", "shellenv-missing"} {
		_, err := LookPath(ctx, name)
		var ee *exec.Error
		if !errors.Is(err, exec.ErrNotFound) || !errors.As(err, &ee) || ee.Name != name {
			t.Errorf("LookPath(%q) err = %v, want *exec.Error ErrNotFound", name, err)
		}
	}
	// A path is checked, not searched.
	if got, err := LookPath(ctx, tool); err != nil || got != tool {
		t.Errorf("LookPath(abs) = %q, %v", got, err)
	}
}
