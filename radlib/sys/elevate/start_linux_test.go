package elevate

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// TestMain lets the test binary stand in for pkexec: Start runs it as
// [pkexec, helper, HelperArg, args...]. No real prompt is ever tried.
func TestMain(m *testing.M) {
	switch os.Getenv("ELEVATE_FAKE_PKEXEC") {
	case "":
		os.Exit(m.Run())
	case "cancel":
		os.Exit(126)
	case "deny":
		fmt.Fprintln(os.Stderr, "\x1b[31mError executing command as another user: Not authorized")
		os.Exit(127)
	case "noagent":
		fmt.Fprintln(os.Stderr, "Error creating textual authentication agent: Error opening current controlling terminal for the process (`/dev/tty'): No such device or address")
		os.Exit(127)
	case "crash":
		fmt.Fprintln(os.Stderr, "something broke")
		os.Exit(3)
	case "badhello":
		os.Stdout.Write(raw(`{"kind":"hello","version":9,"pid":1}`))
		io.Copy(io.Discard, os.Stdin)
		os.Exit(1)
	case "laterhello":
		fmt.Fprintf(os.Stdout, "%s", raw(fmt.Sprintf(`{"kind":"hello","version":1,"pid":%d,"euid":0,"features":["x"]}`, os.Getpid())))
		io.Copy(io.Discard, os.Stdin)
		os.Exit(0)
	case "hang", "nohello":
		time.Sleep(time.Minute)
		os.Exit(0)
	case "realserve":
		// The real Serve with only the elevation check stubbed: prepare
		// and channel run for real (SR0 B2).
		sys.elevated = func() bool { return true }
		os.Args = []string{os.Args[0], HelperArg}
		err := Serve(context.Background(), &Server{Commands: map[string]Handler{
			"epipe": func(ctx context.Context, r *Request) (any, error) {
				// Write to fd 2 while it is a pipe with no reader, as after
				// the caller exits: EPIPE, not death by SIGPIPE.
				pr, pw, err := os.Pipe()
				if err != nil {
					return nil, err
				}
				pr.Close()
				defer pw.Close()
				saved, err := syscall.Dup(2)
				if err != nil {
					return nil, err
				}
				syscall.Dup3(int(pw.Fd()), 2, 0)
				_, werr := os.Stderr.Write([]byte("x"))
				syscall.Dup3(saved, 2, 0)
				syscall.Close(saved)
				return werr != nil, nil
			},
			"state": func(ctx context.Context, r *Request) (any, error) {
				wd, _ := os.Getwd()
				um := syscall.Umask(0)
				syscall.Umask(um)
				fmt.Println("stray print") // must go to stderr, not the channel
				return map[string]any{"env": os.Environ(), "wd": wd, "umask": um, "uid": r.Caller().UID, "sigpipe": sigpipeCaught(), "limits": readLimits(), "tty": hasTerminal()}, nil
			},
		}})
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	case "serve":
		sys.euid = func() int { return 0 }
		if e, err := strconv.Atoi(os.Getenv("ELEVATE_FAKE_EUID")); err == nil {
			sys.euid = func() int { return e }
		}
		cmds := testCommands()
		cmds["argv"] = func(ctx context.Context, r *Request) (any, error) { return os.Args[1:], nil }
		cmds["linger"] = func(ctx context.Context, r *Request) (any, error) {
			// A program that outlives the helper with its stderr.
			c := exec.Command("sleep", "4")
			c.Stderr = os.Stderr
			return nil, c.Start()
		}
		s := &Server{Commands: cmds}
		err := s.serve(context.Background(), os.Stdin, os.Stdout, Caller{UID: os.Getuid()}, os.Exit)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
}

// fakePkexec points Start at the test binary and skips the location
// check, which a test binary in a temporary folder fails.
func fakePkexec(t *testing.T, mode string) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	oldPaths, oldHooks := pkexecPaths, startHooks
	t.Cleanup(func() { pkexecPaths, startHooks = oldPaths, oldHooks })
	pkexecPaths = []string{"/nonexistent/pkexec", exe}
	var checked []string
	startHooks.check = func(p string, setuidOK bool) error {
		checked = append(checked, fmt.Sprint(p, " ", setuidOK))
		return nil
	}
	startHooks.sandbox = func() bool { return false }
	startHooks.execed = func(int) (bool, bool) { return true, true }
	startHooks.env = func() []string {
		e := pkexecEnv()
		for _, k := range []string{"ELEVATE_FAKE_PKEXEC", "ELEVATE_FAKE_EUID"} {
			if v := os.Getenv(k); v != "" {
				e = append(e, k+"="+v)
			}
		}
		return e
	}
	t.Setenv("ELEVATE_FAKE_PKEXEC", mode)
	t.Cleanup(func() {
		// The helper without setuid, then the resolved pkexec with it.
		if want := []string{exe + " false", exe + " true"}; !slices.Equal(checked, want) {
			t.Errorf("location checks: %q, want %q", checked, want)
		}
	})
	return exe
}

