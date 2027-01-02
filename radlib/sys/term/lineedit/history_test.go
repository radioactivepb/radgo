package lineedit

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestHistoryMemory(t *testing.T) {
	h := NewHistory(&HistoryOptions{Max: 3, MaxLine: 5})
	for _, l := range []string{"a", "", "b", "b", "toolong", "c", "d"} {
		h.Add(l)
	}
	if got := h.Entries(); !reflect.DeepEqual(got, []string{"b", "c", "d"}) {
		t.Errorf("entries %q", got)
	}
}

func TestHistoryFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hist")
	h, err := OpenHistory(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	odd := []string{"one", "two\nlines", `back\slash`, `\n literal`, "tab\there", "trailing\\"}
	for _, l := range odd {
		if err := h.Add(l); err != nil {
			t.Fatal(err)
		}
	}
	h.Close()
	h.Add("after close")
	h2, err := OpenHistory(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := h2.Entries(); !reflect.DeepEqual(got, odd) {
		t.Errorf("round trip:\n got %q\nwant %q", got, odd)
	}
	if runtime.GOOS != "windows" {
		fi, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm() != 0o600 {
			t.Errorf("mode %v", fi.Mode())
		}
	}
}

func TestHistoryShared(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hist")
	opt := &HistoryOptions{Max: 5}
	a, err := OpenHistory(path, opt)
	if err != nil {
		t.Fatal(err)
	}
	b, err := OpenHistory(path, opt)
	if err != nil {
		t.Fatal(err)
	}
	var want []string
	for i := range 23 {
		h := a
		if i%2 == 1 {
			h = b
		}
		l := strings.Repeat("x", i+1)
		if err := h.Add(l); err != nil {
			t.Fatal(err)
		}
		want = append(want, l)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(data), "\n"); n > 2*5+1 || n < 5 {
		t.Errorf("file has %d lines, want it trimmed to 5..11", n)
	}
	c, err := OpenHistory(path, opt)
	if err != nil {
		t.Fatal(err)
	}
	if got := c.Entries(); !reflect.DeepEqual(got, want[len(want)-5:]) {
		t.Errorf("shared file:\n got %q\nwant %q", got, want[len(want)-5:])
	}
}

func TestHistorySkipsLong(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hist")
	content := "a\n" + strings.Repeat("y", 300) + "\n" + strings.Repeat(`\\`, 60) + "\nb\n\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	h, err := OpenHistory(path, &HistoryOptions{MaxLine: 100})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"a", strings.Repeat(`\`, 60), "b"}
	if got := h.Entries(); !reflect.DeepEqual(got, want) {
		t.Errorf("got %q", got)
	}
}

func FuzzOpenHistory(f *testing.F) {
	f.Add([]byte("a\nb\\nc\n\\\\\n"), 3, 10)
	f.Add([]byte("\\"), 1, 1)
	f.Add([]byte("x\r\ny\n\x00\n"), 2, 4)
	f.Fuzz(func(t *testing.T, data []byte, max, maxLine int) {
		max, maxLine = 1+int(uint(max)%20), 1+int(uint(maxLine)%50)
		path := filepath.Join(t.TempDir(), "hist")
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		opt := &HistoryOptions{Max: max, MaxLine: maxLine}
		h, err := OpenHistory(path, opt)
		if err != nil {
			t.Fatal(err)
		}
		got := h.Entries()
		if len(got) > max {
			t.Fatalf("%d entries, max %d", len(got), max)
		}
		for _, e := range got {
			if e == "" || len(e) > maxLine {
				t.Fatalf("entry %q", e)
			}
		}
		// Entries written back read the same.
		path2 := filepath.Join(t.TempDir(), "hist2")
		h2, err := OpenHistory(path2, opt)
		if err != nil {
			t.Fatal(err)
		}
		var want []string
		for _, e := range got {
			h2.Add(e)
			if len(want) == 0 || want[len(want)-1] != e {
				want = append(want, e)
			}
		}
		h3, err := OpenHistory(path2, opt)
		if err != nil {
			t.Fatal(err)
		}
		if g := h3.Entries(); len(want) > 0 && !reflect.DeepEqual(g, want) {
			t.Fatalf("round trip: %q, want %q", g, want)
		}
	})
}

func TestHistoryNoFinalNewline(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hist")
	if err := os.WriteFile(path, []byte("git status\r\nmake"), 0o600); err != nil {
		t.Fatal(err)
	}
	h, err := OpenHistory(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	h.Add("ls")
	h2, err := OpenHistory(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := h2.Entries(); !reflect.DeepEqual(got, []string{"git status", "make", "ls"}) {
		t.Errorf("got %q", got)
	}
}

func TestHistoryTrimInPlace(t *testing.T) {
	old := trimInPlace
	trimInPlace = true
	defer func() { trimInPlace = old }()
	TestHistoryShared(t)
}

func TestOnlyCtrlC(t *testing.T) {
	for in, want := range map[string]bool{
		"\x03": true, "\x03\x03": true, "\x1b[99;5u": true, "\x1b[99;5u\x1b[99;5:3u": true,
		"\x1b[99;69u": true, "\x1b[27;5;99~": true,
		"q\x03": false, "\x03\x1b[200~hi": false, "\x03\x1b[201~": false, "\x03x": false, "": false, "\x1b[99;7u": false, "c": false,
	} {
		if got := onlyCtrlC([]byte(in)); got != want {
			t.Errorf("onlyCtrlC(%q) = %v", in, got)
		}
	}
}

// Errors of the file say which package they are from and keep their
// cause.
func TestHistoryErrorPrefix(t *testing.T) {
	dir := t.TempDir()
	if _, err := OpenHistory(dir, nil); err == nil || !strings.HasPrefix(err.Error(), "lineedit: ") {
		t.Errorf("open a folder: %v", err)
	}
	h, err := OpenHistory(filepath.Join(dir, "no", "history"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Add("x"); !errors.Is(err, fs.ErrNotExist) || !strings.HasPrefix(err.Error(), "lineedit: ") {
		t.Errorf("add without the folder: %v", err)
	}
}

// An entry that ends in a carriage return was read back without it (found
// by FuzzOpenHistory).
func TestHistoryTrailingCR(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hist")
	h, err := OpenHistory(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"\r", "a\r\r", `b\r`, "c\\\r"}
	for _, e := range want {
		if err := h.Add(e); err != nil {
			t.Fatal(err)
		}
	}
	again, err := OpenHistory(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := again.Entries(); !slices.Equal(got, want) {
		t.Fatalf("%q, want %q", got, want)
	}
}
