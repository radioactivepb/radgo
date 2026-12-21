//go:build darwin && !ios

package screenshot

import (
	"context"
	"errors"
	"image"
	"os"
	"path/filepath"
	"testing"
)

// fakeScreencapture points screencapturePath at a script that copies
// src (if not empty) to its last argument and records its arguments.
func fakeScreencapture(t *testing.T, src string) (argsFile string) {
	t.Helper()
	dir := t.TempDir()
	argsFile = filepath.Join(dir, "args")
	script := "#!/bin/sh\necho \"$@\" > '" + argsFile + "'\nfor a; do out=$a; done\n"
	if src != "" {
		script += "cp '" + src + "' \"$out\"\n"
	}
	p := filepath.Join(dir, "screencapture")
	if err := os.WriteFile(p, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	old := screencapturePath
	screencapturePath = p
	t.Cleanup(func() { screencapturePath = old })
	return argsFile
}

func TestScreencapturePick(t *testing.T) {
	png := filepath.Join(t.TempDir(), "in.png")
	if err := os.WriteFile(png, pngBytes(t, image.NewGray(image.Rect(0, 0, 7, 5))), 0o600); err != nil {
		t.Fatal(err)
	}
	args := fakeScreencapture(t, png)
	shot, err := Pick(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if shot.Image.Rect != image.Rect(0, 0, 7, 5) || shot.File != "" {
		t.Errorf("shot = %v %q", shot.Image.Rect, shot.File)
	}
	if b, _ := os.ReadFile(args); len(b) < 12 || string(b[:12]) != "-x -t png -i" {
		t.Errorf("args = %q", b)
	}
	if _, err := Pick(context.Background(), &Options{MaxPixels: 34}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("MaxPixels: %v", err)
	}

	fakeScreencapture(t, "") // writes nothing: the user pressed Esc
	if _, err := Pick(context.Background(), nil); !errors.Is(err, ErrCancelled) {
		t.Errorf("cancel: %v", err)
	}
}

// TestDarwinLive runs the real capture paths. With
// RADLIB_SCREENSHOT_LIVE=1 only: the first capture may show macOS's
// permission prompt. Without the permission ErrPermission is accepted.
func TestDarwinLive(t *testing.T) {
	if os.Getenv("RADLIB_SCREENSHOT_LIVE") == "" {
		t.Skip("set RADLIB_SCREENSHOT_LIVE=1 on a Mac with a desktop")
	}
	ctx := context.Background()
	ms, err := Monitors(ctx)
	if err != nil || len(ms) == 0 {
		t.Fatalf("Monitors = %v, %v", ms, err)
	}
	t.Logf("monitors: %+v, permission %v", ms, HasPermission())
	shot, err := Screen(ctx, nil)
	switch {
	case errors.Is(err, ErrPermission):
		t.Log("Screen: no permission")
	case err != nil:
		t.Fatal(err)
	default:
		t.Logf("Screen: %v at scale %v, image %v", shot.Bounds, shot.Scale, shot.Image.Rect)
		if shot.Image.Rect.Empty() || shot.Scale < 1 {
			t.Errorf("Screen = %v %v", shot.Image.Rect, shot.Scale)
		}
	}
	// The screencapture fallback, on a corner of the main monitor.
	forceScreencapture = true
	defer func() { forceScreencapture = false }()
	r := image.Rect(0, 0, 50, 40).Add(ms[0].Bounds.Min)
	shot, err = Area(ctx, r, nil)
	switch {
	case errors.Is(err, ErrPermission):
		t.Log("Area (screencapture): no permission")
	case err != nil:
		t.Fatal(err)
	default:
		if shot.Bounds != r || shot.Image.Rect.Dx() < 50 {
			t.Errorf("Area (screencapture) = %v, image %v", shot.Bounds, shot.Image.Rect)
		}
	}
	if _, err := Window(ctx, 0xfffffff0, nil); !errors.Is(err, ErrNoWindow) {
		t.Errorf("Window of nothing: %v", err)
	}
}
