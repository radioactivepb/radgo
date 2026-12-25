//go:build windows

package assoc

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

func TestOpenWindowsArgs(t *testing.T) {
	if err := Open(context.Background(), ""); err == nil {
		t.Error("empty target accepted")
	}
	if err := Open(context.Background(), "a\x00b"); err == nil {
		t.Error("NUL in target accepted")
	}
	if err := Open(context.Background(), `C:\none\a" b`); err == nil {
		t.Error("quote in path accepted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := Open(ctx, "https://example.com"); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled context: %v", err)
	}
}

// A file without an extension does not start the program beside it.
func TestOpenWindowsSibling(t *testing.T) {
	dir := t.TempDir()
	file, ran := filepath.Join(dir, "report"), filepath.Join(dir, "ran")
	if err := os.WriteFile(file, []byte("text"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{file, file + " "} {
		if err := os.WriteFile(target+".cmd", []byte("@echo x>\"%~dp0ran\"\r\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := Open(context.Background(), target); err == nil {
			t.Errorf("Open(%q) accepted", target)
			time.Sleep(3 * time.Second) // the shell does not wait for it
		}
		if _, err := os.Stat(ran); err == nil {
			t.Fatalf("Open(%q) ran the program beside it", target)
		}
	}
}

// UnregisterContext removes an extension's keys when RegisterContext's values
// were all they held, and keeps them when something else is there (radgo
// #112). The extensions are this test's own.
func TestWindowsUnregisterExtensionKeys(t *testing.T) {
	const hkcu = win32.HKEY_CURRENT_USER
	pid := os.Getpid()
	app := App{ID: fmt.Sprintf("radlibtest%d", pid), Name: "test", Exec: []string{`C:\none\a.exe`}}
	ours, value, subkey := fmt.Sprintf(".radlibt%da", pid), fmt.Sprintf(".radlibt%db", pid), fmt.Sprintf(".radlibt%dc", pid)
	t.Cleanup(func() {
		UnregisterContext(context.Background(), app)
		for _, e := range []string{ours, value, subkey} {
			win32.RegDeleteTree(hkcu, winClasses+e)
		}
		// The manifests' parents, only when empty: other apps use them.
		win32.RegDeleteKeyNoLink(hkcu, `Software\radlib\assoc`, nil)
		win32.RegDeleteKeyNoLink(hkcu, `Software\radlib`, nil)
	})
	// A key is there when a tree delete finds it.
	exists := func(key string) bool { return !winNotFound(win32.RegDeleteTree(hkcu, key)) }

	err := RegisterContext(context.Background(), app, Types{Files: []FileType{{MIME: "application/x-radlib-test", Patterns: []string{"*" + ours, "*" + value, "*" + subkey}}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := win32.RegSetString(hkcu, winClasses+value, "PerceivedType", "text"); err != nil {
		t.Fatal(err)
	}
	if err := win32.RegSetString(hkcu, winClasses+subkey+`\OpenWithProgids`, "Other.App", ""); err != nil {
		t.Fatal(err)
	}
	if err := UnregisterContext(context.Background(), app); err != nil {
		t.Fatal(err)
	}
	if exists(winClasses + ours) {
		t.Errorf("%s left", ours)
	}
	if v, err := win32.RegString(hkcu, winClasses+value, "PerceivedType"); err != nil || v != "text" {
		t.Errorf("another program's value = %q, %v", v, err)
	}
	if exists(winClasses + value + `\OpenWithProgids`) {
		t.Errorf("%s: empty OpenWithProgids left", value)
	}
	if _, err := win32.RegString(hkcu, winClasses+subkey+`\OpenWithProgids`, "Other.App"); err != nil {
		t.Errorf("another program's OpenWithProgids entry: %v", err)
	}
}
