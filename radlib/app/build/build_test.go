package build

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/app/pack"
	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// newTest returns a Builder over a temporary directory with args.
func newTest(t *testing.T, dir string, args ...string) (*Builder, *bytes.Buffer) {
	t.Helper()
	if dir == "" {
		dir = t.TempDir()
	}
	var out bytes.Buffer
	if args == nil {
		args = []string{}
	}
	// Commands' error output is kept and shown if the test fails, so a
	// failing go command says why (#185: "go test ./...: exit status 1" on
	// Windows amd64 came with nothing else).
	stderr := &syncBuffer{}
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("build stdout:\n%s\nbuild stderr:\n%s", out.String(), stderr.String())
		}
	})
	b := New(&Options{Dir: dir, Args: args, Stdout: &out, Stderr: stderr})
	return b, &out
}

// syncBuffer is a bytes.Buffer that steps running at once can share.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Len()
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func TestOrderAndParallel(t *testing.T) {
	b, _ := newTest(t, "", "-j", "4", "all")
	var mu sync.Mutex
	var order []string
	var running, peak atomic.Int32
	rec := func(name string) func(context.Context, *Run) error {
		return func(context.Context, *Run) error {
			n := running.Add(1)
			for {
				p := peak.Load()
				if n <= p || peak.CompareAndSwap(p, n) {
					break
				}
			}
			time.Sleep(30 * time.Millisecond)
			running.Add(-1)
			mu.Lock()
			order = append(order, name)
			mu.Unlock()
			return nil
		}
	}
	a := b.Step("a", rec("a"))
	b1 := b.Step("b1", rec("b1")).DependOn(a)
	b2 := b.Step("b2", rec("b2")).DependOn(a)
	c := b.Step("c", rec("c")).DependOn(b1, b2)
	b.Group("all", c)
	if err := b.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(order) != 4 || order[0] != "a" || order[3] != "c" {
		t.Fatalf("order %v", order)
	}
	if peak.Load() < 2 {
		t.Errorf("b1 and b2 did not run in parallel (peak %d)", peak.Load())
	}
}

func TestJobsLimit(t *testing.T) {
	b, _ := newTest(t, "", "-j1", "all")
	var running, peak atomic.Int32
	var steps []*Step
	for _, n := range []string{"x", "y", "z"} {
		steps = append(steps, b.Step(n, func(context.Context, *Run) error {
			if v := running.Add(1); v > peak.Load() {
				peak.Store(v)
			}
			time.Sleep(10 * time.Millisecond)
			running.Add(-1)
			return nil
		}))
	}
	b.Group("all", steps...)
	if err := b.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if peak.Load() != 1 {
		t.Errorf("-j1 ran %d at once", peak.Load())
	}
}

func TestFailureStopsDependents(t *testing.T) {
	b, _ := newTest(t, "", "top")
	boom := errors.New("boom")
	ran := false
	bad := b.Step("bad", func(context.Context, *Run) error { return boom })
	b.Step("top", func(context.Context, *Run) error { ran = true; return nil }).DependOn(bad)
	err := b.Run(context.Background())
	var se *StepError
	if !errors.As(err, &se) || se.Step != "bad" || !errors.Is(err, boom) {
		t.Fatalf("got %v", err)
	}
	if ran {
		t.Error("dependent of a failed step ran")
	}
}

func TestFailureCancelsOthers(t *testing.T) {
	b, _ := newTest(t, "", "-j2", "all")
	slow := b.Step("slow", func(ctx context.Context, r *Run) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(testutil.Scale(5 * time.Second)):
			return errors.New("not cancelled")
		}
	})
	bad := b.Step("bad", func(context.Context, *Run) error { return errors.New("boom") })
	b.Group("all", slow, bad)
	start := time.Now()
	err := b.Run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "bad: boom") || strings.Contains(err.Error(), "slow") {
		t.Fatalf("got %v", err)
	}
	if time.Since(start) > testutil.Scale(3*time.Second) {
		t.Error("slow step was not cancelled")
	}
}

func TestCycle(t *testing.T) {
	b, _ := newTest(t, "", "a")
	a := b.Step("a", nil)
	c := b.Step("c", nil).DependOn(a)
	a.DependOn(c)
	if err := b.Run(context.Background()); !errors.Is(err, ErrCycle) || !strings.Contains(err.Error(), "a -> c -> a") {
		t.Fatalf("got %v", err)
	}
}

