// Command zzhidpi is a throwaway check for radgo #33: it opens a window
// whose every device pixel is known (stripes one pixel wide in a magenta
// frame), takes a screenshot and compares. Stripes only survive if nothing
// between radgo and the screen scales the picture. Not for committing.
package main

import (
	"context"
	"flag"
	"fmt"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/screenshot"
	"git.radon.win/radon/radgo/radui/window"
)

func init() { runtime.LockOSThread() }

var (
	out   = flag.String("out", "hidpi", "folder for the report and pictures")
	label = flag.String("label", "now", "name of this run, such as 125")
	want  = flag.Float64("scale", 0, "scale the system is set to; 0 doesn't check it")
	shot  = flag.String("shot", "", "screenshot command, FILE is the picture (default by system)")
	watch = flag.Duration("watch", 0, "afterwards stay open this long and check again after each change of scale")
)

func draw(w *window.Window) (fw, fh int, err error) {
	s := w.Framebuffer()
	if s == nil {
		return 0, 0, fmt.Errorf("no framebuffer")
	}
	fw, fh = w.FramebufferSize()
	for y := range fh {
		row := s.Pix[y*s.Stride:]
		for x := range fw {
			b, g, r := byte(255), byte(255), byte(255)
			switch {
			case x == 0 || y == 0 || x == fw-1 || y == fh-1:
				g = 0
			case y < fh/2 && x%2 == 0, y >= fh/2 && y%2 == 0:
				b, g, r = 0, 0, 0
			}
			row[4*x], row[4*x+1], row[4*x+2], row[4*x+3] = b, g, r, 255
		}
	}
	return fw, fh, w.Present()
}

func capture(file string) (image.Image, error) {
	cmd := *shot
	if cmd == "" {
		switch runtime.GOOS {
		case "darwin":
			cmd = "screencapture -x FILE"
		case "linux":
			if os.Getenv("WAYLAND_DISPLAY") != "" {
				cmd = "spectacle -b -n -f -o FILE"
			}
		}
	}
	if cmd == "" {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		sh, err := screenshot.Screen(ctx, nil)
		if err != nil {
			return nil, err
		}
		f, err := os.Create(file)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		return sh.Image, png.Encode(f, sh.Image)
	}
	a := strings.Fields(cmd)
	for i := range a {
		if a[i] == "FILE" {
			a[i] = file
		}
	}
	os.Remove(file)
	if o, err := exec.Command(a[0], a[1:]...).CombinedOutput(); err != nil {
		return nil, fmt.Errorf("%s: %v %s", cmd, err, o)
	}
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return png.Decode(f)
}

// check looks for the picture of a window of fw x fh device pixels.
func check(img image.Image, fw, fh int) (problems []string, info string) {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	lum := make([]int, w*h)
	mag := make([]bool, w*h)
	for y := range h {
		for x := range w {
			r, g, bl, _ := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
			R, G, B := int(r>>8), int(g>>8), int(bl>>8)
			lum[y*w+x] = (R + 2*G + B) / 4
			mag[y*w+x] = R > 170 && B > 170 && G < 110
		}
	}
	const contrast = 180
	// Vertical stripes: the longest run of pixels that differ from the next.
	best, bx, by, rows := 0, 0, 0, 0
	for y := range h {
		for x := 0; x+1 < w; {
			n := 0
			for x+n+1 < w && abs(lum[y*w+x+n]-lum[y*w+x+n+1]) > contrast && !mag[y*w+x+n] && !mag[y*w+x+n+1] {
				n++
			}
			if n+1 > best {
				best, bx, by, rows = n+1, x, y, 0
			}
			if n+1 == best && x == bx {
				rows++
			}
			x += n + 1
		}
	}
	info = fmt.Sprintf("picture %dx%d; longest row of sharp stripes %d of %d at (%d,%d), %d rows of %d", w, h, best, fw-2, bx, by, rows, fh/2-1)
	if best != fw-2 {
		return append(problems, "the stripes across are not one device pixel each: the picture was scaled, cut or covered"), info
	}
	// A few rows may be missing at rounded corners.
	if rows < fh/2-1-40 {
		problems = append(problems, "too few rows of sharp stripes")
	}
	if bx == 0 || !mag[by*w+bx-1] || bx+best >= w || !mag[by*w+bx+best] {
		problems = append(problems, "the frame at the left or right edge is missing")
	}
	// Stripes down, in the middle column. The first of them lies right
	// below the last row of the stripes across.
	x := bx + best/2
	top := by
	for top > 0 && !mag[(top-1)*w+x] {
		top--
	}
	if top == 0 {
		problems = append(problems, "the frame at the top edge is missing")
	}
	end := top
	for end < h && !mag[end*w+x] {
		end++
	}
	if end == h {
		return append(problems, "the frame at the bottom edge is missing"), info
	}
	if end-top != fh-2 {
		problems = append(problems, fmt.Sprintf("%d rows between the frames, want %d", end-top, fh-2))
		return problems, info
	}
	for y := top + fh/2; y+1 < end; y++ {
		if abs(lum[y*w+x]-lum[(y+1)*w+x]) <= contrast {
			return append(problems, fmt.Sprintf("the stripes down are blurred at row %d", y-top+1)), info
		}
	}
	return problems, info
}

