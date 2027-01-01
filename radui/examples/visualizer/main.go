// Command visualizer shows moving pictures for music:
//
//	go run ./radui/examples/visualizer song.flac
//
// Without a file it shows them for a made-up tune. Space stops and goes on, the
// arrow keys change the visual and the place in the song, and a file dropped
// on the window plays.
//
// With -glsl it shows a program of your own, in the language that package
// gfx/effect describes. It can read spectrum and wave (each a sampler2D), bass
// (a float), and its own last picture as canvas:
//
//	go run ./radui/examples/visualizer -glsl mine.glsl song.flac
package main

import (
	"context"
	"flag"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/media/player"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/gfx/effect"
	"git.radon.win/radon/radgo/radui/gfx/gpu"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/effectview"
	"git.radon.win/radon/radgo/radui/window"
)

func main() {
	glsl := flag.String("glsl", "", "show the program in this `file`")
	flag.Parse()
	show := visuals
	if *glsl != "" {
		source, err := os.ReadFile(*glsl)
		if err != nil {
			log.Fatal(err)
		}
		mine := visual{filepath.Base(*glsl), []effect.Layer{{Name: "canvas", Float: true, Source: string(source)}}}
		if _, err := effect.New(mine.layers...); err != nil {
			log.Fatal(err) // it tells the line
		}
		show = append([]visual{mine}, show...)
	}

	var a *app
	err := widget.RunApp(context.Background(), &widget.AppOptions{
		// Without a graphics card, the processor draws.
		Window: window.Options{Title: "Visualizer", Width: 960, Height: 600, Renderer: gpu.New(nil)},
	}, func(r *widget.Root) widget.Widget {
		a = newApp(r, show)
		if flag.NArg() > 0 {
			r.Post(func() { a.open(flag.Arg(0)) })
		}
		return a
	})
	if a != nil {
		a.close()
	}
	if err != nil {
		log.Fatal(err)
	}
}

// app is the window's content. It takes the keys and files.
type app struct {
	*widget.Flex
	root    *widget.Root
	view    *effectview.View
	visuals []visual
	choice  *widget.SegmentedControl
	play    *widget.Button

	song  *player.Player
	ear   *ear
	look  *look
	start time.Time
}

func newApp(r *widget.Root, show []visual) *app {
	a := &app{root: r, view: effectview.New(nil), visuals: show, look: newLook()}
	a.view.Label = "Visualizer"
	a.view.Grow = 1
	a.view.OnFrame = a.frame
	// Whoever starts a visualizer wants to see it move.
	a.view.ReducedMotion = effectview.Move
	var names []string
	for _, v := range show {
		names = append(names, v.name)
	}
	a.choice = widget.NewSegmentedControl(a.choose, names...)
	a.play = widget.NewButton("Pause", a.toggle)
	a.Flex = widget.Column(
		a.view,
		widget.Row(widget.NewButton("Open…", a.ask), a.play, a.choice).WithGap(8).WithPadding(widget.Pad(8)),
	)
	r.OnKey = a.key
	a.choose(0)
	return a
}

// choose shows a visual.
func (a *app) choose(i int) {
	e, err := effect.New(a.visuals[i].layers...)
	if err != nil {
		log.Print(err)
		return
	}
	a.view.SetEffect(e)
	a.choice.Select(i)
}

// frame gives the effect what is heard now.
func (a *app) frame(now time.Time) {
	if a.start.IsZero() {
		a.start = now
	}
	if a.song != nil {
		heard := int64(-1)
		if a.song.State() == player.Playing {
			heard = a.song.SoundFrame()
		}
		a.ear.listen(a.look, heard)
	} else {
		pretend(a.look, now.Sub(a.start).Seconds())
	}
	a.look.fall(now)
	// The error says that a visual doesn't use one of them, which is fine.
	e := a.view.Effect()
	_ = e.SetData("spectrum", a.look.spectrum)
	_ = e.SetData("wave", a.look.wave)
	_ = e.Set("bass", a.look.bass)
}

func (a *app) open(name string) {
	ear := &ear{}
	p, err := player.OpenFile(name, &player.Options{Name: "Visualizer", Video: player.Off, Filter: ear.filter})
	if err != nil {
		a.root.ShowToast(widget.Toast{Text: filepath.Base(name) + ": " + err.Error()})
		return
	}
	a.close()
	a.song, a.ear = p, ear
	p.Watch(func() { a.root.Post(a.ended) })
	a.pause(false)
}

// ended shows that the song is over. Play begins it again.
func (a *app) ended() {
	if a.song != nil && a.song.State() >= player.Ended && !a.view.Paused() {
		a.pause(true)
	}
}

func (a *app) close() {
	if a.song != nil {
		a.song.Close()
		a.song = nil
	}
}

func (a *app) toggle() { a.pause(!a.view.Paused()) }

func (a *app) pause(on bool) {
	a.view.SetPaused(on)
	label := "Pause"
	if on {
		label = "Play"
	}
	a.play.SetText(label)
	switch {
	case a.song == nil:
	case on:
		a.song.Pause()
	default:
		a.song.Play()
	}
}

func (a *app) ask() {
	a.root.ShowFileDialog(window.FileDialog{Mode: window.OpenFile, Filters: []window.FileFilter{{Name: "Sound", Patterns: []string{
		"*.flac", "*.mp3", "*.m4a", "*.ogg", "*.opus", "*.wav", "*.aiff", "*.caf", "*.mka", "*.mkv", "*.mp4", "*.webm",
	}}}}, func(e window.FileDialogEvent) {
		if e.Err == nil && len(e.Paths) > 0 {
			a.open(e.Paths[0])
		}
	})
}

// key gets the keys that no button has used.
func (a *app) key(k *widget.KeyEvent) bool {
	if !k.Pressed || k.Mods != 0 {
		return false
	}
	switch i, n := a.choice.Selected(), len(a.visuals); k.Key {
	case window.KeySpace:
		a.toggle()
	case window.KeyUp:
		a.choose((i + n - 1) % n)
	case window.KeyDown:
		a.choose((i + 1) % n)
	case window.KeyLeft:
		a.skip(-5 * time.Second)
	case window.KeyRight:
		a.skip(5 * time.Second)
	default:
		return false
	}
	return true
}

func (a *app) skip(d time.Duration) {
	if a.song != nil {
		_ = a.song.Seek(max(0, a.song.Position()+d)) // or it goes on here
	}
}

// AcceptDrop implements widget.DropTarget.
func (a *app) AcceptDrop(mimes []string, _ gfx.Point) string {
	for _, m := range mimes {
		if m == "text/uri-list" {
			return m
		}
	}
	return ""
}

// Drop implements widget.DropTarget.
func (a *app) Drop(_ string, data []byte, _ gfx.Point) {
	for line := range strings.Lines(string(data)) {
		u, err := url.Parse(strings.TrimSpace(line))
		if err != nil || u.Scheme != "file" {
			continue
		}
		name := u.Path
		if runtime.GOOS == "windows" {
			name = filepath.FromSlash(strings.TrimPrefix(name, "/"))
		}
		a.open(name)
		return
	}
}
