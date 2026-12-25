package atomicfile

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// noReplace calls RenameNoReplace, and skips the test on systems that have
// no such rename.
func noReplace(t *testing.T, src, dst string) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	err := RenameNoReplace(ctx, src, dst)
	switch runtime.GOOS {
	case "linux", "android", "darwin", "ios", "windows":
	default:
		if errors.Is(err, errors.ErrUnsupported) {
			t.Skip(err)
		}
	}
	return err
}

func put(t *testing.T, name, data string) {
	t.Helper()
	if err := os.WriteFile(name, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

func mkdir(t *testing.T, name string) {
	t.Helper()
	if err := os.Mkdir(name, 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestRenameNoReplaceFile(t *testing.T) {
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "src"), filepath.Join(dir, "dst")
	put(t, src, "new")
	if err := noReplace(t, src, dst); err != nil {
		t.Fatal(err)
	}
	wantContent(t, dst, "new")
	wantOnly(t, dir, "dst")

	// Between two folders.
	sub := filepath.Join(dir, "sub")
	mkdir(t, sub)
	if err := noReplace(t, dst, filepath.Join(sub, "dst")); err != nil {
		t.Fatal(err)
	}
	wantContent(t, filepath.Join(sub, "dst"), "new")
	wantOnly(t, dir, "sub")
}

func TestRenameNoReplaceFolder(t *testing.T) {
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "src"), filepath.Join(dir, "dst")
	mkdir(t, src)
	put(t, filepath.Join(src, "a"), "a")
	// A trailing separator names the folder itself.
	if err := noReplace(t, src+string(filepath.Separator), dst); err != nil {
		t.Fatal(err)
	}
	wantContent(t, filepath.Join(dst, "a"), "a")
	wantOnly(t, dir, "dst")
}

// Nothing at the destination is ever replaced, including the things that
// a plain rename replaces: a file, and on Unix an empty folder or a link.
func TestRenameNoReplaceTaken(t *testing.T) {
	for _, src := range []string{"file", "folder"} {
		for _, dst := range []string{"file", "empty folder", "full folder", "dangling link"} {
			t.Run(src+" onto "+dst, func(t *testing.T) {
				dir := t.TempDir()
				from, to := filepath.Join(dir, "from"), filepath.Join(dir, "to")
				if src == "file" {
					put(t, from, "from")
				} else {
					mkdir(t, from)
				}
				switch dst {
				case "file":
					put(t, to, "to")
				case "empty folder":
					mkdir(t, to)
				case "full folder":
					mkdir(t, to)
					put(t, filepath.Join(to, "kept"), "kept")
				case "dangling link":
					if err := os.Symlink("nowhere", to); err != nil {
						t.Skip(err) // Windows without the right to link
					}
				}
				before, err := os.Lstat(to)
				if err != nil {
					t.Fatal(err)
				}
				if err := noReplace(t, from, to); !errors.Is(err, fs.ErrExist) {
					t.Fatalf("got %v, want fs.ErrExist", err)
				}
				after, err := os.Lstat(to)
				if err != nil || !os.SameFile(before, after) {
					t.Fatalf("destination changed: %v", err)
				}
				if _, err := os.Lstat(from); err != nil {
					t.Fatalf("source gone: %v", err)
				}
			})
		}
	}
}

// A link is moved itself, and what it points to stays.
func TestRenameNoReplaceLink(t *testing.T) {
	dir := t.TempDir()
	file, link, moved := filepath.Join(dir, "file"), filepath.Join(dir, "link"), filepath.Join(dir, "moved")
	put(t, file, "data")
	if err := os.Symlink("file", link); err != nil {
		t.Skip(err)
	}
	if err := noReplace(t, link, moved); err != nil {
		t.Fatal(err)
	}
	if got, err := os.Readlink(moved); err != nil || got != "file" {
		t.Fatalf("Readlink = %q, %v", got, err)
	}
	wantContent(t, file, "data")
	wantOnly(t, dir, "file", "moved")
}

func TestRenameNoReplaceErrors(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	mkdir(t, src)
	mkdir(t, filepath.Join(src, "sub"))

	err := noReplace(t, filepath.Join(dir, "missing"), filepath.Join(dir, "dst"))
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("missing source: %v", err)
	}
	err = noReplace(t, src, filepath.Join(dir, "no", "folder"))
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("missing folder: %v", err)
	}
	// Into itself is an error of the caller's, not a missing feature, and
	// on Windows not something to wait out.
	for _, dst := range []string{filepath.Join(src, "new"), filepath.Join(src, "sub", "new")} {
		err = noReplace(t, src, dst)
		if err == nil || errors.Is(err, errors.ErrUnsupported) || errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("into itself: %v", err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err = RenameNoReplace(ctx, src, filepath.Join(dir, "dst"))
	if !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
	wantOnly(t, dir, "src")
	wantOnly(t, src, "sub")
}

// A change of letter case only, where the file system ignores case.
func TestRenameNoReplaceCase(t *testing.T) {
	if runtime.GOOS != "windows" && runtime.GOOS != "darwin" {
		t.Skip("file systems that ignore case on Windows and macOS")
	}
	for _, folder := range []bool{false, true} {
		dir := t.TempDir()
		if folder {
			mkdir(t, filepath.Join(dir, "name"))
		} else {
			put(t, filepath.Join(dir, "name"), "data")
		}
		if err := noReplace(t, filepath.Join(dir, "name"), filepath.Join(dir, "Name")); err != nil {
			t.Fatalf("folder %v: %v", folder, err)
		}
		wantOnly(t, dir, "Name")
	}
}

func TestParent(t *testing.T) {
	sep := string(filepath.Separator)
	for in, want := range map[string]string{
		"a":                          ".",
		"a" + sep:                    ".",
		"d" + sep + "a":              "d" + sep,
		"d" + sep + "a" + sep + sep:  "d" + sep,
		"l" + sep + ".." + sep + "a": "l" + sep + ".." + sep,
		sep + "a":                    sep,
	} {
		if got := parent(in); got != want {
			t.Errorf("parent(%q) = %q, want %q", in, got, want)
		}
	}
}
