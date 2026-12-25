package proc

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// The tests start copies of the test binary as helper processes (see
// procHelper) and only ever signal those. Every helper exits on its own
// after procHelperLife, so a failed test leaves nothing running for long.

const procHelperEnv = "RADLIB_PROC_TEST_HELPER"

const procHelperLife = 60 * time.Second

// procHelperOutEnv names a file for a helper whose standard output the
// test cannot read (one started through another program): the helper
// writes its own PID there as the first line, then what it prints. The
// helpers it starts in turn don't get it.
const procHelperOutEnv = "RADLIB_PROC_TEST_HELPER_OUT"

func TestMain(m *testing.M) {
	if mode := os.Getenv(procHelperEnv); mode != "" {
		if out := os.Getenv(procHelperOutEnv); out != "" {
			os.Unsetenv(procHelperOutEnv)
			f, err := os.Create(out)
			if err != nil {
				os.Exit(4)
			}
			fmt.Fprintln(f, os.Getpid())
			os.Stdout = f
		}
		procHelper(mode)
		return
	}
	os.Exit(m.Run())
}

// procHelperModes holds the helper modes of a single system.
var procHelperModes = map[string]func(){}

// procHelper runs a helper mode, and prints one line once it is set up
// ("ready", or the PIDs of the helpers it started):
//
//	sleep          sleep
//	launch         start a sleeper with StartDetached, print its PID, exit
//	launchwait     the same, once a line has come on stdin
//	succeed        exit with status 0
//	complain       say why on stderr and exit with status 1
//	ignoreterm     ignore SIGTERM, then sleep
//	tree:N:MODE    start N helpers in MODE, print their PIDs, wait
//	escape:MODE    start one helper in MODE in a new session (Unix),
//	               print its PID, wait
//	orphan:MODE    start one helper in MODE, print its PID, exit at once
//	               (the helper is reparented but stays in the group)
//
// and the modes in procHelperModes.
func procHelper(mode string) {
	go func() {
		time.Sleep(procHelperLife)
		os.Exit(3)
	}()
	switch {
	case mode == "sleep":
		fmt.Println("ready")
	case mode == "launch", mode == "launchwait":
		if mode == "launchwait" {
			bufio.NewReader(os.Stdin).ReadString('\n')
		}
		c := procHelperCmd("sleep")
		if err := StartDetached(context.Background(), c, &DetachOptions{Wait: 100 * time.Millisecond}); err != nil {
			fmt.Println("error", err)
			os.Exit(2)
		}
		fmt.Println(c.Process.Pid)
		os.Exit(0)
	case mode == "succeed":
		os.Exit(0)
	case mode == "complain":
		fmt.Fprintln(os.Stderr, "cannot do that")
		os.Exit(1)
	case mode == "ignoreterm":
		signal.Ignore(syscall.SIGTERM)
		fmt.Println("ready")
	case strings.HasPrefix(mode, "orphan:"):
		c := procHelperCmd(strings.TrimPrefix(mode, "orphan:"))
		out, err := c.StdoutPipe()
		if err == nil {
			err = c.Start()
		}
		if err == nil {
			_, err = bufio.NewReader(out).ReadString('\n')
		}
		if err != nil {
			fmt.Println("error", err)
			os.Exit(2)
		}
		fmt.Println(c.Process.Pid)
		os.Exit(0)
	case strings.HasPrefix(mode, "tree:"), strings.HasPrefix(mode, "escape:"):
		n, sub := 1, strings.TrimPrefix(mode, "escape:")
		if strings.HasPrefix(mode, "tree:") {
			parts := strings.SplitN(strings.TrimPrefix(mode, "tree:"), ":", 2)
			n, _ = strconv.Atoi(parts[0])
			sub = parts[1]
			if sub == "ignoreterm" {
				signal.Ignore(syscall.SIGTERM)
			}
		}
		var pids []string
		for i := 0; i < n; i++ {
			c := procHelperCmd(sub)
			if strings.HasPrefix(mode, "escape:") {
				procSetsid(c)
			}
			out, err := c.StdoutPipe()
			if err == nil {
				err = c.Start()
			}
			if err == nil {
				// Wait until the child has set itself up.
				_, err = bufio.NewReader(out).ReadString('\n')
			}
			if err != nil {
				fmt.Println("error", err)
				os.Exit(2)
			}
			pids = append(pids, strconv.Itoa(c.Process.Pid))
			go c.Wait()
		}
		fmt.Println(strings.Join(pids, " "))
	case procHelperModes[mode] != nil:
		procHelperModes[mode]()
	default:
		os.Exit(2)
	}
	select {}
}

func procHelperCmd(mode string) *exec.Cmd {
	exe, err := os.Executable()
	if err != nil {
		panic(err)
	}
	c := exec.Command(exe, "-test.run=^$")
	c.Env = append(os.Environ(), procHelperEnv+"="+mode)
	return c
}

