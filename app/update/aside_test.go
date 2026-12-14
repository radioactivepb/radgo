package update

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
)

// TestApplyAside takes Apply's Windows path (move the target aside, then
// move the update in) on any system, and checks that what an earlier
// Apply left aside is removed by the next Download.
func TestApplyAside(t *testing.T) {
	defer func(v bool) { replaceAside = v }(replaceAside)
	replaceAside = true
	v1, v2 := binaries()
	f := setup(t, v1)
	dir := filepath.Dir(f.target)
	leftover := filepath.Join(dir, ".app.old-0123456789ab") // from an earlier Apply
	other := filepath.Join(dir, ".app.old-notours")
	for _, p := range []string{leftover, other} {
		if err := os.WriteFile(p, v1, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	f.srv.put("/rel/full", v2)
	f.publish(t, &Manifest{Version: "1.1.0", Assets: []Asset{{OS: "linux", URL: "full", Size: int64(len(v2)), SHA256: sum(v2)}}})
	r, err := f.u.Check(context.Background())
	if err != nil || r == nil {
		t.Fatal(r, err)
	}
	if err := r.Download(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(leftover); !os.IsNotExist(err) {
		t.Errorf("Download left the old aside file: %v", err)
	}
	if err := r.Apply(); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(f.target); !bytes.Equal(got, v2) {
		t.Error("target not updated")
	}
	// The old file was not running, so Apply removed it at once.
	var names []string
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	if len(names) != 2 || names[0] != ".app.old-notours" || names[1] != "app" {
		t.Errorf("files after Apply: %q", names)
	}
}

// TestApplyRunningExecutable replaces the running test binary, as a
// program updating itself does. On Windows that needs the move-aside
// path: the image file of a running process cannot be replaced, only
// renamed. Elsewhere a plain rename works; the test runs there too.
func TestApplyRunningExecutable(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Skip(err)
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		t.Skip(err)
	}
	// Only ever a go test binary (pkg.test or pkg.test.exe), never an
	// installed program. The test appends to it, which is harmless.
	if name := strings.TrimSuffix(filepath.Base(exe), ".exe"); !strings.HasSuffix(name, ".test") {
		t.Skipf("%s is not a test binary", exe)
	}
	orig, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	v2 := append(append([]byte(nil), orig...), "updated"...)
	f := setup(t, nil)
	f.u.Target = exe
	f.srv.put("/rel/full", v2)
	f.publish(t, &Manifest{Version: "1.1.0", Assets: []Asset{{OS: "linux", URL: "full", Size: int64(len(v2)), SHA256: sum(v2)}}})
	r, err := f.u.Check(context.Background())
	if err != nil || r == nil {
		t.Fatal(r, err)
	}
	if err := r.Download(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if err := r.Apply(); err != nil {
		t.Fatalf("Apply over the running executable (%s): %v", runtime.GOOS, err)
	}
	fh, err := os.Open(exe)
	if err != nil {
		t.Fatal(err)
	}
	defer fh.Close()
	if _, err := fh.Seek(int64(len(orig)), io.SeekStart); err != nil {
		t.Fatal(err)
	}
	if tail, _ := io.ReadAll(fh); string(tail) != "updated" {
		t.Errorf("executable not replaced: tail %q", tail)
	}
}