func TestStartServe(t *testing.T) {
	exe := fakePkexec(t, "serve")
	ctx := context.Background()
	h, err := Start(ctx, &Options{Path: exe, Args: []string{"--mode", "a&b"}})
	if err != nil {
		t.Fatal(err)
	}
	var argv []string
	if err := h.Call(ctx, "argv", nil, &argv, nil); err != nil {
		t.Fatal(err)
	}
	if want := []string{exe, HelperArg, "--mode", "a&b"}; !slices.Equal(argv, want) {
		t.Errorf("helper argv = %q, want %q", argv, want)
	}
	var s string
	if err := h.Call(ctx, "echo", map[string]string{"S": "x"}, &s, nil); err != nil || s != "x" {
		t.Errorf("echo: %q %v", s, err)
	}
	if h.PID() <= 0 {
		t.Error("no pid from hello")
	}
	if err := h.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
	if err := h.Call(ctx, "echo", nil, nil, nil); !errors.Is(err, ErrClosed) {
		t.Errorf("call after Close: %v", err)
	}
}

func TestStartExitMapping(t *testing.T) {
	for mode, check := range map[string]func(error) bool{
		"cancel": func(err error) bool { return errors.Is(err, ErrCancelled) },
		"deny": func(err error) bool {
			return errors.Is(err, ErrDenied) && strings.HasSuffix(err.Error(), "the password prompt was cancelled, or the password was not accepted")
		},
		"noagent": func(err error) bool {
			return errors.Is(err, ErrDenied) && strings.HasSuffix(err.Error(), "this session has no password prompt")
		},
		"crash": func(err error) bool { return err != nil && strings.Contains(err.Error(), "status 3: something broke") },
	} {
		t.Run(mode, func(t *testing.T) {
			exe := fakePkexec(t, mode)
			_, err := Start(context.Background(), &Options{Path: exe})
			if !check(err) {
				t.Errorf("%s: %v", mode, err)
			}
		})
	}
}

// TestStartHelloTimeout: a helper that never answers once pkexec has
// exec'd it is given up on (SR0 I6).
func TestStartHelloTimeout(t *testing.T) {
	exe := fakePkexec(t, "nohello")
	old := helloTimeout
	helloTimeout = 200 * time.Millisecond
	defer func() { helloTimeout = old }()
	if _, err := Start(context.Background(), &Options{Path: exe}); err == nil || !strings.Contains(err.Error(), "in time") {
		t.Errorf("Start: %v", err)
	}
}

// TestStartWrongPeer: a hello whose euid is not 0 is refused.
func TestStartWrongPeer(t *testing.T) {
	exe := fakePkexec(t, "serve")
	t.Setenv("ELEVATE_FAKE_EUID", "1000")
	if _, err := Start(context.Background(), &Options{Path: exe}); !errors.Is(err, errProtocol) {
		t.Errorf("Start: %v", err)
	}
}

