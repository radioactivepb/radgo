package download

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/net/retry"
)

// A partial file from one server is not continued with the bytes of
// another, even when both use the same validator and length.
func TestDownloadOtherURLNotResumed(t *testing.T) {
	data := downloadData(4_000)
	other := []byte(strings.Repeat("x", len(data)))
	for _, toDir := range []bool{false, true} {
		first := &downloadServer{data: other, etag: `"v1"`, dropAfter: []int{len(other) - 1}, disposition: "attachment; filename=f.bin"}
		second := &downloadServer{data: data, etag: `"v1"`, disposition: "attachment; filename=f.bin"}
		u1, u2 := downloadStart(t, first), downloadStart(t, second)
		dir := t.TempDir()
		get := func(u string) (*Result, error) {
			o := &Options{Retry: &retry.Options{MaxAttempts: 1}}
			if toDir {
				return ToDir(context.Background(), u, dir, o)
			}
			return File(context.Background(), u, filepath.Join(dir, "f.bin"), o)
		}
		if _, err := get(u1); err == nil {
			t.Fatal("the first download did not fail")
		}
		if _, err := os.Stat(filepath.Join(dir, "f.bin"+MetaSuffix)); err != nil {
			t.Fatal(err)
		}
		res, err := get(u2)
		if err != nil {
			t.Fatal(err)
		}
		if res.Resumed != 0 {
			t.Errorf("toDir %v: resumed %d bytes of another URL", toDir, res.Resumed)
		}
		downloadWant(t, res.Name, data)
	}
}

func TestDownloadSourceOf(t *testing.T) {
	base := sourceOf("https://example.org/a/f.bin")
	for _, same := range []string{
		"https://example.org/a/f.bin?sig=1", "https://example.org/a/f.bin#x",
		"https://me:pw@example.org/a/f.bin", "HTTPS://Example.ORG/a/f.bin",
	} {
		if sourceOf(same) != base {
			t.Errorf("%s: another source", same)
		}
	}
	for _, other := range []string{
		"http://example.org/a/f.bin", "https://example.org:8443/a/f.bin",
		"https://example.net/a/f.bin", "https://example.org/b/f.bin", "https://example.org/a%2Ff.bin",
	} {
		if sourceOf(other) == base {
			t.Errorf("%s: the same source", other)
		}
	}
}

// A server cannot name its file like the package's own files.
func TestDownloadToDirOwnNames(t *testing.T) {
	// Cut to 245 bytes, the first name would end in ".part.meta".
	long := strings.Repeat("a", 235) + ".part" + strings.Repeat("b", 30) + ".meta"
	for name, want := range map[string]string{
		"f.exe.part":      "f.exe_part",
		"f.exe.PART":      "f.exe_PART",
		"f.exe.part.meta": "f.exe.part_meta",
		"f.meta":          "f.meta",
		"f.part.rar":      "f.part.rar",
		"part":            "part",
		long:              strings.Repeat("a", 235) + ".part_meta",
	} {
		srv := &downloadServer{data: []byte("x"), disposition: `attachment; filename="` + name + `"`}
		u := downloadStart(t, srv)
		dir := t.TempDir()
		res, err := ToDir(context.Background(), u, dir, nil)
		if err != nil {
			t.Fatal(err)
		}
		if got := filepath.Base(res.Name); got != want {
			t.Errorf("%q saved as %q, want %q", name, got, want)
		}
	}
}

// downloadDuring serves "server content\n" and calls fn once the ".part"
// file part exists.
func downloadDuring(t *testing.T, part string, fn func()) string {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(len("server content\n")))
		w.Write([]byte("server "))
		w.(http.Flusher).Flush()
		for range 1000 {
			if _, err := os.Stat(part); err == nil {
				fn()
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		w.Write([]byte("content\n"))
	}))
	t.Cleanup(ts.Close)
	return ts.URL
}

