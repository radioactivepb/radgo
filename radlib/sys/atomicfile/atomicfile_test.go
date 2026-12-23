package atomicfile

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

// entries lists the names in dir, so tests can check that no temporary
// file was left behind.
func entries(t *testing.T, dir string) []string {
	t.Helper()
	des, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, de := range des {
		names = append(names, de.Name())
	}
	return names
}

func wantContent(t *testing.T, name, want string) {
	t.Helper()
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != want {
		t.Fatalf("%s = %q, want %q", name, b, want)
	}
}

func wantOnly(t *testing.T, dir string, names ...string) {
	t.Helper()
	got := strings.Join(entries(t, dir), ",")
	if want := strings.Join(names, ","); got != want {
		t.Fatalf("folder holds %q, want %q", got, want)
	}
}

func TestWriteFileNew(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a.json")
	if err := WriteFile(p, []byte("hello"), &Options{Perm: 0o600}); err != nil {
		t.Fatal(err)
	}
	wantContent(t, p, "hello")
	wantOnly(t, dir, "a.json")
	if runtime.GOOS != "windows" {
		fi, _ := os.Stat(p)
		if fi.Mode().Perm() != 0o600 {
			t.Fatalf("mode %v, want 0600", fi.Mode().Perm())
		}
	}
}

func TestWriteFileReplaceKeepsMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix permission bits")
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "a")
	if err := os.WriteFile(p, []byte("old contents"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, 0o640); err != nil {
		t.Fatal(err)
	}
	if err := WriteFile(p, []byte("new"), &Options{Perm: 0o666}); err != nil {
		t.Fatal(err)
	}
	wantContent(t, p, "new")
	fi, _ := os.Stat(p)
	if fi.Mode().Perm() != 0o640 {
		t.Fatalf("mode %v, want 0640", fi.Mode().Perm())
	}
	wantOnly(t, dir, "a")
}

func TestCreateCommitStreams(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "state")
	if err := os.WriteFile(p, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := Create(p, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Abort()
	if f.Name() != p {
		t.Fatalf("Name = %q, want %q", f.Name(), p)
	}
	f.WriteString("new ")
	if _, err := f.ReadFrom(strings.NewReader("contents")); err != nil {
		t.Fatal(err)
	}
	// Nothing changes before Commit.
	wantContent(t, p, "old")
	if err := f.Commit(); err != nil {
		t.Fatal(err)
	}
	wantContent(t, p, "new contents")
	wantOnly(t, dir, "state")
	if err := f.Abort(); err != nil {
		t.Fatalf("Abort after Commit: %v", err)
	}
	if err := f.Commit(); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("second Commit: %v, want ErrClosed", err)
	}
	if _, err := f.Write([]byte("x")); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("Write after Commit: %v, want ErrClosed", err)
	}
}

func TestAbortLeavesTarget(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a")
	os.WriteFile(p, []byte("keep"), 0o644)
	f, err := Create(p, nil)
	if err != nil {
		t.Fatal(err)
	}
	f.Write([]byte("discard"))
	if err := f.Abort(); err != nil {
		t.Fatal(err)
	}
	wantContent(t, p, "keep")
	wantOnly(t, dir, "a")
	if err := f.Abort(); err != nil {
		t.Fatalf("second Abort: %v", err)
	}
	if err := f.Commit(); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("Commit after Abort: %v, want ErrClosed", err)
	}
}

func TestAbortNewFile(t *testing.T) {
	dir := t.TempDir()
	f, err := Create(filepath.Join(dir, "new"), nil)
	if err != nil {
		t.Fatal(err)
	}
	f.Abort()
	wantOnly(t, dir)
}

func TestBackup(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "notes.txt")
	// No old file: no backup.
	if err := WriteFile(p, []byte("v1"), &Options{Backup: true}); err != nil {
		t.Fatal(err)
	}
	wantOnly(t, dir, "notes.txt")
	if err := WriteFile(p, []byte("v2"), &Options{Backup: true}); err != nil {
		t.Fatal(err)
	}
	if err := WriteFile(p, []byte("v3"), &Options{Backup: true}); err != nil {
		t.Fatal(err)
	}
	wantContent(t, p, "v3")
	wantContent(t, p+"~", "v2")
	wantOnly(t, dir, "notes.txt", "notes.txt~")
}

func TestBackupCopyFallback(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a")
	os.WriteFile(p, []byte("old"), 0o600)
	fi, _ := os.Stat(p)
	// makeBackup links where it can; check the copy path on its own.
	if err := copyFile(p, p+"~", fi.Mode().Perm()); err != nil {
		t.Fatal(err)
	}
	wantContent(t, p+"~", "old")
}

