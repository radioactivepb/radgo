//go:build unix && !darwin

package trash

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// env points HOME and XDG_DATA_HOME into a temporary folder and returns
// a work folder and the home trash. Every test writes only below it.
func env(t *testing.T) (work, homeTrash string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", filepath.Join(root, "home"))
	data := filepath.Join(root, "data")
	t.Setenv("XDG_DATA_HOME", data)
	work = filepath.Join(root, "work")
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	return work, filepath.Join(data, "Trash")
}

func write(t *testing.T, p, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func gone(t *testing.T, p string) {
	t.Helper()
	if _, err := os.Lstat(p); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("%s still exists (err %v)", p, err)
	}
}

// infoPath parses a .trashinfo file and returns its Path value and date.
func infoPath(t *testing.T, p string) (string, time.Time) {
	t.Helper()
	s := read(t, p)
	lines := strings.Split(s, "\n")
	if len(lines) != 4 || lines[0] != "[Trash Info]" || lines[3] != "" ||
		!strings.HasPrefix(lines[1], "Path=") || !strings.HasPrefix(lines[2], "DeletionDate=") {
		t.Fatalf("%s: malformed:\n%s", p, s)
	}
	d, err := time.ParseInLocation("2006-01-02T15:04:05", strings.TrimPrefix(lines[2], "DeletionDate="), time.Local)
	if err != nil {
		t.Fatalf("%s: %v", p, err)
	}
	return strings.TrimPrefix(lines[1], "Path="), d
}

func TestMoveFileToHomeTrash(t *testing.T) {
	work, tr := env(t)
	src := filepath.Join(work, "a b%ü.txt")
	write(t, src, "hello")
	before := time.Now().Truncate(time.Second)
	if err := Move(context.Background(), src); err != nil {
		t.Fatal(err)
	}
	after := time.Now()
	gone(t, src)
	if got := read(t, filepath.Join(tr, "files", "a b%ü.txt")); got != "hello" {
		t.Errorf("trashed content %q", got)
	}
	p, d := infoPath(t, filepath.Join(tr, "info", "a b%ü.txt.trashinfo"))
	if want := escapePath(work) + "/a%20b%25%C3%BC.txt"; p != want {
		t.Errorf("Path=%s, want %s", p, want)
	}
	if d.Before(before) || d.After(after) {
		t.Errorf("DeletionDate %v is not between %v and %v", d, before, after)
	}
	for _, d := range []string{tr, filepath.Join(tr, "files"), filepath.Join(tr, "info")} {
		fi, err := os.Stat(d)
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm() != 0o700 {
			t.Errorf("%s mode %v, want 0700", d, fi.Mode().Perm())
		}
	}
	fi, err := os.Stat(filepath.Join(tr, "info", "a b%ü.txt.trashinfo"))
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm()&0o077 != 0 {
		t.Errorf("trashinfo mode %v is open to others", fi.Mode().Perm())
	}
}

func TestMoveDefaultDataHome(t *testing.T) {
	work, _ := env(t)
	t.Setenv("XDG_DATA_HOME", "") // falls back to $HOME/.local/share
	src := filepath.Join(work, "f")
	write(t, src, "x")
	if err := Move(context.Background(), src); err != nil {
		t.Fatal(err)
	}
	if got := read(t, filepath.Join(os.Getenv("HOME"), ".local/share/Trash/files/f")); got != "x" {
		t.Errorf("got %q", got)
	}
}

func TestMoveRelativePath(t *testing.T) {
	work, tr := env(t)
	write(t, filepath.Join(work, "rel"), "r")
	t.Chdir(work)
	if err := Move(context.Background(), "rel"); err != nil {
		t.Fatal(err)
	}
	if p, _ := infoPath(t, filepath.Join(tr, "info", "rel.trashinfo")); p != escapePath(filepath.Join(work, "rel")) {
		t.Errorf("Path=%s", p)
	}
}