// A name that is taken while ToDir downloads is left alone.
func TestDownloadToDirNameTakenMeanwhile(t *testing.T) {
	for _, kind := range []string{"file", "folder", "link", "dangling link"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			outside := filepath.Join(t.TempDir(), "outside")
			name := filepath.Join(dir, "f.txt")
			if kind == "link" {
				os.WriteFile(outside, []byte("keep"), 0o644)
			}
			if strings.HasSuffix(kind, "link") {
				downloadSymlink(t, outside, filepath.Join(t.TempDir(), "probe"))
			}
			// The next name belongs to a running or failed download.
			os.WriteFile(filepath.Join(dir, "f (1).txt"+PartSuffix), []byte("other"), 0o644)
			u := downloadDuring(t, name+PartSuffix, func() {
				switch kind {
				case "file":
					os.WriteFile(name, []byte("keep"), 0o644)
				case "folder":
					os.Mkdir(name, 0o755)
				default:
					os.Symlink(outside, name)
				}
			})
			res, err := ToDir(context.Background(), u+"/f.txt", dir, nil)
			if err != nil {
				t.Fatal(err)
			}
			if res.Name != filepath.Join(dir, "f (2).txt") {
				t.Errorf("Name %q", res.Name)
			}
			downloadWant(t, res.Name, []byte("server content\n"))
			downloadOnly(t, dir, "f (1).txt"+PartSuffix, "f (2).txt", "f.txt")
			switch kind {
			case "file":
				downloadWant(t, name, []byte("keep"))
			case "link":
				downloadWant(t, outside, []byte("keep"))
			case "dangling link":
				if _, err := os.Lstat(outside); !errors.Is(err, fs.ErrNotExist) {
					t.Errorf("the link's target was made: %v", err)
				}
			}
		})
	}
}

// A link of the user's own at File's target is still followed.
func TestDownloadFileOwnLink(t *testing.T) {
	data := downloadData(500)
	u := downloadStart(t, &downloadServer{data: data})
	for _, mode := range []fs.FileMode{0o755, 0o777 | fs.ModeSticky} {
		dir := t.TempDir()
		os.Chmod(dir, mode)
		real := filepath.Join(t.TempDir(), "real")
		name := filepath.Join(dir, "f")
		downloadSymlink(t, real, name)
		if _, err := File(context.Background(), u, name, nil); err != nil {
			t.Fatal(err)
		}
		downloadWant(t, real, data)
		if fi, err := os.Lstat(name); err != nil || fi.Mode()&fs.ModeSymlink == 0 {
			t.Errorf("the link is gone: %v %v", fi, err)
		}
	}
}

// File into a shared folder works, for a new and an existing target, and
// leaves nothing else behind.
func TestDownloadFileShared(t *testing.T) {
	data := downloadData(500)
	u := downloadStart(t, &downloadServer{data: data})
	dir := t.TempDir()
	os.Chmod(dir, 0o777|fs.ModeSticky)
	name := filepath.Join(dir, "f")
	for range 2 {
		if _, err := File(context.Background(), u, name, nil); err != nil {
			t.Fatal(err)
		}
		downloadWant(t, name, data)
		downloadOnly(t, dir, "f")
	}
}

func TestDownloadForeignIn(t *testing.T) {
	const tmp = 0o777 | fs.ModeSticky
	for _, c := range []struct {
		mode                 fs.FileMode
		folderUID, uid, euid int
		want                 bool
	}{
		{tmp, 0, 1001, 1000, true},
		{tmp, 0, 1001, 0, true},
		{0o770 | fs.ModeSticky, 5, 1001, 1000, true},
		{tmp, 0, 1000, 1000, false},                   // our own
		{tmp, 1001, 1001, 1000, false},                // the folder's owner
		{tmp, 5, 0, 1000, false},                      // root
		{0o777, 0, 1001, 1000, false},                 // no sticky bit
		{0o755 | fs.ModeSticky, 0, 1001, 1000, false}, // nobody else writes here
	} {
		if got := foreignIn(c.mode, c.folderUID, c.uid, c.euid); got != c.want {
			t.Errorf("foreignIn(%v, %d, %d, %d) = %v", c.mode, c.folderUID, c.uid, c.euid, got)
		}
	}
}