func TestFollowsSymlink(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "real")
	sub := filepath.Join(dir, "sub")
	os.Mkdir(sub, 0o755)
	os.WriteFile(real, []byte("old"), 0o644)
	link := filepath.Join(sub, "link")
	if err := os.Symlink("../real", link); err != nil {
		t.Skip("symbolic links not available:", err)
	}
	f, err := Create(link, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Name has the links in its folder resolved (TempDir may be under
	// one, as on macOS).
	realDir, _ := filepath.EvalSymlinks(dir)
	if want := filepath.Join(realDir, "real"); f.Name() != want {
		t.Fatalf("Name = %q, want %q", f.Name(), want)
	}
	f.Write([]byte("new"))
	if err := f.Commit(); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Lstat(link)
	if err != nil || fi.Mode()&fs.ModeSymlink == 0 {
		t.Fatalf("link replaced: %v %v", fi, err)
	}
	wantContent(t, real, "new")
	wantOnly(t, dir, "real", "sub")
	wantOnly(t, sub, "link")
}

// A relative link target is placed like the kernel does: ".." is applied
// after the links in the folder are followed, not cleaned lexically.
func TestSymlinkThroughLinkedFolder(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "x", "y"), 0o755)
	os.Mkdir(filepath.Join(dir, "a"), 0o755)
	if err := os.Symlink(filepath.Join("..", "x", "y"), filepath.Join(dir, "a", "ld")); err != nil {
		t.Skip("symbolic links not available:", err)
	}
	// a/ld/f -> ../z: through a/ld = x/y that is x/z, not a/z.
	if err := os.Symlink(filepath.Join("..", "z"), filepath.Join(dir, "x", "y", "f")); err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(dir, "a", "ld", "f")
	os.WriteFile(filepath.Join(dir, "x", "z"), []byte("old"), 0o644)
	if got, err := os.ReadFile(name); err != nil || string(got) != "old" {
		t.Fatalf("setup: ReadFile = %q, %v", got, err)
	}
	if err := WriteFile(name, []byte("new"), nil); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(name); err != nil || string(got) != "new" {
		t.Fatalf("ReadFile after WriteFile = %q, %v", got, err)
	}
	wantContent(t, filepath.Join(dir, "x", "z"), "new")
	wantOnly(t, filepath.Join(dir, "a"), "ld")
	wantOnly(t, filepath.Join(dir, "x"), "y", "z")
}

func TestBackupAlreadyLinked(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "notes.txt")
	os.WriteFile(p, []byte("v1"), 0o644)
	if err := os.Link(p, p+"~"); err != nil {
		t.Skip("hard links not available:", err)
	}
	if err := WriteFile(p, []byte("v2"), &Options{Backup: true}); err != nil {
		t.Fatal(err)
	}
	wantContent(t, p, "v2")
	wantContent(t, p+"~", "v1")
	wantOnly(t, dir, "notes.txt", "notes.txt~")
}

func TestDanglingSymlink(t *testing.T) {
	dir := t.TempDir()
	link := filepath.Join(dir, "link")
	if err := os.Symlink("target", link); err != nil {
		t.Skip("symbolic links not available:", err)
	}
	if err := WriteFile(link, []byte("x"), nil); err != nil {
		t.Fatal(err)
	}
	wantContent(t, filepath.Join(dir, "target"), "x")
}

func TestSymlinkLoop(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	if err := os.Symlink("b", a); err != nil {
		t.Skip("symbolic links not available:", err)
	}
	os.Symlink("a", b)
	if err := WriteFile(a, []byte("x"), nil); err == nil {
		t.Fatal("loop: no error")
	}
	wantOnly(t, dir, "a", "b")
}

func TestNotRegular(t *testing.T) {
	dir := t.TempDir()
	if _, err := Create(dir, nil); !errors.Is(err, ErrNotRegular) {
		t.Fatalf("folder: %v, want ErrNotRegular", err)
	}
}

func TestMissingFolder(t *testing.T) {
	dir := t.TempDir()
	err := WriteFile(filepath.Join(dir, "no", "a"), []byte("x"), nil)
	if !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("got %v, want ErrNotExist", err)
	}
}

