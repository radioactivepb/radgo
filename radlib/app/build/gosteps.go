package build

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"go/format"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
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

// goCommand returns the go command with args, run in dir (relative to
// the project root; empty means the root) for the target t (nil means
// the host), with env added to its environment.
func (b *Builder) goCommand(ctx context.Context, r *Run, dir string, t *Target, env []string, args ...string) *exec.Cmd {
	name := b.goCmd
	// A relative path of a go command counts from the project root,
	// whatever dir is.
	if filepath.Base(name) != name && !filepath.IsAbs(name) {
		name = filepath.Join(b.dir, name)
	}
	cmd := r.Command(ctx, name, args...)
	if d := b.abs(dir, "."); d != b.dir {
		cmd.Dir = d
		// exec sets PWD only without an environment of its own, and the
		// go command takes a linked folder's name from it.
		env = append([]string{"PWD=" + d}, env...)
	}
	cmd.Env = goEnv(t, env)
	return cmd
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
	// Dir is the folder the go command runs in, relative to the project
	// root (or absolute), for a program of a Go module below the project,
	// such as "helper" with its own go.mod. The package given to Exe, and
	// relative paths in Flags and Env, count from there. The resources
	// of Windows are written beside that package, and [Builder.Licenses]
	// asks the go command there for the program's modules. Other paths,
	// such as the binary's and Windows.Icons, do not change. Empty means
	// the project root.
	//
	// Experimental: new in 1.4.
	Dir string
	// Windows, when not nil, embeds an icon, version information and
	// a manifest in the programs built for Windows. For each Windows
	// target, before go build, the step writes them as
	// zz_appbuild_windows_ARCH.syso into the main package's directory
	// and leaves the file there, so that a plain go build embeds them
	// too; it is rewritten only when its contents change. Add
	// zz_appbuild_windows_*.syso to .gitignore: an untracked file
	// marks the build as modified in its embedded VCS information. If
	// the package already has another .syso file with resources for
	// the target (from rsrc or go-winres), the build fails, as the Go
	// linker takes one resource section only. An empty
	// OriginalFilename is the program's file name.
	Windows *WinResources
	// GUI links the programs built for Windows for the GUI subsystem
	// (-ldflags=-H=windowsgui), so that opening one does not also open
	// a console window. It has no effect on other platforms.
	// [Builder.App] sets it unless the program is a command-line one
	// (pack.App.Terminal).
	GUI bool
	// SignWindows, when not nil, signs each program built for Windows in
	// place, for example by running signtool with [Run.Command]. With
	// several Windows targets it is called for them at the same time.
	//
	// Experimental: new in 0.6.
	SignWindows func(ctx context.Context, r *Run, file string) error
}

// exeInfo is what an Exe step builds.
type exeInfo struct {
	name    string
	targets []Target
	flat    bool // one host binary written straight into OutDir
	// winAuto: the Windows resources were filled in by App, so another
	// resource file in the package skips them instead of failing.
	winAuto bool
	// What go build was given that decides which packages are linked,
	// for [Builder.Licenses].
	pkg, dir         string
	tags, flags, env []string
	signed           bool   // its Windows programs are signed
	os               string // Program.OS
}

// Exe adds a step named name that builds the main package pkg (an
// import path or a "./" path relative to the project root) with go
// build, once per target, all at once, with CGO_ENABLED=0. Each binary
// is written to OutDir/bin/OS-ARCH/BASE, where BASE is the last element
// of name (with ".exe" for Windows); [Step.Binary] returns the path.
// Packaging steps use that base name for the program inside the
// package. The go command caches compiling, so the step always runs and
// is quick when nothing changed. It panics like [Builder.Step].
func (b *Builder) Exe(name, pkg string, opt *ExeOptions) *Step {
	return b.exeStep(name, path.Base(name), pkg, opt, false)
}

