package build

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// linkedProject is a project whose folder "assets" is a link to a folder
// outside it, which holds help.txt and sub/a.png.
func linkedProject(t *testing.T) (b *Builder, assets string) {
	t.Helper()
	testutil.NeedSymlinks(t)
	root := t.TempDir()
	assets = filepath.Join(root, "shared")
	proj := filepath.Join(root, "proj")
	for _, d := range []string{filepath.Join(assets, "sub"), proj} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{"help.txt", "sub/a.png"} {
		if err := os.WriteFile(filepath.Join(assets, f), []byte("1"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(assets, filepath.Join(proj, "assets")); err != nil {
		t.Fatal(err)
	}
	return New(&Options{Dir: proj, Stdout: io.Discard, Stderr: io.Discard}), assets
}

// A folder in WindowsInstallerOptions.Files that is a link brings its
// files like any other, not nothing.
func TestSetupFilesLinkedFolder(t *testing.T) {
	b, _ := linkedProject(t)
	files, err := b.setupFiles("Pad.exe", &WindowsInstallerOptions{Files: map[string]string{"data": "assets"}})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range files {
		names = append(names, f.Name)
	}
	if want := []string{"data/help.txt", "data/sub/a.png"}; !reflect.DeepEqual(names, want) {
		t.Errorf("files to pack = %q, want %q", names, want)
	}
}

// A change in a linked folder that is a step's input runs the step again.
func TestInputsLinkedFolder(t *testing.T) {
	for _, in := range []string{"assets", "assets/**/*.png"} {
		first, assets := linkedProject(t)
		runs := 0
		for _, data := range []string{"1", "2", "2"} {
			if err := os.WriteFile(filepath.Join(assets, "sub", "a.png"), []byte(data), 0o644); err != nil {
				t.Fatal(err)
			}
			b := New(&Options{Dir: first.Dir(), Args: []string{"use"}, Stdout: io.Discard, Stderr: io.Discard})
			b.Step("use", func(context.Context, *Run) error { runs++; return nil }).Inputs(in)
			if err := b.Run(context.Background()); err != nil {
				t.Fatal(err)
			}
		}
		if runs != 2 {
			t.Errorf("Inputs(%q): %d runs, want 2", in, runs)
		}
	}
}

// The output and cache folders are left out below a link too, also
// when the pattern goes on below it. A pattern for names below a file is
// not an error.
func TestExpandThroughLink(t *testing.T) {
	testutil.NeedSymlinks(t)
	dir := t.TempDir()
	b := New(&Options{Dir: dir, OutDir: "sub/dist", Stdout: io.Discard, Stderr: io.Discard})
	for _, f := range []string{filepath.Join(dir, "docs"), filepath.Join(dir, "sub", "a"), filepath.Join(b.outDir, "out.bin"), filepath.Join(b.cacheDir, "c")} {
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte("1"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(dir, filepath.Join(dir, "self")); err != nil {
		t.Fatal(err)
	}
	for in, want := range map[string][]string{
		"self":        {filepath.Join(dir, "self", "docs"), filepath.Join(dir, "self", "sub", "a")},
		"self/sub/**": {filepath.Join(dir, "self", "sub", "a")},
		"docs/*.md":   nil,
	} {
		if got, err := b.expand([]string{in}); err != nil || !slices.Equal(got, want) {
			t.Errorf("%s: %q, %v, want %q", in, got, err, want)
		}
	}
}
