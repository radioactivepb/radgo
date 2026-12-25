package build

import (
	"bytes"
	"context"
	"debug/pe"
	"errors"
	"fmt"
	"image"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/app/pack"
	"git.radon.win/radon/radgo/radlib/internal/setuppack"
	"git.radon.win/radon/radgo/radlib/sys/assoc"
)

// radgoModule is module with a go.mod that requires this radgo, which a
// setup program is built from.
func radgoModule(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	dir := module(t)
	writeFile(t, filepath.Join(dir, "go.mod"), "module example.com/hello\n\ngo 1.24\n\n"+
		"require git.radon.win/radon/radgo v0.0.0\n\nreplace git.radon.win/radon/radgo => "+filepath.ToSlash(root)+"\n")
	return dir
}

func openSetup(t *testing.T, p string) (*setuppack.Payload, []byte) {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	payload, err := setuppack.Open(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatalf("%s: %v", p, err)
	}
	return payload, b
}

func TestWindowsInstaller(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the go command")
	}
	dir := radgoModule(t)
	writeFile(t, filepath.Join(dir, "assets/a.txt"), "a")
	writeFile(t, filepath.Join(dir, "assets/sub/b.txt"), "b")

	var mu sync.Mutex
	var signed []string
	spec := func() *AppSpec {
		return &AppSpec{
			App: pack.App{ID: "com.example.Hello", Name: "Hello World", Summary: "says hello",
				Developer: "Example", Homepage: "https://example.com"},
			Main:    "./cmd/hello",
			Icon:    func(size int) image.Image { return image.NewRGBA(image.Rect(0, 0, size, size)) },
			Targets: MustTargets("windows/amd64"),
			WindowsInstaller: &WindowsInstallerOptions{
				Files: map[string]string{"data": "assets", "read me.txt": "README"},
				// Marks what it signs, to see which copy went where.
				Sign: func(ctx context.Context, r *Run, file string) error {
					mu.Lock()
					signed = append(signed, filepath.Base(file))
					mu.Unlock()
					f, err := os.OpenFile(file, os.O_APPEND|os.O_WRONLY, 0)
					if err != nil {
						return err
					}
					_, err = f.WriteString("SIGNED")
					return errors.Join(err, f.Close())
				},
			},
		}
	}
	run := func(args ...string) {
		t.Helper()
		b, _ := newTest(t, dir, append([]string{"-Dversion=1.0"}, args...)...)
		st := b.App(spec())
		if st.WindowsInstaller == nil || st.WindowsInstaller.Name() != "setup" {
			t.Fatal("no setup step")
		}
		if err := b.Run(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	run("package")

	const name = "Hello-World-1.0-windows-amd64-setup.exe"
	setup := filepath.Join(dir, "dist", name)
	payload, first := openSetup(t, setup)
	m := payload.Manifest
	if m.ID != "com.example.Hello" || m.Name != "Hello World" || m.Version != "1.0" || m.Publisher != "Example" ||
		m.Summary != "says hello" || m.Homepage != "https://example.com" ||
		!m.FileVersion || m.Program != "Hello World.exe" || m.Uninstaller != "uninstall.exe" {
		t.Errorf("manifest %+v", m)
	}
	var names []string
	fs.WalkDir(payload.Files, ".", func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			names = append(names, p)
		}
		return err
	})
	if want := []string{"Hello World.exe", "data/a.txt", "data/sub/b.txt", "read me.txt", "uninstall.exe"}; !slices.Equal(names, want) {
		t.Errorf("files %q, want %q", names, want)
	}
	if want := []string{"Hello World.exe", "uninstall.exe", name}; !slices.Equal(signed, want) {
		t.Errorf("signed %q, want %q", signed, want)
	}
	if !bytes.HasSuffix(first, []byte("SIGNED")) {
		t.Error("the finished setup program was not signed")
	}
	built, err := os.ReadFile(filepath.Join(dir, "dist/bin/windows-amd64/helloworld.exe"))
	if err != nil {
		t.Fatal(err)
	}
	packed, _ := fs.ReadFile(payload.Files, "Hello World.exe")
	if !bytes.Equal(packed, append(slices.Clone(built), "SIGNED"...)) {
		t.Error("the packed program is not a signed copy of the built one")
	}
	// The setup program and the uninstaller are one Windows GUI program
	// with resources.
	un, _ := fs.ReadFile(payload.Files, "uninstall.exe")
	stub := bytes.TrimSuffix(un, []byte("SIGNED"))
	if !bytes.HasPrefix(first, stub) {
		t.Error("uninstall.exe is not the setup program without its payload")
	}
	f, err := pe.NewFile(bytes.NewReader(stub))
	if err != nil {
		t.Fatal(err)
	}
	if h, ok := f.OptionalHeader.(*pe.OptionalHeader64); !ok || f.Machine != pe.IMAGE_FILE_MACHINE_AMD64 || h.Subsystem != pe.IMAGE_SUBSYSTEM_WINDOWS_GUI {
		t.Errorf("not a windows/amd64 GUI program: %v %+v", f.Machine, f.OptionalHeader)
	}
	if f.Section(".rsrc") == nil {
		t.Error("no resources")
	}
	sums, err := os.ReadFile(filepath.Join(dir, "dist/SHA256SUMS"))
	if err != nil || !strings.Contains(string(sums), "  "+name+"\n") {
		t.Errorf("SHA256SUMS %q, %v", sums, err)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "dist", ".setup-*")); len(left) != 0 {
		t.Errorf("work folders left: %q", left)
	}

	// The source is out of the project's own packages.
	cmd := exec.Command("go", "list", "./...")
	cmd.Dir = dir
	list, err := cmd.Output()
	if err != nil || strings.Contains(string(list), "setup") {
		t.Errorf("go list ./...: %q, %v", list, err)
	}

	// Cached until forced.
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(setup, old, old); err != nil {
		t.Fatal(err)
	}
	run("setup")
	if fi, err := os.Stat(setup); err != nil || time.Since(fi.ModTime()) < time.Minute {
		t.Errorf("not cached: written again, %v", err)
	}
	signed = nil
	run("-f", "setup")
	if _, again := openSetup(t, setup); !bytes.Equal(first, again) {
		t.Error("a second build gave other bytes")
	}

	// What the install on the user's machine would refuse fails here.
	fail := func(want string, change func(*WindowsInstallerOptions, *pack.App)) {
		t.Helper()
		b, _ := newTest(t, dir, "-Dversion=1.0", "setup")
		s := spec()
		change(s.WindowsInstaller, &s.App)
		b.App(s)
		if err := b.Run(context.Background()); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("error %v, want %q", err, want)
		}
	}
	for key, want := range map[string]string{
		"Uninstall.exe":   "name of the uninstaller",
		"hello world.EXE": "name of the program",
		"a:b":             `a:b`,
		"DATA/c":          "only in case",
	} {
		fail(want, func(o *WindowsInstallerOptions, _ *pack.App) { o.Files[key] = "README" })
	}
	fail("no-such-file", func(o *WindowsInstallerOptions, _ *pack.App) { o.Files["x"] = "no-such-file" })
	fail("device name", func(_ *WindowsInstallerOptions, a *pack.App) { a.Name = "NUL" })
	fail("App.ID", func(_ *WindowsInstallerOptions, a *pack.App) { a.ID = "hello" })

	// With AppUninstalls the program is its own uninstaller.
	s := spec()
	s.WindowsInstaller = &WindowsInstallerOptions{AppUninstalls: true}
	b, _ := newTest(t, dir, "-Dversion=1.0", "setup")
	b.App(s)
	if err := b.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	payload, _ = openSetup(t, setup)
	if _, err := fs.Stat(payload.Files, "uninstall.exe"); err == nil || payload.Manifest.Uninstaller != "" {
		t.Errorf("an uninstaller with AppUninstalls: %q, %v", payload.Manifest.Uninstaller, err)
	}
}

