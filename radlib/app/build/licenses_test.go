package build

import (
	"context"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// licensedProject writes a program with local dependencies into a
// temporary directory and returns the project's root.
func licensedProject(t *testing.T) string {
	t.Helper()
	top := t.TempDir()
	app := filepath.Join(top, "app")
	put := func(rel, content string) { writeFile(t, filepath.Join(top, filepath.FromSlash(rel)), content) }

	put("app/go.mod", `module example.com/app

go 1.22

require (
	example.com/dep v0.0.0
	example.com/tagged v0.0.0
	example.com/unused v0.0.0
	example.com/win v0.0.0
)

replace (
	example.com/dep => ../dep
	example.com/tagged => ../tagged
	example.com/unused => ../unused
	example.com/win => ../win
)
`)
	put("app/main.go", "package main\n\nimport (\n\t\"example.com/app/internal/font\"\n\t\"example.com/dep/sub/deep\"\n)\n\nfunc main() { println(font.Name, deep.Name()) }\n")
	put("app/win_windows.go", "package main\n\nimport _ \"example.com/win\"\n")
	put("app/tagged.go", "//go:build extra\n\npackage main\n\nimport _ \"example.com/tagged\"\n")
	put("app/internal/font/font.go", "package font\n\nconst Name = \"mono\"\n")
	put("app/internal/font/OFL.txt", "font license")
	put("app/LICENSE", "the program's own")
	put("app/README", "read me")

	put("dep/go.mod", "module example.com/dep\n\ngo 1.22\n")
	put("dep/LICENSE.md", "dep license")
	put("dep/NOTICE", "dep notice")
	put("dep/LICENSES/MIT.txt", "mit text")
	put("dep/license.go", "package dep\n")
	put("dep/sub/COPYING", "between license")
	put("dep/sub/deep/deep.go", "package deep\n\nimport \"embed\"\n\n//go:embed data/grammar.json\nvar data embed.FS\n\nfunc Name() string { return \"deep\" }\n")
	put("dep/sub/deep/Notice.txt", "deep notice")
	put("dep/sub/deep/data/grammar.json", "{}")
	put("dep/sub/deep/data/LICENSE.textmate", "data license")
	put("dep/sub/deep/testdata/LICENSE", "test data, not linked")
	put("dep/other/LICENSE", "package not linked")
	put("dep/other/other.go", "package other\n")

	for _, m := range []string{"win", "tagged", "unused"} {
		put(m+"/go.mod", "module example.com/"+m+"\n\ngo 1.22\n")
		put(m+"/"+m+".go", "package "+m+"\n")
		put(m+"/LICENSE", m+" license")
	}
	return app
}

// folderFiles returns the slash-separated names of the files under dir.
func folderFiles(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		out = append(out, filepath.ToSlash(rel))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(out)
	return out
}

// runLicenses runs a licenses step over one Exe step of the project.
func runLicenses(dir string, exe *ExeOptions, opt *LicensesOptions) error {
	b := New(&Options{Dir: dir, Args: []string{"licenses"}, Stdout: io.Discard, Stderr: io.Discard})
	b.Licenses("licenses", opt, b.Exe("app", ".", exe))
	return b.Run(context.Background())
}

func TestLicenses(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the go command")
	}
	dir := licensedProject(t)
	out := filepath.Join(dir, "dist", "licenses")
	linux := &ExeOptions{Targets: MustTargets("linux/amd64")}

	base := []string{
		"LICENSE-Go",
		"example.com-app/internal/font/OFL.txt",
		"example.com-dep/LICENSE.md",
		"example.com-dep/LICENSES/MIT.txt",
		"example.com-dep/NOTICE",
		"example.com-dep/sub/COPYING",
		"example.com-dep/sub/deep/Notice.txt",
		"example.com-dep/sub/deep/data/LICENSE.textmate",
	}
	check := func(want ...string) {
		t.Helper()
		want = append(want, base...)
		slices.Sort(want)
		if got := folderFiles(t, out); !slices.Equal(got, want) {
			t.Errorf("files:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
	}

	// Every target and the step's tags decide what is linked.
	both := &ExeOptions{Targets: MustTargets("linux/amd64", "windows/amd64"), Tags: []string{"extra"}}
	err := runLicenses(dir, both, &LicensesOptions{Extra: map[string]string{"own/LICENSE": "LICENSE"}})
	if err != nil {
		t.Fatal(err)
	}
	check("example.com-tagged/LICENSE", "example.com-win/LICENSE", "own/LICENSE")
	if b, err := os.ReadFile(filepath.Join(out, "example.com-dep", "LICENSE.md")); err != nil || string(b) != "dep license" {
		t.Errorf("LICENSE.md = %q, %v", b, err)
	}

	// Running again replaces the folder: nothing stale stays.
	if err := runLicenses(dir, linux, nil); err != nil {
		t.Fatal(err)
	}
	check()
	if left, _ := filepath.Glob(out + ".*.tmp"); len(left) > 0 {
		t.Errorf("left over: %v", left)
	}

	// Vendored modules are found under vendor/.
	cmd := exec.Command("go", "mod", "vendor")
	cmd.Dir = dir
	if msg, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go mod vendor: %v\n%s", err, msg)
	}
	if err := runLicenses(dir, linux, nil); err != nil {
		t.Fatal(err)
	}
	got := folderFiles(t, out)
	// go mod vendor leaves LICENSES folders out; they are still found.
	for _, f := range []string{"example.com-dep/LICENSES/MIT.txt", "example.com-dep/LICENSE.md", "example.com-dep/sub/deep/Notice.txt", "example.com-app/internal/font/OFL.txt"} {
		if !slices.Contains(got, f) {
			t.Errorf("vendored: no %s in %v", f, got)
		}
	}
}

// Every module of a go.work is a main module to go. Only the program's own
// gives nothing from its root, and none of them has to have a license.
func TestLicensesWorkspace(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the go command")
	}
	dir := licensedProject(t)
	writeFile(t, filepath.Join(dir, "go.work"), "go 1.22\n\nuse (\n\t.\n\t../dep\n\t../win\n)\n")
	if err := os.Remove(filepath.Join(dir, "..", "win", "LICENSE")); err != nil {
		t.Fatal(err)
	}
	both := &ExeOptions{Targets: MustTargets("linux/amd64", "windows/amd64")}
	if err := runLicenses(dir, both, nil); err != nil {
		t.Fatal(err)
	}
	got := folderFiles(t, filepath.Join(dir, "dist", "licenses"))
	for _, f := range []string{"example.com-dep/LICENSE.md", "example.com-dep/LICENSES/MIT.txt", "example.com-dep/NOTICE"} {
		if !slices.Contains(got, f) {
			t.Errorf("no %s in %v", f, got)
		}
	}
	if slices.Contains(got, "example.com-app/LICENSE") {
		t.Errorf("the program's own license is in %v", got)
	}
}

