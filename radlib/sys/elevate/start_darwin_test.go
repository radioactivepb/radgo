package elevate

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
)

// TestMain lets the test binary be the helper. Started by the system's
// own dialog (the E2E tests) it is one for real; ELEVATE_FAKE_HELPER,
// which that way in cannot be seen, stands in for it without any rights.
func TestMain(m *testing.M) {
	switch os.Getenv("ELEVATE_FAKE_HELPER") {
	case "":
		if IsHelper(os.Args) {
			serveTest()
		}
		os.Exit(m.Run())
	case "badhello":
		os.Stdout.Write(raw(`{"kind":"hello","version":9,"pid":1}`))
		io.Copy(io.Discard, os.Stdin)
	case "wrongpid":
		os.Stdout.Write(raw(fmt.Sprintf(`{"kind":"hello","version":1,"pid":%d,"euid":%d}`, os.Getppid(), os.Getuid())))
		io.Copy(io.Discard, os.Stdin)
	case "exit":
	case "nohello":
		io.Copy(io.Discard, os.Stdin) // until the channel ends
	case "serve":
		sys.elevated = func() bool { return true }
		serveTest()
	}
	os.Exit(0)
}

// serveTest is the helper: the real Serve with commands for the tests.
func serveTest() {
	cmds := testCommands()
	cmds["state"] = func(ctx context.Context, r *Request) (any, error) {
		wd, _ := os.Getwd()
		um := syscall.Umask(0)
		syscall.Umask(um)
		fmt.Println("stray print") // must go to stderr, not the channel
		n, _ := os.Stdin.Read(make([]byte, 1))
		groups, _ := os.Getgroups()
		d, err := os.Open("/dev/fd")
		if err != nil {
			return nil, err
		}
		defer d.Close()
		fds, _ := d.Readdirnames(-1)
		var core, file syscall.Rlimit
		syscall.Getrlimit(syscall.RLIMIT_CORE, &core)
		syscall.Getrlimit(syscall.RLIMIT_FSIZE, &file)
		sid, _ := syscall.Getsid(0)
		return state{SID: sid, PID: os.Getpid(), HangupIgnored: signal.Ignored(syscall.SIGHUP), Env: os.Environ(), Dir: wd, Umask: um, Stdin: n, Caller: r.Caller().UID,
			UID: os.Getuid(), EUID: os.Geteuid(), GID: os.Getgid(), Groups: groups, Files: len(fds),
			Core: core.Cur, FileSize: file.Cur, Args: os.Args[1:]}, nil
	}
	cmds["exit"] = func(ctx context.Context, r *Request) (any, error) { os.Exit(7); return nil, nil }
	err := Serve(context.Background(), &Server{Commands: cmds, CheckArgs: func(args []string) error {
		if len(args) > 0 && args[0] != "--test-arg" {
			return errors.New("argument not known")
		}
		return nil
	}})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

type state struct {
	Env                  []string
	Dir                  string
	Umask, Stdin, Caller int
	UID, EUID, GID       int
	SID, PID             int
	HangupIgnored        bool
	Groups               []int
	Files                int
	Core, FileSize       uint64
	Args                 []string
}

// fakeLaunch runs the test binary as the helper over a socket pair, as
// AuthorizationExecuteWithPrivileges would, without asking anyone.
func fakeLaunch(t *testing.T, mode string) {
	t.Helper()
	old := startHooks
	t.Cleanup(func() { startHooks = old })
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	startHooks.euid = os.Geteuid()
	startHooks.check = func(string) error { return nil }
	startHooks.launch = func(ctx context.Context, path string, args []string, prompt string) (*os.File, error) {
		fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
		if err != nil {
			return nil, err
		}
		syscall.CloseOnExec(fds[0])
		syscall.CloseOnExec(fds[1])
		theirs := os.NewFile(uintptr(fds[1]), "helper")
		defer theirs.Close()
		cmd := exec.Command(exe, args...)
		cmd.Env = []string{"ELEVATE_FAKE_HELPER=" + mode, "LANG=nl_NL.UTF-8", "SECRET=1", callerEnv + "=77"}
		cmd.Stdin, cmd.Stdout, cmd.Stderr = theirs, theirs, os.Stderr
		if err := cmd.Start(); err != nil { // the package reaps it
			syscall.Close(fds[0])
			return nil, err
		}
		return socketFile(fds[0])
	}
}

func TestDarwinStartServe(t *testing.T) {
	fakeLaunch(t, "serve")
	ctx := context.Background()
	h, err := Start(ctx, &Options{Args: []string{"--test-arg"}})
	if err != nil {
		t.Fatal(err)
	}
	var s string
	if err := h.Call(ctx, "echo", map[string]string{"S": strings.Repeat("é", 9000)}, &s, nil); err != nil || len(s) != 18000 {
		t.Fatalf("echo: %d bytes, %v", len(s), err)
	}
	var st state
	if err := h.Call(ctx, "state", nil, &st, nil); err != nil {
		t.Fatal(err)
	}
	slices.Sort(st.Env)
	if want := []string{"HOME=/var/root", "LANG=nl_NL.UTF-8", "PATH=/usr/bin:/bin:/usr/sbin:/sbin"}; !slices.Equal(st.Env, want) {
		t.Errorf("environment %q, want %q", st.Env, want)
	}
	if st.Dir != "/" || st.Umask != 0o022 || st.Stdin != 0 || st.Caller != 77 || !slices.Equal(st.Args, []string{HelperArg, "--test-arg"}) {
		t.Errorf("state %+v", st)
	}
	if err := h.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
	if isChild(h.PID()) {
		t.Error("the helper was not reaped")
	}
	if err := h.Call(ctx, "echo", nil, nil, nil); !errors.Is(err, ErrClosed) {
		t.Errorf("Call after Close: %v", err)
	}
}

func TestDarwinHelperExit(t *testing.T) {
	fakeLaunch(t, "serve")
	h, err := Start(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Call(context.Background(), "exit", nil, nil, nil); !errors.Is(err, ErrClosed) {
		t.Errorf("Call: %v, want ErrClosed", err)
	}
	if err := h.Close(); err == nil || !strings.Contains(err.Error(), "status 7") {
		t.Errorf("Close: %v, want status 7", err)
	}
}

func TestDarwinBadHelpers(t *testing.T) {
	old := helloTimeout
	helloTimeout = 2 * time.Second
	defer func() { helloTimeout = old }()
	for mode, want := range map[string]string{
		"badhello": "different versions of radgo",
		"wrongpid": "not the helper started",
		"exit":     "exited before answering",
		"nohello":  "did not answer in time",
	} {
		t.Run(mode, func(t *testing.T) {
			fakeLaunch(t, mode)
			h, err := Start(context.Background(), nil)
			if err == nil {
				h.Close()
			}
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("Start: %v, want %q", err, want)
			}
		})
	}
}

func TestDarwinContext(t *testing.T) {
	// While the helper is silent.
	fakeLaunch(t, "nohello")
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if _, err := Start(ctx, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Start: %v, want the context's error", err)
	}
	// While the dialog is open: a helper that still starts is ended.
	fakeLaunch(t, "serve")
	run, release, after := startHooks.launch, make(chan struct{}), make(chan *os.File, 1)
	startHooks.launch = func(ctx context.Context, path string, args []string, prompt string) (*os.File, error) {
		<-release
		f, err := run(ctx, path, args, prompt)
		after <- f
		return f, err
	}
	if _, err := Start(ctx, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Start with an ended context: %v", err)
	}
	ctx2, cancel2 := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel2()
	if _, err := Start(ctx2, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Start: %v, want the context's error", err)
	}
	close(release)
	f := <-after
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, err := f.Stat(); errors.Is(err, os.ErrClosed) {
			break
		}
		if time.Now().After(end) {
			t.Fatal("the helper nobody waits for was not ended")
		}
	}
}

