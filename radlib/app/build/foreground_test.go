package build

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/pty"
)

// foregroundHelper is this test binary playing the program that a
// foreground step runs, or a build.go. It runs when BUILD_TEST_PROGRAM
// is set, before any test.
func foregroundHelper() {
	mode := os.Getenv("BUILD_TEST_PROGRAM")
	if mode == "" {
		return
	}
	dir := os.Getenv("BUILD_TEST_DIR")
	touch := func(name string) { os.WriteFile(filepath.Join(dir, name), nil, 0o644) }
	await := func(name string) {
		for i := 0; i < 1000; i++ {
			if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		os.Exit(9)
	}
	switch mode {
	case "echo":
		in, _ := io.ReadAll(os.Stdin)
		fmt.Printf("args=%q in=%q env=%s\n", os.Args[1:], in, os.Getenv("BUILD_TEST_EXTRA"))
		fmt.Fprintln(os.Stderr, "to stderr")
		os.Exit(0)
	case "exit3":
		os.Exit(3)
	case "turns":
		fmt.Println("first")
		touch("started")
		await("printed")
		fmt.Println("second")
		os.Exit(0)
	case "interrupted", "stubborn":
		ch := make(chan os.Signal, 10)
		signal.Notify(ch, os.Interrupt)
		touch("started")
		<-ch
		touch("signaled")
		if mode == "stubborn" {
			time.Sleep(time.Minute)
		}
		// A second interrupt would show that the build sent one of its
		// own on top of the terminal's.
		n := 1
		for {
			select {
			case <-ch:
				n++
				continue
			case <-time.After(600 * time.Millisecond):
			}
			break
		}
		os.WriteFile(filepath.Join(dir, "count"), fmt.Appendf(nil, "%d", n), 0o644)
		os.Exit(0)
	case "main-exit3", "main-serve", "main-group":
		child := "exit3"
		if mode != "main-exit3" {
			child = "interrupted"
		}
		b := New(&Options{Dir: dir, Args: []string{"run"}})
		name := "run"
		if mode == "main-group" {
			name = "serve"
		}
		s := b.Step(name, func(ctx context.Context, r *Run) error {
			os.Setenv("BUILD_TEST_PROGRAM", child)
			return r.Foreground(ctx, os.Args[0])
		})
		if mode == "main-group" {
			b.Group("run", b.Group("inner", s))
		}
		b.Main()
	}
	os.Exit(8)
}

// selfStep is a step that runs this test binary in the given mode.
func selfStep(b *Builder, name, mode string, grace time.Duration) *Step {
	return b.Step(name, func(ctx context.Context, r *Run) error {
		cmd := r.Command(ctx, os.Args[0])
		cmd.Env = append(os.Environ(), "BUILD_TEST_PROGRAM="+mode, "BUILD_TEST_DIR="+b.Dir())
		return r.foreground(ctx, cmd, grace)
	})
}

func setStdin(t *testing.T, s string) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "stdin")
	writeFile(t, p, s)
	f, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdin
	os.Stdin = f
	t.Cleanup(func() { os.Stdin = old; f.Close() })
}

func waitFile(t *testing.T, p string) {
	t.Helper()
	for i := 0; i < 1000; i++ {
		if _, err := os.Stat(p); err == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Errorf("%s never appeared", p)
}

func TestForegroundStreams(t *testing.T) {
	setStdin(t, "typed")
	t.Setenv("BUILD_TEST_PROGRAM", "echo")
	var out, errw bytes.Buffer
	b := New(&Options{Dir: t.TempDir(), Args: []string{"run"}, Stdout: &out, Stderr: &errw})
	b.Step("run", func(ctx context.Context, r *Run) error { return r.Foreground(ctx, os.Args[0], "a b") })
	if err := b.Run(context.Background()); err != nil {
		t.Fatal(err, errw.String())
	}
	if want := "args=[\"a b\"] in=\"typed\" env=\n"; out.String() != want {
		t.Errorf("stdout = %q, want %q", out.String(), want)
	}
	if !strings.HasPrefix(errw.String(), "to stderr\n") {
		t.Errorf("stderr = %q", errw.String())
	}
}

// Builder.Foreground runs the program an Exe step built for this machine.
func TestForegroundExe(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the go command")
	}
	setStdin(t, "")
	dir := module(t)
	writeFile(t, filepath.Join(dir, "cmd/show/main.go"), `package main

import (
	"fmt"
	"os"
	"path/filepath"
)

func main() {
	wd, _ := os.Getwd()
	fmt.Println(os.Args[1:], os.Getenv("SHOW"), filepath.Base(wd))
}
`)
	b, out := newTest(t, dir, "-Dversion=1.0", "run")
	exe := b.Exe("show", "./cmd/show", nil)
	b.Foreground("run", exe, &ForegroundOptions{Args: []string{"--demo"}, Env: []string{"SHOW=yes"}, Dir: "lib"})
	if err := b.Run(context.Background()); err != nil {
		t.Fatal(err, out)
	}
	if !strings.Contains(out.String(), "[--demo] yes lib\n") {
		t.Errorf("output = %q", out.String())
	}
}

// A program that is not built for this machine cannot run, and the step
// says so only when it is to run.
func TestForegroundNotForHost(t *testing.T) {
	b := New(&Options{Dir: t.TempDir(), Args: []string{"run"}, Stdout: io.Discard, Stderr: io.Discard})
	exe := b.Exe("show", ".", &ExeOptions{Targets: []Target{{OS: "plan9", Arch: "386"}}})
	b.Foreground("run", exe, nil)
	if err := b.Run(context.Background()); err == nil || !strings.Contains(err.Error(), "not built for") {
		t.Errorf("err = %v", err)
	}
}

