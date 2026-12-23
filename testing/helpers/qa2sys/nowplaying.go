package main

// The nowplaying subcommand (radgo #22): a fake two-track player that
// shows itself in the system's media controls and prints one line per
// command it gets, for the smoke items in smoke-items-22.md.

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"sync"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/nowplaying"
)

func init() { extra["nowplaying"] = doNowPlaying }

// npTrack is one track of the fake queue.
type npTrack struct {
	title string
	art   []byte
}

// npPlayer is the fake player's state.
type npPlayer struct {
	ready   chan struct{} // closed once s is set
	mu      sync.Mutex
	s       *nowplaying.Session
	tracks  []npTrack
	cur     int
	playing bool
	pos     time.Duration
	shuffle bool
	loop    nowplaying.Loop
}

const npLength = 200 * time.Second // 3:20

// doNowPlaying runs the fake player until Ctrl+C or -wait.
//
//	qa2sys nowplaying [-art FILE] [-window] [-no-runloop] [-wait D]
//
// On Windows the media controls say "Unknown app" unless qa2sys is
// installed ("qa2sys install", removed by "qa2sys uninstall"). With
// -window the window gets no ID, so the name stays unknown.
func doNowPlaying(args []string) {
	fs := flag.NewFlagSet("nowplaying", flag.ExitOnError)
	artFile := fs.String("art", "", "cover for Track One (PNG or JPEG); default a red square")
	window := fs.Bool("window", false, "Windows: open a small window of its own and pass it as Options.Window")
	noRunLoop := fs.Bool("no-runloop", false, "macOS: do not run the AppKit run loop (commands should not arrive)")
	wait := fs.Duration("wait", 0, "stop after this long (0: Ctrl+C)")
	fs.Parse(args)

	art1 := square(color.RGBA{200, 30, 30, 255})
	if *artFile != "" {
		b, err := os.ReadFile(*artFile)
		if err != nil {
			fmt.Println("-art:", err)
			os.Exit(2)
		}
		art1 = b
	}
	p := &npPlayer{ready: make(chan struct{}), tracks: []npTrack{
		{"Track One", art1},
		{"Track Two", square(color.RGBA{30, 60, 200, 255})},
	}}
	ctx, why := untilStopped(*wait)
	var hwnd uintptr
	if *window {
		hwnd = openTestWindow()
		fmt.Printf("window: %#x\n", hwnd)
	}
	// A command can come before New returns: wait for the session.
	say := func(format string, args ...any) { <-p.ready; stamp(format, args...) }
	s, err := nowplaying.New(ctx, &nowplaying.Options{
		Name:     "qa2sys",
		Identity: "qa2sys",
		// Windows names the program by the shortcut with this ID, which
		// "qa2sys install" writes (radgo #115).
		DesktopEntry: appID,
		Window:       hwnd,
		OnPlay:       func() { say("play"); p.setPlaying(true) },
		OnPause:      func() { say("pause"); p.setPlaying(false) },
		OnStop:       func() { say("stop"); p.stop() },
		OnNext:       func() { say("next"); p.skip(1) },
		OnPrevious: func() {
			say("previous")
			p.skip(-1)
		},
		OnSeek:        func(d time.Duration) { say("seek %v", d); p.seek(d) },
		OnSetPosition: func(d time.Duration) { say("position %v", d.Round(time.Second)); p.setPos(d) },
		OnShuffle:     func(on bool) { say("shuffle %v", on) },
		OnLoop:        func(l nowplaying.Loop) { say("loop %v", l) },
		OnRaise:       func() { say("raise") },
	})
	if err != nil {
		fmt.Println("New:", err)
		if errors.Is(err, nowplaying.ErrUnavailable) {
			result("NOTRUN", "%v", err)
		} else {
			result("FAIL", "New: %v", err)
		}
		os.Exit(1)
	}
	p.s = s
	close(p.ready)
	p.show()
	p.setPlaying(true)
	fmt.Println("playing \"Track One\" by \"Radon Test\"; press the media keys, Ctrl+C to stop")

	go p.clock(ctx)
	finish := func() {
		<-ctx.Done()
		err := s.Close()
		fmt.Println("closed:", err)
		result("PASS", "%s", why())
		os.Exit(0)
	}
	if *noRunLoop || !runMainLoop(finish) {
		finish()
	}
}

// clock moves the position on while playing and goes to the next track
// at the end.
func (p *npPlayer) clock(ctx context.Context) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		p.mu.Lock()
		if !p.playing {
			p.mu.Unlock()
			continue
		}
		p.pos += time.Second
		end := p.pos >= npLength
		pos := p.pos
		p.mu.Unlock()
		if end {
			p.skip(1)
			continue
		}
		if pos%(5*time.Second) == 0 {
			p.s.SetPosition(pos)
		}
	}
}

// show reports the current track, status and position.
func (p *npPlayer) show() {
	p.mu.Lock()
	t, playing, pos, cur := p.tracks[p.cur], p.playing, p.pos, p.cur
	p.mu.Unlock()
	p.s.SetMetadata(nowplaying.Metadata{
		Title: t.title, Artists: []string{"Radon Test"}, Album: "radgo smoke test",
		Length: npLength, TrackNumber: cur + 1, Art: t.art,
	})
	p.s.SetCanGoPrevious(cur > 0)
	p.s.SetCanGoNext(cur < len(p.tracks)-1)
	p.s.SetPosition(pos)
	st := nowplaying.Paused
	if playing {
		st = nowplaying.Playing
	}
	p.s.SetStatus(st)
}

func (p *npPlayer) setPlaying(on bool) {
	p.mu.Lock()
	p.playing = on
	pos := p.pos
	p.mu.Unlock()
	p.s.SetPosition(pos)
	if on {
		p.s.SetStatus(nowplaying.Playing)
	} else {
		p.s.SetStatus(nowplaying.Paused)
	}
}

func (p *npPlayer) stop() {
	p.mu.Lock()
	p.playing, p.pos = false, 0
	p.mu.Unlock()
	p.s.Seeked(0)
	p.s.SetStatus(nowplaying.Stopped)
}

func (p *npPlayer) skip(n int) {
	p.mu.Lock()
	next := p.cur + n
	if next < 0 || next >= len(p.tracks) {
		p.playing = false
		p.mu.Unlock()
		p.s.SetStatus(nowplaying.Stopped)
		return
	}
	p.cur, p.pos = next, 0
	p.mu.Unlock()
	p.show()
}

func (p *npPlayer) seek(d time.Duration) {
	p.mu.Lock()
	p.pos = min(max(p.pos+d, 0), npLength)
	pos := p.pos
	p.mu.Unlock()
	p.s.Seeked(pos)
}

func (p *npPlayer) setPos(d time.Duration) {
	p.mu.Lock()
	p.pos = d
	p.mu.Unlock()
	p.s.Seeked(d)
}

// square returns a 256-pixel PNG of one color, as a cover.
func square(c color.RGBA) []byte {
	img := image.NewRGBA(image.Rect(0, 0, 256, 256))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = c.R, c.G, c.B, c.A
	}
	var b bytes.Buffer
	png.Encode(&b, img)
	return b.Bytes()
}