// procReadPIDs reads the line of PIDs a tree helper prints.
func procReadPIDs(t *testing.T, r io.Reader) []int {
	t.Helper()
	line, err := bufio.NewReader(r).ReadString('\n')
	if err != nil {
		t.Fatalf("reading helper PIDs: %v", err)
	}
	var out []int
	if line == "ready\n" {
		return nil
	}
	for _, f := range strings.Fields(line) {
		n, err := strconv.Atoi(f)
		if err != nil {
			t.Fatalf("helper said %q", line)
		}
		out = append(out, n)
	}
	return out
}

// procAlive reports whether pid is a live (non-zombie) process.
func procAlive(pid int) bool {
	p, err := Find(pid)
	// macOS tells nothing but the PID of a zombie, which is what an ended
	// helper is until this process has collected it.
	return err == nil && !p.Zombie && !(runtime.GOOS == "darwin" && p.Start.IsZero())
}

// procStartGroup starts a helper tree in a Group and returns it with
// the children's PIDs; cleanup kills it.
func procStartGroup(t *testing.T, mode string) (*Group, []int) {
	t.Helper()
	c := procHelperCmd(mode)
	// Not StdoutPipe: Start's wait for a helper that exits at once may
	// close that before it is read.
	out, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	c.Stdout = w
	g, err := Start(c)
	w.Close()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		g.Kill()
		g.Wait(context.Background())
		g.Close()
	})
	return g, procReadPIDs(t, out)
}

func procSkipUnsupported(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" && runtime.GOOS != "windows" {
		t.Skip("not supported on " + runtime.GOOS)
	}
}