func TestForegroundExitCode(t *testing.T) {
	setStdin(t, "")
	b := New(&Options{Dir: t.TempDir(), Args: []string{"run"}, Stdout: io.Discard, Stderr: io.Discard})
	selfStep(b, "run", "exit3", time.Second)
	err := b.Run(context.Background())
	var x *exitError
	var ee *exec.ExitError
	if !errors.As(err, &x) || x.code != 3 || !errors.As(err, &ee) {
		t.Fatalf("err = %v", err)
	}
}

// Main ends with the program's exit code.
func TestForegroundMainExitCode(t *testing.T) {
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), "BUILD_TEST_PROGRAM=main-exit3", "BUILD_TEST_DIR="+t.TempDir())
	out, err := cmd.CombinedOutput()
	var ee *exec.ExitError
	if !errors.As(err, &ee) || ee.ExitCode() != 3 {
		t.Fatalf("err = %v, want exit 3\n%s", err, out)
	}
}

// What other steps say while a program runs in the foreground comes
// after it.
func TestForegroundHolds(t *testing.T) {
	setStdin(t, "")
	dir := t.TempDir()
	var mu sync.Mutex
	var out bytes.Buffer
	w := lockedWriter{&mu, &out}
	b := New(&Options{Dir: dir, Args: []string{"-j", "4", "all"}, Stdout: w, Stderr: w})
	run := selfStep(b, "run", "turns", time.Second)
	other := b.Step("other", func(ctx context.Context, r *Run) error {
		waitFile(t, filepath.Join(dir, "started"))
		r.Printf("held")
		return nil
	})
	after := b.Step("after", func(context.Context, *Run) error {
		// other has ended and its line is written, or held.
		return os.WriteFile(filepath.Join(dir, "printed"), nil, 0o644)
	}).DependOn(other)
	b.Group("all", run, after)
	if err := b.Run(context.Background()); err != nil {
		t.Fatal(err, out.String())
	}
	s := out.String()
	second, held := strings.Index(s, "second\n"), strings.Index(s, "held\n")
	if second < 0 || held < second {
		t.Errorf("output of another step did not wait:\n%s", s)
	}
	if !strings.Contains(s, "✓ other") || strings.Index(s, "✓ other") < second {
		t.Errorf("status line did not wait:\n%s", s)
	}
}

type lockedWriter struct {
	mu *sync.Mutex
	w  io.Writer
}

func (l lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

// When the build fails, the program is interrupted, and killed if it
// goes on.
func TestForegroundStopped(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no interrupt for another process")
	}
	for _, mode := range []string{"interrupted", "stubborn"} {
		setStdin(t, "")
		dir := t.TempDir()
		b := New(&Options{Dir: dir, Args: []string{"-j", "4", "all"}, Stdout: io.Discard, Stderr: io.Discard})
		run := selfStep(b, "run", mode, 2*time.Second)
		bad := b.Step("bad", func(context.Context, *Run) error {
			waitFile(t, filepath.Join(dir, "started"))
			return errors.New("broken")
		})
		b.Group("all", run, bad)
		start := time.Now()
		err := b.Run(context.Background())
		var se *StepError
		if !errors.As(err, &se) || se.Step != "bad" {
			t.Errorf("%s: err = %v, want that of step bad alone", mode, err)
		}
		if d := time.Since(start); d > 30*time.Second {
			t.Errorf("%s: took %s", mode, d)
		}
		if _, err := os.Stat(filepath.Join(dir, "signaled")); err != nil {
			t.Errorf("%s: the program got no interrupt", mode)
		}
	}
}

// Ctrl+C in a terminal reaches the program once, and stopping it that way
// is not a failure.
func TestForegroundCtrlC(t *testing.T) { testCtrlC(t, "main-serve") }

// Nor is it when groups were asked for, which have nothing of their own
// left to do.
func TestForegroundCtrlCGroup(t *testing.T) { testCtrlC(t, "main-group") }

func testCtrlC(t *testing.T, mode string) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("needs a pseudo-terminal")
	}
	dir := t.TempDir()
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), "BUILD_TEST_PROGRAM="+mode, "BUILD_TEST_DIR="+dir, "TERM=xterm")
	p, err := pty.Start(cmd, nil)
	if err != nil {
		t.Skip("no pseudo-terminal:", err)
	}
	defer p.Close()
	var mu sync.Mutex
	var out bytes.Buffer
	read := make(chan struct{})
	go func() {
		defer close(read)
		io.Copy(lockedWriter{&mu, &out}, p)
	}()
	waitFile(t, filepath.Join(dir, "started"))
	if _, err := p.Write([]byte{3}); err != nil {
		t.Fatal(err)
	}
	err = cmd.Wait()
	select {
	case <-read:
	case <-time.After(2 * time.Second):
	}
	mu.Lock()
	defer mu.Unlock()
	if err != nil {
		t.Errorf("build: %v\n%s", err, out.String())
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "count")); string(got) != "1" {
		t.Errorf("the program got %s interrupts, want 1\n%s", got, out.String())
	}
	if strings.Contains(out.String(), "canceled") {
		t.Errorf("output:\n%s", out.String())
	}
}
