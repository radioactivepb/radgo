package lsp

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestServerConfigLanguageID(t *testing.T) {
	s := &ServerConfig{Languages: map[string]string{".h": "c", ".go": "go", "CMakeLists.txt": "cmake"}}
	for path, want := range map[string]string{
		"a/b.go": "go", "B.GO": "go", "x.h": "c",
		filepath.Join("p", "CMakeLists.txt"): "cmake",
		"notes.txt":                          "", "Makefile": "",
	} {
		if id, ok := s.LanguageID(path); id != want || ok != (want != "") {
			t.Errorf("LanguageID(%q) = %q, %v; want %q", path, id, ok, want)
		}
	}
}

func TestFindRoot(t *testing.T) {
	top := t.TempDir()
	dir := filepath.Join(top, "mod", "pkg")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"x-outer", filepath.Join("mod", "x-inner")} {
		if err := os.WriteFile(filepath.Join(top, f), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		markers []string
		want    string
		ok      bool
	}{
		{[]string{"x-inner"}, filepath.Join(top, "mod"), true},
		{[]string{"x-outer", "x-inner"}, top, true}, // order is priority
		{[]string{"x-none", "x-inner"}, filepath.Join(top, "mod"), true},
		{[]string{"x-none"}, dir, false},
		{nil, dir, false},
	} {
		if got, ok := FindRoot(dir, c.markers...); got != c.want || ok != c.ok {
			t.Errorf("FindRoot(%v) = %q, %v; want %q, %v", c.markers, got, ok, c.want, c.ok)
		}
	}
}

func TestServerConfigFind(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	name := "radgo-test-server"
	exe := filepath.Join(dir, name)
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	if err := os.WriteFile(exe, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	dirs := func(context.Context) []string { return []string{"relative", dir} }
	if p, err := (&ServerConfig{Command: name, Dirs: dirs}).Find(ctx); err != nil || p != exe {
		t.Errorf("Find in Dirs = %q, %v", p, err)
	}
	for _, cmd := range []string{name, filepath.Join(dir, "absent")} {
		if _, err := (&ServerConfig{Command: cmd}).Find(ctx); !errors.Is(err, exec.ErrNotFound) {
			t.Errorf("Find(%q) = %v, want ErrNotFound", cmd, err)
		}
		if _, err := (&ServerConfig{Command: cmd}).Start(ctx, dir, nil); !errors.Is(err, exec.ErrNotFound) {
			t.Errorf("Start(%q) = %v, want ErrNotFound", cmd, err)
		}
	}
	for _, cmd := range []string{"", "bin/server", "./server"} {
		_, err := (&ServerConfig{Command: cmd}).Find(ctx)
		if err == nil || errors.Is(err, exec.ErrNotFound) {
			t.Errorf("Find(%q) = %v, want it refused", cmd, err)
		}
	}
}

func TestAbsolutePATH(t *testing.T) {
	a, b := filepath.Join(t.TempDir(), "a"), filepath.Join(t.TempDir(), "b")
	list := func(dirs ...string) string { return strings.Join(dirs, string(filepath.ListSeparator)) }
	rel := filepath.Join("node_modules", ".bin")
	for _, c := range []struct{ in, want []string }{
		{[]string{"X=.", "PATH=" + list(a, b), "Y="}, []string{"X=.", "PATH=" + list(a, b), "Y="}},
		{[]string{"PATH=" + list(".", a, "", rel, b, "")}, []string{"PATH=" + list(a, b)}},
		{[]string{"PATH=" + list(".", rel), "X=1"}, []string{"X=1"}},
		{[]string{"PATH="}, []string{}},
		{[]string{"MANPATH=" + list("", a)}, []string{"MANPATH=" + list("", a)}},
	} {
		if got := absolutePATH(c.in); !slices.Equal(got, c.want) {
			t.Errorf("absolutePATH(%q) = %q, want %q", c.in, got, c.want)
		}
	}
	if runtime.GOOS == "windows" {
		got := absolutePATH([]string{`=C:=C:\x`, `Path=.;"C:\a;b";C:\c;\d;C:e`})
		if want := []string{`=C:=C:\x`, `Path="C:\a;b";C:\c`}; !slices.Equal(got, want) {
			t.Errorf("absolutePATH = %q, want %q", got, want)
		}
	}
}