func TestProcListSelf(t *testing.T) {
	procSkipUnsupported(t)
	list, err := List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var me *Process
	for i := range list {
		if i > 0 && list[i-1].PID >= list[i].PID {
			t.Fatalf("not in PID order at %d", i)
		}
		if list[i].PID == os.Getpid() {
			me = &list[i]
		}
	}
	if me == nil {
		t.Fatal("own process not listed")
	}
	if me.PPID != os.Getppid() {
		t.Errorf("PPID = %d, want %d", me.PPID, os.Getppid())
	}
	// The system may give the path with symlinks resolved (macOS:
	// /private/var/... for $TMPDIR under /var), os.Executable as run.
	exe, _ := os.Executable()
	if me.Exe != exe && !procSameFile(me.Exe, exe) {
		t.Errorf("Exe = %q, want %q", me.Exe, exe)
	}
	if len(me.Args) != len(os.Args) || me.Args[len(me.Args)-1] != os.Args[len(os.Args)-1] {
		t.Errorf("Args = %q, want %q", me.Args, os.Args)
	}
	if runtime.GOOS != "windows" && me.UID != os.Getuid() {
		t.Errorf("UID = %d, want %d", me.UID, os.Getuid())
	}
	if me.User == "" {
		t.Error("User empty")
	}
	if me.Name == "" || !strings.HasPrefix(filepath.Base(exe), me.Name[:min(len(me.Name), 15)]) {
		t.Errorf("Name = %q for %q", me.Name, exe)
	}
	if age := time.Since(me.Start); age < 0 || age > time.Hour {
		t.Errorf("Start = %v (age %v)", me.Start, age)
	}
	if me.RSS == 0 {
		t.Error("RSS = 0")
	}
	if me.Zombie {
		t.Error("own process is a zombie")
	}
	f, err := Find(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	if f.PID != me.PID || !f.Start.Equal(me.Start) || f.Exe != me.Exe {
		t.Errorf("Find = %+v, List = %+v", f, *me)
	}
}

func TestProcListCanceled(t *testing.T) {
	procSkipUnsupported(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := List(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

func TestProcFindMissing(t *testing.T) {
	procSkipUnsupported(t)
	for _, pid := range []int{-1, 1 << 30} {
		_, err := Find(pid)
		if !errors.Is(err, ErrNotFound) || !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("Find(%d) = %v, want ErrNotFound", pid, err)
		}
	}
	if _, err := Cwd(1 << 30); !errors.Is(err, ErrNotFound) {
		t.Errorf("Cwd = %v, want ErrNotFound", err)
	}
	if err := EndTree(context.Background(), 1<<30, time.Second); err != nil {
		t.Errorf("EndTree on a missing PID = %v", err)
	}
	if err := WaitExit(context.Background(), 1<<30); err != nil {
		t.Errorf("WaitExit on a missing PID = %v", err)
	}
}

// TestProcNonPositivePID: PIDs of zero or less name no process. EndTree
// and WaitExit return nil at once and Find and Cwd return ErrNotFound;
// on macOS EndTree(0) used to reach kill(0) and end the caller's own
// process group, on Windows pid 0 is the System Idle Process (#549).
func TestProcNonPositivePID(t *testing.T) {
	procSkipUnsupported(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, pid := range []int{0, -1, -2} {
		if err := EndTree(ctx, pid, 0); err != nil {
			t.Errorf("EndTree(%d) = %v", pid, err)
		}
		if err := WaitExit(ctx, pid); err != nil {
			t.Errorf("WaitExit(%d) = %v", pid, err)
		}
		if _, err := Find(pid); !errors.Is(err, ErrNotFound) {
			t.Errorf("Find(%d) = %v, want ErrNotFound", pid, err)
		}
		if _, err := Cwd(pid); !errors.Is(err, ErrNotFound) {
			t.Errorf("Cwd(%d) = %v, want ErrNotFound", pid, err)
		}
		if err := sendSignal(Process{PID: pid}, false); err != nil {
			t.Errorf("sendSignal(%d) = %v", pid, err)
		}
		if err := signalCheck(Process{PID: pid}); err == nil {
			t.Errorf("signalCheck(%d) = nil: the process-group path was taken", pid)
		}
	}
}

func TestProcCwdAndArgs(t *testing.T) {
	procSkipUnsupported(t)
	dir := t.TempDir()
	if d, err := filepath.EvalSymlinks(dir); err == nil {
		dir = d
	}
	c := procHelperCmd("sleep")
	c.Args = append(c.Args, "with space", "")
	c.Dir = dir
	g, err := Start(c)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		g.Kill()
		g.Wait(context.Background())
		g.Close()
	}()
	got, err := Cwd(g.PID())
	if err != nil {
		t.Fatal(err)
	}
	if got != dir {
		t.Errorf("Cwd = %q, want %q", got, dir)
	}
	p, err := Find(g.PID())
	// Linux tells Start that the program runs a moment before
	// /proc/PID/cmdline has its arguments.
	for end := time.Now().Add(10 * time.Second); err == nil && len(p.Args) == 0 && time.Now().Before(end); {
		time.Sleep(time.Millisecond)
		p, err = Find(g.PID())
	}
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Args) == 0 || !reflect.DeepEqual(p.Args[1:], c.Args[1:]) {
		t.Errorf("Args = %q, want %q", p.Args, c.Args)
	}
	if p.PPID != os.Getpid() {
		t.Errorf("PPID = %d, want %d", p.PPID, os.Getpid())
	}
	if runtime.GOOS != "windows" && p.PGID != p.PID {
		t.Errorf("PGID = %d, want own group %d", p.PGID, p.PID)
	}
}

func TestProcGroupStopGraceful(t *testing.T) {
	procSkipUnsupported(t)
	if runtime.GOOS == "windows" {
		t.Skip("console helpers end only when forced on Windows")
	}
	g, kids := procStartGroup(t, "tree:3:sleep")
	list, err := List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	ds := Descendants(list, g.PID())
	if len(ds) != 3 {
		t.Fatalf("Descendants = %d processes, want 3", len(ds))
	}
	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := g.Stop(ctx, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("graceful stop took %v; SIGTERM should end the helpers at once", d)
	}
	for _, k := range kids {
		if procAlive(k) {
			t.Errorf("child %d still running", k)
		}
	}
	var ee *exec.ExitError
	if err := g.Wait(ctx); !errors.As(err, &ee) {
		t.Errorf("Wait = %v, want an ExitError for SIGTERM", err)
	}
}

func TestProcGroupStopForced(t *testing.T) {
	procSkipUnsupported(t)
	g, kids := procStartGroup(t, "tree:2:ignoreterm")
	const grace = 300 * time.Millisecond
	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := g.Stop(ctx, grace); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && time.Since(start) < grace {
		t.Errorf("stopped after %v, before the grace period", time.Since(start))
	}
	for _, k := range kids {
		if procAlive(k) {
			t.Errorf("child %d still running", k)
		}
	}
	select {
	case <-g.Done():
	default:
		t.Error("Done not closed after Stop")
	}
}

func TestProcGroupKillWaitClose(t *testing.T) {
	procSkipUnsupported(t)
	g, kids := procStartGroup(t, "tree:1:sleep")
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := g.Wait(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Wait = %v, want DeadlineExceeded", err)
	}
	if err := g.Kill(); err != nil {
		t.Fatal(err)
	}
	if err := g.Wait(context.Background()); err == nil {
		t.Error("Wait after Kill = nil, want an exit error")
	}
	ctx2, cancel2 := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel2()
	if err := WaitExit(ctx2, kids[0]); err != nil {
		t.Errorf("child: %v", err)
	}
	if err := g.Close(); err != nil {
		t.Fatal(err)
	}
	if err := g.Close(); err != nil {
		t.Errorf("second Close = %v", err)
	}
	if err := g.Stop(context.Background(), 0); !errors.Is(err, ErrClosed) {
		t.Errorf("Stop after Close = %v, want ErrClosed", err)
	}
	if err := g.Kill(); !errors.Is(err, ErrClosed) {
		t.Errorf("Kill after Close = %v, want ErrClosed", err)
	}
	if err := g.Wait(context.Background()); err == nil {
		t.Error("Wait after Close lost the exit status")
	}
}

func TestProcStartRejects(t *testing.T) {
	procSkipUnsupported(t)
	c := procHelperCmd("sleep")
	c.Path = filepath.Join(t.TempDir(), "missing")
	if _, err := Start(c); err == nil {
		t.Error("Start of a missing program succeeded")
	}
}

func TestProcEndTree(t *testing.T) {
	procSkipUnsupported(t)
	// A plain child, not in a Group: EndTree follows parent links.
	c := procHelperCmd("tree:2:ignoreterm")
	out, err := c.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	waited := make(chan error, 1)
	kids := procReadPIDs(t, out)
	go func() { waited <- c.Wait() }()
	defer c.Process.Kill()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := EndTree(ctx, c.Process.Pid, 200*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	for _, k := range kids {
		if procAlive(k) {
			t.Errorf("child %d still running", k)
		}
	}
	select {
	case <-waited:
	case <-time.After(10 * time.Second):
		t.Error("head did not end")
	}
}

func TestProcEndTreeCanceled(t *testing.T) {
	procSkipUnsupported(t)
	if runtime.GOOS == "windows" {
		t.Skip("graceful end does not reach console helpers on Windows")
	}
	g, _ := procStartGroup(t, "ignoreterm")
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := EndTree(ctx, g.PID(), time.Minute); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("EndTree = %v, want DeadlineExceeded", err)
	}
	if !procAlive(g.PID()) {
		t.Error("process ended though it ignores the graceful signal")
	}
}

func TestProcWaitExit(t *testing.T) {
	procSkipUnsupported(t)
	g, _ := procStartGroup(t, "sleep")
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := WaitExit(ctx, g.PID()); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("WaitExit = %v, want DeadlineExceeded", err)
	}
	done := make(chan error, 1)
	go func() { done <- WaitExit(context.Background(), g.PID()) }()
	g.Kill()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("WaitExit did not return after the process ended")
	}
}

