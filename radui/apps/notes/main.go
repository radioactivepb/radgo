// Notes is a Markdown notes app built on radui-go and radlib-go: a
// sidebar of notes and folders with search, an editor with a live
// preview, autosave, and the desktop pieces a real app has (one
// instance, a tray icon, notifications, file watching). Notes are plain
// .md files in a folder (Documents/Notes by default), so other editors
// and sync tools work on them too.
//
//	go run ./apps/notes [-dir folder] [-gpu] [note.md ...]
package main

import (
	"context"
	"errors"
	"flag"
	"image"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/app/instance"
	"git.radon.win/radon/radgo/radlib/sys/fswatch"
	"git.radon.win/radon/radgo/radlib/sys/notify"
	"git.radon.win/radon/radgo/radlib/sys/tray"
	"git.radon.win/radon/radgo/radui/apps/notes/brand"
	"git.radon.win/radon/radgo/radui/gfx/gpu"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/window"
)

// appID names the app to the desktop and to later launches.
const appID = "win.radon.Notes"

// trayPollEvery is how often the tray's clicks are collected.
const trayPollEvery = 100 * time.Millisecond

// pollRepeatedly calls poll every d using after (Root.After's shape: it
// schedules fn once and returns a cancel func) and re-arms after each
// call. The returned stop cancels the timer pending at that moment.
func pollRepeatedly(after func(time.Duration, func()) func(), d time.Duration, poll func()) (stop func()) {
	var cancel func()
	var tick func()
	tick = func() {
		poll()
		cancel = after(d, tick)
	}
	cancel = after(d, tick)
	return func() { cancel() }
}

func main() {
	dir := flag.String("dir", "", "notes folder (default from settings, else Documents/Notes)")
	useCard := flag.Bool("gpu", false, "draw with the graphics card, where that works")
	flag.Parse()

	// One window per user: a second launch hands its files to the first.
	args := absPaths(flag.Args())
	inst, err := instance.Start(appID, args)
	if errors.Is(err, instance.ErrRunning) {
		return
	}
	if holdsLock(err) {
		// A second copy on the same folder and settings would save over
		// the first one.
		log.Fatal("Notes is already running and did not answer, perhaps because it is still saving. Try again once it has closed.")
	}
	if err != nil {
		log.Print("single instance: ", err) // carry on without it
	}
	if inst != nil {
		// Each message is replied to once its files are open, so a
		// hung window must not be answered for.
		inst.RequireReply()
	}

	setPath := settingsPath()
	set, err := LoadSettings(setPath)
	if err != nil {
		log.Print("settings: ", err)
	}
	if *dir != "" {
		set.NotesDir = *dir
	}
	store := &Store{Root: set.notesDir()}
	firstRun := false
	if _, err := os.Stat(store.Root); os.IsNotExist(err) {
		firstRun = true
	}
	if err := os.MkdirAll(store.Root, 0o755); err != nil {
		log.Fatal(err)
	}
	if firstRun {
		store.Write("Welcome.md", welcome)
	}

	app := window.NewApp()
	var card *gpu.Renderer // nil: the CPU draws
	if *useCard {
		card = gpu.New(nil)
	}
	w, err := app.NewWindow(window.Options{Title: "Notes", Width: set.Width, Height: set.Height, AppID: appID, MinWidth: 480, MinHeight: 320, HandleCloseKey: true, Renderer: card})
	if err != nil {
		log.Fatal(err)
	}
	theme, err := widget.NewTheme(widget.Light)
	if err != nil {
		log.Fatal(err)
	}
	setWindowIcon(w)
	root := widget.NewRoot(w, theme)
	a := newApp(root, store, set, setPath)
	a.openURL = openURL

	// Once the window closes, every step of shutting down is named and,
	// unless it saves the user's files, bounded (#326).
	guard := newQuitGuard(quitLimit, os.Exit, log.Printf, os.Getenv(quitDebugEnv) != "")
	defer guard.finish() // runs last: the deferred closes below are steps
	defer func() {
		guard.enter("closing the app", true)
		app.Close()
	}()
	a.closing = func() { guard.enter("in the event loop after the window closed", true) }
	if d, err := openDictionary(set.SpellLanguage, dictionaryDirs()); err == nil {
		a.setDictionary(d, wordsPath())
	} else {
		log.Print("spelling: ", err)
	}
	for _, p := range args {
		a.openPath(p)
	}

	// Watch the folder so edits from other programs show up.
	var watcher *fswatch.Watcher
	watch := func(dir string) {
		if watcher != nil {
			watcher.Close()
		}
		watcher, err = fswatch.New(nil)
		if err != nil {
			log.Print("watch: ", err)
			return
		}
		if err := watcher.AddRecursive(dir); err != nil {
			log.Print("watch: ", err)
		}
		go func(wt *fswatch.Watcher) {
			for {
				select {
				case ev, ok := <-wt.Events:
					if !ok {
						return
					}
					name := ev.Name
					root.Post(func() { a.fsEvent(name) })
				case _, ok := <-wt.Errors:
					if !ok {
						return
					}
				}
			}
		}(watcher)
	}
	watch(store.Root)
	a.onFolder = watch

	// With no ctx deadline and a zero CallTimeout, notify.New bounds each
	// backend attempt by its own 5 s (as v1 did), so a stuck notification
	// server cannot hold up the window and the fallback still gets its
	// turn. A ctx deadline would cover all attempts, so none is set. (tray.New
	// bounds its own setup by 5 s when ctx has no deadline.)
	n, err := notify.New(context.Background(), &notify.Options{AppName: "Notes", AppIcon: "accessories-text-editor", DesktopEntry: appID})
	if err == nil {
		defer func() {
			guard.enter("closing the notifier", true)
			n.Close()
		}()
		a.notify = func(title, body string) {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			n.Send(ctx, notify.Notification{Title: title, Body: body, Icon: "accessories-text-editor"})
		}
	}

	if set.Tray {
		t, err := tray.New(context.Background(), &tray.Options{
			ID: appID, Title: "Notes", Icon: "accessories-text-editor", Image: brand.Icon(64), Tooltip: "Notes",
			Menu: []*tray.MenuItem{
				{Label: "_New Note", OnClick: func() { root.Post(func() { a.newNote() }) }},
				{Separator: true},
				{Label: "_Quit", OnClick: func() { root.Post(a.quit) }},
			},
		})
		if err == nil {
			defer func() {
				guard.enter("removing the tray icon", true)
				t.Close()
			}()
			// Menu clicks reach OnClick only through Poll, and only on
			// macOS (it is a no-op elsewhere, so no timer there). Poll
			// from a repeating timer on the UI goroutine; it is
			// cancelled when Run returns.
			if runtime.GOOS == "darwin" {
				stop := pollRepeatedly(root.After, trayPollEvery, t.Poll)
				defer stop()
			}
		}
	}

	if inst != nil {
		defer func() {
			guard.enter("closing the single-instance socket", true)
			inst.Close()
		}()
		go func() {
			for msg := range inst.Messages() {
				m := msg
				root.Post(func() {
					if !app.Running() {
						return // the loop's last turn: no reply, as below
					}
					for _, p := range m.Args {
						if !filepath.IsAbs(p) {
							p = filepath.Join(m.Dir, p)
						}
						a.openPath(p)
					}
					// Only now: a launch whose files were not
					// opened gets no answer and takes over.
					m.Reply(nil)
				})
			}
		}()
	}

	if err := widget.Run(app, root); err != nil {
		log.Print(err)
	}
	if inst != nil {
		// Before saving: a later launch must not hand its files to a
		// copy that will not open them. The lock stays until Close.
		guard.enter("no longer taking later launches", false)
		inst.StopListening()
	}
	guard.enter("saving the open note", false)
	a.leave()
	if ww, hh := w.Size(); ww > 0 && hh > 0 {
		a.set.Width, a.set.Height = ww, hh
	}
	guard.enter("saving the settings", false)
	a.saveSettings()
	if watcher != nil {
		guard.enter("closing the folder watcher", true)
		watcher.Close()
	}
}

