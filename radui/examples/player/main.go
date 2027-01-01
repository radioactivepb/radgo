// Command player plays a video or sound file:
//
//	go run ./radui/examples/player film.mkv
//
// The name can also be a web address, of a file or of an HTTP Live Streaming
// playlist. Without a name it asks for a file. A file dropped on the window
// plays too. Subtitle files that lie beside the video are added to its tracks,
// and the menu can open another.
package main

import (
	"context"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/player"
	"git.radon.win/radon/radgo/radlib/media/player/remote"
	"git.radon.win/radon/radgo/radlib/media/subtitle"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/gfx/gpu"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/playerview"
	"git.radon.win/radon/radgo/radui/window"
)

func main() {
	var a *app
	err := widget.RunApp(context.Background(), &widget.AppOptions{
		// The graphics card turns the pictures into colours and scales them,
		// which would take the processor a good part of its time.
		Window: window.Options{Title: "Player", Width: 960, Height: 540, Renderer: gpu.New(nil)},
	}, func(r *widget.Root) widget.Widget {
		a = newApp(r)
		r.Post(a.Focus) // the keys work at once
		if len(os.Args) > 1 {
			a.open(os.Args[1])
		} else {
			r.Post(a.ask)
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

// app is the window's content: the PlayerView, which also takes files.
type app struct {
	*playerview.PlayerView
	root *widget.Root
}

func newApp(r *widget.Root) *app {
	a := &app{PlayerView: playerview.New(nil), root: r}
	a.MoreItems = func() []*widget.MenuItem {
		return []*widget.MenuItem{
			{Label: "Open file…", Action: a.ask},
			{Label: "Open subtitles…", Action: a.askSubtitles},
		}
	}
	return a
}

func (a *app) close() {
	if p := a.Player(); p != nil {
		a.SetPlayer(nil)
		p.Close()
	}
}

func (a *app) open(name string) {
	o := &player.Options{Name: "Player"}
	if strings.HasPrefix(name, "http://") || strings.HasPrefix(name, "https://") {
		go func() { // the server can take its time
			p, err := remote.Open(context.Background(), name, &remote.Options{Player: o})
			a.root.Post(func() {
				if err != nil {
					a.failed(name, err)
					return
				}
				a.play(p)
			})
		}()
		return
	}
	a.Focus() // after the file dialog too
	p, err := player.OpenFile(name, o)
	if err != nil {
		a.failed(name, err)
		return
	}
	dir, base := filepath.Split(name)
	if dir == "" {
		dir = "."
	}
	files := os.DirFS(dir)
	beside, _ := subtitle.Find(files, base)
	for _, b := range beside {
		loaded, err := b.Load(files, nil)
		if err != nil {
			log.Print(b.Path, ": ", err)
		}
		for _, l := range loaded {
			if l.Label == "" && l.Language == "" {
				l.Label = b.Path
			}
			p.AddLoaded(l)
		}
	}
	a.play(p)
}

func (a *app) play(p *player.Player) {
	a.close()
	a.SetPlayer(p)
	a.root.SetFocus(a)
	p.Play()
}

func (a *app) failed(name string, err error) {
	a.ShowToast(widget.Toast{Text: filepath.Base(name) + ": " + err.Error()})
}

func readSubtitles(name string) (*subtitle.Script, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return subtitle.Parse(f)
}

func (a *app) ask() {
	a.choose(window.FileFilter{Name: "Video and sound", Patterns: []string{
		"*.mkv", "*.webm", "*.mp4", "*.m4v", "*.mov", "*.mka", "*.m4a", "*.ogg", "*.opus", "*.flac", "*.mp3", "*.wav", "*.aiff", "*.caf",
	}}, a.open)
}

func (a *app) askSubtitles() {
	a.choose(window.FileFilter{Name: "Subtitles", Patterns: []string{"*.srt", "*.vtt", "*.ass", "*.ssa"}}, func(name string) {
		s, err := readSubtitles(name)
		if err != nil {
			a.failed(name, err)
			return
		}
		if p := a.Player(); p != nil {
			p.SetTrack(media.KindSubtitle, p.AddSubtitles(s, filepath.Base(name), ""))
		}
	})
}

func (a *app) choose(f window.FileFilter, do func(name string)) {
	a.root.ShowFileDialog(window.FileDialog{Mode: window.OpenFile, Filters: []window.FileFilter{f}}, func(e window.FileDialogEvent) {
		if e.Err == nil && len(e.Paths) > 0 {
			do(e.Paths[0])
		}
	})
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