func TestMoveCollisions(t *testing.T) {
	work, tr := env(t)
	for i := 0; i < 2; i++ {
		write(t, filepath.Join(work, "x"), strconv.Itoa(i))
		if err := Move(context.Background(), filepath.Join(work, "x")); err != nil {
			t.Fatal(err)
		}
	}
	// An entry in files/ with no .trashinfo keeps its name.
	write(t, filepath.Join(tr, "files", "x.3"), "orphan")
	write(t, filepath.Join(work, "x"), "2")
	if err := Move(context.Background(), filepath.Join(work, "x")); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"x": "0", "x.2": "1", "x.3": "orphan", "x.4": "2"} {
		if got := read(t, filepath.Join(tr, "files", name)); got != want {
			t.Errorf("files/%s = %q, want %q", name, got, want)
		}
	}
	gone(t, filepath.Join(tr, "info", "x.3.trashinfo"))
	if p, _ := infoPath(t, filepath.Join(tr, "info", "x.4.trashinfo")); p != escapePath(filepath.Join(work, "x")) {
		t.Errorf("x.4 Path=%s", p)
	}
}

func TestMoveFolderAndLinks(t *testing.T) {
	work, tr := env(t)
	write(t, filepath.Join(work, "dir", "sub", "f"), "deep")
	target := filepath.Join(work, "target")
	write(t, target, "kept")
	link(t, target, filepath.Join(work, "link"))
	link(t, filepath.Join(work, "nowhere"), filepath.Join(work, "dangling"))
	for _, n := range []string{"dir", "link", "dangling"} {
		if err := Move(context.Background(), filepath.Join(work, n)); err != nil {
			t.Fatalf("%s: %v", n, err)
		}
		gone(t, filepath.Join(work, n))
	}
	if got := read(t, filepath.Join(tr, "files", "dir", "sub", "f")); got != "deep" {
		t.Errorf("folder content %q", got)
	}
	if got := read(t, target); got != "kept" {
		t.Errorf("link target changed: %q", got)
	}
	for _, n := range []string{"link", "dangling"} {
		fi, err := os.Lstat(filepath.Join(tr, "files", n))
		if err != nil || fi.Mode()&os.ModeSymlink == 0 {
			t.Errorf("files/%s is not a link (%v)", n, err)
		}
	}
}

func TestMoveThroughLinkedFolder(t *testing.T) {
	work, tr := env(t)
	write(t, filepath.Join(work, "real", "f"), "x")
	link(t, filepath.Join(work, "real"), filepath.Join(work, "via"))
	if err := Move(context.Background(), filepath.Join(work, "via", "f")); err != nil {
		t.Fatal(err)
	}
	gone(t, filepath.Join(work, "real", "f"))
	if p, _ := infoPath(t, filepath.Join(tr, "info", "f.trashinfo")); p != escapePath(filepath.Join(work, "real", "f")) {
		t.Errorf("Path=%s", p)
	}
}

func TestMoveErrors(t *testing.T) {
	work, tr := env(t)
	if err := Move(context.Background(), filepath.Join(work, "missing")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("missing: %v", err)
	}
	if err := Move(context.Background(), ""); err == nil {
		t.Error("empty path: no error")
	}
	if err := Move(context.Background(), filepath.Join(work, "a\x00b")); err == nil {
		t.Error("NUL: no error")
	}
	write(t, filepath.Join(work, "f"), "x")
	if err := Move(context.Background(), filepath.Join(work, "f")); err != nil {
		t.Fatal(err)
	}
	// Items in the trash, the trash itself and folders holding it stay.
	for _, p := range []string{filepath.Join(tr, "files", "f"), tr, filepath.Dir(tr)} {
		if err := Move(context.Background(), p); err == nil || !strings.HasPrefix(err.Error(), "trash: ") {
			t.Errorf("Move(context.Background(), %s) = %v, want a trash: error", p, err)
		}
		if _, err := os.Lstat(p); err != nil {
			t.Errorf("%s: %v", p, err)
		}
	}
	if err := Move(context.Background(), "/"); err == nil {
		t.Error("root: no error")
	}
}