func TestLicensesMissing(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the go command")
	}
	dir := licensedProject(t)
	lic := filepath.Join(dir, "..", "dep", "LICENSE.md")
	if err := os.Remove(lic); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(dir, "..", "dep", "LICENSES")); err != nil {
		t.Fatal(err)
	}
	// A NOTICE and a license deeper down are not the module's license.
	err := runLicenses(dir, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "no license file in example.com/dep") {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "dist", "licenses")); err == nil {
		t.Error("a folder was written although the step failed")
	}
	writeFile(t, filepath.Join(dir, "third", "dep.txt"), "given")
	err = runLicenses(dir, nil, &LicensesOptions{ModuleFiles: map[string][]string{"example.com/dep": {"third/dep.txt"}}})
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "dist", "licenses", "example.com-dep", "dep.txt"))
	if err != nil || string(b) != "given" {
		t.Errorf("given license = %q, %v", b, err)
	}
}

func TestLicensesKeepsOtherFolders(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the go command")
	}
	dir := licensedProject(t)
	mine := filepath.Join(dir, "dist", "licenses", "mine.txt")
	writeFile(t, mine, "keep")
	err := runLicenses(dir, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "did not write it") {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Stat(mine); err != nil {
		t.Error(err)
	}
}

func TestLicensesTakenName(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the go command")
	}
	dir := licensedProject(t)
	for _, n := range []string{"LICENSE-Go", "example.com-dep/NOTICE"} {
		err := runLicenses(dir, nil, &LicensesOptions{Extra: map[string]string{n: "README"}})
		if err == nil || !strings.Contains(err.Error(), "already taken") {
			t.Errorf("Extra %q: err = %v", n, err)
		}
	}
}

