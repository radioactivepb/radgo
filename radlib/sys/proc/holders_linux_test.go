package proc

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
	"time"
)

const (
	holdMainExitEnv = "RADLIB_PROC_TEST_MAINEXIT" // the file to hold
	holdUnprivEnv   = "RADLIB_PROC_TEST_UNPRIV"
	holdNobody      = 65534
)

var holdMainExitFile *os.File

func init() {
	holdVerbs["nodump"] = func() {
		const prSetDumpable = 4
		if _, _, e := syscall.Syscall(syscall.SYS_PRCTL, prSetDumpable, 0, 0); e != 0 {
			fmt.Println("error:", e)
			os.Exit(2)
		}
	}
	// A helper whose main thread ends while the others run on. Only init
	// is sure to run on the main thread.
	name := os.Getenv(holdMainExitEnv)
	if name == "" {
		return
	}
	var err error
	if holdMainExitFile, err = os.Open(name); err != nil {
		os.Exit(2)
	}
	time.AfterFunc(procHelperLife, func() { os.Exit(3) })
	go func() {
		io.Copy(io.Discard, os.Stdin)
		os.Exit(0)
	}()
	fmt.Println("ready")
	syscall.Syscall(syscall.SYS_EXIT, 0, 0, 0) // this thread only
}

func TestHoldersMainThreadEnded(t *testing.T) {
	dir := holdDir(t)
	file := holdFile(t, filepath.Join(dir, "file"))
	pid := holdStart(t, dir, func(c *exec.Cmd) {
		c.Env = append(os.Environ(), holdMainExitEnv+"="+file)
	})
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if p, err := Find(pid); err == nil && p.Zombie {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the main thread did not end")
		}
	}
	holders, _ := holdersOf(t, dir)
	if got := holdPaths(holders, pid); !slices.Equal(got, []string{dir, file}) {
		t.Errorf("paths %q, want %q", got, []string{dir, file})
	}
}

// TestHoldersUnreadable: a process of the caller's that cannot be read
// makes the answer incomplete, and another user's is neither listed nor
// counted. Root can read everything, so run as root the test runs itself
// again as nobody.
func TestHoldersUnreadable(t *testing.T) {
	if os.Geteuid() == 0 {
		holdAsNobody(t)
		return
	}
	dir := holdDir(t)
	plain := holdStart(t, dir, nil)
	holders, complete := holdersOf(t, dir)
	if holdPaths(holders, plain) == nil {
		t.Fatal("the plain helper is not listed")
	}
	// Run by this test, nobody has no other processes, so all are read.
	// A desktop user may well have some that cannot be.
	if os.Getenv(holdUnprivEnv) != "" && !complete && !holdOthers(t, plain) {
		t.Error("incomplete with every process readable")
	}
	hidden := holdStart(t, dir, nil, "nodump")
	holders, complete = holdersOf(t, dir)
	if complete {
		t.Error("complete, with a non-dumpable process")
	}
	if holdPaths(holders, plain) == nil || holdPaths(holders, hidden) != nil {
		t.Errorf("holders %+v", holders)
	}
}

func holdAsNobody(t *testing.T) {
	// The test binary and t.TempDir are closed to other users.
	shared, err := os.MkdirTemp("", "holders")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(shared) })
	if err := os.Chmod(shared, 0o777|os.ModeSticky); err != nil {
		t.Fatal(err)
	}
	self, err := os.ReadFile("/proc/self/exe")
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(shared, "test.bin")
	if err := os.WriteFile(bin, self, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(bin, 0o755); err != nil { // whatever the umask
		t.Fatal(err)
	}
	asNobody := &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: holdNobody, Gid: holdNobody}}

	// Root does not see nobody's processes.
	theirs := exec.Command(bin, "-test.run=^TestHoldersHelper$")
	theirs.Dir = shared
	theirs.Env = append(os.Environ(), holdEnv+"=1")
	theirs.SysProcAttr = asNobody
	in, err := theirs.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := theirs.Start(); err != nil {
		t.Skip("cannot run as another user:", err)
	}
	defer func() { in.Close(); theirs.Wait() }()
	holders, _ := holdersOf(t, shared)
	if holdPaths(holders, theirs.Process.Pid) != nil {
		t.Error("another user's process is listed")
	}

	c := exec.Command(bin, "-test.run=^TestHoldersUnreadable$", "-test.v")
	c.Dir = shared
	c.Env = append(os.Environ(), holdUnprivEnv+"=1", "TMPDIR="+shared, "GOTMPDIR="+shared)
	c.SysProcAttr = asNobody
	out, err := c.CombinedOutput()
	t.Logf("as nobody:\n%s", out)
	if err != nil {
		t.Error(err)
	}
}

func TestHoldersMapsLine(t *testing.T) {
	for _, c := range []struct {
		line string
		ino  uint64
		path string
	}{
		{"7f00-7f01 r-xp 00000000 08:01 42      /usr/lib/libc.so.6", 42, "/usr/lib/libc.so.6"},
		{"7f00-7f01 rw-s 00001000 00:2e 7 /a b/two  words\\012line (deleted)", 7, "/a b/two  words\nline (deleted)"},
		{"7f00-7f01 rw-p 00000000 00:00 0 ", 0, ""},
		{"7ffd-7ffe rw-p 00000000 00:00 0                          [stack]", 0, ""},
		{"", 0, ""},
		{"garbage", 0, ""},
	} {
		ino, path, ok := parseMapsLine(c.line)
		if ino != c.ino || path != c.path || ok != (c.path != "") {
			t.Errorf("parseMapsLine(%q) = %d, %q, %v", c.line, ino, path, ok)
		}
	}
}

// holdOthers reports whether the caller has processes besides this one and
// the helper, any of which may be one that cannot be read.
func holdOthers(t *testing.T, helper int) bool {
	list, err := List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	me, err := Find(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	return slices.ContainsFunc(list, func(p Process) bool {
		return p.User == me.User && p.PID != me.PID && p.PID != helper
	})
}
