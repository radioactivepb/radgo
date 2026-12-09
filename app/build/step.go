package build

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Task is anything that stands for a step: a [*Step], or a type that
// embeds one such as [*Exe]. Your own types can embed *Step to be Tasks
// too.
type Task interface {
	step() *Step
}

// Step is a named node of the build graph. Make steps with the
// [Builder] methods; the methods here add to a step and return it, so
// calls chain:
//
//	gen := b.Cmd("icons", "go", "run", "./tools/icons").
//		Inputs("tools/icons/**").Outputs("assets/icons")
//
// Describe a step before running starts; it must not change afterwards.
type Step struct {
	b       *Builder
	name    string
	desc    string
	deps    []*Step
	action  func(ctx context.Context, r *Run) error
	inputs  []string
	outputs []string
	key     []string
	keyed   bool
	autoKey []string // hashed into the key without making the step cacheable
	// dynOutputs returns outputs known only at run time (Sign's
	// signatures), or is nil.
	dynOutputs func() []string
}

func (s *Step) step() *Step { return s }

// Name returns the step's name, the one used on the command line.
func (s *Step) Name() string { return s.name }

// Describe sets the one-line description shown by -l.
func (s *Step) Describe(text string) *Step {
	s.desc = text
	return s
}

// DependOn makes s run after each of deps has finished successfully.
// It panics if a dependency belongs to another Builder.
func (s *Step) DependOn(deps ...Task) *Step {
	for _, d := range deps {
		s.deps = append(s.deps, s.b.own(d))
	}
	return s
}

// Inputs declares the files the step reads, as patterns relative to the
// project root (or absolute): a file, a directory (every file under
// it), or a pattern in [path.Match] syntax per element, where an element
// "**" matches any number of directories ("gfx/**/*.go"). Declaring
// inputs makes the step cacheable (see the package doc). Directories
// named .git, the output directory and the cache directory are never
// searched. A pattern that matches nothing is not an error.
func (s *Step) Inputs(patterns ...string) *Step {
	s.inputs = append(s.inputs, patterns...)
	return s
}

// Outputs declares the files or directories the step writes, relative
// to the project root (or absolute). A cacheable step is only skipped
// when they all exist, and steps that depend on it hash their contents
// into their own keys.
func (s *Step) Outputs(paths ...string) *Step {
	s.outputs = append(s.outputs, paths...)
	return s
}

// OutputPaths returns the step's declared outputs as absolute paths.
// The returned slice is a copy.
func (s *Step) OutputPaths() []string {
	out := make([]string, len(s.outputs))
	for i, p := range s.outputs {
		out[i] = s.b.abs(p, "")
	}
	return out
}

// outputsNow returns the declared outputs plus those only known at
// run time.
func (s *Step) outputsNow() []string {
	out := s.OutputPaths()
	if s.dynOutputs != nil {
		out = append(out, s.dynOutputs()...)
	}
	return out
}

// Key adds strings to the step's cache key, such as a version or the
// settings a step function uses, and makes the step cacheable.
func (s *Step) Key(values ...string) *Step {
	s.key = append(s.key, values...)
	s.keyed = true
	return s
}

func (s *Step) cacheable() bool { return len(s.inputs) > 0 || s.keyed }

// own returns t's step, checking that it belongs to b.
func (b *Builder) own(t Task) *Step {
	s := t.step()
	if s == nil || s.b != b {
		panic("build: step belongs to another Builder")
	}
	return s
}

// newStep registers a step. It panics on an invalid or duplicate name:
// step names are fixed in build.go, so either is a programming error.
func (b *Builder) newStep(name string, action func(context.Context, *Run) error) *Step {
	if !validName(name) {
		panic(fmt.Sprintf("build: invalid step name %q", name))
	}
	if b.steps[name] != nil {
		panic(fmt.Sprintf("build: step %q defined twice", name))
	}
	s := &Step{b: b, name: name, action: action}
	b.steps[name] = s
	b.order = append(b.order, s)
	return s
}

// Step adds a step that calls fn. fn runs on its own goroutine, possibly
// at the same time as other steps; ctx is cancelled when another step
// fails or the build is interrupted. A nil fn makes a step that only
// groups its dependencies. Step names are letters, digits and "-_./:";
// Step panics on an invalid name or one already used.
func (b *Builder) Step(name string, fn func(ctx context.Context, r *Run) error) *Step {
	return b.newStep(name, fn)
}

// Group adds a step that does nothing itself and depends on steps, so
// that one name runs them all. It panics like [Builder.Step].
func (b *Builder) Group(name string, steps ...Task) *Step {
	return b.newStep(name, nil).DependOn(steps...)
}

// Cmd adds a step that runs the command argv in the project root with
// the environment of the build. The arguments are part of the step's
// cache key when it is cacheable. It panics if argv is empty and like
// [Builder.Step].
func (b *Builder) Cmd(name string, argv ...string) *Step {
	if len(argv) == 0 {
		panic("build: Cmd needs a command")
	}
	argv = append([]string(nil), argv...)
	s := b.newStep(name, func(ctx context.Context, r *Run) error {
		return r.Exec(ctx, argv[0], argv[1:]...)
	})
	s.autoKey = argv
	return s
}

