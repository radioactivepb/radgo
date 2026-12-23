package logging

import (
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/flock"
)

func logfileOpen(t *testing.T, opt *FileOptions) (*File, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "sub", "app.log")
	f, err := OpenFile(path, opt)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	return f, path
}

func logfileRead(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	if strings.HasSuffix(name, ".gz") {
		zr, err := gzip.NewReader(bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		if b, err = io.ReadAll(zr); err != nil {
			t.Fatal(err)
		}
	}
	return string(b)
}

func logfileList(t *testing.T, dir string) []string {
	t.Helper()
	es, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range es {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	return names
}

func logfileWrite(t *testing.T, f *File, s string) {
	t.Helper()
	if n, err := f.Write([]byte(s)); err != nil || n != len(s) {
		t.Fatalf("Write(%q) = %d, %v", s, n, err)
	}
}

func TestLogfileRotateSize(t *testing.T) {
	f, path := logfileOpen(t, &FileOptions{MaxSize: 10, MaxFiles: 2})
	for i := range 5 {
		logfileWrite(t, f, fmt.Sprintf("line %d\n", i)) // 7 bytes: one per file
	}
	got := logfileList(t, filepath.Dir(path))
	want := []string{"app.log", "app.log.1", "app.log.2", "app.log.lock"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("files %v, want %v", got, want)
	}
	for name, want := range map[string]string{path: "line 4\n", path + ".1": "line 3\n", path + ".2": "line 2\n"} {
		if got := logfileRead(t, name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	// A write larger than MaxSize still goes whole into a fresh file.
	logfileWrite(t, f, "a long line past the limit\n")
	if got := logfileRead(t, path); got != "a long line past the limit\n" {
		t.Errorf("long write: %q", got)
	}
	if got := logfileRead(t, path+".1"); got != "line 4\n" {
		t.Errorf("after long write .1 = %q", got)
	}
}

func TestLogfileFitsExactly(t *testing.T) {
	f, path := logfileOpen(t, &FileOptions{MaxSize: 10})
	logfileWrite(t, f, "12345")
	logfileWrite(t, f, "67890") // exactly 10: no rotation
	if _, err := os.Stat(path + ".1"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("rotated at exactly MaxSize: %v", err)
	}
	logfileWrite(t, f, "x")
	if got := logfileRead(t, path+".1"); got != "1234567890" {
		t.Errorf(".1 = %q", got)
	}
}

func TestLogfileCompress(t *testing.T) {
	f, path := logfileOpen(t, &FileOptions{MaxSize: 4, MaxFiles: 2, Compress: true})
	for _, s := range []string{"aaa\n", "bbb\n", "ccc\n", "ddd\n"} {
		logfileWrite(t, f, s)
	}
	got := logfileList(t, filepath.Dir(path))
	want := []string{"app.log", "app.log.1.gz", "app.log.2.gz", "app.log.lock"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("files %v, want %v", got, want)
	}
	if got := logfileRead(t, path+".1.gz"); got != "ccc\n" {
		t.Errorf(".1.gz = %q", got)
	}
	if got := logfileRead(t, path+".2.gz"); got != "bbb\n" {
		t.Errorf(".2.gz = %q", got)
	}
}

func TestLogfileNoBackups(t *testing.T) {
	f, path := logfileOpen(t, &FileOptions{MaxSize: 4, MaxFiles: -1})
	logfileWrite(t, f, "aaa\n")
	logfileWrite(t, f, "bbb\n")
	if got := logfileList(t, filepath.Dir(path)); fmt.Sprint(got) != "[app.log app.log.lock]" {
		t.Fatalf("files %v", got)
	}
	if got := logfileRead(t, path); got != "bbb\n" {
		t.Errorf("log = %q", got)
	}
}

func TestLogfileAge(t *testing.T) {
	f, path := logfileOpen(t, &FileOptions{MaxAge: time.Hour})
	now := time.Now()
	f.mu.Lock()
	f.now = func() time.Time { return now }
	f.mu.Unlock()
	logfileWrite(t, f, "one\n")
	now = now.Add(59 * time.Minute)
	logfileWrite(t, f, "two\n")
	now = now.Add(2 * time.Minute)
	logfileWrite(t, f, "three\n")
	if got := logfileRead(t, path+".1"); got != "one\ntwo\n" {
		t.Fatalf(".1 = %q", got)
	}
	// The start time lives in the lock file and survives reopening.
	li, err := os.Stat(path + ".lock")
	if err != nil {
		t.Fatal(err)
	}
	if !li.ModTime().Equal(now) && li.ModTime().Sub(now).Abs() > time.Second {
		t.Errorf("lock time %v, want %v", li.ModTime(), now)
	}
	f.Close()
	g, err := OpenFile(path, &FileOptions{MaxAge: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	g.now = func() time.Time { return now.Add(time.Hour + time.Second) }
	logfileWrite(t, g, "four\n")
	if got := logfileRead(t, path+".1"); got != "three\n" {
		t.Errorf("after reopen .1 = %q", got)
	}
}

func TestLogfileAppendsExisting(t *testing.T) {
	f, path := logfileOpen(t, nil)
	logfileWrite(t, f, "first\n")
	f.Close()
	g, err := OpenFile(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	logfileWrite(t, g, "second\n")
	g.Close()
	if got := logfileRead(t, path); got != "first\nsecond\n" {
		t.Errorf("log = %q", got)
	}
	// Windows has no group or other permission bits: every file is 0666.
	if fi, _ := os.Stat(path); runtime.GOOS != "windows" && fi.Mode().Perm()&0o077 != 0 {
		t.Errorf("mode %v readable by others", fi.Mode())
	}
}

func TestLogfileClosed(t *testing.T) {
	f, _ := logfileOpen(t, nil)
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write([]byte("x")); err != ErrClosed {
		t.Errorf("Write after Close: %v", err)
	}
	if err := f.Rotate(); err != ErrClosed {
		t.Errorf("Rotate after Close: %v", err)
	}
	if err := f.Sync(); err != ErrClosed {
		t.Errorf("Sync after Close: %v", err)
	}
	if err := f.Close(); err != ErrClosed {
		t.Errorf("second Close: %v", err)
	}
	if _, err := OpenFile("", nil); err == nil {
		t.Error("OpenFile(\"\") succeeded")
	}
}

func TestLogfileRotateManual(t *testing.T) {
	f, path := logfileOpen(t, nil)
	if err := f.Rotate(); err != nil { // empty: nothing to do
		t.Fatal(err)
	}
	if _, err := os.Stat(path + ".1"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("empty file rotated: %v", err)
	}
	logfileWrite(t, f, "old\n")
	if err := f.Rotate(); err != nil {
		t.Fatal(err)
	}
	logfileWrite(t, f, "new\n")
	if got := logfileRead(t, path+".1"); got != "old\n" {
		t.Errorf(".1 = %q", got)
	}
	if got := logfileRead(t, path); got != "new\n" {
		t.Errorf("log = %q", got)
	}
}

// Two Files on one path, as two processes would have: a rotation by one
// is followed by the other, and nothing is lost.
func TestLogfileTwoWriters(t *testing.T) {
	a, path := logfileOpen(t, &FileOptions{MaxSize: 12, MaxFiles: 10})
	b, err := OpenFile(path, &FileOptions{MaxSize: 12, MaxFiles: 10})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	logfileWrite(t, a, "a1\n")
	logfileWrite(t, b, "b1\n")
	logfileWrite(t, a, "a2\n")
	logfileWrite(t, b, "b2\n") // 12 bytes: full
	logfileWrite(t, a, "a3\n") // a rotates
	logfileWrite(t, b, "b3\n") // b must follow into the new file
	if got := logfileRead(t, path+".1"); got != "a1\nb1\na2\nb2\n" {
		t.Errorf(".1 = %q", got)
	}
	if got := logfileRead(t, path); got != "a3\nb3\n" {
		t.Errorf("log = %q", got)
	}
	// The log removed under both: the next Write recreates it.
	os.Remove(path)
	logfileWrite(t, b, "b4\n")
	logfileWrite(t, a, "a4\n")
	if got := logfileRead(t, path); got != "b4\na4\n" {
		t.Errorf("recreated log = %q", got)
	}
}

func TestLogfileConcurrent(t *testing.T) {
	f, path := logfileOpen(t, &FileOptions{MaxSize: 1000, MaxFiles: 100})
	g, err := OpenFile(path, &FileOptions{MaxSize: 1000, MaxFiles: 100})
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	const workers, lines = 8, 200
	var wg sync.WaitGroup
	for w := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out := f
			if w%2 == 1 {
				out = g
			}
			for i := range lines {
				if _, err := fmt.Fprintf(out, "w%d line %04d\n", w, i); err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	wg.Wait()
	var all strings.Builder
	for _, name := range logfileList(t, filepath.Dir(path)) {
		if name == "app.log.lock" {
			continue
		}
		s := logfileRead(t, filepath.Join(filepath.Dir(path), name))
		if len(s) > 1000+13 { // the other "process" may add one line
			t.Errorf("%s is %d bytes, over MaxSize", name, len(s))
		}
		all.WriteString(s)
	}
	got := strings.Split(strings.TrimSuffix(all.String(), "\n"), "\n")
	if len(got) != workers*lines {
		t.Fatalf("%d lines, want %d", len(got), workers*lines)
	}
	seen := map[string]bool{}
	for _, l := range got {
		if len(l) != len("w0 line 0000") || seen[l] {
			t.Fatalf("bad or repeated line %q", l)
		}
		seen[l] = true
	}
}

func TestLogfileDefaultPath(t *testing.T) {
	p := DefaultPath("myapp")
	if filepath.Base(p) != "myapp.log" || filepath.Base(filepath.Dir(p)) != "myapp" {
		t.Errorf("DefaultPath = %q", p)
	}
}

// A rename that keeps failing (on Windows, the log held open by another
// process) must not drop an old file on every retry.
func TestLogfileRenameFails(t *testing.T) {
	for _, failing := range []string{".rotating", ".1"} {
		t.Run(failing, func(t *testing.T) {
			f, path := logfileOpen(t, &FileOptions{MaxSize: 4, MaxFiles: 3})
			for _, s := range []string{"aaa\n", "bbb\n", "ccc\n", "ddd\n"} {
				logfileWrite(t, f, s) // .3=aaa .2=bbb .1=ccc, log=ddd
			}
			fail := errors.New("injected")
			rename = func(src, dst string) error {
				if dst == path+failing {
					return fail
				}
				return os.Rename(src, dst)
			}
			defer func() { rename = os.Rename }()
			for range 5 {
				if n, err := f.Write([]byte("eee\n")); n != 4 || !errors.Is(err, fail) {
					t.Fatalf("Write = %d, %v; want 4, injected", n, err)
				}
			}
			rename = os.Rename
			logfileWrite(t, f, "fff\n")
			// Only aaa is gone, as by one successful rotation.
			want := map[string]string{
				"":   "fff\n",
				".1": "ddd\n" + strings.Repeat("eee\n", 5),
				".2": "ccc\n",
				".3": "bbb\n",
			}
			for ext, w := range want {
				if got := logfileRead(t, path+ext); got != w {
					t.Errorf("%s = %q, want %q", ext, got, w)
				}
			}
			if _, err := os.Stat(path + ".rotating"); !errors.Is(err, os.ErrNotExist) {
				t.Errorf(".rotating left behind: %v", err)
			}
		})
	}
}

// A forced Rotate that finds another process has just rotated must not
// rotate the new, empty file too.
func TestLogfileRotateAfterOther(t *testing.T) {
	f, path := logfileOpen(t, nil)
	logfileWrite(t, f, "old\n")
	lk, err := os.OpenFile(path+".lock", os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer lk.Close()
	if err := flock.Lock(lk, flock.Exclusive); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- f.Rotate() }() // follows, then waits for the lock
	time.Sleep(50 * time.Millisecond)
	// The "other process" rotates meanwhile.
	if err := os.Rename(path, path+".1"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	flock.Unlock(lk)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if got := logfileRead(t, path+".1"); got != "old\n" {
		t.Errorf(".1 = %q", got)
	}
	if _, err := os.Stat(path + ".2"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("empty file rotated: .2 exists (%v)", err)
	}
}