func TestDarwinPrepareRestart(t *testing.T) {
	oldServe := serveHooks
	defer func() { serveHooks = oldServe }()
	uid := 501
	var steps []string
	serveHooks.uid = func() int { return uid }
	serveHooks.euid = func() int { return 0 }
	serveHooks.check = func(string) error { steps = append(steps, "check"); return errors.New("bad place") }
	serveHooks.become = func() error { steps = append(steps, "become"); return errors.New("no root") }
	serveHooks.exec = func(path string, argv, env []string) error {
		t.Error("exec without root")
		return errors.New("test")
	}
	// A caller's own value does not get around the restart.
	t.Setenv(callerEnv, "0")
	if _, err := prepare(); err == nil || !strings.Contains(err.Error(), "bad place") || !slices.Equal(steps, []string{"check"}) {
		t.Errorf("prepare: %v after %q; a helper in a bad place must stop there", err, steps)
	}
	steps = nil
	serveHooks.check = func(string) error { return nil }
	if _, err := prepare(); err == nil || !strings.Contains(err.Error(), "no root") || !slices.Equal(steps, []string{"become"}) {
		t.Errorf("prepare: %v after %q", err, steps)
	}
	// Root without a caller restarts too, as when run with sudo.
	uid = 0
	for _, v := range []string{"", "x", "-1", "007", "99999999999"} {
		steps = nil
		t.Setenv(callerEnv, v)
		if _, err := prepare(); err == nil || len(steps) != 1 {
			t.Errorf("%s=%q: %v after %q, want a restart", callerEnv, v, err, steps)
		}
	}
	// Past the checks: the program again, its arguments and the fixed
	// environment. (The limits and the folder are this test's own until
	// then, so the real restart is left to the E2E test.)
}