// TestCommitFailureLeavesTarget makes the final rename fail (the target
// became a non-empty folder meanwhile) and checks that the temporary file
// is gone and the target untouched.
func TestCommitFailureLeavesTarget(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a")
	f, err := Create(p, nil)
	if err != nil {
		t.Fatal(err)
	}
	f.Write([]byte("new"))
	os.Mkdir(p, 0o755)
	os.WriteFile(filepath.Join(p, "inside"), []byte("x"), 0o644)
	if err := f.Commit(); err == nil {
		t.Fatal("Commit over a folder: no error")
	}
	wantOnly(t, dir, "a")
	wantOnly(t, p, "inside")
}

// TestWriteErrorBlocksCommit checks that after a failed write the partial
// file is never published.
func TestWriteErrorBlocksCommit(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a")
	os.WriteFile(p, []byte("old"), 0o644)
	f, err := Create(p, nil)
	if err != nil {
		t.Fatal(err)
	}
	f.f.Close() // the next write fails
	if _, err := f.Write([]byte("x")); err == nil {
		t.Fatal("Write on closed file: no error")
	}
	if err := f.Commit(); err == nil {
		t.Fatal("Commit after failed Write: no error")
	}
	wantContent(t, p, "old")
	wantOnly(t, dir, "a")
}

func TestRelativeName(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	if err := WriteFile("rel", []byte("x"), nil); err != nil {
		t.Fatal(err)
	}
	wantContent(t, filepath.Join(dir, "rel"), "x")
	wantOnly(t, dir, "rel")
}

// TestConcurrentWriters has many goroutines replace one file while others
// read it: every read sees one whole version, and nothing is left behind.
func TestConcurrentWriters(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a")
	const n = 20
	version := func(i int) string { return strings.Repeat(string(rune('a'+i)), 4096) }
	os.WriteFile(p, []byte(version(0)), 0o644)
	done := make(chan error, n)
	for i := range n {
		go func() { done <- WriteFile(p, []byte(version(i)), nil) }()
	}
	for range 200 {
		b, err := os.ReadFile(p)
		if err != nil {
			if runtime.GOOS == "windows" {
				continue // a replace can briefly deny access there
			}
			t.Fatal(err)
		}
		if len(b) != 4096 || strings.Count(string(b), string(b[:1])) != 4096 {
			t.Fatalf("read a mixed or partial file (%d bytes)", len(b))
		}
		if runtime.GOOS == "windows" {
			// Each open read handle makes a replace wait (no delete
			// sharing), so back-to-back reads could starve the writers
			// past replace's one-second retry on a slow runner (seen on
			// windows-arm64). Leave them gaps, as real readers do.
			time.Sleep(time.Millisecond)
		}
	}
	ok := 0
	for range n {
		err := <-done
		if err != nil && runtime.GOOS == "windows" && (errors.Is(err, fs.ErrPermission) || errors.Is(err, syscall.Errno(32))) { // 32: ERROR_SHARING_VIOLATION
			// Twenty replaces of one file at once, with Defender
			// opening each new version, can keep one refused past
			// replace's one-second retry (seen on windows-arm64):
			// the documented limit, not a broken file.
			t.Log(err)
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		ok++
	}
	if ok == 0 {
		t.Fatal("no writer succeeded")
	}
	wantOnly(t, dir, "a")
}

func TestRenamePublishesPart(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "a.bin")
	part := target + ".part"
	if err := os.WriteFile(target, []byte("old"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(part, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Rename(part, target, &Options{Backup: true}); err != nil {
		t.Fatal(err)
	}
	wantContent(t, target, "new")
	wantContent(t, target+"~", "old")
	wantOnly(t, dir, "a.bin", "a.bin~")
	if runtime.GOOS != "windows" {
		fi, err := os.Stat(target)
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm() != 0o640 {
			t.Errorf("mode %v, want the old file's 0640", fi.Mode().Perm())
		}
	}
}

func TestRenameNewAndErrors(t *testing.T) {
	dir := t.TempDir()
	part := filepath.Join(dir, "x.part")
	if err := os.WriteFile(part, []byte("data"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Rename(part, dir, nil); !errors.Is(err, ErrNotRegular) {
		t.Errorf("Rename over a folder: %v, want ErrNotRegular", err)
	}
	if err := Rename(dir, filepath.Join(dir, "y"), nil); !errors.Is(err, ErrNotRegular) {
		t.Errorf("Rename of a folder: %v, want ErrNotRegular", err)
	}
	if err := Rename(filepath.Join(dir, "missing"), filepath.Join(dir, "y"), nil); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Rename of a missing file: %v, want ErrNotExist", err)
	}
	wantContent(t, part, "data")
	if err := Rename(part, filepath.Join(dir, "x"), nil); err != nil {
		t.Fatal(err)
	}
	wantOnly(t, dir, "x")
}
