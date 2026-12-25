//go:build darwin

package window

import (
	"math"
	"path/filepath"
	"strings"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/droparea"
	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// cocoaDesktop reads appearance from AppKit and shows NSOpenPanel and
// NSSavePanel. It reads the appearance again when macOS says that it
// changed (observeLook) and whenever the key window changes.
type cocoaDesktop struct {
	b    *cocoaBackend
	look AppearanceEvent
}

func newDesktop(a *App) desktop {
	b, ok := a.be.(*cocoaBackend)
	if !ok {
		return nil
	}
	d := &cocoaDesktop{b: b}
	b.desk = d
	d.look = d.read()
	a.push(d.look)
	return d
}

func (d *cocoaDesktop) read() AppearanceEvent {
	pool := darwin.PoolPush()
	defer darwin.PoolPop(pool)
	look := AppearanceEvent{Scheme: PreferLight}
	style := darwin.Class("NSUserDefaults").Send("standardUserDefaults").
		Send("stringForKey:", darwin.String("AppleInterfaceStyle"))
	if strings.EqualFold(style.GoString(), "dark") {
		look.Scheme = PreferDark
	}
	look.HighContrast = darwin.Class("NSWorkspace").Send("sharedWorkspace").
		SendBool("accessibilityDisplayShouldIncreaseContrast")
	look.ReduceMotion = darwin.Class("NSWorkspace").Send("sharedWorkspace").
		SendBool("accessibilityDisplayShouldReduceMotion")
	accent := darwin.Class("NSColor").Send("controlAccentColor").
		Send("colorUsingColorSpace:", darwin.Class("NSColorSpace").Send("sRGBColorSpace"))
	if accent != 0 {
		c := func(sel string) uint8 {
			v := accent.SendFloat(sel)
			return uint8(math.Round(math.Max(0, math.Min(1, v)) * 255))
		}
		look.Accent, look.HasAccent = gfx.RGB(c("redComponent"), c("greenComponent"), c("blueComponent")), true
	}
	return look
}

func (d *cocoaDesktop) refresh() {
	if look := d.read(); look != d.look {
		d.look = look
		d.b.app.push(look)
	}
}

func (d *cocoaDesktop) appearance() AppearanceEvent { return d.look }

func (d *cocoaDesktop) windowClosed(*Window) {}
func (d *cocoaDesktop) close()               {}

// fileDialog runs the panel modally; AppKit runs its own event loop
// until the user answers.
func (d *cocoaDesktop) fileDialog(w *Window, id int, fd FileDialog) {
	pool := darwin.PoolPush()
	defer darwin.PoolPop(pool)
	var panel darwin.ID
	if fd.Mode == SaveFile {
		panel = darwin.Class("NSSavePanel").Send("savePanel")
		name := fd.Name
		if fd.File != "" {
			if name == "" {
				name = filepath.Base(fd.File)
			}
			if fd.Folder == "" {
				fd.Folder = filepath.Dir(fd.File)
			}
		}
		if name != "" {
			panel.Send("setNameFieldStringValue:", darwin.String(name))
		}
		panel.Send("setCanCreateDirectories:", true)
	} else {
		panel = darwin.Class("NSOpenPanel").Send("openPanel")
		panel.Send("setCanChooseFiles:", fd.Mode != OpenFolder)
		panel.Send("setCanChooseDirectories:", fd.Mode == OpenFolder)
		panel.Send("setAllowsMultipleSelection:", fd.Mode == OpenFiles)
	}
	if fd.Title != "" {
		panel.Send("setTitle:", darwin.String(fd.Title))
		panel.Send("setMessage:", darwin.String(fd.Title))
	}
	if fd.AcceptLabel != "" {
		panel.Send("setPrompt:", darwin.String(strings.Replace(fd.AcceptLabel, "_", "", 1)))
	}
	if fd.Folder != "" {
		panel.Send("setDirectoryURL:", darwin.Class("NSURL").Send("fileURLWithPath:", darwin.String(fd.Folder)))
	}
	if exts := extensions(fd); len(exts) > 0 {
		arr := darwin.Class("NSMutableArray").Send("array")
		for _, e := range exts {
			arr.Send("addObject:", darwin.String(e))
		}
		panel.Send("setAllowedFileTypes:", arr)
	}
	ev := FileDialogEvent{Window: w, ID: id, Filter: -1, Err: ErrDialogCancelled}
	const modalOK = 1
	var res uint64
	d.b.runModal(func() { res = panel.SendUint("runModal") })
	if res == modalOK {
		ev.Err = nil
		if fd.Mode == SaveFile {
			ev.Paths = []string{panel.Send("URL").Send("path").GoString()}
		} else {
			urls := panel.Send("URLs")
			for i := range int(urls.SendUint("count")) {
				ev.Paths = append(ev.Paths, urls.Send("objectAtIndex:", i).Send("path").GoString())
			}
		}
		if len(fd.Filters) > 0 && fd.Filter >= 0 && fd.Filter < len(fd.Filters) {
			ev.Filter = fd.Filter
		}
	}
	d.b.app.push(ev)
}

// runModal calls run, which shows a native panel and returns when the
// user has answered it.
func (b *cocoaBackend) runModal(run func()) {
	// pollState doesn't run during the panel's own loop, so secure input
	// for a focused password field would stay on even after the user
	// switches to another app. The next pollState turns it back on.
	b.secure.set(false)
	// The app's menu items stay disabled while the panel runs.
	b.menus.setModal(true)
	b.commitSize()
	key := b.nsapp.Send("keyWindow")
	// Nor does the app hear of a drag until then: it takes none.
	setDropReplies(dragOpNone)
	droparea.Clear() // package widget sets them again
	run()
	setDropReplies(dragOpCopy)
	b.dnd.asked = b.dnd.win != nil // settleDrop goes by the app's answer again
	b.menus.setModal(false)
	b.keyBack(key)
	// The panel's loop took the releases of the keys and buttons that
	// were down when it opened (the shortcut's own).
	b.modalEnded()
}

// extensions lists the file extensions a dialog allows: for saving,
// those of the selected filter; for opening, of every filter. None
// (any file) when a filter matches everything or has no "*.ext" form.
func extensions(fd FileDialog) []string {
	fs := fd.Filters
	if fd.Mode == SaveFile && fd.Filter >= 0 && fd.Filter < len(fs) {
		fs = fs[fd.Filter : fd.Filter+1]
	}
	var out []string
	for _, f := range fs {
		if len(f.Patterns) == 0 {
			return nil
		}
		for _, p := range f.Patterns {
			ext, ok := strings.CutPrefix(p, "*.")
			if !ok || ext == "" || strings.ContainsAny(ext, "*?[") {
				return nil
			}
			out = append(out, ext)
		}
	}
	return out
}