func TestDarwinSecurePaths(t *testing.T) {
	check := func(p string) error {
		r, err := filepath.EvalSymlinks(p)
		if err != nil {
			t.Fatal(err)
		}
		return checkUnix(osUnixFS{}, r, false)
	}
	if err := check("/usr/bin/true"); err != nil {
		t.Errorf("/usr/bin/true: %v", err)
	}
	exe, _ := os.Executable()
	if err := check(exe); !errors.Is(err, ErrInsecurePath) {
		t.Errorf("the test binary: %v, want ErrInsecurePath", err)
	}
	// A real access list, which the mode does not show.
	f := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(f, nil, 0o700); err != nil {
		t.Fatal(err)
	}
	if aces, err := (osUnixFS{}).acl(f); err != nil || len(aces) != 0 {
		t.Errorf("no access list: %v, %v", aces, err)
	}
	// TempDir could not delete a file that denies it.
	t.Cleanup(func() {
		if out, err := exec.Command("/bin/chmod", "-N", f).CombinedOutput(); err != nil {
			t.Errorf("chmod -N: %v %s", err, out)
		}
	})
	for _, rule := range []string{"everyone deny delete", "everyone allow read", "everyone allow write"} {
		if out, err := exec.Command("/bin/chmod", "+a", rule, f).CombinedOutput(); err != nil {
			t.Fatalf("chmod +a %q: %v %s", rule, err, out)
		}
		aces, err := (osUnixFS{}).acl(f)
		if err != nil || len(aces) == 0 {
			t.Fatalf("after %q: %v, %v", rule, aces, err)
		}
		if bad := checkMacACL(aces) != ""; bad != (rule == "everyone allow write") {
			t.Errorf("after %q: refused %v, entries %+v", rule, bad, aces)
		}
	}
}

func TestDarwinAuthFunctions(t *testing.T) {
	if _, err := loadAuth(); err != nil {
		t.Errorf("Authorization Services: %v", err)
	}
}

// The helper must not get this program's environment, which C keeps
// apart from Go's.
func TestDarwinCleanEnviron(t *testing.T) {
	api, err := loadAuth()
	if err != nil {
		t.Fatal(err)
	}
	lib, _ := libSystem()
	getenv := lib.MustSym("getenv")
	get := func(name string) string {
		b := append([]byte(name), 0)
		f := new(ffi.Frame).Ptr(unsafe.Pointer(&b[0]))
		if err := f.Call(getenv); err != nil {
			t.Fatal(err)
		}
		if f.R0 == 0 {
			return ""
		}
		return ffi.GoString(f.R0)
	}
	home := get("HOME")
	if home == "" || home == "/var/root" {
		t.Skipf("HOME is %q", home)
	}
	stop := errors.New("stop")
	err = api.cleanEnviron(func() error {
		if h, u := get("HOME"), get("TMPDIR"); h != "/var/root" || u != "" {
			t.Errorf("inside: HOME %q, TMPDIR %q", h, u)
		}
		return stop
	})
	if err != stop || get("HOME") != home {
		t.Errorf("after: %v, HOME %q, want %q", err, get("HOME"), home)
	}
}

