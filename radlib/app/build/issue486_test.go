package build

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/app/pack"
)

// Output files have no spaces in their names: GitHub would store them as
// dots, and SHA256SUMS would name files that are not there (#486).
func TestNoSpacesInNames(t *testing.T) {
	for name, want := range map[string]string{
		"My Pad": "My-Pad-1.0", " My  Big Pad ": "My-Big-Pad-1.0", "Pad": "Pad-1.0",
		"My Pad (Beta)": "My-Pad-Beta-1.0", "R&D: Pad's": "R-D-Pad-s-1.0", "Café_2+.x": "Cafe_2+.x-1.0",
		"Cafe\u0301 Ærø 日本": "Cafe-AEro-1.0",
		".Pad.":             "Pad-1.0",
	} {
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
		b.Checksums("win", &ChecksumsOptions{File: "windows/SHA256SUMS.txt"}, inWin),
	)
	if err := b.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	for file, names := range map[string][]string{
		"SHA256SUMS": {"  top.zip\n"},
		// Relative to the sums file, so sha256sum -c works there.
		"windows/SHA256SUMS.txt": {"  app.zip\n"},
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

// A release lists files by name alone, and may rename one.
func TestPublishedNames(t *testing.T) {
	p := filepath.Join(t.TempDir(), "SHA256SUMS")
	for _, c := range []struct {
		sums        string
		github, bad bool
	}{
		{"00  a.zip\n", true, false},
		{"00  My Pad.zip\n", false, false},
		{"00  My Pad.zip\n", true, true},
		{"00  bin/linux-amd64/pad\n", false, true},
	} {
		writeFile(t, p, c.sums)
		if err := checkPublishedSums(p, c.github); (err != nil) != c.bad {
			t.Errorf("%q github %v: %v", c.sums, c.github, err)
		}
	}
	for answer, bad := range map[string]bool{"": false, "{}": false, `{"name":"a.zip"}`: false, `{"name":"a.1.zip"}`: true} {
		if err := checkStored("a.zip", []byte(answer)); (err != nil) != bad {
			t.Errorf("%q: %v", answer, err)
		}
	}
}

func TestNameWithNoFileName(t *testing.T) {
	for _, name := range []string{"()", "日本語"} {
		if checkFileName(name) == nil {
			t.Errorf("%q: no error", name)
		}
	}
	dir := t.TempDir()
	b, _ := newTest(t, dir, "x")
	b.AppImage("x", b.Exe("pad", "./pad", &ExeOptions{Targets: MustTargets("linux/amd64")}),
		&pack.App{ID: "com.example.Pad", Name: "日本語", Version: "1.0"}, &AppImageOptions{RuntimeDir: "."})
	if err := b.Run(context.Background()); err == nil || !strings.Contains(err.Error(), "file names") {
		t.Errorf("err = %v", err)
	}
}
