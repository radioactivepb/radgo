package build

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

// metaDirNames returns project directory names holding pattern
// characters. Windows does not allow "*" or "?" in a file name.
func metaDirNames() []string {
	names := []string{"proj[1]", "App [old]", "[a-z]", "plain"}
	if runtime.GOOS != "windows" {
		names = append(names, "my*proj", "what?", `back\[slash`)
	}
	return names
}

// #522: a project root with "[", "*" or "?" in its path made every
// input a pattern that matched nothing, so the cache key never changed
// and a cacheable step stayed "up to date" whatever its sources did.
func TestIssue522CacheInMetaDir(t *testing.T) {
	for _, name := range metaDirNames() {
		for _, input := range []string{"src/**/*.txt", "src", ".", "src/a.txt"} {
			dir := filepath.Join(t.TempDir(), name)
			writeFile(t, filepath.Join(dir, "src/a.txt"), "one")
			runs := 0
			run := func() {
				b, _ := newTest(t, dir, "gen")
				b.Step("gen", func(ctx context.Context, r *Run) error {
					runs++
					return os.WriteFile(r.Path("dist/out.txt"), []byte("x"), 0o644)
				}).Inputs(input).Outputs("dist/out.txt")
				if err := os.MkdirAll(filepath.Join(dir, "dist"), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := b.Run(context.Background()); err != nil {
					t.Fatal(err)
				}
			}
			run()
			run()
			if runs != 1 {
				t.Errorf("%s, input %s: nothing changed but the step ran %d times, want 1", name, input, runs)
			}
			writeFile(t, filepath.Join(dir, "src/a.txt"), "CHANGED")
			run()
			if runs != 2 {
				t.Errorf("%s, input %s: input changed but the step ran %d time(s), want 2", name, input, runs)
			}
		}
	}
}

func TestIssue522ExpandInMetaDir(t *testing.T) {
	for _, name := range metaDirNames() {
		dir := filepath.Join(t.TempDir(), name)
		file := filepath.Join(dir, "src", "a.go")
		writeFile(t, file, "package a")
		b, _ := newTest(t, dir)
		for _, p := range []string{
			"src/*.go", "src", "src/a.go", "**/*.go", "s?c/[a-c].go", "./src/../src/*.go",
			// Absolute, below the project root: the root is not a pattern.
			filepath.Join(dir, "src", "*.go"), filepath.Join(dir, "src"), file,
		} {
			files, err := b.expand([]string{p})
			if err != nil || !slices.Equal(files, []string{file}) {
				t.Errorf("%s: expand(%s) = %v, %v; want %s", name, p, files, err, file)
			}
		}
	}
}

// A pattern that leaves the project root with ".." keeps the root's own
// elements literal too.
func TestIssue522ExpandDotDot(t *testing.T) {
	top := t.TempDir()
	dir := filepath.Join(top, "App [old]", "proj")
	file := filepath.Join(top, "App [old]", "shared", "a.go")
	writeFile(t, file, "package a")
	writeFile(t, filepath.Join(dir, "main.go"), "package main")
	b, _ := newTest(t, dir)
	for _, p := range []string{"../shared/*.go", "../shared", "../shared/a.go", "../sh*/**"} {
		files, err := b.expand([]string{p})
		if err != nil || !slices.Equal(files, []string{file}) {
			t.Errorf("expand(%s) = %v, %v; want %s", p, files, err, file)
		}
	}
}

// A file or directory whose own name holds a pattern character can be
// named as it is, inside the project and outside it.
func TestIssue522LiteralMetaName(t *testing.T) {
	top := t.TempDir()
	dir := filepath.Join(top, "proj")
	icon := filepath.Join(dir, "assets", "icon [large].png")
	other := filepath.Join(dir, "assets", "icon l.png") // what the pattern reading matches
	outside := filepath.Join(top, "shared [1]", "sub", "notes.txt")
	for _, f := range []string{icon, other, outside} {
		writeFile(t, f, "x")
	}
	b, _ := newTest(t, dir)
	for _, c := range []struct {
		p    string
		want []string
	}{
		{"assets/icon [large].png", []string{icon, other}},
		{icon, []string{icon, other}},
		{outside, []string{outside}},
		{filepath.Dir(filepath.Dir(outside)), []string{outside}},
	} {
		files, err := b.expand([]string{c.p})
		if err != nil || !slices.Equal(files, c.want) {
			t.Errorf("expand(%s) = %v, %v; want %v", c.p, files, err, c.want)
		}
	}
}

// The outputs of a dependency are paths, never patterns: a release
// file with "[" in its name is still hashed into the key of the step
// that reads it (Checksums and Sign work this way).
func TestIssue522DepOutputMetaName(t *testing.T) {
	for _, name := range metaDirNames() {
		dir := filepath.Join(t.TempDir(), name)
		content := "one"
		runs := 0
		run := func() {
			b, _ := newTest(t, dir, "sum")
			gen := b.Step("gen", func(ctx context.Context, r *Run) error {
				return os.WriteFile(r.Path("dist/app [x64].bin"), []byte(content), 0o644)
			}).Outputs("dist/app [x64].bin")
			b.Step("sum", func(ctx context.Context, r *Run) error {
				runs++
				return os.WriteFile(r.Path("dist/SUMS"), []byte("s"), 0o644)
			}).DependOn(gen).Key("v1").Outputs("dist/SUMS")
			if err := os.MkdirAll(filepath.Join(dir, "dist"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := b.Run(context.Background()); err != nil {
				t.Fatal(err)
			}
		}
		run()
		run()
		if runs != 1 {
			t.Errorf("%s: output unchanged but the dependent step ran %d times, want 1", name, runs)
		}
		content = "two"
		run()
		if runs != 2 {
			t.Errorf("%s: dependency's output changed but the dependent step ran %d time(s), want 2", name, runs)
		}
	}
}

// A pattern directly under a filesystem root is searched from that
// root: on Windows `C:\*.x` used to walk "C:", the drive's current
// directory.
// A pattern directly under a filesystem root is searched from that
// root: on Windows `C:\*.x` used to walk "C:", the drive's current
// directory.
func TestIssue522SplitPattern(t *testing.T) {
	dir := t.TempDir()
	b, _ := newTest(t, dir)
	root := filepath.VolumeName(b.dir) + string(filepath.Separator) // "/" or `C:\`
	for _, c := range []struct {
		p, base, pat string
	}{
		{"src/*.go", b.dir, "src/*.go"},
		{"", b.dir, "."},
		{"../x/*.go", b.dir, "../x/*.go"},
		{filepath.Join(b.dir, "src", "*.go"), b.dir, "src/*.go"},
		{b.dir, b.dir, "."},
		{b.dir + "2", root, filepath.ToSlash(b.dir[len(root):]) + "2"},
		{root + "*.go", root, "*.go"},
		{root + "no such dir" + string(filepath.Separator) + "*.go", root, "no such dir/*.go"},
		{root, root, "."},
	} {
		base, pat := b.splitPattern(c.p)
		if base != c.base || pat != c.pat {
			t.Errorf("splitPattern(%q) = %q, %q; want %q, %q", c.p, base, pat, c.base, c.pat)
		}
	}
	// The walk for "/*.go" starts at the root itself.
	if got := globRoot(root, nil); got != root {
		t.Errorf("globRoot(%q) = %q", root, got)
	}
	if got, want := globRoot(root, []string{"a", "b"}), root+filepath.Join("a", "b"); got != want {
		t.Errorf("globRoot = %q, want %q", got, want)
	}
	// A pattern at the root finds nothing in an unrelated directory and
	// does not fail.
	if files, err := b.expand([]string{root + "no such dir 522" + string(filepath.Separator) + "*.go"}); err != nil || len(files) != 0 {
		t.Errorf("expand = %v, %v", files, err)
	}
}