func TestUsageErrors(t *testing.T) {
	for _, args := range [][]string{
		{"-x"}, {"-j", "0"}, {"-j"}, {"-Dcount=many"}, {"-Dnope=1"}, {"-D=1"},
	} {
		b, _ := newTest(t, "", args...)
		b.Int("count", 1, "")
		b.Step("s", nil)
		b.Default(b.steps["s"])
		if err := b.Run(context.Background()); !errors.Is(err, ErrUsage) {
			t.Errorf("%q: got %v, want ErrUsage", args, err)
		}
	}
	b, _ := newTest(t, "", "missing")
	b.Step("s", nil)
	if err := b.Run(context.Background()); !errors.Is(err, ErrUnknownStep) {
		t.Errorf("got %v, want ErrUnknownStep", err)
	}
}

func TestBuildOptions(t *testing.T) {
	b, _ := newTest(t, "", "-Dversion=1.2.0", "-D", "level=3", "-Drelease", "-Dempty=", "-j=3", "-n", "-v", "-f")
	if v := b.Version(); v != "1.2.0" {
		t.Errorf("version %q", v)
	}
	if v := b.Int("level", 1, ""); v != 3 {
		t.Errorf("level %d", v)
	}
	if v := b.Bool("release", false, ""); !v {
		t.Error("release false")
	}
	if v := b.Bool("other", true, ""); !v {
		t.Error("default lost")
	}
	if v := b.String("empty", "x", ""); v != "" {
		t.Errorf("empty %q", v)
	}
	if b.jobs != 3 || !b.DryRun() || !b.Verbose() || !b.force {
		t.Errorf("flags: jobs %d dry %v verbose %v force %v", b.jobs, b.dryRun, b.verbose, b.force)
	}
	defer func() {
		if recover() == nil {
			t.Error("duplicate option did not panic")
		}
	}()
	b.String("level", "", "")
}

func TestList(t *testing.T) {
	b, out := newTest(t, "", "-l")
	b.String("channel", "stable", "release channel")
	s := b.Step("test", nil).Describe("run the tests")
	b.Default(s)
	if err := b.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"test  run the tests (default)", `channel=string  release channel (default "stable")`, `version=string  the version for packages and archives (default "from git describe")`, "-Dname=value"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("listing lacks %q:\n%s", want, out)
		}
	}
}