// procGateWriter blocks the first write until release is closed, which
// holds back Group.Wait (and Done) after the head has been reaped.
type procGateWriter struct {
	wrote, release chan struct{}
	once           sync.Once
}

func (w *procGateWriter) Write(p []byte) (int, error) {
	w.once.Do(func() { close(w.wrote) })
	<-w.release
	return len(p), nil
}

// Stop returns only once Done is closed, even when nothing of the group
// is left in the process list.
func TestProcGroupStopWaitsForDone(t *testing.T) {
	procSkipUnsupported(t)
	w := &procGateWriter{wrote: make(chan struct{}), release: make(chan struct{})}
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(w.release) }) }
	c := procHelperCmd("sleep")
	c.Stdout = w
	g, err := Start(c)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		release()
		g.Kill()
		g.Wait(context.Background())
		g.Close()
	})
	select {
	case <-w.wrote:
	case <-time.After(20 * time.Second):
		t.Fatal("helper did not start")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	stopped := make(chan error, 1)
	go func() { stopped <- g.Stop(ctx, 0) }()
	// The head dies at once; Done stays open while the writer blocks.
	if err := WaitExit(ctx, g.PID()); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-stopped:
		t.Fatalf("Stop returned %v before Done was closed", err)
	case <-time.After(300 * time.Millisecond):
	}
	release()
	select {
	case err := <-stopped:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("Stop did not return after Done was closed")
	}
	select {
	case <-g.Done():
	default:
		t.Error("Done not closed after Stop")
	}
}

// tree.end signals the group once when it starts, and once more when it
// forces what is left after the grace period.
func TestProcTreeSignalsGroup(t *testing.T) {
	procSkipUnsupported(t)
	done := make(chan struct{})
	var calls []bool
	tr := &tree{
		known: map[ident]bool{},
		group: func(force bool) {
			calls = append(calls, force)
			if force {
				close(done) // the forced group signal ends the head
			}
		},
		done: done,
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := tr.end(ctx, 50*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(calls, []bool{false, true}) {
		t.Errorf("group signals = %v, want [false true]", calls)
	}
}

// procSameFile reports whether paths a and b name the same file.
func procSameFile(a, b string) bool {
	fa, err1 := os.Stat(a)
	fb, err2 := os.Stat(b)
	return err1 == nil && err2 == nil && os.SameFile(fa, fb)
}