// Run is the handle a step's function gets: where to work, how to log
// and how to run commands. It is used from the step's goroutine.
type Run struct {
	b    *Builder
	step *Step
	// Stdout and Stderr receive the step's output. While several steps
	// run at once, each line is prefixed with the step's name.
	Stdout, Stderr io.Writer
}

// Name returns the running step's name.
func (r *Run) Name() string { return r.step.name }

// Dir returns the absolute project root.
func (r *Run) Dir() string { return r.b.dir }

// OutDir returns the absolute output directory. It may not exist yet.
func (r *Run) OutDir() string { return r.b.outDir }

// Path returns p made absolute against the project root; an absolute p
// is returned cleaned.
func (r *Run) Path(p string) string { return r.b.abs(p, ".") }

// Logf writes a line to the step's Stderr.
func (r *Run) Logf(format string, args ...any) {
	fmt.Fprintf(r.Stderr, strings.TrimSuffix(format, "\n")+"\n", args...)
}

// Command returns an exec.Cmd for name and args that runs in the
// project root, writes to the step's Stdout and Stderr, inherits the
// build's environment, and is killed when ctx is cancelled. Change its
// fields before starting it as needed.
func (r *Run) Command(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = r.b.dir
	cmd.Stdout, cmd.Stderr = r.Stdout, r.Stderr
	return cmd
}

// Exec runs name with args like [Run.Command] and waits for it. With -v
// it prints the command first. The error says which command failed.
func (r *Run) Exec(ctx context.Context, name string, args ...string) error {
	return r.run(r.Command(ctx, name, args...))
}

func (r *Run) run(cmd *exec.Cmd) error {
	if r.b.verbose {
		var env []string
		for _, e := range cmd.Env {
			if strings.HasPrefix(e, "GOOS=") || strings.HasPrefix(e, "GOARCH=") || strings.HasPrefix(e, "CGO_ENABLED=") {
				env = append(env, e)
			}
		}
		r.Logf("$ %s", strings.Join(append(env, cmd.Args...), " "))
	}
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s: %w", strings.Join(cmd.Args, " "), err)
	}
	return nil
}

// topo returns roots and their dependencies with every step after its
// dependencies, or an error wrapping ErrCycle.
func topo(roots []*Step) ([]*Step, error) {
	const (
		visiting = 1
		done     = 2
	)
	state := map[*Step]int{}
	var order []*Step
	var stack []string
	var visit func(s *Step) error
	visit = func(s *Step) error {
		switch state[s] {
		case done:
			return nil
		case visiting:
			i := len(stack) - 1
			for i > 0 && stack[i] != s.name {
				i--
			}
			return fmt.Errorf("%w: %s -> %s", ErrCycle, strings.Join(stack[i:], " -> "), s.name)
		}
		state[s] = visiting
		stack = append(stack, s.name)
		for _, d := range s.deps {
			if err := visit(d); err != nil {
				return err
			}
		}
		stack = stack[:len(stack)-1]
		state[s] = done
		order = append(order, s)
		return nil
	}
	for _, s := range roots {
		if err := visit(s); err != nil {
			return nil, err
		}
	}
	return order, nil
}

// execute runs plan (in dependency order) with at most b.jobs steps at
// once.
func (b *Builder) execute(ctx context.Context, plan []*Step) error {
	if b.dryRun {
		for _, s := range plan {
			b.printf(b.stdout, "%s\n", b.planLine(s))
		}
		return nil
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(map[*Step]chan struct{}, len(plan))
	failed := make(map[*Step]bool, len(plan))
	for _, s := range plan {
		done[s] = make(chan struct{})
	}
	sem := make(chan struct{}, b.jobs)
	var (
		mu   sync.Mutex
		errs []error
		wg   sync.WaitGroup
	)
	for _, s := range plan {
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer close(done[s])
			for _, d := range s.deps {
				<-done[d]
			}
			mu.Lock()
			skip := ctx.Err() != nil
			for _, d := range s.deps {
				skip = skip || failed[d]
			}
			if skip {
				failed[s] = true
			}
			mu.Unlock()
			if skip {
				return
			}
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				mu.Lock()
				failed[s] = true
				mu.Unlock()
				return
			}
			err := b.runStep(ctx, s)
			<-sem
			if err != nil {
				mu.Lock()
				failed[s] = true
				if ctx.Err() == nil || !errors.Is(err, context.Canceled) {
					errs = append(errs, &StepError{Step: s.name, Err: err})
				}
				mu.Unlock()
				cancel()
			}
		}()
	}
	wg.Wait()
	if len(errs) == 0 && ctx.Err() != nil {
		if err := context.Cause(ctx); err != nil && !errors.Is(err, context.Canceled) {
			return err
		}
		return fmt.Errorf("build: %w", ctx.Err())
	}
	return errors.Join(errs...)
}

