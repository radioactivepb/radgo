// Command demo is the radui-go API sketch made real: a window, an event
// loop and a CPU-drawn frame. Move the pointer, click, scroll and type.
// F2 resizes the window to 800x600 (F3 to 640x480); the monitors are
// printed at start and whenever they change, and the window shows a
// drawn icon (where the desktop lets an app set one).
//
//	go run ./examples/demo
package main

import (
	"flag"
	"fmt"
	"image"
	"log"
	"math"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

func main() {
	maxFrames := flag.Int("frames", 0, "exit after this many frames (0 = until closed)")
	flag.Parse()

	app := window.NewApp()
	defer app.Close()
	w, err := app.NewWindow(window.Options{Title: "demo", Width: 800, Height: 600, AppID: "radui-demo"})
	if err != nil {
		log.Fatal(err)
	}
	printMonitors(app, w)
	if err := w.SetIcon(demoIcon(16), demoIcon(32), demoIcon(64), demoIcon(256)); err != nil {
		fmt.Println("icon:", err) // ErrIconUnsupported on some Wayland compositors
	}
	var (
		mx, my  float64
		down    bool
		scrollY float64
		typed   string
		frames  int
	)
	for app.Running() {
		for ev := range app.Poll() {
			switch e := ev.(type) {
			case window.KeyEvent:
				if e.Pressed && e.Key == window.KeyEscape {
					w.Close()
				}
				if e.Pressed && (e.Key == window.KeyF2 || e.Key == window.KeyF3) {
					wd, ht := 800, 600
					if e.Key == window.KeyF3 {
						wd, ht = 640, 480
					}
					if err := w.SetSize(wd, ht); err != nil {
						fmt.Println("resize:", err)
					}
				}
				if e.Pressed && e.Key == window.KeyBackspace && len(typed) > 0 {
					typed = typed[:len(typed)-1]
				}
			case window.TextEvent:
				typed += e.Text
				fmt.Printf("typed %q\n", typed)
			case window.PointerEvent:
				mx, my = e.X, e.Y
			case window.ButtonEvent:
				down = e.Pressed && e.Button == window.ButtonLeft
			case window.ScrollEvent:
				scrollY += e.DY * 20
			case window.ResizeEvent:
				fmt.Printf("resize %dx%d (%dx%d px)\n", e.Width, e.Height, e.FramebufferWidth, e.FramebufferHeight)
			case window.ScaleEvent:
				fmt.Printf("scale %.2f\n", e.Scale)
			case window.MonitorEvent:
				printMonitors(app, w)
			case window.CloseEvent:
				w.Close()
			}
		}
		if w.Closed() {
			break
		}
		fb := w.Framebuffer() // *gfx.Surface in device pixels
		s := w.Scale()
		fb.SetTransform(gfx.Scale(s, s)) // draw in logical units
		fb.Clear(gfx.RGB(30, 30, 30))
		fb.FillRect(gfx.Rect{X: 10, Y: 10, W: 200, H: 40}, gfx.RGB(80, 160, 255))

		ww, wh := w.Size()
		t := float64(frames) / 60
		var p gfx.Path
		p.Circle(float64(ww)/2+math.Cos(t)*150, float64(wh)/2+math.Sin(t)*100-scrollY, 40)
		fb.Fill(&p, gfx.RGBA(240, 180, 60, 220))

		c := gfx.RGB(230, 230, 230)
		if down {
			c = gfx.RGB(255, 90, 90)
		}
		p.Reset()
		fb.Stroke(p.Circle(mx, my, 12), gfx.StrokeStyle{Width: 2}, c)
		w.Present()

		frames++
		if *maxFrames > 0 && frames >= *maxFrames {
			w.Close()
		}
	}
	if err := app.Err(); err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%d frames\n", frames)
}

// printMonitors prints the monitor list and the window's monitor.
func printMonitors(app *window.App, w *window.Window) {
	ms, err := app.Monitors()
	if err != nil {
		fmt.Println("monitors:", err)
		return
	}
	for _, m := range ms {
		fmt.Printf("monitor %q at %.0f,%.0f %.0fx%.0f (work area %.0fx%.0f) scale %.2f %.0f Hz primary %v\n",
			m.Name, m.Bounds.X, m.Bounds.Y, m.Bounds.W, m.Bounds.H, m.WorkArea.W, m.WorkArea.H, m.Scale, m.RefreshHz, m.Primary)
	}
	if m, ok := w.Monitor(); ok {
		fmt.Printf("window is on %q\n", m.Name)
	}
}

// demoIcon draws the demo's icon, an orange disc on blue, size pixels
// square.
func demoIcon(size int) image.Image {
	s := gfx.NewSurface(size, size)
	f := float64(size)
	var p gfx.Path
	p.RoundRect(gfx.Rect{W: f, H: f}, f/5)
	s.Fill(&p, gfx.RGB(80, 160, 255))
	p.Reset()
	s.Fill(p.Circle(f/2, f/2, f/3), gfx.RGB(240, 180, 60))
	return s // a gfx.Surface is an image.Image
}
