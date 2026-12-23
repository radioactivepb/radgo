// Package soffice runs LibreOffice for the office-format packages'
// interoperability tests. It is for tests only.
//
// The tests run only when the SOFFICE environment variable names the
// soffice binary (SOFFICE=soffice, or a full path); otherwise they skip, so
// the default test run needs no outside tools. CI sets it in the jobs that
// install LibreOffice.
package soffice

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Path returns the soffice binary named by $SOFFICE, or skips the test.
func Path(t testing.TB) string {
	t.Helper()
	p := os.Getenv("SOFFICE")
	if p == "" {
		t.Skip("SOFFICE not set")
	}
	if lp, err := exec.LookPath(p); err == nil {
		return lp
	}
	t.Fatalf("SOFFICE=%s: not found", p)
	return ""
}

// Convert writes data to a file named name in a temporary directory,
// converts it with soffice --convert-to to, and returns the converted
// file's bytes. to is a format or "ext:filter" as soffice takes it. Each
// call uses its own LibreOffice profile, so tests may run in parallel.
func Convert(t testing.TB, name string, data []byte, to string) []byte {
	t.Helper()
	bin := Path(t)
	dir := t.TempDir()
	src := filepath.Join(dir, name)
	if err := os.WriteFile(src, data, 0o600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "out")
	prof := "file://" + filepath.ToSlash(filepath.Join(dir, "profile"))
	cmd := exec.Command(bin, "-env:UserInstallation="+prof, "--headless", "--norestore",
		"--convert-to", to, "--outdir", out, src)
	// LibreOffice's GLib side makes $XDG_RUNTIME_DIR/dconf and may write
	// to the home, cache and config folders: keep all of it in dir
	// (radlib-go #172).
	cmd.Env = append(os.Environ(), "HOME="+dir, "XDG_RUNTIME_DIR="+dir,
		"XDG_CACHE_HOME="+filepath.Join(dir, "cache"), "XDG_CONFIG_HOME="+filepath.Join(dir, "config"),
		"XDG_DATA_HOME="+filepath.Join(dir, "data"))
	done := make(chan struct{})
	var msg []byte
	var err error
	go func() {
		msg, err = cmd.CombinedOutput()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Minute):
		cmd.Process.Kill()
		<-done
		t.Fatalf("soffice timed out converting %s", name)
	}
	if err != nil {
		t.Fatalf("soffice: %v\n%s", err, msg)
	}
	ext := to
	if i := strings.IndexByte(ext, ':'); i >= 0 {
		ext = ext[:i]
	}
	base := strings.TrimSuffix(name, filepath.Ext(name)) + "." + ext
	b, err := os.ReadFile(filepath.Join(out, base))
	if err != nil {
		t.Fatalf("soffice wrote no %s: %v\n%s", base, err, msg)
	}
	return b
}
