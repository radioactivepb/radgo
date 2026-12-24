package instance

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// testLocalAppData names, for this process and the copies it starts, a
// folder to use as LocalAppData: Start has no Options.
const testLocalAppData = "INSTANCE_LOCALAPPDATA"

var (
	realLocalAppData = localAppData
	realProgramFiles = programFiles
)

// The tests run elevated on GitHub's runners. They act as normal copies,
// as on a user's machine, unless they call setElevated.
func init() {
	elevated = func() bool { return false }
	localAppData = func() (string, error) {
		if d := os.Getenv(testLocalAppData); d != "" {
			return d, nil
		}
		return realLocalAppData()
	}
	programFiles = func() (string, error) {
		if d := os.Getenv(testLocalAppData); d != "" {
			return d, nil
		}
		return realProgramFiles()
	}
}

// setElevated makes paths act as for an elevated or a normal copy.
func setElevated(t *testing.T, v bool) {
	old := elevated
	elevated = func() bool { return v }
	t.Cleanup(func() { elevated = old })
}

// The files are in the user's LocalAppData folder whatever the variables
// say: TMP may name a folder that all users share.
func TestWindowsUserDir(t *testing.T) {
	setElevated(t, false)
	local, err := realLocalAppData()
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(local, "radgo", "instance")
	// Leave nothing behind; Remove keeps a folder that is in use.
	for _, d := range []string{filepath.Dir(want), want} {
		if _, err := os.Stat(d); errors.Is(err, os.ErrNotExist) {
			t.Cleanup(func() { os.Remove(d) })
		}
	}
	shared := t.TempDir()
	for _, v := range []string{"TMP", "TEMP", "LOCALAPPDATA", "USERPROFILE", "XDG_RUNTIME_DIR"} {
		t.Setenv(v, shared)
	}
	if got, err := userDir(); err != nil || got != want {
		t.Fatalf("%q, %v; want %q", got, err, want)
	}
	os.Unsetenv("USERPROFILE")
	if got, err := userDir(); err != nil || got != want {
		t.Fatalf("without USERPROFILE: %q, %v; want %q", got, err, want)
	}
	lock, sock, err := paths("org.example.UserDir", nil)
	if err != nil {
		t.Fatal(err)
	}
	if base := filepath.Base(sock); !strings.HasSuffix(filepath.Dir(sock), "instance") || filepath.Dir(lock) != filepath.Dir(sock) || !strings.HasSuffix(base, ".sock") {
		t.Errorf("lock %q, socket %q", lock, sock)
	}
	if e, _ := os.ReadDir(shared); len(e) != 0 {
		t.Errorf("files in the shared folder: %v", e)
	}
}

// Without LocalAppData there is an error, not a folder others can reach.
func TestWindowsNoLocalAppData(t *testing.T) {
	setElevated(t, false)
	old := localAppData
	defer func() { localAppData = old }()
	missing := errors.New("no such folder")
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, f := range []func() (string, error){
		func() (string, error) { return "", missing },
		func() (string, error) { return file, nil },
	} {
		localAppData = f
		if inst, err := Lock("org.example.NoLocal", nil); err == nil {
			inst.Close()
			t.Errorf("Lock used %s", inst.sock)
		} else if errors.Is(err, ErrRunning) {
			t.Errorf("Lock: %v", err)
		}
		if err := Send(t.Context(), "org.example.NoLocal", nil, Message{}); err == nil || errors.Is(err, ErrNotRunning) {
			t.Errorf("Send: %v", err)
		}
	}
}
