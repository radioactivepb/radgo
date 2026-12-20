//go:build unix && !darwin

package assoc

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// A cancelled context is refused before anything is written.
func TestRegisterContextDone(t *testing.T) {
	home := sandbox(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	app := App{ID: "org.example.App", Name: "Example"}
	if err := RegisterContext(ctx, app, types); !errors.Is(err, context.Canceled) {
		t.Errorf("RegisterContext: %v, want context.Canceled", err)
	}
	if _, err := os.Stat(filepath.Join(home, ".local/share/applications/org.example.App.desktop")); err == nil {
		t.Error("desktop file written under a cancelled context")
	}
	if err := UnregisterContext(ctx, app); !errors.Is(err, context.Canceled) {
		t.Errorf("UnregisterContext: %v, want context.Canceled", err)
	}
}

// ctx bounds the cache refresh: a refresh tool that hangs is stopped at
// the deadline, the error wraps it, and the files stay written.
func TestRegisterContextRefresh(t *testing.T) {
	home := sandbox(t)
	bin := t.TempDir()
	for _, name := range []string{"update-desktop-database", "update-mime-database"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(fmt.Sprintf("#!/bin/sh\nexec sleep %d\n", int(testutil.Scale(30*time.Second).Seconds()))), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	app := App{ID: "org.example.App", Name: "Example"}
	start := time.Now()
	err := RegisterContext(ctx, app, types)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("RegisterContext: %v, want context.DeadlineExceeded", err)
	}
	if d := time.Since(start); d > testutil.ScaleMax(10*time.Second, 15*time.Second) { // below the 20 s refresh timeout
		t.Errorf("took %v", d)
	}
	if _, err := os.Stat(filepath.Join(home, ".local/share/applications/org.example.App.desktop")); err != nil {
		t.Errorf("desktop file: %v", err)
	}
	if got, _ := Default("x-scheme-handler/example"); got != "org.example.App.desktop" {
		t.Errorf("Default = %q", got)
	}
}