func TestLicensesPanics(t *testing.T) {
	b := New(&Options{Dir: t.TempDir(), Args: []string{}, Stdout: io.Discard, Stderr: io.Discard})
	exe := b.Exe("app", ".", nil)
	step := b.Step("plain", nil)
	for name, f := range map[string]func(){
		"no exe":      func() { b.Licenses("a", nil) },
		"not an exe":  func() { b.Licenses("b", nil, step) },
		"name dot":    func() { b.Licenses(".", nil, exe) },
		"name leaves": func() { b.Licenses("..", nil, exe) },
		"extra leaves": func() {
			b.Licenses("c", &LicensesOptions{Extra: map[string]string{"../x": "x"}}, exe)
		},
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: no panic", name)
				}
			}()
			f()
		}()
	}
}

func TestNoticeKind(t *testing.T) {
	for name, want := range map[string][2]bool{
		"LICENSE": {true, false}, "License.txt": {true, false}, "LICENSE-MIT": {true, false},
		"licence_apache": {true, false}, "COPYING.LESSER": {true, false}, "UNLICENSE": {true, false},
		"OFL.txt": {true, false}, "NOTICE": {false, true}, "NOTICES.md": {false, true},
		"PATENTS": {false, true}, "COPYRIGHT": {false, true},
		"license.go": {}, "notice_test.go": {}, "licenses.json": {}, "licensing.md": {},
		"README": {}, "oflags.txt": {},
	} {
		license, notice := noticeKind(name)
		if got := [2]bool{license, notice}; got != want {
			t.Errorf("noticeKind(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestFindGoLicense(t *testing.T) {
	// findGoLicense resolves links, and on Windows short names (RUNNER~1).
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(t.TempDir(), "LICENSE")
	if _, err := findGoLicense(root, []string{other}); err == nil {
		t.Error("found a license where there is none")
	}
	writeFile(t, other, "go")
	if p, err := findGoLicense(root, []string{other}); err != nil || p != other {
		t.Errorf("distribution: %q, %v", p, err)
	}
	own := filepath.Join(root, "LICENSE")
	writeFile(t, own, "go")
	if p, err := findGoLicense(root, []string{other}); err != nil || p != own {
		t.Errorf("GOROOT: %q, %v", p, err)
	}
}

// Packagers that keep Go's license out of GOROOT.
func TestGoLicensePackaged(t *testing.T) {
	for _, c := range []struct{ name, goroot, license string }{
		{"Homebrew", "Cellar/go/1.27/libexec", "Cellar/go/1.27/LICENSE"},
		{"MacPorts", "local/lib/go-1.26", "local/share/doc/go-1.26/LICENSE"},
		{"Debian", "usr/lib/go-1.26", "usr/share/doc/golang-1.26-go/copyright"},
	} {
		dir, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		goroot, want := filepath.Join(dir, c.goroot), filepath.Join(dir, c.license)
		writeFile(t, filepath.Join(goroot, "VERSION"), "go")
		writeFile(t, want, "license")
		if p, err := findGoLicense(goroot, nil); err != nil || p != want {
			t.Errorf("%s: %q, %v; want %q", c.name, p, err, want)
		}
		// Also through a link, as Homebrew's opt/go and Debian's lib/go are.
		link := filepath.Join(dir, "go")
		if err := os.Symlink(goroot, link); err != nil {
			t.Log(err) // Windows without Developer Mode
			continue
		}
		if p, err := findGoLicense(link, nil); err != nil || p != want {
			t.Errorf("%s through a link: %q, %v; want %q", c.name, p, err, want)
		}
	}
	// A LICENSE above some other folder is not Go's.
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "LICENSE"), "another")
	writeFile(t, filepath.Join(dir, "go/VERSION"), "go")
	if p, err := findGoLicense(filepath.Join(dir, "go"), nil); err == nil {
		t.Errorf("took %q", p)
	}
}

// Modules below the project may each use their own version of a
// dependency: the notices of both are shipped.
func TestLicensesTwoVersions(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the go command")
	}
	top := t.TempDir()
	put := func(rel, content string) { writeFile(t, filepath.Join(top, filepath.FromSlash(rel)), content) }
	main := "package main\n\nimport \"example.com/dep\"\n\nfunc main() { println(dep.Name) }\n"
	gomod := func(module, dep string) string {
		return "module " + module + "\n\ngo 1.22\n\nrequire example.com/dep v0.0.0\n\nreplace example.com/dep => " + dep + "\n"
	}
	put("app/go.mod", gomod("example.com/app", "../old"))
	put("app/main.go", main)
	put("app/helper/go.mod", gomod("example.com/helper", "../../new"))
	put("app/helper/main.go", main)
	for _, v := range []string{"old", "new"} {
		put(v+"/go.mod", "module example.com/dep\n\ngo 1.22\n")
		put(v+"/dep.go", "package dep\n\nconst Name = \""+v+"\"\n")
		put(v+"/LICENSE", v+" license")
	}
	dir := filepath.Join(top, "app")
	b := New(&Options{Dir: dir, Args: []string{"licenses"}, Stdout: io.Discard, Stderr: io.Discard})
	linux := MustTargets("linux/amd64")
	b.Licenses("licenses", nil,
		b.Exe("app", ".", &ExeOptions{Targets: linux}),
		b.Exe("helper", ".", &ExeOptions{Targets: linux, Dir: "helper"}))
	if err := b.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "dist", "licenses")
	var got []string
	for _, f := range folderFiles(t, out) {
		if f != "LICENSE-Go" {
			data, err := os.ReadFile(filepath.Join(out, f))
			if err != nil {
				t.Fatal(err)
			}
			got = append(got, f+": "+string(data))
		}
	}
	want := []string{"example.com-dep/LICENSE: old license", "example.com-dep@2/LICENSE: new license"}
	if !slices.Equal(got, want) {
		t.Errorf("files = %q, want %q", got, want)
	}
}