// planLine describes what a dry run would do with s.
func (b *Builder) planLine(s *Step) string {
	switch {
	case s.action == nil:
		return s.name + " (group)"
	case s.cacheable() && !b.force:
		key, err := b.cacheKey(s)
		if err == nil && b.upToDate(s, key) {
			return s.name + " (up to date)"
		}
	}
	return s.name
}

// runStep runs one step, consulting and updating the cache.
func (b *Builder) runStep(ctx context.Context, s *Step) error {
	if s.action == nil {
		return nil
	}
	cacheable := s.cacheable()
	if cacheable && !b.force {
		key, err := b.cacheKey(s)
		if err != nil {
			return err
		}
		if b.upToDate(s, key) {
			// Printed always, so a skipped step does not look like one
			// that never ran.
			b.printf(b.stderr, "• %s (up to date)\n", s.name)
			return nil
		}
	}
	b.printf(b.stderr, "• %s\n", s.name)
	b.active.Add(1)
	defer b.active.Add(-1)
	lo := &lineWriter{b: b, w: b.stdout, prefix: s.name + " | "}
	le := &lineWriter{b: b, w: b.stderr, prefix: s.name + " | "}
	start := time.Now()
	err := s.action(ctx, &Run{b: b, step: s, Stdout: lo, Stderr: le})
	lo.flush()
	le.flush()
	if err != nil {
		return err
	}
	if b.verbose {
		b.printf(b.stderr, "• %s done in %v\n", s.name, time.Since(start).Round(time.Millisecond))
	}
	if cacheable {
		// The key is taken after the run, so a step that rewrites its
		// own inputs (go generate) is not rerun next time.
		key, err := b.cacheKey(s)
		if err != nil {
			return err
		}
		return b.storeKey(s, key)
	}
	return nil
}

// lineWriter writes whole lines, so parallel steps' output does not
// interleave mid-line, and prefixes them while several steps run.
type lineWriter struct {
	b      *Builder
	w      io.Writer
	prefix string
	mu     sync.Mutex
	buf    []byte
}

func (l *lineWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.buf = append(l.buf, p...)
	if i := bytes.LastIndexByte(l.buf, '\n'); i >= 0 {
		l.emit(l.buf[:i+1])
		l.buf = append(l.buf[:0], l.buf[i+1:]...)
	}
	return len(p), nil
}

func (l *lineWriter) flush() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.buf) > 0 {
		l.emit(append(l.buf, '\n'))
		l.buf = l.buf[:0]
	}
}

func (l *lineWriter) emit(lines []byte) {
	prefix := ""
	if l.b.active.Load() > 1 {
		prefix = l.prefix
	}
	var out []byte
	for len(lines) > 0 {
		i := bytes.IndexByte(lines, '\n')
		out = append(out, prefix...)
		out = append(out, lines[:i+1]...)
		lines = lines[i+1:]
	}
	l.b.outMu.Lock()
	l.w.Write(out)
	l.b.outMu.Unlock()
}

// cacheKey hashes everything a cacheable step declares it depends on.
func (b *Builder) cacheKey(s *Step) (string, error) {
	h := sha256.New()
	field := func(kind, v string) { fmt.Fprintf(h, "%s %d %s\n", kind, len(v), v) }
	field("step", s.name)
	for _, k := range s.autoKey {
		field("auto", k)
	}
	for _, k := range s.key {
		field("key", k)
	}
	files, err := b.expand(s.inputs)
	if err != nil {
		return "", fmt.Errorf("inputs: %w", err)
	}
	for _, d := range s.deps {
		for _, p := range d.outputsNow() {
			more, err := b.expand([]string{p})
			if err != nil {
				return "", fmt.Errorf("outputs of %s: %w", d.name, err)
			}
			files = append(files, more...)
		}
	}
	files = dedupSorted(files)
	for _, f := range files {
		rel, err := filepath.Rel(b.dir, f)
		if err != nil {
			rel = f
		}
		field("file", filepath.ToSlash(rel))
		sum, err := fileHash(f)
		if err != nil {
			return "", err
		}
		field("sum", sum)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func fileHash(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func (b *Builder) keyFile(s *Step) string {
	name := strings.NewReplacer("/", "_", ":", "_").Replace(s.name)
	return filepath.Join(b.cacheDir, "keys", name)
}

func (b *Builder) upToDate(s *Step, key string) bool {
	old, err := os.ReadFile(b.keyFile(s))
	if err != nil || strings.TrimSpace(string(old)) != key {
		return false
	}
	for _, p := range s.outputsNow() {
		if _, err := os.Stat(p); err != nil {
			return false
		}
	}
	return true
}

func (b *Builder) storeKey(s *Step, key string) error {
	p := b.keyFile(s)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.%d.tmp", p, os.Getpid())
	if err := os.WriteFile(tmp, []byte(key+"\n"), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}
