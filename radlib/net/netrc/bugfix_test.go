package netrc

import (
	"math"
	"os"
	"path/filepath"
	"testing"
)

// MaxSize = MaxInt64 means "huge".
func TestMaxSizeHuge(t *testing.T) {
	p := filepath.Join(t.TempDir(), "n")
	if err := os.WriteFile(p, []byte("machine h login a password b\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	e, ok, err := Lookup("h", &Options{Path: p, MaxSize: math.MaxInt64})
	if err != nil || !ok || e.Login != "a" {
		t.Errorf("e=%+v ok=%v err=%v", e, ok, err)
	}
}