// The E2E tests go through the system for real. The test binary must
// itself be somewhere only root can write, and either somebody answers
// the dialogs (RADLIB_ELEVATE_E2E=ask) or the machine is one, such as a CI
// runner, that lets everyone have system.privilege.admin
// (RADLIB_ELEVATE_E2E=silent).
func e2e(t *testing.T) string {
	mode := os.Getenv("RADLIB_ELEVATE_E2E")
	if mode == "" {
		t.Skip("set RADLIB_ELEVATE_E2E=ask to answer real password dialogs")
	}
	return mode
}

func TestDarwinElevateE2E(t *testing.T) {
	mode := e2e(t)
	t.Setenv("SECRET", "1")
	t.Setenv("LANG", "../../evil")
	t.Setenv(callerEnv, "0")
	var small syscall.Rlimit
	syscall.Getrlimit(syscall.RLIMIT_FSIZE, &small)
	low := small
	low.Cur = 1 << 30
	syscall.Setrlimit(syscall.RLIMIT_FSIZE, &low)
	defer syscall.Setrlimit(syscall.RLIMIT_FSIZE, &small)

	signal.Ignore(syscall.SIGHUP)
	defer signal.Reset(syscall.SIGHUP)

	began := time.Now()
	h, err := Start(context.Background(), &Options{Args: []string{"--test-arg"}, Prompt: "This is the radgo test, please approve."})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("started pid %d in %v", h.PID(), time.Since(began))
	var st state
	if err := h.Call(context.Background(), "state", nil, &st, nil); err != nil {
		t.Fatal(err)
	}
	t.Logf("%+v", st)
	slices.Sort(st.Env)
	if want := []string{"HOME=/var/root", "PATH=/usr/bin:/bin:/usr/sbin:/sbin"}; !slices.Equal(st.Env, want) {
		t.Errorf("environment %q, want %q", st.Env, want)
	}
	if st.UID != 0 || st.EUID != 0 || st.GID != 0 || slices.ContainsFunc(st.Groups, func(g int) bool { return g != 0 }) {
		t.Errorf("not root alone: %+v", st)
	}
	if st.Caller != os.Getuid() || st.Dir != "/" || st.Umask != 0o022 || st.Stdin != 0 || st.Core != 0 || st.FileSize != 1<<63-1 {
		t.Errorf("state %+v", st)
	}
	if st.SID != st.PID || st.HangupIgnored {
		t.Errorf("the caller's session or signals: %+v", st)
	}
	// 0 to 2, the channel twice, the runtime's kqueue and its pipe, and
	// the folder being read.
	if st.Files > 10 {
		t.Errorf("%d open files in the helper", st.Files)
	}
	if err := h.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
	if mode != "silent" {
		return
	}
	// SR0 I7: many in a row, in a program with many threads and other
	// child processes.
	stop := make(chan struct{})
	defer close(stop)
	for range 4 {
		go func() {
			for {
				select {
				case <-stop:
					return
				default:
					if out, err := exec.Command("/bin/echo", "x").Output(); err != nil || string(out) != "x\n" {
						t.Errorf("another child: %q, %v", out, err)
					}
				}
			}
		}()
	}
	for i := range 50 {
		h, err := Start(context.Background(), nil)
		if err != nil {
			t.Fatalf("start %d: %v", i, err)
		}
		var s string
		if err := h.Call(context.Background(), "echo", map[string]string{"S": strconv.Itoa(i)}, &s, nil); err != nil || s != strconv.Itoa(i) {
			t.Fatalf("call %d: %q, %v", i, s, err)
		}
		if err := h.Close(); err != nil {
			t.Fatalf("close %d: %v", i, err)
		}
	}
}

// The helper ends with its caller, also in the middle of a handler.
func TestDarwinCallerGoneE2E(t *testing.T) {
	if e2e(t) != "silent" {
		t.Skip("no dialog is worth this one")
	}
	h, err := Start(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if err := h.Call(ctx, "stuck", nil, nil, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Call: %v", err)
	}
	h.Close()
	for end := time.Now().Add(graceTimeout + 10*time.Second); isChild(h.PID()); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the helper is still running")
		}
	}
}

// The person at the machine presses Cancel.
func TestDarwinCancelE2E(t *testing.T) {
	if e2e(t) != "ask" {
		t.Skip("needs somebody to press Cancel")
	}
	if _, err := Start(context.Background(), &Options{Prompt: "This is the radgo test, please press Cancel."}); !errors.Is(err, ErrCancelled) {
		t.Errorf("Start: %v, want ErrCancelled", err)
	}
}
