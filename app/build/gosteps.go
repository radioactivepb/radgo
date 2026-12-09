package build

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"go/format"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// Target is a platform to build for, as GOOS and GOARCH values.
type Target struct {
	OS   string // GOOS, such as "linux", "darwin", "windows"
	Arch string // GOARCH, such as "amd64", "arm64", "386"
}

// Host returns the platform the build runs on.
func Host() Target { return Target{OS: runtime.GOOS, Arch: runtime.GOARCH} }

// String returns "os/arch".
func (t Target) String() string { return t.OS + "/" + t.Arch }

// ExeName returns name with ".exe" added for Windows.
func (t Target) ExeName(name string) string {
	if t.OS == "windows" && !strings.HasSuffix(name, ".exe") {
		return name + ".exe"
	}
	return name
}

// ParseTarget parses "os/arch", as listed by go tool dist list. It
// checks the form only; the go command rejects platforms it does not
// support when it runs.
func ParseTarget(s string) (Target, error) {
	osName, arch, ok := strings.Cut(s, "/")
	if !ok || !lowerAlnum(osName) || !lowerAlnum(arch) {
		return Target{}, fmt.Errorf("build: target %q is not os/arch", s)
	}
	return Target{OS: osName, Arch: arch}, nil
}

// MustTargets parses each "os/arch" with [ParseTarget] and panics on a
// malformed one. It is meant for literals in build.go.
func MustTargets(s ...string) []Target {
	ts := make([]Target, len(s))
	for i, v := range s {
		t, err := ParseTarget(v)
		if err != nil {
			panic(err)
		}
		ts[i] = t
	}
	return ts
}

func lowerAlnum(s string) bool {
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9') {
			return false
		}
	}
	return s != ""
}

// goEnv returns the environment for a go command: the build's own,
// CGO_ENABLED=0, the target, then extra (later entries win).
func goEnv(t *Target, extra []string) []string {
	env := append(os.Environ(), "CGO_ENABLED=0")
	if t != nil {
		env = append(env, "GOOS="+t.OS, "GOARCH="+t.Arch)
	}
	return append(env, extra...)
}

// forTargets runs fn for each target at once and joins the errors.
func forTargets(targets []Target, fn func(t Target) error) error {
	errs := make([]error, len(targets))
	var wg sync.WaitGroup
	for i, t := range targets {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := fn(t); err != nil {
				errs[i] = fmt.Errorf("%s: %w", t, err)
			}
		}()
	}
	wg.Wait()
	return errors.Join(errs...)
}

func orHost(ts []Target) []Target {
	if len(ts) == 0 {
		return []Target{Host()}
	}
	return append([]Target(nil), ts...)
}

// ExeOptions configure [Builder.Exe]. The zero value builds for the
// host with -trimpath.
type ExeOptions struct {
	// Targets are the platforms to build for, all at once. Empty means
	// the host.
	Targets []Target
	// LDFlags are joined with spaces and passed as -ldflags, such as
	// "-X main.version=1.2.0".
	LDFlags []string
	// Tags are build tags, passed as -tags.
	Tags []string
	// Strip drops the symbol table and debug information (-ldflags
	// "-s -w"), for smaller release binaries.
	Strip bool
	// KeepPaths leaves out -trimpath, so binaries record the local file
	// paths of the source. The default trims them, which keeps builds
	// reproducible across machines.
	KeepPaths bool
	// Flags are more go build flags, placed before the package.
	Flags []string
	// Env adds environment variables ("NAME=value") for the go command.
	// CGO_ENABLED is 0 unless Env sets it.
	Env []string
}

// Exe is a step that builds one program for one or more targets. It
// embeds its [*Step], so the Step methods apply to it.
type Exe struct {
	*Step
	name    string
	targets []Target
}

