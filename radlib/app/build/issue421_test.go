package build

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Two steps that write one file: the later one is refused before anything
// runs, as nothing would tell that one overwrote the other (#421).
func TestSameFileTwice(t *testing.T) {
	linux := &ExeOptions{Targets: MustTargets("linux/amd64")}
	for _, c := range []struct {
		name string
		make func(b *Builder)
		file string // "" if the build is fine
	}{
		{"checksums", func(b *Builder) {
			b.Checksums("one", nil)
			b.Checksums("two", nil)
		}, "SHA256SUMS"},
		{"archives", func(b *Builder) {
			b.Archive("one", b.Exe("a/tool", "./cmd/hello", linux), &ArchiveOptions{Version: "1.0"})
			b.Archive("two", b.Exe("b/tool", "./cmd/hello", linux), &ArchiveOptions{Version: "1.0"})
		}, "tool-1.0-linux-amd64.tar.gz"},
		{"archives of two versions", func(b *Builder) {
			exe := b.Exe("tool", "./cmd/hello", linux)
			b.Archive("one", exe, &ArchiveOptions{Version: "1.0"})
			b.Archive("two", exe, &ArchiveOptions{Version: "1.1"})
		}, ""},
		{"archives of two platforms", func(b *Builder) {
			b.Archive("one", b.Exe("a/tool", "./cmd/hello", linux), &ArchiveOptions{Version: "1.0"})
			b.Archive("two", b.Exe("b/tool", "./cmd/hello", &ExeOptions{Targets: MustTargets("darwin/arm64")}), &ArchiveOptions{Version: "1.0"})
		}, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			b, _ := newTest(t, dir, "two")
			c.make(b)
			err := b.steps["two"].invalid
			if c.file == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if b.steps["one"].invalid != nil {
				t.Errorf("the first step is refused: %v", b.steps["one"].invalid)
			}
			err = b.Run(context.Background())
			if err == nil {
				t.Fatal("no error")
			}
			for _, w := range []string{"two", `step "one" writes`, c.file} {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("error %q lacks %q", err, w)
				}
			}
			if _, err := os.Stat(filepath.Join(dir, "dist")); !os.IsNotExist(err) {
				t.Errorf("something ran: dist: %v", err)
			}
		})
	}

	// One step that is given a target twice writes its file once.
	b, _ := newTest(t, t.TempDir(), "one")
	twice := &ExeOptions{Targets: MustTargets("linux/amd64", "linux/amd64")}
	b.Archive("one", b.Exe("tool", "./cmd/hello", twice), &ArchiveOptions{Version: "1.0"})
	if err := b.steps["one"].invalid; err != nil {
		t.Error(err)
	}

	// The first of the two still runs alone.
	dir := t.TempDir()
	b, _ = newTest(t, dir, "one")
	b.Checksums("one", nil)
	b.Checksums("two", nil)
	if err := b.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "dist", "SHA256SUMS")); err != nil {
		t.Error(err)
	}
}