func abs(a int) int { return max(a, -a) }

func run() error {
	if err := os.MkdirAll(*out, 0o755); err != nil {
		return err
	}
	rep, err := os.OpenFile(filepath.Join(*out, "report.txt"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer rep.Close()
	say := func(f string, a ...any) {
		l := fmt.Sprintf(f, a...)
		fmt.Println(l)
		fmt.Fprintln(rep, l)
	}
	app := window.NewApp()
	defer app.Close()
	w, err := app.NewWindow(window.Options{Title: "radgo HiDPI check", Width: 600, Height: 400})
	if err != nil {
		return err
	}
	changed := false
	pump := func(d time.Duration) error {
		for end := time.Now().Add(d); time.Now().Before(end); {
			for e := range app.PollTimeout(50 * time.Millisecond) {
				switch e := e.(type) {
				case window.ScaleEvent:
					say("%s: scale event %v", *label, e.Scale)
					changed = true
				}
			}
			if !app.Running() {
				return fmt.Errorf("the window was closed: %v", app.Err())
			}
			if _, _, err := draw(w); err != nil {
				return err
			}
		}
		return nil
	}
	n, bad := 0, 0
	one := func() error {
		n++
		if err := pump(1200 * time.Millisecond); err != nil {
			return err
		}
		lw, lh := w.Size()
		fw, fh := w.FramebufferSize()
		s := w.Scale()
		file, _ := filepath.Abs(filepath.Join(*out, fmt.Sprintf("%s-%d.png", *label, n)))
		// The window has to go on answering while the screen is read.
		type res struct {
			img image.Image
			err error
		}
		c := make(chan res, 1)
		go func() { img, err := capture(file); c <- res{img, err} }()
		var r res
		for done := false; !done; {
			select {
			case r = <-c:
				done = true
			default:
				if err := pump(50 * time.Millisecond); err != nil {
					return err
				}
			}
		}
		var p []string
		info := ""
		if r.err != nil {
			p = []string{"no screenshot: " + r.err.Error()}
		} else {
			p, info = check(r.img, fw, fh)
		}
		if *want != 0 && abs(int(1000*(s-*want))) > 5 {
			p = append(p, fmt.Sprintf("scale is %v, want %v", s, *want))
		}
		if dw, dh := float64(fw)-float64(lw)*s, float64(fh)-float64(lh)*s; dw < -1 || dw > 1 || dh < -1 || dh > 1 {
			p = append(p, "device pixels don't match size times scale")
		}
		verdict := "PASS"
		if len(p) > 0 {
			verdict = "FAIL: " + strings.Join(p, "; ")
			bad++
		}
		say("%s %d: %s [size %dx%d, scale %v, device pixels %dx%d; %s]", *label, n, verdict, lw, lh, s, fw, fh, info)
		return nil
	}
	for i, sz := range [][2]int{{600, 400}, {601, 401}, {733, 517}, {500, 333}} {
		if i > 0 {
			if err := w.SetSize(sz[0], sz[1]); err != nil {
				say("SetSize: %v", err)
			}
		}
		if err := one(); err != nil {
			return err
		}
	}
	changed = false
	for end := time.Now().Add(*watch); time.Now().Before(end); {
		if err := pump(200 * time.Millisecond); err != nil {
			return err
		}
		if changed {
			changed = false
			*want = 0
			if err := pump(2 * time.Second); err != nil {
				return err
			}
			if err := one(); err != nil {
				return err
			}
		}
	}
	say("%s: %d of %d pass (%s/%s)", *label, n-bad, n, runtime.GOOS, runtime.GOARCH)
	return nil
}

func main() {
	flag.Parse()
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "zzhidpi:", err)
		os.Exit(1)
	}
}