func writeFile(t *testing.T, p, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCache(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "src/a.txt"), "one")
	writeFile(t, filepath.Join(dir, "src/sub/b.txt"), "two")
	writeFile(t, filepath.Join(dir, "src/sub/skip.md"), "x")
	runs := 0
	run := func(args ...string) {
		t.Helper()
		b, _ := newTest(t, dir, append(args, "gen")...)
		gen := b.Step("gen", func(ctx context.Context, r *Run) error {
			runs++
			return os.WriteFile(r.Path("dist/out.txt"), []byte("x"), 0o644)
		}).Inputs("src/**/*.txt").Outputs("dist/out.txt")
		gen.Key("v1")
		os.MkdirAll(filepath.Join(dir, "dist"), 0o755)
		if err := b.Run(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	step := func(want int, what string) {
		t.Helper()
		run()
		if runs != want {
			t.Fatalf("%s: %d runs, want %d", what, runs, want)
		}
	}
	step(1, "first run")
	step(1, "unchanged")
	writeFile(t, filepath.Join(dir, "src/sub/skip.md"), "y")
	step(1, "file outside the pattern changed")
	writeFile(t, filepath.Join(dir, "src/sub/b.txt"), "three")
	step(2, "input changed")
	writeFile(t, filepath.Join(dir, "src/sub/deep/c.txt"), "new")
	step(3, "input added")
	os.Remove(filepath.Join(dir, "dist/out.txt"))
	step(4, "output removed")
	run("-f")
	if runs != 5 {
		t.Fatalf("-f: %d runs", runs)
	}
}

func TestCacheDependencyOutputs(t *testing.T) {
	dir := t.TempDir()
	runs := 0
	content := "a"
	run := func() {
		t.Helper()
		b, _ := newTest(t, dir, "use")
		mk := b.Step("make", func(ctx context.Context, r *Run) error {
			return writeAtomic(r.Path("dist/x"), []byte(content), 0o644)
		}).Outputs("dist/x")
		b.Step("use", func(context.Context, *Run) error { runs++; return nil }).DependOn(mk).Key()
		if err := b.Run(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	run()
	run()
	if runs != 1 {
		t.Fatalf("unchanged dependency output: %d runs", runs)
	}
	content = "b"
	run()
	if runs != 2 {
		t.Fatalf("changed dependency output: %d runs", runs)
	}
}

func TestDryRun(t *testing.T) {
	b, out := newTest(t, "", "-n", "top")
	ran := false
	a := b.Step("a", func(context.Context, *Run) error { ran = true; return nil })
	b.Group("top", a)
	if err := b.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if ran || out.String() != "a\ntop (group)\n" {
		t.Fatalf("ran %v, plan %q", ran, out)
	}
}

func TestPrefixedOutput(t *testing.T) {
	b, out := newTest(t, "", "-v", "-j2", "all")
	started := make(chan struct{})
	x := b.Step("x", func(ctx context.Context, r *Run) error {
		<-started
		io.WriteString(r.Stdout, "par")
		io.WriteString(r.Stdout, "tial\nline two\nend")
		return nil
	})
	y := b.Step("y", func(ctx context.Context, r *Run) error {
		close(started)
		time.Sleep(50 * time.Millisecond) // x writes while y runs
		return nil
	})
	b.Group("all", x, y)
	if err := b.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if out.String() != "x | partial\nx | line two\nx | end\n" {
		t.Fatalf("%q", out)
	}
}

func TestMatchElems(t *testing.T) {
	for _, c := range []struct {
		pat, name string
		want      bool
	}{
		{"**", "a/b/c", true},
		{"**/*.go", "a.go", true},
		{"**/*.go", "x/y/a.go", true},
		{"**/*.go", "x/y/a.txt", false},
		{"a/**/b", "a/b", true},
		{"a/**/b", "a/x/y/b", true},
		{"a/**/b", "a/x/y/c", false},
		{"*.go", "x/a.go", false},
		{"a/*/c", "a/b/c", true},
	} {
		if got := matchElems(strings.Split(c.pat, "/"), strings.Split(c.name, "/")); got != c.want {
			t.Errorf("%s ~ %s = %v", c.pat, c.name, got)
		}
	}
}

func TestExpandSkipsOutAndCache(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "a.go"), "")
	writeFile(t, filepath.Join(dir, "dist/b.go"), "")
	writeFile(t, filepath.Join(dir, ".build-cache/c.go"), "")
	writeFile(t, filepath.Join(dir, ".git/d.go"), "")
	b, _ := newTest(t, dir)
	got, err := b.expand([]string{"**/*.go", ".", "missing/**"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, []string{filepath.Join(dir, "a.go")}) {
		t.Fatalf("got %v", got)
	}
	// Named directly, the output directory is searched.
	if got, _ := b.expand([]string{"dist"}); len(got) != 1 {
		t.Fatalf("dist: %v", got)
	}
}

func TestTargets(t *testing.T) {
	ts := MustTargets("linux/amd64", "windows/arm64")
	if ts[1].ExeName("app") != "app.exe" || ts[0].ExeName("app") != "app" || ts[1].String() != "windows/arm64" {
		t.Fatal(ts)
	}
	for _, bad := range []string{"linux", "linux/", "Linux/amd64", "linux/amd64/x"} {
		if _, err := ParseTarget(bad); err == nil {
			t.Errorf("%q parsed", bad)
		}
	}
}

func TestPanics(t *testing.T) {
	mustPanic := func(name string, f func()) {
		t.Helper()
		defer func() {
			if recover() == nil {
				t.Errorf("%s did not panic", name)
			}
		}()
		f()
	}
	b, _ := newTest(t, "")
	b.Step("s", nil)
	mustPanic("duplicate", func() { b.Step("s", nil) })
	mustPanic("bad name", func() { b.Step("a b", nil) })
	mustPanic("empty cmd", func() { b.Cmd("c") })
	other, _ := newTest(t, "")
	mustPanic("foreign step", func() { b.Group("g", other.Step("o", nil)) })
	exe := b.Exe("e", "./x", &ExeOptions{Targets: MustTargets("linux/amd64")})
	app := &pack.App{ID: "org.example.App", Name: "App"}
	mustPanic("MacApp without darwin", func() { b.MacApp("m", exe, app, nil) })
	mustPanic("Sign without key", func() { b.Sign("sig", nil, exe) })
	// A nil app panics with words, not with a fault: on some Windows
	// machines Go can't recover from a fault (golang/go#81238).
	noApp := func(name string, f func()) {
		t.Helper()
		defer func() {
			if s, ok := recover().(string); !ok || !strings.Contains(s, "needs an app") {
				t.Errorf("%s without an app: %q", name, s)
			}
		}()
		f()
	}
	noApp("MacApp", func() { b.MacApp("n1", exe, nil, nil) })
	noApp("FlatpakManifest", func() { b.FlatpakManifest("n2", "app.json", nil, nil) })
	noApp("AppImageFromDir", func() { b.AppImageFromDir("n3", "AppDir", nil, nil) })
}

func TestQuietOutput(t *testing.T) {
	dir := t.TempDir()
	run := func(fail bool) string {
		var errOut, out bytes.Buffer
		b := New(&Options{Dir: dir, Args: []string{"all"}, Stdout: &out, Stderr: &errOut})
		s := b.Step("s", func(ctx context.Context, r *Run) error {
			fmt.Fprintln(r.Stdout, "log line")
			r.Printf("result")
			return nil
		}).Key("k")
		f := b.Step("f", func(ctx context.Context, r *Run) error {
			r.Logf("why it failed")
			if fail {
				return errors.New("boom")
			}
			return nil
		}).DependOn(s)
		b.Group("all", s, f)
		b.Run(context.Background())
		if fail && !strings.Contains(out.String(), "result\n") || strings.Contains(out.String(), "log line") {
			t.Errorf("stdout %q", out.String())
		}
		return errOut.String()
	}
	got := run(true)
	for _, re := range []string{`(?m)^✓ s \d+\.\ds$`, `(?m)^✗ f failed after \d+\.\ds\nwhy it failed$`, `(?m)^build: 1 ran, 1 failed in `} {
		if !regexp.MustCompile(re).MatchString(got) {
			t.Errorf("first run: no %s in\n%s", re, got)
		}
	}
	if strings.Contains(got, "log line") {
		t.Errorf("log of a passing step shown:\n%s", got)
	}
	got = run(false)
	for _, re := range []string{`(?m)^✓ s \(up to date\)$`, `(?m)^✓ f `, `(?m)^build: 1 ran, 1 up to date in `} {
		if !regexp.MustCompile(re).MatchString(got) {
			t.Errorf("second run: no %s in\n%s", re, got)
		}
	}
}

func TestTailBuffer(t *testing.T) {
	var tb tailBuffer
	chunk := bytes.Repeat([]byte("x"), maxLog/2)
	for i := 0; i < 6; i++ {
		tb.Write(chunk)
	}
	tb.Write([]byte("END"))
	got := tb.Bytes()
	if !bytes.HasPrefix(got, []byte("[earlier output dropped]\n")) || !bytes.HasSuffix(got, []byte("END")) || len(got) > maxLog+100 {
		t.Fatalf("len %d, prefix %q", len(got), got[:30])
	}
}

func TestVersionAndDate(t *testing.T) {
	dir := t.TempDir()
	b, _ := newTest(t, dir)
	if v := b.Version(); v != "dev" {
		t.Errorf("version outside git: %q", v)
	}
	if d := b.SourceDate(); !d.IsZero() {
		t.Errorf("date outside git: %v", d)
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t",
			"GIT_COMMITTER_EMAIL=t@example.com", "GIT_COMMITTER_DATE=1700000000 +0000", "GIT_AUTHOR_DATE=1700000000 +0000")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q")
	writeFile(t, filepath.Join(dir, "a"), "a")
	git("add", "a")
	git("commit", "-q", "-m", "one")
	b, _ = newTest(t, dir)
	if v := b.Version(); !regexp.MustCompile(`^0\.0\.0-[0-9a-f]{7,}$`).MatchString(v) {
		t.Errorf("untagged version %q", v)
	}
	git("tag", "v1.2.0")
	b, _ = newTest(t, dir)
	if v := b.Version(); v != "1.2.0" {
		t.Errorf("tagged version %q", v)
	}
	if d := b.SourceDate(); d.Unix() != 1700000000 {
		t.Errorf("commit date %v", d)
	}
	writeFile(t, filepath.Join(dir, "a"), "changed")
	b, _ = newTest(t, dir, "-Dversion=9")
	if v := b.Version(); v != "9" {
		t.Errorf("-Dversion: %q", v)
	}
	b, _ = newTest(t, dir)
	if v := b.Version(); v != "1.2.0-dirty" {
		t.Errorf("dirty version %q", v)
	}
	t.Setenv("SOURCE_DATE_EPOCH", "1600000000")
	b, _ = newTest(t, dir)
	if d := b.SourceDate(); d.Unix() != 1600000000 {
		t.Errorf("SOURCE_DATE_EPOCH: %v", d)
	}
	t.Setenv("SOURCE_DATE_EPOCH", "soon")
	b, _ = newTest(t, dir, "s")
	b.Step("s", nil)
	b.SourceDate()
	if err := b.Run(context.Background()); !errors.Is(err, ErrUsage) {
		t.Errorf("bad SOURCE_DATE_EPOCH: %v", err)
	}
	defer func() {
		if recover() == nil {
			t.Error("declaring version did not panic")
		}
	}()
	b.String("version", "", "")
}