func TestTopTrash(t *testing.T) {
	uid := os.Getuid()
	u := strconv.Itoa(uid)
	cases := []struct {
		name  string
		setup func(t *testing.T, top string)
		want  string // relative to top; "" means an error
	}{
		{"none", func(*testing.T, string) {}, ".Trash-" + u},
		{"sticky", func(t *testing.T, top string) {
			mkdir(t, filepath.Join(top, ".Trash"), 0o777|os.ModeSticky)
		}, filepath.Join(".Trash", u)},
		{"sticky with own folder", func(t *testing.T, top string) {
			mkdir(t, filepath.Join(top, ".Trash"), 0o777|os.ModeSticky)
			mkdir(t, filepath.Join(top, ".Trash", u), 0o700)
		}, filepath.Join(".Trash", u)},
		{"not sticky", func(t *testing.T, top string) {
			mkdir(t, filepath.Join(top, ".Trash"), 0o777)
		}, ".Trash-" + u},
		{"sticky link", func(t *testing.T, top string) {
			mkdir(t, filepath.Join(top, "elsewhere"), 0o777|os.ModeSticky)
			link(t, "elsewhere", filepath.Join(top, ".Trash"))
		}, ".Trash-" + u},
		{"sticky but uid entry is a link", func(t *testing.T, top string) {
			mkdir(t, filepath.Join(top, ".Trash"), 0o777|os.ModeSticky)
			mkdir(t, filepath.Join(top, "elsewhere"), 0o700)
			link(t, "../elsewhere", filepath.Join(top, ".Trash", u))
		}, ".Trash-" + u},
		{"sticky but uid entry is a file", func(t *testing.T, top string) {
			mkdir(t, filepath.Join(top, ".Trash"), 0o777|os.ModeSticky)
			write(t, filepath.Join(top, ".Trash", u), "")
		}, ".Trash-" + u},
		{"own trash is a link", func(t *testing.T, top string) {
			mkdir(t, filepath.Join(top, "elsewhere"), 0o700)
			link(t, "elsewhere", filepath.Join(top, ".Trash-"+u))
		}, ""},
		{"own trash is a file", func(t *testing.T, top string) {
			write(t, filepath.Join(top, ".Trash-"+u), "")
		}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			top := t.TempDir()
			c.setup(t, top)
			got, err := topTrash(top, uid)
			if c.want == "" {
				if err == nil {
					t.Fatalf("got %s, want an error", got)
				}
				return
			}
			if err != nil || got != filepath.Join(top, c.want) {
				t.Fatalf("got %q, %v; want %s", got, err, c.want)
			}
			if fi, err := os.Lstat(got); err != nil || !fi.IsDir() {
				t.Fatalf("%s not made: %v", got, err)
			}
		})
	}
	// A folder that belongs to this user is not taken as another uid's.
	top := t.TempDir()
	mkdir(t, filepath.Join(top, ".Trash-"+strconv.Itoa(uid+1)), 0o700)
	if _, err := topTrash(top, uid+1); err == nil {
		t.Error("folder of another owner accepted")
	}
}

func mkdir(t *testing.T, p string, mode os.FileMode) {
	t.Helper()
	if err := os.Mkdir(p, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, mode); err != nil {
		t.Fatal(err)
	}
}

func link(t *testing.T, target, p string) {
	t.Helper()
	if err := os.Symlink(target, p); err != nil {
		t.Fatal(err)
	}
}

func TestTopdirTrashRelativePath(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(top, "my docs", "r.txt")
	write(t, src, "r")
	tr, err := topTrash(top, os.Getuid())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 14, 9, 8, 7, 0, time.Local)
	if err := toTrash(src, tr, top, now); err != nil {
		t.Fatal(err)
	}
	gone(t, src)
	want := "[Trash Info]\nPath=my%20docs/r.txt\nDeletionDate=2026-12-14T09:08:07\n"
	if got := read(t, filepath.Join(tr, "info", "r.txt.trashinfo")); got != want {
		t.Errorf("trashinfo:\n%s\nwant:\n%s", got, want)
	}
	if read(t, filepath.Join(tr, "files", "r.txt")) != "r" {
		t.Error("file not in files/")
	}
}