// setWindowIcon gives the window the Notes icon. An AppImage installs no
// desktop entry, so on Wayland the compositor has no other icon to show
// for it. On macOS this would replace the Dock icon of the bundle, which
// is right already.
func setWindowIcon(w *window.Window) {
	if runtime.GOOS == "darwin" {
		return
	}
	var icons []image.Image
	for _, size := range []int{16, 32, 48, 64, 128, 256} {
		icons = append(icons, brand.Icon(size))
	}
	if err := w.SetIcon(icons...); err != nil && !errors.Is(err, window.ErrIconUnsupported) {
		log.Print("window icon: ", err)
	}
}

// holdsLock reports whether an error of instance.Start says that another
// copy has the lock and did not take the files: it did not answer in
// time, or it has stopped listening and is still saving.
func holdsLock(err error) bool {
	return errors.Is(err, context.DeadlineExceeded) || errors.Is(err, instance.ErrNotRunning)
}

// openPath opens a note given by file path, if it lies in the notes
// folder.
func (a *App) openPath(p string) {
	rel, err := filepath.Rel(a.store.Root, p)
	if err != nil || strings.HasPrefix(rel, "..") {
		a.say("Not in the notes folder: " + p)
		return
	}
	rel = filepath.ToSlash(rel)
	if !a.index.Has(rel) {
		a.rescan()
	}
	if a.index.Has(rel) {
		a.open(rel)
	}
}

func absPaths(ps []string) []string {
	out := make([]string, 0, len(ps))
	for _, p := range ps {
		if a, err := filepath.Abs(p); err == nil {
			p = a
		}
		out = append(out, p)
	}
	return out
}

const welcome = `# Welcome to Notes

Each note is a Markdown file in this folder. Write on the left; the
formatted note shows on the right.

- [ ] Press **Ctrl+N** for a new note
- [ ] Search every note from the box at the top of the sidebar (**Ctrl+F**)
- [ ] Tick these boxes in the preview: the file changes too

Notes save themselves as you type. **Help → Markdown Guide** shows the
syntax.
`