// Two vendor folders with the same version of a module make one entry,
// with the folders that either program uses.
func TestLicensesTwoVendorFolders(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the go command")
	}
	top := t.TempDir()
	put := func(rel, content string) { writeFile(t, filepath.Join(top, filepath.FromSlash(rel)), content) }
	gomod := func(module, dep string) string {
		return "module " + module + "\n\ngo 1.22\n\nrequire example.com/dep v0.0.0\n\nreplace example.com/dep => " + dep + "\n"
	}
	main := func(pkg string) string {
		return "package main\n\nimport _ \"example.com/dep/" + pkg + "\"\n\nfunc main() {}\n"
	}
	put("app/go.mod", gomod("example.com/app", "../dep"))
	put("app/main.go", main("a"))
	put("app/helper/go.mod", gomod("example.com/helper", "../../dep"))
	put("app/helper/main.go", main("b"))
	put("dep/go.mod", "module example.com/dep\n\ngo 1.22\n")
	put("dep/LICENSE", "dep")
	for _, p := range []string{"a", "b"} {
		put("dep/"+p+"/"+p+".go", "package "+p+"\n")
		put("dep/"+p+"/NOTICE", p)
	}
	dir := filepath.Join(top, "app")
	for _, d := range []string{dir, filepath.Join(dir, "helper")} {
		cmd := exec.Command("go", "mod", "vendor")
		cmd.Dir = d
		cmd.Env = append(os.Environ(), "GOFLAGS=", "GOWORK=off")
		if msg, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("go mod vendor: %v\n%s", err, msg)
		}
	}
	b := New(&Options{Dir: dir, Args: []string{"licenses"}, Stdout: io.Discard, Stderr: io.Discard})
	linux := MustTargets("linux/amd64")
	b.Licenses("licenses", nil,
		b.Exe("app", ".", &ExeOptions{Targets: linux}),
		b.Exe("helper", ".", &ExeOptions{Targets: linux, Dir: "helper"}))
	if err := b.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	want := []string{"LICENSE-Go", "example.com-dep/LICENSE", "example.com-dep/a/NOTICE", "example.com-dep/b/NOTICE"}
	if got := folderFiles(t, filepath.Join(dir, "dist", "licenses")); !slices.Equal(got, want) {
		t.Errorf("files = %q, want %q", got, want)
	}
}
