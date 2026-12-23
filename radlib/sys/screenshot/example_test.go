package screenshot_test

import (
	"context"
	"errors"
	"fmt"
	"image/png"
	"log"
	"os"

	"git.radon.win/radon/radgo/radlib/sys/screenshot"
)

// Capture the whole desktop and save it as a PNG.
func ExampleScreen() {
	shot, err := screenshot.Screen(context.Background(), nil)
	if errors.Is(err, screenshot.ErrPermission) {
		// macOS: the user has not allowed screen recording yet.
		screenshot.RequestPermission()
		return
	}
	if err != nil {
		log.Fatal(err)
	}
	f, err := os.Create("screen.png")
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, shot.Image); err != nil {
		log.Fatal(err)
	}
}

// Capture each monitor on its own: Area with the monitor's bounds.
func ExampleMonitors() {
	ctx := context.Background()
	ms, err := screenshot.Monitors(ctx)
	if err != nil {
		log.Fatal(err) // ErrUnsupported on Wayland: use Screen or Pick
	}
	for _, m := range ms {
		shot, err := screenshot.Area(ctx, m.Bounds, nil)
		if err != nil {
			log.Fatal(err)
		}
		fmt.Println(m.Name, shot.Image.Bounds().Size(), m.Scale)
	}
}

// Let the user choose what to capture.
func ExamplePick() {
	shot, err := screenshot.Pick(context.Background(), &screenshot.Options{
		Parent: "", // radui: window.PortalHandle()
	})
	switch {
	case errors.Is(err, screenshot.ErrCancelled):
		return
	case errors.Is(err, screenshot.ErrUnsupported):
		// Windows, or X11 without a portal: draw your own area picker
		// over a Screen capture.
		return
	case err != nil:
		log.Fatal(err)
	}
	if shot.File != "" {
		// The desktop wrote this file; remove it if you do not want it.
		os.Remove(shot.File)
	}
}
