package main

// The screenshot subcommand (radgo #23): sys/screenshot on a real
// desktop. It writes PNGs into ~/Downloads/radtest-0.4/screenshot/ and
// prints their size, bounds and scale for a person to compare with the
// smoke list (smoke-items-23.md).
//
//	qa2sys screenshot monitors
//	qa2sys screenshot screen [-request]
//	qa2sys screenshot area [-request] [--] X,Y,W,H   (-- before a negative X)
//	qa2sys screenshot window [-request] [-id N]
//	qa2sys screenshot pick [-request]
//	qa2sys screenshot color          (Linux and the BSDs: the portal's colour picker)

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/screenshot"
)

// ownWindow opens a small window of one colour and returns its id for
// screenshot.Window, and a function that closes it. Set per system.
var ownWindow func() (id uintptr, closeWin func(), err error)

// pickColor runs the portal's colour picker. Set on Linux and the BSDs.
var pickColor func(ctx context.Context) (r, g, b float64, err error)

func init() { extra["screenshot"] = doScreenshot }

func doScreenshot(args []string) {
	if len(args) == 0 {
		fmt.Println("usage: qa2sys screenshot monitors|screen|area [--] X,Y,W,H|window [-id N]|pick|color [-request]")
		os.Exit(2)
	}
	sub := args[0]
	fs := flag.NewFlagSet("screenshot "+sub, flag.ExitOnError)
	request := fs.Bool("request", false, "macOS: show the Screen Recording prompt first")
	id := fs.Uint64("id", 0, "window: capture this window (HWND, CGWindowID or XID) instead of the helper's own")
	timeout := fs.Duration("timeout", 2*time.Minute, "give up after this long")
	fs.Parse(args[1:])
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()

	fmt.Println("permission:", screenshot.HasPermission())
	if *request {
		fmt.Println("RequestPermission:", screenshot.RequestPermission(), "(the answer may only count after a restart)")
	}

	var shot *screenshot.Shot
	var err error
	switch sub {
	case "monitors":
		ms, err := screenshot.Monitors(ctx)
		if report("monitors", err) {
			return
		}
		for _, m := range ms {
			fmt.Printf("monitor %q bounds %v scale %g primary %v\n", m.Name, m.Bounds, m.Scale, m.Primary)
		}
		result("PASS", "%d monitors", len(ms))
		return
	case "color":
		if pickColor == nil {
			result("NOTRUN", "color: only on Linux and the BSDs")
			return
		}
		r, g, b, err := pickColor(ctx)
		if report("color", err) {
			return
		}
		result("PASS", "color %.3f %.3f %.3f", r, g, b)
		return
	case "screen":
		shot, err = screenshot.Screen(ctx, nil)
	case "area":
		r, perr := parseRect(fs.Arg(0))
		if perr != nil {
			fmt.Println("area wants X,Y,W,H:", perr)
			os.Exit(2)
		}
		shot, err = screenshot.Area(ctx, r, nil)
	case "window":
		w := uintptr(*id)
		if w == 0 {
			if ownWindow == nil {
				result("NOTRUN", "window: give -id N on this system")
				return
			}
			var closeWin func()
			w, closeWin, err = ownWindow()
			if err != nil {
				result("FAIL", "window: opening the helper's window: %v", err)
				return
			}
			defer closeWin()
			fmt.Printf("helper window %#x (filled with sRGB 153,102,51)\n", w)
		}
		shot, err = screenshot.Window(ctx, w, nil)
	case "pick":
		shot, err = screenshot.Pick(ctx, nil)
	default:
		fmt.Println("unknown screenshot command", sub)
		os.Exit(2)
	}
	if report(sub, err) {
		return
	}
	path, err := savePNG(sub, shot.Image)
	if err != nil {
		result("FAIL", "%s: saving: %v", sub, err)
		return
	}
	fmt.Printf("image %dx%d, bounds %v, scale %g\n", shot.Image.Rect.Dx(), shot.Image.Rect.Dy(), shot.Bounds, shot.Scale)
	if shot.File != "" {
		fmt.Println("the portal's file (left in place):", shot.File)
	}
	result("PASS", "%s: wrote %s", sub, path)
}

// report prints an error the smoke list asks about and returns true if
// there was one.
func report(what string, err error) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, screenshot.ErrPermission):
		result("FAIL", "%s: permission denied (%v); on a Mac run again with -request", what, err)
	case errors.Is(err, screenshot.ErrCancelled):
		result("PASS", "%s: cancelled", what)
	case errors.Is(err, screenshot.ErrUnsupported):
		result("NOTRUN", "%s: unsupported here (%v)", what, err)
	default:
		result("FAIL", "%s: %v", what, err)
	}
	return true
}

func parseRect(s string) (image.Rectangle, error) {
	f := strings.Split(s, ",")
	if len(f) != 4 {
		return image.Rectangle{}, fmt.Errorf("%q has %d numbers", s, len(f))
	}
	var n [4]int
	for i, v := range f {
		var err error
		if n[i], err = strconv.Atoi(strings.TrimSpace(v)); err != nil {
			return image.Rectangle{}, err
		}
	}
	return image.Rect(n[0], n[1], n[0]+n[2], n[1]+n[3]), nil
}

func savePNG(name string, img image.Image) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(home, "Downloads", "radtest-0.4", "screenshot")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	path := filepath.Join(dir, fmt.Sprintf("%s-%s.png", name, time.Now().Format("150405")))
	f, err := os.Create(path)
	if err != nil {
		return "", err
	}
	if err := png.Encode(f, img); err != nil {
		f.Close()
		return "", err
	}
	return path, f.Close()
}