func TestWindowsInstallerSetupDir(t *testing.T) {
	root := t.TempDir()
	for cache, want := range map[string]string{
		"":                               filepath.Join(root, ".build-cache", "setup"),
		"out/.cache":                     filepath.Join(root, "out", ".cache", "setup"),
		"_cache":                         filepath.Join(root, "_cache", "setup"),
		"cache":                          filepath.Join(root, ".appbuild-setup"),
		".":                              filepath.Join(root, ".appbuild-setup"),
		filepath.Join(root, "..", "x"):   filepath.Join(root, ".appbuild-setup"),
		filepath.Join(t.TempDir(), ".c"): filepath.Join(root, ".appbuild-setup"),
	} {
		b := New(&Options{Dir: root, CacheDir: cache, Args: []string{}})
		if got := b.setupDir("setup"); got != want {
			t.Errorf("CacheDir %q: %s, want %s", cache, got, want)
		}
	}
}

func TestWindowsInstallerNoTarget(t *testing.T) {
	b, _ := newTest(t, "", "-Dversion=1.0")
	st := b.App(&AppSpec{App: pack.App{ID: "com.example.Hello", Name: "Hello"}, Targets: MustTargets("linux/amd64"),
		WindowsInstaller: &WindowsInstallerOptions{}})
	if st.WindowsInstaller != nil {
		t.Error("a setup step without a Windows target")
	}
	defer func() {
		if r := recover(); r == nil || !strings.Contains(fmt.Sprint(r), "windows") {
			t.Errorf("panic %v", r)
		}
	}()
	b.WindowsInstaller("other", st.Binaries, &pack.App{ID: "com.example.Hello", Name: "Hello"}, nil)
}

// TestWindowsInstallerRefuses: what the user's machine would refuse is
// refused here, and two steps do not write one file.
func TestWindowsInstallerRefuses(t *testing.T) {
	for name, types := range map[string]assoc.Types{
		"scheme":    {Schemes: []string{"bad scheme"}},
		"MIME type": {Files: []assoc.FileType{{MIME: "notmime", Patterns: []string{"*.x"}}}},
	} {
		b, _ := newTest(t, module(t), "setup")
		exe := b.Exe("hello", "./cmd/hello", &ExeOptions{Targets: MustTargets("windows/amd64")})
		b.WindowsInstaller("setup", exe, &pack.App{ID: "a.b", Name: "A", Version: "1", Types: types}, nil)
		if err := b.Run(context.Background()); err == nil || !strings.Contains(err.Error(), "App.Types") {
			t.Errorf("bad %s: %v", name, err)
		}
	}
	b, _ := newTest(t, module(t), "two")
	exe := b.Exe("hello", "./cmd/hello", &ExeOptions{Targets: MustTargets("windows/amd64")})
	app := &pack.App{ID: "a.b", Name: "A", Version: "1"}
	b.WindowsInstaller("one", exe, app, nil)
	b.WindowsInstaller("two", exe, app, nil)
	if err := b.Run(context.Background()); err == nil || !strings.Contains(err.Error(), `step "one" writes`) {
		t.Errorf("two steps, one file: %v", err)
	}
}
