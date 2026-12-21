package elevate

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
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
	case "crash":
		fmt.Fprintln(os.Stderr, "something broke")
		os.Exit(3)
	case "hang":
		time.Sleep(time.Minute)
		os.Exit(0)
	case "serve":
		cmds := testCommands()
		cmds["argv"] = func(ctx context.Context, r *Request) (any, error) { return os.Args[1:], nil }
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
	startHooks.check = func(p string, setuidOK bool) error { checked = append(checked, p); return nil }
	startHooks.sandbox = func() bool { return false }
	t.Setenv("ELEVATE_FAKE_PKEXEC", mode)
	t.Cleanup(func() {
		if len(checked) != 2 {
			t.Errorf("location checks: %v (want the helper and pkexec)", checked)
		}
	})
	return exe
}

func TestStartServe(t *testing.T) {
	exe := fakePkexec(t, "serve")
	ctx := context.Background()
	h, err := Start(ctx, &Options{Path: exe, Args: []string{"--mode", "a b"}})
	if err != nil {
		t.Fatal(err)
	}
	var argv []string
	if err := h.Call(ctx, "argv", nil, &argv, nil); err != nil {
		t.Fatal(err)
	}
	if want := []string{exe, HelperArg, "--mode", "a b"}; !slices.Equal(argv, want) {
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
		"cancel": func(err error) bool { return errors.Is(err, ErrCanceled) },
		"deny": func(err error) bool {
			return errors.Is(err, ErrDenied) && strings.Contains(err.Error(), "Not authorized") && !strings.Contains(err.Error(), "\x1b")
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