// exeStep is Exe with the binary's base name given; flat writes a host
// build to OutDir/base instead of OutDir/bin/OS-ARCH/base.
func (b *Builder) exeStep(name, base, pkg string, opt *ExeOptions, flat bool) *Step {
	o := ExeOptions{}
	if opt != nil {
		o = *opt
	}
	ldflags := append([]string(nil), o.LDFlags...)
	if o.Strip {
		ldflags = append(ldflags, "-s", "-w")
	}
	var s *Step
	s = b.newStep(name, func(ctx context.Context, r *Run) error {
		return forTargets(s.exe.targets, func(t Target) error {
			args := []string{"build", "-o", s.Binary(t)}
			if !o.KeepPaths {
				args = append(args, "-trimpath")
			}
			if len(o.Tags) > 0 {
				args = append(args, "-tags", strings.Join(o.Tags, ","))
			}
			flags := ldflags
			if o.GUI && t.OS == "windows" {
				// First, so that an -H in LDFlags wins.
				flags = append([]string{"-H=windowsgui"}, flags...)
			}
			if len(flags) > 0 {
				args = append(args, "-ldflags", strings.Join(flags, " "))
			}
			args = append(append(args, o.Flags...), pkg)
			if t.OS == "windows" && o.Windows != nil {
				if err := b.writeWinRes(ctx, r, t, o.Dir, pkg, o.Env, o.Windows, s.exe.name, s.exe.winAuto); err != nil {
					return err
				}
			}
			sign := t.OS == "windows" && o.SignWindows != nil
			if sign {
				// go build may leave an output that is up to date, which
				// would then be signed a second time.
				if err := os.Remove(s.Binary(t)); err != nil && !errors.Is(err, fs.ErrNotExist) {
					return err
				}
			}
			if err := r.run(b.goCommand(ctx, r, o.Dir, &t, o.Env, args...)); err != nil || !sign {
				return err
			}
			if err := o.SignWindows(ctx, r, s.Binary(t)); err != nil {
				return fmt.Errorf("signing %s: %w", filepath.Base(s.Binary(t)), err)
			}
			return nil
		})
	})
	s.exe = &exeInfo{name: base, targets: orHost(o.Targets), flat: flat, signed: o.SignWindows != nil,
		pkg: pkg, dir: o.Dir, tags: slices.Clone(o.Tags), flags: slices.Clone(o.Flags), env: slices.Clone(o.Env)}
	if flat {
		s.exe.targets = []Target{Host()}
	}
	for _, t := range s.exe.targets {
		s.claim(s.Binary(t), "give one of the programs another name")
		s.Outputs(s.Binary(t))
	}
	return s
}

// Targets returns the platforms an [Builder.Exe] step builds for, or
// nil for other steps. The slice is a copy.
func (s *Step) Targets() []Target {
	if s.exe == nil {
		return nil
	}
	return append([]Target(nil), s.exe.targets...)
}

// Binary returns the absolute path an [Builder.Exe] step writes its
// program to for t, or "" if s is not an Exe step or does not build
// for t.
func (s *Step) Binary(t Target) string {
	if s.exe == nil || !slices.Contains(s.exe.targets, t) {
		return ""
	}
	if s.exe.flat {
		return filepath.Join(s.b.outDir, t.ExeName(s.exe.name))
	}
	return filepath.Join(s.b.outDir, "bin", t.OS+"-"+t.Arch, t.ExeName(s.exe.name))
}

// mustExe returns s's build information, panicking if s is not an Exe
// step: packaging a step that builds nothing is a mistake in build.go.
func mustExe(s *Step, what string) *exeInfo {
	if s == nil || s.exe == nil {
		panic(fmt.Sprintf("build: %s needs a step made by Exe", what))
	}
	return s.exe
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
	// Dir is the folder the go command runs in, and that Packages count
	// from, relative to the project root, as ExeOptions.Dir. Empty means
	// the project root.
	//
	// Experimental: new in 1.4.
	Dir string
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
			target := &t
			if !explicit {
				target = nil
			}
			return r.run(b.goCommand(ctx, r, o.Dir, target, o.Env, args...))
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
	// Dir is the folder the go command runs in, and that Packages count
	// from, relative to the project root, as ExeOptions.Dir. Empty means
	// the project root.
	//
	// Experimental: new in 1.4.
	Dir string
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
			return r.run(b.goCommand(ctx, r, o.Dir, &t, o.Env, args...))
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
	// Dir is the folder go generate runs in, and that Packages count
	// from, relative to the project root, as ExeOptions.Dir. Empty means
	// the project root.
	//
	// Experimental: new in 1.4.
	Dir string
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
		return r.run(b.goCommand(ctx, r, o.Dir, nil, o.Env, append(args, pkgs...)...))
	})
	s.autoKey = append([]string{o.Run}, pkgs...)
	if o.Dir != "" {
		s.autoKey = append(s.autoKey, "dir="+o.Dir)
	}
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