// TestServeReal runs Serve's real Linux setup in a child process: the
// environment is cleared and fixed, the working folder is /, the umask
// 022, PKEXEC_UID becomes Caller, and stdout no longer reaches the
// channel (SR0 B2).
func TestServeReal(t *testing.T) {
	exe, _ := os.Executable()
	cmd := exec.Command(exe)
	cmd.Env = []string{"ELEVATE_FAKE_PKEXEC=realserve", "PKEXEC_UID=1234", "LC_ALL=xx", "TERM=evil", "SHELL=/bin/evil", "LD_PRELOAD=/x.so", "PATH=/evil"}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	in, _ := cmd.StdinPipe()
	outR, outW, _ := os.Pipe()
	cmd.Stdout = outW
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	outW.Close()
	defer outR.Close()
	h, err := handshake(outR, in, DefaultMaxMessage, nil)
	if err != nil {
		cmd.Wait()
		t.Fatalf("handshake: %v; stderr: %s", err, stderr.String())
	}
	var st struct {
		Env     []string
		WD      string
		Umask   int
		UID     int
		SIGPIPE bool
	}
	if err := h.Call(context.Background(), "state", nil, &st, nil); err != nil {
		t.Fatal(err)
	}
	var epipe bool
	if err := h.Call(context.Background(), "epipe", nil, &epipe, nil); err != nil || !epipe {
		t.Errorf("write to a broken stderr: %v %v (want an EPIPE error, not a dead helper)", epipe, err)
	}
	h.Close()
	cmd.Wait()
	slices.Sort(st.Env)
	if want := []string{"HOME=/root", "LANG=C.UTF-8", "PATH=/usr/sbin:/usr/bin:/sbin:/bin"}; !slices.Equal(st.Env, want) {
		t.Errorf("env = %q, want %q", st.Env, want)
	}
	if st.WD != "/" || st.Umask != 0o022 || st.UID != 1234 || !st.SIGPIPE {
		t.Errorf("wd %q umask %o caller %d SIGPIPE ignored %v", st.WD, st.Umask, st.UID, st.SIGPIPE)
	}
	if !strings.Contains(stderr.String(), "stray print") {
		t.Errorf("stdout did not go to stderr: %q", stderr.String())
	}
}

// TestStartContext: ctx ending while the prompt would be open stops
// pkexec and returns ctx's error.
func TestStartContext(t *testing.T) {
	exe := fakePkexec(t, "hang")
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := Start(ctx, &Options{Path: exe}); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Start: %v", err)
	}
	if time.Since(start) > 5*time.Second {
		t.Error("Start did not return promptly")
	}
}

