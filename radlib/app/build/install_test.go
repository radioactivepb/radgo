package build

import (
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/app/pack"
)

// installed lists the files below root, each with its mode.
func installed(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		mode := fi.Mode().Perm()
		if runtime.GOOS == "windows" {
			mode = 0
		}
		if d.IsDir() {
			if runtime.GOOS != "windows" && mode != 0o755 && p != root {
				t.Errorf("folder %s has mode %o", rel, mode)
			}
			return nil
		}
		out = append(out, filepath.ToSlash(rel)+" "+mode.String())
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestInstall(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the go command")
	}
	if runtime.GOOS == "windows" {
		t.Skip("file modes")
	}
	umask(t, 0o077)
	dir := module(t)
	writeFile(t, filepath.Join(dir, "cmd/tool/main.go"), "package main\n\nfunc main() {}\n")
	writeFile(t, filepath.Join(dir, "own.desktop"), "[Desktop Entry]\nName=Mine\n")
	writeFile(t, filepath.Join(dir, "helpers/worker"), "#!/bin/sh\n")
	writeFile(t, filepath.Join(dir, "helpers/data.txt"), "d")
	writeFile(t, filepath.Join(dir, "COPYING"), "license")
	writeFile(t, filepath.Join(dir, "extra/note"), "n")

	b, out := newTest(t, dir, "-Dversion=1.0", "install")
	linux := MustTargets("linux/amd64")[0]
	opt := &ExeOptions{Targets: []Target{linux}}
	exe := b.Exe("pad", "./cmd/hello", opt)
	tool := b.Exe("padctl", "./cmd/tool", opt)
	made := b.Step("made", func(ctx context.Context, r *Run) error {
		return os.WriteFile(r.Path("made.txt"), []byte("m"), 0o644)
	})
	app := &pack.App{ID: "org.example.Pad", Name: "Pad", LinuxFiles: map[string]string{"share/pad/note": "extra/note", "share/pad/made": "extra/note"}}
	b.Install("install", exe, app, &InstallOptions{
		Prefix: "/usr", DestDir: "stage", Target: linux, Programs: []*Step{tool},
		Files: map[string]string{
			"share/applications/org.example.Pad.desktop": "own.desktop",
			"libexec/pad":                "helpers",
			"share/licenses/pad/COPYING": "COPYING",
			"share/pad/made":             "made.txt",
		},
	}).DependOn(made)
	if err := b.Run(context.Background()); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	want := []string{
		"bin/pad -rwxr-xr-x",
		"bin/padctl -rwxr-xr-x",
		"libexec/pad/data.txt -rwxr-xr-x",
		"libexec/pad/worker -rwxr-xr-x",
		"share/applications/org.example.Pad.desktop -rw-r--r--",
		"share/licenses/pad/COPYING -rw-r--r--",
		"share/metainfo/org.example.Pad.metainfo.xml -rw-r--r--",
		"share/pad/made -rw-r--r--",
		"share/pad/note -rw-r--r--",
	}
	root := filepath.Join(dir, "stage", "usr")
	if got := installed(t, root); !slices.Equal(got, want) {
		t.Errorf("installed\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	for f, want := range map[string]string{"share/applications/org.example.Pad.desktop": "Name=Mine", "share/pad/made": "m"} {
		if got, _ := os.ReadFile(filepath.Join(root, f)); !strings.Contains(string(got), want) {
			t.Errorf("%s = %q", f, got)
		}
	}
}

// A prefix that is not on every path gives a desktop entry with the
// program's full path, without DestDir.
func TestInstallCommand(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the go command")
	}
	if runtime.GOOS == "windows" {
		t.Skip("a Unix prefix")
	}
	dir := module(t)
	for prefix, want := range map[string]string{"/opt/pad": "Exec=/opt/pad/bin/pad\n", "/usr/local": "Exec=pad\n"} {
		b, out := newTest(t, dir, "-Dversion=1.0", "install")
		exe := b.Exe("pad", "./cmd/hello", &ExeOptions{Targets: MustTargets("linux/arm64")})
		dest := t.TempDir()
		b.Install("install", exe, &pack.App{ID: "org.example.Pad", Name: "Pad"},
			&InstallOptions{Prefix: prefix, DestDir: dest, Target: exe.Targets()[0]})
		if err := b.Run(context.Background()); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		got, err := os.ReadFile(filepath.Join(dest, prefix, "share/applications/org.example.Pad.desktop"))
		if err != nil || !strings.Contains(string(got), want) {
			t.Errorf("%s: desktop entry lacks %q (%v):\n%s", prefix, want, err, got)
		}
	}
}

// A program that is running keeps its file: the new one is another.
func TestInstallOverRunning(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("runs a Linux program")
	}
	if testing.Short() {
		t.Skip("runs the go command")
	}
	dir := module(t)
	prefix := t.TempDir()
	sleep, err := exec.LookPath("sleep")
	if err != nil {
		t.Skip(err)
	}
	old := filepath.Join(prefix, "bin", "pad")
	if err := makeDirs(filepath.Dir(old)); err != nil {
		t.Fatal(err)
	}
	if err := copyFile(old, sleep, 0o755); err != nil {
		t.Fatal(err)
	}
	// sleep from coreutils or busybox goes by the name it was started
	// under, so keep that name.
	cmd := exec.Command(old, "30")
	cmd.Args[0] = "sleep"
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cmd.Process.Kill(); cmd.Wait() }()
	before, _ := os.Stat(old)
	b, out := newTest(t, dir, "-Dversion=1.0", "install")
	b.Install("install", b.Exe("pad", "./cmd/hello", nil), nil, &InstallOptions{Prefix: prefix})
	if err := b.Run(context.Background()); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	after, err := os.Stat(old)
	if err != nil || os.SameFile(before, after) {
		t.Errorf("the running program's file was written into (%v)", err)
	}
}

// A folder that cannot be written fails the step before anything is
// written, with what to do.
func TestInstallNoPermission(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the go command")
	}
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs a folder that refuses writing")
	}
	dir := module(t)
	prefix := t.TempDir()
	locked := filepath.Join(prefix, "share")
	if err := os.Mkdir(locked, 0o555); err != nil {
		t.Fatal(err)
	}
	b, _ := newTest(t, dir, "-Dversion=1.0", "install")
	b.Install("install", b.Exe("pad", "./cmd/hello", nil), nil, &InstallOptions{Prefix: prefix, Files: map[string]string{"share/x/y": "README"}})
	err := b.Run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "DestDir") {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(prefix, "bin", "pad")); err == nil {
		t.Error("a program was installed before the failure")
	}
}

func TestInstallInvalid(t *testing.T) {
	dir := t.TempDir()
	linux := Target{"linux", "amd64"}
	for want, o := range map[string]InstallOptions{
		"not an absolute path": {Target: linux, Prefix: "~/.local"},
		"not built for":        {Target: Target{"linux", "386"}},
		"for Windows":          {Target: Target{"windows", "amd64"}},
	} {
		b, _ := newTest(t, dir, "install")
		exe := b.Exe("pad", ".", &ExeOptions{Targets: []Target{linux, {"windows", "amd64"}}})
		b.Install("install", exe, nil, &o)
		if err := b.Run(context.Background()); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want %q", err, want)
		}
	}
}
