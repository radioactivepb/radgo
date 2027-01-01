package build

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// nested is the project of module with a program in a module of its own
// below it, which uses the project's package lib.
func nested(t *testing.T) string {
	t.Helper()
	dir := module(t)
	writeFile(t, filepath.Join(dir, "LICENSE"), "the project's own")
	writeFile(t, filepath.Join(dir, "lib/lib.go"), "package lib\n\nconst Name = \"lib\"\n")
	writeFile(t, filepath.Join(dir, "helper/go.mod"), "module example.com/helper\n\ngo 1.22\n\n"+
		"require example.com/hello v0.0.0\n\nreplace example.com/hello => ../\n")
	writeFile(t, filepath.Join(dir, "helper/cmd/helper/main.go"), "package main\n\nimport \"example.com/hello/lib\"\n\nfunc main() { println(lib.Name) }\n")
	writeFile(t, filepath.Join(dir, "helper/x_test.go"), "package helper\n\nimport \"testing\"\n\nfunc TestOK(t *testing.T) {}\n")
	writeFile(t, filepath.Join(dir, "helper/doc.go"), "package helper\n\n//go:generate go run ./gen\n")
	writeFile(t, filepath.Join(dir, "helper/gen/main.go"), "package main\n\nimport \"os\"\n\nfunc main() { os.WriteFile(\"made.txt\", []byte(\"ok\"), 0o644) }\n")
	return dir
}

// Every go step works in a module below the project (#729).
func TestDir(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the go command")
	}
	t.Setenv("GOWORK", "off")
	dir := nested(t)
	b, out := newTest(t, dir, "-Dversion=1.0", "all")
	gen := b.Generate("generate", &GenerateOptions{Dir: "helper"})
	exe := b.Exe("helper", "./cmd/helper", &ExeOptions{
		Dir:     "helper",
		Targets: MustTargets("linux/amd64", "windows/amd64"),
		Windows: &WinResources{ProductName: "Helper"},
	}).DependOn(gen)
	test := b.Test("test", &TestOptions{Dir: "helper"})
	vet := b.Vet("vet", &VetOptions{Dir: filepath.Join(dir, "helper")})
	lic := b.Licenses("licenses", nil, exe)
	b.Group("all", exe, test, vet, lic)
	if err := b.Run(context.Background()); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, tg := range exe.Targets() {
		if _, err := os.Stat(exe.Binary(tg)); err != nil {
			t.Error(err)
		}
		if !strings.HasPrefix(exe.Binary(tg), filepath.Join(dir, "dist")) {
			t.Errorf("binary at %s, not in the project's output folder", exe.Binary(tg))
		}
	}
	for _, f := range []string{"helper/made.txt", "helper/cmd/helper/zz_appbuild_windows_amd64.syso"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Error(err)
		}
	}
	// The project's own module is the program's, not a dependency whose
	// license goes in the folder.
	entries, err := os.ReadDir(lic.OutputPaths()[0])
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if got := strings.Join(names, " "); got != "LICENSE-Go" {
		t.Errorf("licenses folder holds %s, want only LICENSE-Go", got)
	}
}

// A relative go command is found from the project root, not from Dir.
func TestDirRelativeGo(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the go command is a shell script here")
	}
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "tools/go"), "#!/bin/sh\npwd >cwd\n")
	if err := os.Chmod(filepath.Join(dir, "tools/go"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "sub/go.mod"), "module example.com/sub\n")
	b := New(&Options{Dir: dir, Go: "./tools/go", Args: []string{"vet"}})
	b.Vet("vet", &VetOptions{Dir: "sub"})
	if err := b.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "sub", "cwd"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(strings.TrimSpace(string(got)), "sub") {
		t.Errorf("go ran in %s", got)
	}
}