// Exe adds a step named name that builds the main package pkg (an
// import path or a "./" path relative to the project root) with go
// build, once per target, with CGO_ENABLED=0. Each binary is written to
// OutDir/bin/OS-ARCH/name (name.exe for Windows); see [Exe.Path]. The
// go command caches compiling, so the step always runs and is quick
// when nothing changed. It panics like [Builder.Step].
func (b *Builder) Exe(name, pkg string, opt *ExeOptions) *Exe {
	o := ExeOptions{}
	if opt != nil {
		o = *opt
	}
	e := &Exe{name: filepath.Base(name), targets: orHost(o.Targets)}
	ldflags := append([]string(nil), o.LDFlags...)
	if o.Strip {
		ldflags = append(ldflags, "-s", "-w")
	}
	e.Step = b.newStep(name, func(ctx context.Context, r *Run) error {
		return forTargets(e.targets, func(t Target) error {
			args := []string{"build", "-o", e.Path(t)}
			if !o.KeepPaths {
				args = append(args, "-trimpath")
			}
			if len(o.Tags) > 0 {
				args = append(args, "-tags", strings.Join(o.Tags, ","))
			}
			if len(ldflags) > 0 {
				args = append(args, "-ldflags", strings.Join(ldflags, " "))
			}
			args = append(append(args, o.Flags...), pkg)
			cmd := r.Command(ctx, b.goCmd, args...)
			cmd.Env = goEnv(&t, o.Env)
			return r.run(cmd)
		})
	})
	for _, t := range e.targets {
		e.Outputs(e.Path(t))
	}
	return e
}

// Describe is [Step.Describe], returning e so calls chain.
func (e *Exe) Describe(text string) *Exe { e.Step.Describe(text); return e }

// DependOn is [Step.DependOn], returning e so calls chain.
func (e *Exe) DependOn(deps ...Task) *Exe { e.Step.DependOn(deps...); return e }

// Inputs is [Step.Inputs], returning e so calls chain. Inputs make e
// skip go build entirely while they are unchanged.
func (e *Exe) Inputs(patterns ...string) *Exe { e.Step.Inputs(patterns...); return e }

// Key is [Step.Key], returning e so calls chain.
func (e *Exe) Key(values ...string) *Exe { e.Step.Key(values...); return e }

// Targets returns the platforms e builds for. The slice is a copy.
func (e *Exe) Targets() []Target { return append([]Target(nil), e.targets...) }

// Path returns the absolute path e writes its binary to for t, whether
// or not t is one of e's targets.
func (e *Exe) Path(t Target) string {
	return filepath.Join(e.b.outDir, "bin", t.OS+"-"+t.Arch, t.ExeName(e.name))
}

// TestOptions configure [Builder.Test]. The zero value tests ./... on
// the host.
type TestOptions struct {
	// Packages to test. Empty means "./...".
	Packages []string
	// Targets run the tests once per platform, which works for
	// platforms the host can execute (linux/386 on linux/amd64) or with
	// a go_GOOS_GOARCH exec wrapper on PATH. Empty means the host.
	Targets []Target
	Short   bool          // -short
	Run     string        // -run regexp; empty runs every test
	Count   int           // -count; zero means go test's default (cached results allowed)
	Timeout time.Duration // -timeout; zero means go test's default (10 minutes)
	Tags    []string      // -tags
	// Flags are more go test flags, placed before the packages.
	Flags []string
	// Env adds environment variables for the go command.
	Env []string
}

// Test adds a step that runs go test with CGO_ENABLED=0 (so -race,
// which needs cgo, is not available). The go command caches passing
// results. It panics like [Builder.Step].
func (b *Builder) Test(name string, opt *TestOptions) *Step {
	o := TestOptions{}
	if opt != nil {
		o = *opt
	}
	targets, explicit := orHost(o.Targets), len(o.Targets) > 0
	pkgs := orAll(o.Packages)
	return b.newStep(name, func(ctx context.Context, r *Run) error {
		return forTargets(targets, func(t Target) error {
			args := []string{"test"}
			if o.Short {
				args = append(args, "-short")
			}
			if o.Run != "" {
				args = append(args, "-run", o.Run)
			}
			if o.Count > 0 {
				args = append(args, fmt.Sprintf("-count=%d", o.Count))
			}
			if o.Timeout > 0 {
				args = append(args, "-timeout", o.Timeout.String())
			}
			if len(o.Tags) > 0 {
				args = append(args, "-tags", strings.Join(o.Tags, ","))
			}
			args = append(append(args, o.Flags...), pkgs...)
			cmd := r.Command(ctx, b.goCmd, args...)
			if explicit {
				cmd.Env = goEnv(&t, o.Env)
			} else {
				cmd.Env = goEnv(nil, o.Env)
			}
			return r.run(cmd)
		})
	})
}

// VetOptions configure [Builder.Vet]. The zero value vets ./... for the
// host.
type VetOptions struct {
	// Packages to vet. Empty means "./...".
	Packages []string
	// Targets vet once per platform, which type-checks the files for
	// each. Empty means the host.
	Targets []Target
	Tags    []string // -tags
	// Flags are more go vet flags, placed before the packages.
	Flags []string
	// Env adds environment variables for the go command.
	Env []string
}

