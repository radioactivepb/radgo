package build

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Output files have no spaces in their names: GitHub would store them as
// dots, and SHA256SUMS would name files that are not there (#486).
func TestNoSpacesInNames(t *testing.T) {
	for name, want := range map[string]string{"My Pad": "My-Pad-1.0", " My  Big Pad ": "My-Big-Pad-1.0", "Pad": "Pad-1.0"} {
		if got := versioned(name, "1.0"); got != want {
			t.Errorf("versioned(%q) = %q, want %q", name, got, want)
		}
	}
}

// Several Checksums steps, each with its own file (#421).
func TestChecksumsFile(t *testing.T) {
	dir := t.TempDir()
	b, _ := newTest(t, dir, "all")
	// put is a step that writes OutDir/name.
	put := func(name string) *Step {
		p := filepath.Join(dir, "dist", filepath.FromSlash(name))
		return b.Step("write-"+strings.ReplaceAll(name, "/", "-"), func(context.Context, *Run) error {
			return writeAtomic(p, []byte(name), 0o644)
		}).Outputs(p)
	}
	top, inWin := put("top.zip"), put("windows/app.zip")
	b.Group("all",
		b.Checksums("plain", nil, top),
		b.Checksums("win", &ChecksumsOptions{File: "windows/SHA256SUMS.txt"}, inWin, top),
	)
	if err := b.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	for file, names := range map[string][]string{
		"SHA256SUMS": {"  top.zip\n"},
		// Relative to the sums file, so sha256sum -c works there.
		"windows/SHA256SUMS.txt": {"  app.zip\n", "  ../top.zip\n"},
	} {
		got, err := os.ReadFile(filepath.Join(dir, "dist", filepath.FromSlash(file)))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Count(string(got), "\n") != len(names) {
			t.Errorf("%s:\n%s", file, got)
		}
		for _, n := range names {
			if !strings.Contains(string(got), n) {
				t.Errorf("%s has no %q:\n%s", file, n, got)
			}
		}
	}
	if s := b.sumsFiles(); len(s) != 2 || !s[filepath.Join(dir, "dist", "SHA256SUMS")] {
		t.Errorf("sums files %v", s)
	}
}

func TestChecksumsFileOutside(t *testing.T) {
	b, _ := newTest(t, "")
	for i, f := range []string{"../SHA256SUMS", ".", "/tmp/sums"} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("File %q: no panic", f)
				}
			}()
			b.Checksums("s"+string(rune('a'+i)), &ChecksumsOptions{File: f})
		}()
	}
}
