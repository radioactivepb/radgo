//go:build linux || windows || darwin

// Command losetest draws moving windows with the graphics card for as long
// as they are open, and writes down who draws them and when that changes. It
// is for trying by hand what the tests only pretend: a driver that is reset
// or turned off, sleep, a locked screen.
//
//	go run ./radui/gfx/gpu/internal/losetest -out lose.txt
//
// The first window draws all the time, the second one only once in 20
// seconds, as an app at rest. The bar at the bottom is green if the card drew
// it and red if the CPU did; while the first one moves and both have a
// checkered blue picture, all is well.
package main

import (
	"flag"
	"io"
	"log"
	"math"
	"os"
	"time"

	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radui/gfx/gpu"
	"git.radon.win/radon/radgo/radui/window"
)

func main() {
	out := flag.String("out", "", "file for the log, besides the terminal")
	length := flag.Duration("time", 0, "end after this time; 0 is when a window is closed")
	flag.Parse()
	log.SetFlags(log.Ltime | log.Lmicroseconds)
	if *out != "" {
		f, err := os.OpenFile(*out, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			log.Fatal(err)
		}
		defer f.Close()
		log.SetOutput(io.MultiWriter(os.Stderr, f))
	}
	if err := run(*length); err != nil {
		log.Fatal(err)
	}
}

// pane is a window and what is known of it.
type pane struct {
	*window.Window
	name   string
	every  time.Duration
	last   time.Time // it was drawn
	card   bool      // drew it then
	known  bool
	err    string
	frames [2]int // since the last line of the log: by the CPU, by the card
}

func run(length time.Duration) error {
	app := window.NewApp()
	defer app.Close()
	card := gpu.New(nil)
	busy, rest := &pane{name: "busy"}, &pane{name: "at rest", every: 20 * time.Second}
	panes := []*pane{busy, rest}
	for _, p := range panes {
		w, err := app.NewWindow(window.Options{Title: "losetest, " + p.name, Width: 480, Height: 320, Renderer: card})
		if err != nil {
			return err
		}
		p.Window = w
	}
	log.Print("start")
	begin, line := time.Now(), time.Now()
	clock := begin.Round(0) // without the monotonic part, which may stop in sleep
	for app.Running() && (length == 0 || time.Since(begin) < length) {
		for e := range app.PollTimeout(5 * time.Millisecond) {
			if _, ok := e.(window.CloseEvent); ok {
				log.Print("closed")
				return nil
			}
		}
		if now := time.Now().Round(0); now.Sub(clock) > time.Second {
			log.Printf("NOTHING ran for %v (sleep, or the app hung)", now.Sub(clock).Round(100*time.Millisecond))
		}
		clock = time.Now().Round(0)
		for _, p := range panes {
			if !p.FramePending() && (p.NeedsFrame() || time.Since(p.last) > p.every) {
				p.draw(time.Since(begin))
			}
		}
		if time.Since(line) > 10*time.Second {
			line = time.Now()
			log.Printf("%s: %d frames by the card, %d by the CPU in 10 s", busy.name, busy.frames[1], busy.frames[0])
			busy.frames = [2]int{}
		}
	}
	log.Print("end")
	return app.Err()
}

func (p *pane) draw(at time.Duration) {
	begin := time.Now()
	var c gfx.Canvas
	byCard := false
	if f := p.BeginFrame(); f != nil {
		c, byCard = f, true
	} else {
		c = p.Framebuffer()
	}
	fw, fh := p.FramebufferSize()
	k := p.Scale()
	w, h := float64(fw), float64(fh)
	c.Clear(gfx.RGB(20, 40, 160))
	for y := 0.0; y < h; y += 40 * k {
		for x := math.Mod(y, 80*k); x < w; x += 80 * k {
			c.FillRect(gfx.Rect{X: x, Y: y, W: 40 * k, H: 40 * k}, gfx.RGB(30, 90, 220))
		}
	}
	if p.every == 0 {
		x := (w - 60*k) * (0.5 + 0.5*math.Sin(at.Seconds()*2))
		c.FillRect(gfx.Rect{X: x, Y: h/2 - 30*k, W: 60 * k, H: 60 * k}, gfx.RGB(255, 230, 0))
	}
	bar := gfx.RGB(220, 40, 40) // the CPU
	if byCard {
		bar = gfx.RGB(40, 200, 60)
	}
	c.FillRect(gfx.Rect{Y: h - 24*k, W: w, H: 24 * k}, bar)
	p.Present()
	i := p.RendererInfo()
	text := ""
	if i.Err != nil {
		text = i.Err.Error()
	}
	if !p.known || byCard != p.card || text != p.err {
		who := "the CPU"
		if byCard {
			who = "the card (" + i.Card + ")"
		}
		if text != "" {
			text = ", because: " + text
		}
		log.Printf("%s: drawn by %s%s", p.name, who, text)
	}
	if took := time.Since(begin); took > 200*time.Millisecond {
		log.Printf("%s: a frame took %v", p.name, took.Round(time.Millisecond))
	}
	if i.Err != nil {
		p.err = i.Err.Error()
	} else {
		p.err = ""
	}
	p.card, p.known, p.last = byCard, true, time.Now()
	if byCard {
		p.frames[1]++
	} else {
		p.frames[0]++
	}
}