// Vet adds a step that runs go vet for each target, all at once. It
// panics like [Builder.Step].
func (b *Builder) Vet(name string, opt *VetOptions) *Step {
	o := VetOptions{}
	if opt != nil {
		o = *opt
	}
	targets := orHost(o.Targets)
	pkgs := orAll(o.Packages)
	return b.newStep(name, func(ctx context.Context, r *Run) error {
		return forTargets(targets, func(t Target) error {
			args := []string{"vet"}
			if len(o.Tags) > 0 {
				args = append(args, "-tags", strings.Join(o.Tags, ","))
			}
			args = append(append(args, o.Flags...), pkgs...)
			cmd := r.Command(ctx, b.goCmd, args...)
			cmd.Env = goEnv(&t, o.Env)
			return r.run(cmd)
		})
	})
}

// GenerateOptions configure [Builder.Generate]. The zero value runs
// every //go:generate line in ./... .
type GenerateOptions struct {
	// Packages to generate. Empty means "./...".
	Packages []string
	// Run selects directives by regexp (-run). Empty runs all.
	Run string
	// Env adds environment variables for the go command.
	Env []string
}

// Generate adds a step that runs go generate. go generate has no cache
// of its own: declare the generators' inputs with [Step.Inputs] (and
// what they write with [Step.Outputs]) to skip it when nothing changed.
// It panics like [Builder.Step].
func (b *Builder) Generate(name string, opt *GenerateOptions) *Step {
	o := GenerateOptions{}
	if opt != nil {
		o = *opt
	}
	pkgs := orAll(o.Packages)
	s := b.newStep(name, func(ctx context.Context, r *Run) error {
		args := []string{"generate"}
		if o.Run != "" {
			args = append(args, "-run", o.Run)
		}
		cmd := r.Command(ctx, b.goCmd, append(args, pkgs...)...)
		cmd.Env = goEnv(nil, o.Env)
		return r.run(cmd)
	})
	s.autoKey = append([]string{o.Run}, pkgs...)
	return s
}

func orAll(pkgs []string) []string {
	if len(pkgs) == 0 {
		return []string{"./..."}
	}
	return append([]string(nil), pkgs...)
}

// FmtOptions configure [Builder.Fmt]. The zero value checks every .go
// file under the project root.
type FmtOptions struct {
	// Dirs to search, relative to the project root. Empty means ".".
	Dirs []string
	// Write rewrites badly formatted files instead of failing.
	Write bool
}

// Fmt adds a step that checks that Go files are formatted as gofmt
// formats them (go/format), and fails listing those that are not; with
// Write it reformats them instead. It skips directories named testdata
// or starting with "." or "_", as the go command does, and the output
// and cache directories. A file that does not parse fails the step. It
// panics like [Builder.Step].
func (b *Builder) Fmt(name string, opt *FmtOptions) *Step {
	o := FmtOptions{}
	if opt != nil {
		o = *opt
	}
	dirs := o.Dirs
	if len(dirs) == 0 {
		dirs = []string{"."}
	}
	return b.newStep(name, func(ctx context.Context, r *Run) error {
		var bad []string
		for _, d := range dirs {
			root := r.Path(d)
			err := filepath.WalkDir(root, func(p string, de fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if err := ctx.Err(); err != nil {
					return err
				}
				n := de.Name()
				if de.IsDir() {
					if p != root && (n == "testdata" || strings.HasPrefix(n, ".") || strings.HasPrefix(n, "_") || p == b.outDir || p == b.cacheDir) {
						return filepath.SkipDir
					}
					return nil
				}
				if !de.Type().IsRegular() || !strings.HasSuffix(n, ".go") {
					return nil
				}
				src, err := os.ReadFile(p)
				if err != nil {
					return err
				}
				out, err := format.Source(src)
				if err != nil {
					return err
				}
				if bytes.Equal(src, out) {
					return nil
				}
				rel, _ := filepath.Rel(b.dir, p)
				if o.Write {
					r.Logf("gofmt %s", rel)
					info, err := de.Info()
					if err != nil {
						return err
					}
					return os.WriteFile(p, out, info.Mode().Perm())
				}
				bad = append(bad, rel)
				return nil
			})
			if err != nil {
				return err
			}
		}
		if len(bad) > 0 {
			return fmt.Errorf("not gofmt-formatted: %s", strings.Join(bad, ", "))
		}
		return nil
	})
}