func TestStartRefusals(t *testing.T) {
	ctx := context.Background()
	oldHooks, oldPaths := startHooks, pkexecPaths
	defer func() { startHooks, pkexecPaths = oldHooks, oldPaths }()
	pkexecPaths = []string{"/nonexistent/pkexec"} // never a real prompt
	startHooks.sandbox = func() bool { return true }
	if _, err := Start(ctx, nil); !errors.Is(err, ErrUnsupported) {
		t.Errorf("sandbox: %v", err)
	}
	startHooks.sandbox = func() bool { return false }
	// The real check on the test binary, which lives in a temporary
	// folder: refused before pkexec is looked for. (As root the build
	// folder may be root's: then it gets as far as the missing pkexec.)
	_, err := Start(ctx, nil)
	if !errors.Is(err, ErrInsecurePath) && !(os.Geteuid() == 0 && errors.Is(err, ErrUnsupported)) {
		t.Errorf("test binary as helper: %v", err)
	}
	if _, err := Start(ctx, &Options{Path: "relative"}); err == nil {
		t.Error("relative path accepted")
	}
	// A clean link to a name with a soft hyphen: the resolved name, the
	// one pkexec shows, is checked, before the location check.
	dir := t.TempDir()
	hidden := filepath.Join(dir, "pa\u00ADd")
	link := filepath.Join(dir, "pad")
	if err := os.WriteFile(hidden, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(hidden, link); err != nil {
		t.Fatal(err)
	}
	startHooks.check = func(string, bool) error { t.Error("location check before the name check"); return nil }
	if _, err := Start(ctx, &Options{Path: link}); err == nil || !strings.Contains(err.Error(), "invisible") {
		t.Errorf("hidden resolved name: %v", err)
	}
}

func TestHelperPathRunning(t *testing.T) {
	p, err := helperPath("")
	if err != nil {
		t.Fatal(err)
	}
	exe, _ := os.Executable()
	if a, _ := os.Stat(p); a == nil {
		t.Fatalf("helperPath = %q", p)
	} else if b, _ := os.Stat(exe); !os.SameFile(a, b) {
		t.Errorf("helperPath = %q, not %q", p, exe)
	}
}

func TestExecedAsRoot(t *testing.T) {
	root, known := execedAsRoot(os.Getpid())
	if !known || root != (os.Getuid() == 0) {
		t.Errorf("own process: root %v known %v", root, known)
	}
	if _, known := execedAsRoot(1 << 30); known {
		t.Error("a process that does not exist is known")
	}
}

// TestStartUnseen: when /proc hides pkexec, the longer bound applies.
func TestStartUnseen(t *testing.T) {
	exe := fakePkexec(t, "nohello")
	startHooks.execed = func(int) (bool, bool) { return false, false }
	old := unseenTimeout
	unseenTimeout = 200 * time.Millisecond
	defer func() { unseenTimeout = old }()
	if _, err := Start(context.Background(), &Options{Path: exe}); err == nil || !strings.Contains(err.Error(), "in time") {
		t.Errorf("Start: %v", err)
	}
}

// TestStartLaterHelper: a helper that says more about itself than this
// version knows starts.
func TestStartLaterHelper(t *testing.T) {
	exe := fakePkexec(t, "laterhello")
	h, err := Start(context.Background(), &Options{Path: exe})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
}

// TestStartBadHello: a first frame with another protocol version is
// ErrVersion, not mistaken for pkexec's exit status.
func TestStartBadHello(t *testing.T) {
	exe := fakePkexec(t, "badhello")
	if _, err := Start(context.Background(), &Options{Path: exe}); !errors.Is(err, ErrVersion) {
		t.Errorf("Start: %v", err)
	}
}

func TestPkexecEnv(t *testing.T) {
	t.Setenv("SHELL", "/home/u/.nix-profile/bin/fish")
	t.Setenv("LANG", "en_US.UTF-8%n")
	t.Setenv("DISPLAY", ":0")
	t.Setenv("TERM", "/evil/term")
	t.Setenv("LD_PRELOAD", "/x.so")
	env := pkexecEnv()
	if !slices.Contains(env, "DISPLAY=:0") {
		t.Errorf("DISPLAY missing: %q", env)
	}
	for _, e := range env {
		if strings.HasPrefix(e, "SHELL=") || strings.HasPrefix(e, "LANG=") || strings.HasPrefix(e, "TERM=") || strings.HasPrefix(e, "LD_PRELOAD=") {
			t.Errorf("pkexec gets %q", e)
		}
	}
}

// TestStartCanceledFirst: a ctx that has already ended starts no pkexec.
func TestStartCanceledFirst(t *testing.T) {
	exe := fakePkexec(t, "serve")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Start(ctx, &Options{Path: exe}); !errors.Is(err, context.Canceled) {
		t.Errorf("Start: %v", err)
	}
}

// TestCloseWithLingeringChild: a program the helper started that keeps
// its stderr open does not hold up Close.
func TestCloseWithLingeringChild(t *testing.T) {
	if _, err := exec.LookPath("sleep"); err != nil {
		t.Skip("no sleep")
	}
	exe := fakePkexec(t, "serve")
	h, err := Start(context.Background(), &Options{Path: exe})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Call(context.Background(), "linger", nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if err := h.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Errorf("Close took %v", d)
	}
}

// readLimits is this process's soft and hard limits that Serve resets.
func readLimits() map[string][2]uint64 {
	m := map[string][2]uint64{}
	for name, res := range map[string]int{"FSIZE": syscall.RLIMIT_FSIZE, "CPU": syscall.RLIMIT_CPU, "AS": syscall.RLIMIT_AS, "DATA": syscall.RLIMIT_DATA, "STACK": syscall.RLIMIT_STACK, "CORE": syscall.RLIMIT_CORE} {
		var l syscall.Rlimit
		if syscall.Getrlimit(res, &l) == nil {
			m[name] = [2]uint64{l.Cur, l.Max}
		}
	}
	return m
}

// TestServeResetsLimits: the limits a caller sets before it starts the
// helper do not reach the handlers. Only the file size limit is low
// enough to matter to the test binary itself.
func TestServeResetsLimits(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	exe, _ := os.Executable()
	// Only the soft limits: raising a hard one again takes
	// CAP_SYS_RESOURCE, which the user running the test may not have.
	had := readLimits()
	cmd := exec.Command(sh, "-c", "ulimit -S -f 8 && ulimit -S -t 1000 && ulimit -S -v 20000000 && ulimit -S -s 1024 && exec \"$0\"", exe)
	cmd.Env = []string{"ELEVATE_FAKE_PKEXEC=realserve"}
	cmd.Stderr = os.Stderr
	in, _ := cmd.StdinPipe()
	outR, outW, _ := os.Pipe()
	cmd.Stdout = outW
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	outW.Close()
	defer outR.Close()
	h, err := handshake(outR, in, DefaultMaxMessage, nil)
	if err != nil {
		cmd.Wait()
		t.Fatalf("handshake: %v", err)
	}
	var st struct{ Limits map[string][2]uint64 }
	err = h.Call(context.Background(), "state", nil, &st, nil)
	h.Close()
	cmd.Wait()
	if err != nil {
		t.Fatal(err)
	}
	const unlimited = ^uint64(0)
	for name, want := range map[string][2]uint64{
		"FSIZE": {unlimited, unlimited}, "CPU": {unlimited, unlimited}, "AS": {unlimited, unlimited},
		"DATA": {unlimited, unlimited}, "STACK": {8 << 20, unlimited}, "CORE": {},
	} {
		if had[name][1] < want[1] {
			continue // the test's own hard limit is lower: see above
		}
		if got := st.Limits[name]; got != want {
			t.Errorf("RLIMIT_%s in the helper = %d, want %d", name, got, want)
		}
	}
}

// hasTerminal reports that this process has a controlling terminal.
func hasTerminal() bool {
	fd, err := syscall.Open("/dev/tty", syscall.O_RDWR|syscall.O_NOCTTY, 0)
	if err == nil {
		syscall.Close(fd)
	}
	return err == nil
}

// TestServeLeavesTerminal: the terminal the helper was started from can
// neither stop nor end it, whatever the helper is in that session.
func TestServeLeavesTerminal(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	exe, _ := os.Executable()
	for name, argv := range map[string][]string{
		"member":         {sh, "-c", `"$0"; :`, exe},
		"group leader":   {sh, "-c", `set -m; "$0"; :`, exe},
		"session leader": {exe},
	} {
		t.Run(name, func(t *testing.T) {
			master, slave := openPty(t)
			cmd := exec.Command(argv[0], argv[1:]...)
			cmd.Env = []string{"ELEVATE_FAKE_PKEXEC=realserve"}
			cmd.Stderr = slave
			cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 2}
			in, _ := cmd.StdinPipe()
			outR, outW, _ := os.Pipe()
			defer outR.Close()
			cmd.Stdout = outW
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			outW.Close()
			slave.Close()
			defer cmd.Wait()
			defer cmd.Process.Kill()
			h, err := handshake(outR, in, DefaultMaxMessage, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer syscall.Kill(h.PID(), syscall.SIGKILL)
			answers := func(after string) {
				t.Helper()
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				var st struct{ TTY bool }
				if err := h.Call(ctx, "state", nil, &st, nil); err != nil {
					t.Fatalf("after %s: %v", after, err)
				}
				if st.TTY {
					t.Errorf("after %s: the helper has a terminal", after)
				}
			}
			answers("the start")
			for _, k := range []struct{ name, key string }{{"Ctrl-Z", "\x1a"}, {"Ctrl-C", "\x03"}, {"Ctrl-\\", "\x1c"}} {
				if _, err := master.WriteString(k.key); err != nil {
					t.Fatal(err)
				}
				time.Sleep(100 * time.Millisecond) // a signal has no other sign
				answers(k.name)
			}
			master.Close()
			time.Sleep(100 * time.Millisecond)
			answers("a hangup")
			h.Close()
		})
	}
}

// openPty opens a new pseudo-terminal, or skips.
func openPty(t *testing.T) (master, slave *os.File) {
	fd, err := syscall.Open("/dev/ptmx", syscall.O_RDWR|syscall.O_NOCTTY|syscall.O_CLOEXEC, 0)
	if err != nil {
		t.Skip("no pseudo-terminals:", err)
	}
	master = os.NewFile(uintptr(fd), "ptmx")
	t.Cleanup(func() { master.Close() })
	var unlock, n int32
	for _, c := range []struct {
		req uintptr
		arg *int32
	}{{syscall.TIOCSPTLCK, &unlock}, {syscall.TIOCGPTN, &n}} {
		if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), c.req, uintptr(unsafe.Pointer(c.arg))); e != 0 {
			t.Skip("no pseudo-terminals:", e)
		}
	}
	slave, err = os.OpenFile("/dev/pts/"+strconv.Itoa(int(n)), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Skip("no pseudo-terminals:", err)
	}
	t.Cleanup(func() { slave.Close() })
	return master, slave
}

// sigpipeCaught reports from /proc/self/status that SIGPIPE has a
// handler (so writes to a gone caller give EPIPE) and is not ignored
// (so programs a handler starts get the default action).
func sigpipeCaught() bool {
	b, _ := os.ReadFile("/proc/self/status")
	var ign, cgt uint64
	for _, l := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(l, "SigIgn:\t"); ok {
			ign, _ = strconv.ParseUint(v, 16, 64)
		}
		if v, ok := strings.CutPrefix(l, "SigCgt:\t"); ok {
			cgt, _ = strconv.ParseUint(v, 16, 64)
		}
	}
	bit := uint64(1) << (syscall.SIGPIPE - 1)
	return cgt&bit != 0 && ign&bit == 0
}
