package build

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// An archive takes a folder of Files with what is in it.
func TestArchiveFolder(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the go command")
	}
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "go.mod"), "module example.com/tool\n\ngo 1.22\n")
	writeFile(t, filepath.Join(dir, "main.go"), "package main\n\nfunc main() {}\n")
	writeFile(t, filepath.Join(dir, "docs", "a.md"), "a")
	writeFile(t, filepath.Join(dir, "docs", "sub", "b.md"), "b")
	writeFile(t, filepath.Join(dir, "LICENSE"), "license")

	b, _ := newTest(t, dir, "dist")
	exe := b.Exe("tool", ".", &ExeOptions{Targets: MustTargets("linux/amd64")})
	b.Archive("dist", exe, &ArchiveOptions{Version: "1.0", Files: []string{"LICENSE", "docs", "LICENSE"}})
	if err := b.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	got := tarNames(t, filepath.Join(dir, "dist", "tool-1.0-linux-amd64.tar.gz"))
	for i, n := range got {
		got[i] = strings.TrimPrefix(n, "tool-1.0-linux-amd64/")
	}
	want := []string{"tool", "LICENSE", "docs/a.md", "docs/sub/b.md"}
	if !slices.Equal(got, want) {
		t.Errorf("entries %v, want %v", got, want)
	}
}

// tarNames lists what a .tar.gz file holds.
func tarNames(t *testing.T, path string) (names []string) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	for tr := tar.NewReader(gz); ; {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return names
		}
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, h.Name)
	}
}

// Two files cannot have one name in an archive.
func TestArchiveNames(t *testing.T) {
	dir := t.TempDir()
	for _, p := range []string{"tool", "README", "other/README", "other/docs/a.md", "docs/a.md", "file/docs"} {
		writeFile(t, filepath.Join(dir, filepath.FromSlash(p)), p)
	}
	b, _ := newTest(t, dir)
	programs := []string{filepath.Join(dir, "tool")}
	for _, c := range []struct {
		extra []string
		want  string
	}{
		{[]string{"README", "other/README"}, "would both be README"},
		{[]string{"docs", "other/docs"}, "would both be docs/a.md"},
		{[]string{"docs", "file/docs"}, "docs is a file"},
		{[]string{"missing"}, "missing"},
	} {
		_, err := b.archiveFiles(programs, c.extra, false)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%v: err = %v, want %q", c.extra, err, c.want)
		}
	}
	// Windows and macOS do not tell case apart.
	writeFile(t, filepath.Join(dir, "up", "TOOL"), "x")
	for fold, ok := range map[bool]bool{false: true, true: false} {
		if _, err := b.archiveFiles(programs, []string{"up/TOOL"}, fold); (err == nil) != ok {
			t.Errorf("fold %v: %v", fold, err)
		}
	}
}