func TestLongName(t *testing.T) {
	work, tr := env(t)
	name := strings.Repeat("é", 127) // 254 bytes: fits a file name, not name.trashinfo
	for i := 0; i < 2; i++ {
		write(t, filepath.Join(work, name), strconv.Itoa(i))
		if err := Move(context.Background(), filepath.Join(work, name)); err != nil {
			t.Fatal(err)
		}
	}
	// 245 bytes are allowed; a cut there would split an "é", so 244.
	for i, n := range []string{strings.Repeat("é", 122), strings.Repeat("é", 121) + ".2"} {
		if got := read(t, filepath.Join(tr, "files", n)); got != strconv.Itoa(i) {
			t.Errorf("files/%s = %q", n, got)
		}
		if p, _ := infoPath(t, filepath.Join(tr, "info", n+".trashinfo")); !strings.HasSuffix(p, escapePath(name)) {
			t.Errorf("Path=%s does not keep the full name", p)
		}
	}
}

func TestTrashName(t *testing.T) {
	cases := []struct {
		base string
		i    int
		want string
	}{
		{"a.txt", 1, "a.txt"},
		{"a.txt", 2, "a.txt.2"},
		{"a.txt", 10, "a.txt.10"},
		{strings.Repeat("x", 300), 1, strings.Repeat("x", 245)},
		{strings.Repeat("x", 300), 3, strings.Repeat("x", 243) + ".3"},
		{"\xff\xfe" + strings.Repeat("x", 300), 1, "\xff\xfe" + strings.Repeat("x", 243)},
	}
	for _, c := range cases {
		if got := trashName(c.base, c.i); got != c.want {
			t.Errorf("trashName(%.10q..., %d): len %d, want len %d", c.base, c.i, len(got), len(c.want))
		}
	}
}

func TestEscapePath(t *testing.T) {
	cases := map[string]string{
		"/home/me/a.txt":        "/home/me/a.txt",
		"/a b/c%d":              "/a%20b/c%25d",
		"/ü":                    "/%C3%BC",
		"/x?y#z&=+;:@$,'!()*[]": "/x%3Fy%23z%26%3D%2B%3B%3A%40%24%2C%27%21%28%29%2A%5B%5D",
		"/-_.~":                 "/-_.~",
		"rel/\n\xff":            "rel/%0A%FF",
	}
	for in, want := range cases {
		if got := escapePath(in); got != want {
			t.Errorf("escapePath(%q) = %q, want %q", in, got, want)
		}
	}
}

// A sticky $topdir/.Trash made by another user is not used: its owner
// could swap the $uid folder inside it for a link.
func TestTopTrashForeignAdmin(t *testing.T) {
	uid := os.Getuid()
	other := uid + 1
	top := t.TempDir()
	admin := filepath.Join(top, ".Trash")
	mkdir(t, admin, 0o777|os.ModeSticky)
	fi, err := os.Lstat(admin)
	if err != nil {
		t.Fatal(err)
	}
	if !adminOwned(fi, uid) {
		t.Error("own .Trash refused")
	}
	if uid != 0 {
		if adminOwned(fi, other) {
			t.Errorf(".Trash of uid %d accepted for uid %d", uid, other)
		}
		return
	}
	// As root the folder can be handed to another user for real.
	if err := os.Lchown(admin, 4242, 4242); err != nil {
		t.Skip(err)
	}
	got, err := topTrash(top, 0)
	if err != nil || got != filepath.Join(top, ".Trash-0") {
		t.Fatalf("got %q, %v; want .Trash-0", got, err)
	}
}

func TestMoveCancelled(t *testing.T) {
	work := t.TempDir()
	f := filepath.Join(work, "f")
	if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := Move(ctx, f); !errors.Is(err, context.Canceled) {
		t.Errorf("Move(cancelled ctx) = %v, want context.Canceled", err)
	}
	if _, err := os.Lstat(f); err != nil {
		t.Errorf("item moved despite cancelled ctx: %v", err)
	}
}
