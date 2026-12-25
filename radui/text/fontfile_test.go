package text

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
	"unsafe"
)

// TestFontFileShared: two catalogs have one copy of a file between them, a
// file that changed is read again, and nothing keeps the bytes of a file
// that no font uses (#530).
func TestFontFileShared(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.ttf")
	old := slices.Repeat([]byte{1}, 1<<20)
	if err := os.WriteFile(path, old, 0o644); err != nil {
		t.Fatal(err)
	}
	load := func() []byte {
		b, err := readFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	a, b := load(), load()
	if !slices.Equal(a, old) || &a[0] != &b[0] {
		t.Errorf("read twice (%d and %d bytes)", len(a), len(b))
	}
	if err := os.WriteFile(path, slices.Repeat([]byte{2}, 1<<20), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, time.Time{}, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if c := load(); c[0] != 2 || a[0] != 1 {
		t.Errorf("after a change: %d, and the old bytes are %d", c[0], a[0])
	}
	runtime.KeepAlive(b)
	// Part of a file keeps all of it.
	part := load()[1000:2000]
	first := uintptr(unsafe.Pointer(&part[0])) - 1000
	runtime.GC()
	if d := load(); uintptr(unsafe.Pointer(&d[0])) != first {
		t.Error("read again while a part of it is in use")
	}
	runtime.KeepAlive(part)
	for range 5 {
		runtime.GC()
	}
	readMu.Lock()
	defer readMu.Unlock()
	if read[path].first.Value() != nil {
		t.Error("the bytes of a file that nothing uses are kept")
	}
}

// TestCatalogsShareFiles: a second theme's fonts take next to no memory.
func TestCatalogsShareFiles(t *testing.T) {
	fonts := func() []*Font {
		f, err := ScanFonts().UI(400)
		if err != nil {
			t.Skip(err)
		}
		return f
	}
	held := func() uint64 {
		runtime.GC()
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return m.HeapAlloc
	}
	before := held()
	one := fonts()
	first := held()
	two := fonts()
	second := held()
	t.Logf("%d fonts: the first catalog holds %d KB, the second %d KB more", len(one), (int64(first)-int64(before))>>10, (int64(second)-int64(first))>>10)
	if second > first+8<<20 {
		t.Errorf("the second catalog holds %d MB more", (second-first)>>20)
	}
	runtime.KeepAlive(one)
	runtime.KeepAlive(two)
}

// TestSystemFile: a font that somebody may change in place is not mapped,
// also when this program can't write to it. A mapped file that is cut short
// ends the program where it is read next.
func TestSystemFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.ttf")
	if err := os.WriteFile(path, []byte("font"), 0o444); err != nil {
		t.Fatal(err)
	}
	if systemFile(path) {
		t.Errorf("%s counts as the system's", path)
	}
	for _, p := range map[string][]string{
		"linux":   {"/usr/local/share/fonts/a.ttf", "/run/host/user-fonts/a.ttf", "/usr/share/fonts/none.ttf"},
		"darwin":  {"/Library/Fonts/a.ttf", "/System/none.ttf"},
		"windows": {`C:\Users\a\AppData\Local\Microsoft\Windows\Fonts\a.ttf`},
	}[runtime.GOOS] {
		if systemFile(p) {
			t.Errorf("%s counts as the system's", p)
		}
	}
	for _, f := range ScanFonts().all {
		if dir := map[string]string{"linux": "/usr/share/fonts/", "darwin": "/System/Library/Fonts/"}[runtime.GOOS]; dir != "" && strings.HasPrefix(f.Path, dir) {
			if real, _ := filepath.EvalSymlinks(f.Path); strings.HasPrefix(real, dir) && !systemFile(f.Path) {
				t.Errorf("%s doesn't count as the system's", f.Path)
			}
			break
		}
	}
}
