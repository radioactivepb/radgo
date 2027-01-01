//go:build linux && (amd64 || arm64)

package openh264

import (
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The tests of real video are in radlib/video/decode.

// stub builds testdata/stub.c and returns its path.
func stub(t *testing.T, what string) string {
	t.Helper()
	cc, err := exec.LookPath("cc")
	if err != nil {
		t.Skip("no C compiler")
	}
	out := filepath.Join(t.TempDir(), "stub.so")
	if b, err := exec.Command(cc, "-shared", "-fPIC", "-w", "-DWHAT="+what, "-o", out, "testdata/stub.c",
		"-Wl,--no-as-needed", "-lc"). // setrlimit is looked for through it
		CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, b)
	}
	return out
}

func TestNotUsable(t *testing.T) {
	for what, want := range map[string]error{"NONE": ErrMissing, "OLD": ErrOld} {
		d, err := Open(Options{Library: stub(t, what)})
		if d != nil || !errors.Is(err, want) || !errors.Is(err, errors.ErrUnsupported) {
			t.Errorf("%s: %v, %v", what, d, err)
		}
	}
	for _, name := range []string{"libnothing-of-this-name.so", "libc.so.6"} {
		if d, err := Open(Options{Library: name}); d != nil || !errors.Is(err, ErrMissing) {
			t.Errorf("%s: %v, %v", name, d, err)
		}
	}
}

// A library that crashes, hangs or gives nonsense costs the decoder, not the
// app.
func TestRunsWild(t *testing.T) {
	for _, what := range []string{"CRASH", "HANG", "HUGE_PICTURE", "WILD_STRIDE", "WILD_PLANE", "STATE", "GREEDY"} {
		t.Run(what, func(t *testing.T) {
			d, err := Open(Options{Library: stub(t, what)})
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			d.b.Timeout = time.Second
			for range 2 {
				if p, err := d.Push([]byte{0, 0, 0, 1, 0x65}, 7); p != nil || !errors.Is(err, ErrLost) {
					t.Fatalf("%v, %v", p, err)
				}
			}
			if err := d.Reset(); !errors.Is(err, ErrLost) {
				t.Errorf("Reset: %v", err)
			}
			if _, err := d.Drain(); !errors.Is(err, ErrLost) {
				t.Errorf("Drain: %v", err)
			}
		})
	}
}

// Cisco's licence asks for its whole text and for this line.
func TestLicense(t *testing.T) {
	for _, s := range []string{Credit, "BSD License", "AVC/H.264 Patent Portfolio License Conditions", "as well as this last condition"} {
		if !strings.Contains(License, s) {
			t.Errorf("LICENSE.txt has no %q", s)
		}
	}
}
