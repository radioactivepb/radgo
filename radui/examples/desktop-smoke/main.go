// Command desktop-smoke is a hand-test app for a real desktop: one page
// per area (window, keyboard and text, clipboard and menus, files and
// drag and drop, appearance and accessibility) and an event log along
// the bottom. Every log line is also printed to the terminal, so a test
// run can be pasted into an issue. docs/desktop-testing.md is the
// checklist that goes with it.
//
//	go run ./examples/desktop-smoke
//	go run ./examples/desktop-smoke -auto   # also runs the automatic checks
//	go run ./examples/desktop-smoke -gpu    # drawn by the graphics card, where that works
//
// It uses only radui's public API.
package main

import (
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"runtime"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/gfx/gpu"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/window"
)

func main() {
	auto := flag.Bool("auto", false, "run the automatic checks after start-up and log PASS or FAIL for each")
	quit := flag.Duration("quit-after", 0, "close the window after this long (0 = stay open)")
	dark := flag.Bool("dark", false, "start in the dark theme instead of following the desktop")
	useCard := flag.Bool("gpu", false, "draw with the graphics card, where that works")
	flag.Parse()
	var card *gpu.Renderer // nil: the CPU draws
	if *useCard {
		card = gpu.New(gpu.Options{})
	}

	app := window.NewApp()
	defer app.Close()
	if err := app.Err(); err != nil {
		log.Fatalf("desktop-smoke: no window system: %v", err)
	}
	w, err := app.NewWindow(window.Options{
		Title: "radui desktop smoke", AppID: "win.radon.radui.desktopsmoke",
		Width: 900, Height: 640, MinWidth: 520, MinHeight: 400,
		Renderer:       card,
		HandleCloseKey: true, // Command-W reaches the app on macOS (issue #19)
	})
	if err != nil {
		log.Fatal(err)
	}
	scheme := widget.Light
	if *dark {
		scheme = widget.Dark
	}
	th, err := widget.NewTheme(scheme)
	if err != nil {
		log.Fatal(err)
	}
	root := widget.NewRoot(w, th)
	root.FollowSystem = !*dark
	s := &smoke{app: app, win: w, root: root}
	root.SetContent(s.build())
	s.logf("start: radui desktop smoke on %s/%s", runtime.GOOS, runtime.GOARCH)
	s.poll()
	if *auto {
		root.After(time.Second, s.runAuto)
	}
	if *quit > 0 {
		root.After(*quit, func() { s.logf("quit-after reached"); w.Close() })
	}
	if err := widget.Run(app, root); err != nil {
		log.Fatal(err)
	}
	fmt.Println("desktop-smoke: closed cleanly")
}

// smoke holds the app's state.
type smoke struct {
	app  *window.App
	win  *window.Window
	root *widget.Root

	lines   []string
	logList *widget.List

	// Readouts refreshed by poll.
	sizeLbl, scaleLbl, stateLbl, lookLbl, focusLbl *widget.Label
	last                                           readout

	docs *widget.TabBar // the "documents" Primary+W closes (issue #19)
	tabs *widget.Tabs
}

// readout is what poll compares between ticks.
type readout struct {
	w, h, fw, fh int
	x, y         int
	scale        float64
	state        window.WindowState
	look         window.AppearanceEvent
	focused      bool
	theme        widget.Scheme
}

// logf adds a line to the on-screen log and prints it.
func (s *smoke) logf(format string, args ...any) {
	line := time.Now().Format("15:04:05.000") + "  " + fmt.Sprintf(format, args...)
	fmt.Println(line)
	s.lines = append(s.lines, line)
	if len(s.lines) > 2000 {
		s.lines = s.lines[len(s.lines)-1000:]
	}
	if s.logList != nil {
		s.logList.SetCount(len(s.lines))
		s.logList.ScrollToRow(len(s.lines) - 1)
	}
}

// named sets the accessible name of w and returns it.
func named[W widget.Widget](w W, name string) W {
	w.WidgetBase().Label = name
	return w
}

func row(title string, ws ...widget.Widget) widget.Widget {
	t := widget.NewLabel(title)
	t.MinW = 170
	return widget.Row(append([]widget.Widget{t}, ws...)...).WithAlign(widget.AlignCenter)
}

func page(ws ...widget.Widget) widget.Widget {
	return widget.NewScrollView(widget.Column(ws...).WithPadding(widget.Pad(14)).WithAlign(widget.AlignStretch))
}

func (s *smoke) build() widget.Widget {
	bar := widget.NewMenuBar().
		AddMenu("File",
			&widget.MenuItem{Label: "Open…", Shortcut: "Primary+O", Action: func() { s.fileDialog(window.OpenFiles) }},
			&widget.MenuItem{Label: "Save", Shortcut: "Primary+S", Action: func() { s.logf("shortcut/menu: Save (Primary+S)") }},
			&widget.MenuItem{Label: "Save As…", Shortcut: "Primary+Shift+S", Action: func() { s.fileDialog(window.SaveFile) }},
			&widget.MenuItem{Label: "Recent", Submenu: []*widget.MenuItem{
				{Label: "first.txt", Action: func() { s.logf("submenu click: first.txt") }},
				{Label: "second.txt", Action: func() { s.logf("submenu click: second.txt") }},
			}},
			widget.Sep(),
			&widget.MenuItem{Label: "Close Tab", Shortcut: "Primary+W", Action: s.closeDoc},
			&widget.MenuItem{Label: "Quit", Shortcut: "Primary+Q", Action: func() { s.logf("menu: Quit"); s.win.Close() }},
		).
		AddMenu("Edit",
			&widget.MenuItem{Label: "Find", Shortcut: "Primary+F", Action: func() { s.logf("shortcut/menu: Find (Primary+F)") }},
			&widget.MenuItem{Label: "Select Tab 1", Shortcut: "Alt+1", Action: func() { s.tabs.Select(0); s.logf("shortcut/menu: Alt+1") }},
			&widget.MenuItem{Label: "Redo", Shortcut: "Primary+Shift+Z", Action: func() { s.logf("shortcut/menu: Redo (Primary+Shift+Z)") }},
			&widget.MenuItem{Label: "Zoom In", Shortcut: "Primary+Plus", Action: func() { s.logf("shortcut/menu: Zoom In (Primary+Plus)") }},
		).
		AddMenu("Window",
			&widget.MenuItem{Label: "Maximize", Action: func() { s.win.SetMaximized(!s.win.State().Maximized) }},
			&widget.MenuItem{Label: "Full Screen", Shortcut: "F11", Action: func() { s.win.SetFullscreen(!s.win.State().Fullscreen) }},
			&widget.MenuItem{Label: "Minimize", Action: s.win.Minimize},
		)

	s.tabs = widget.NewTabs().
		AddTab("1 Window", s.windowPage()).
		AddTab("2 Keys & text", s.textPage()).
		AddTab("3 Clipboard & menus", s.menuPage()).
		AddTab("4 Files & drop", s.filesPage()).
		AddTab("5 Look & a11y", s.lookPage())
	s.tabs.OnChange = func(i int) { s.logf("tab: %s", s.tabs.Title(i)) }

	s.logList = widget.NewList(0, func(i int) string { return s.lines[i] })
	s.logList.Label = "Event log"
	s.logList.MinH = 90
	s.logList.MaxH = 160
	clearLog := widget.NewButton("Clear log", func() { s.lines = nil; s.logList.SetCount(0) })
	copyLog := widget.NewButton("Copy log", func() {
		s.root.SetClipboard(strings.Join(s.lines, "\n") + "\n")
		s.logf("log copied to the clipboard (%d lines)", len(s.lines))
	})
	logHead := widget.Row(widget.NewHeading("Event log"), widget.NewSpacer(), copyLog, clearLog).WithAlign(widget.AlignCenter)

	s.root.OnKey = func(e *widget.KeyEvent) bool {
		if e.Pressed {
			s.logf("key (not used by a widget): %s", keyName(e.Key, e.Mods))
		}
		return false
	}
	s.root.OnThemeChange = func(t *widget.Theme) { s.logf("theme changed: %s", schemeName(t.Scheme)) }
	s.root.OnClose = func() bool { s.logf("close requested (title bar, Alt+F4 or Command-Q)"); return true }
	s.root.OnEvent = func(e window.Event) { s.logf("other event: %T", e) }

	content := widget.Column(
		bar,
		widget.Grow(s.tabs, 3),
		widget.Column(logHead, widget.Grow(s.logList, 1)).WithPadding(widget.PadXY(10, 4)),
	).WithGap(0)
	content.WidgetBase().Grow = 1
	content.ContextMenu = func() []*widget.MenuItem {
		return []*widget.MenuItem{
			{Label: "Context menu: first", Action: func() { s.logf("context menu: first") }},
			{Label: "Context menu: second", Action: func() { s.logf("context menu: second") }},
			{Label: "More", Submenu: s.longMenu("context submenu", 12)},
		}
	}
	return content
}

func (s *smoke) windowPage() widget.Widget {
	s.sizeLbl = widget.NewLabel("")
	s.scaleLbl = widget.NewLabel("")
	s.stateLbl = widget.NewLabel("")
	s.focusLbl = widget.NewLabel("")
	title := named(widget.NewTextField("New window title"), "New window title")
	title.SetText("radui desktop smoke ✓ é 日本")
	title.OnSubmit = func(t string) { s.win.SetTitle(t); s.logf("title set: %q (read back %q)", t, s.win.Title()) }
	return page(
		widget.NewHeading("Window"),
		row("Title", widget.Grow(title, 1), widget.NewButton("Set title", func() { title.OnSubmit(title.Text()) })),
		row("Size (logical / device px)", s.sizeLbl),
		row("Scale (HiDPI)", s.scaleLbl),
		row("State", s.stateLbl),
		row("Focus", s.focusLbl),
		row("Change state",
			widget.NewButton("Maximize / restore", func() {
				on := !s.win.State().Maximized
				s.logf("SetMaximized(%v)", on)
				s.win.SetMaximized(on)
			}),
			widget.NewButton("Full screen / leave (F11)", func() {
				on := !s.win.State().Fullscreen
				s.logf("SetFullscreen(%v)", on)
				s.win.SetFullscreen(on)
			}),
			widget.NewButton("Minimize", func() { s.logf("Minimize()"); s.win.Minimize() }),
		),
		widget.NewParagraph("Resize from every edge and corner; the window must not go below 520 × 400. "+
			"Drag the window to another monitor: Scale must change to that monitor's scale and the text stay sharp."),
	)
}

func (s *smoke) textPage() widget.Widget {
	field := named(widget.NewTextField("Type here, also with an input method"), "Text field")
	field.OnChange = func(t string) { s.logf("text field: %q (%d characters)", t, len([]rune(t))) }
	field.OnSubmit = func(t string) { s.logf("text field Enter: %q", t) }
	area := named(widget.NewTextArea(), "Text area")
	area.Placeholder = "Multi-line text: Tab inserts a tab, Esc then Tab leaves"
	area.Lines = 4
	keys := &keyPad{s: s}
	keys.Label = "Key tester"
	keys.SetFocusable(true)
	return page(
		widget.NewHeading("Keyboard shortcuts"),
		widget.NewParagraph("With focus outside the text fields, press Primary+S, Primary+O, Primary+Shift+S, Primary+Shift+Z, "+
			"Primary+F, Primary+Plus, Alt+1 and F11. Primary is Command on macOS and Ctrl elsewhere. Each logs a line."),
		widget.NewHeading("Key tester"),
		keys,
		widget.NewHeading("Text and input methods"),
		row("Text field", widget.Grow(field, 1)),
		row("Text area", widget.Grow(area, 1)),
	)
}

func (s *smoke) menuPage() widget.Widget {
	src := named(widget.NewTextField("Text to copy"), "Text to copy")
	src.SetText("radui clipboard ✓ 🙂 " + runtime.GOOS)
	var edgeBtn *widget.Button
	edgeBtn = widget.NewButton("Long menu below this button", func() {
		s.root.PopupMenuAt(s.longMenu("long menu", 30), edgeBtn.WindowRect(), window.PopupBelow, func() { s.logf("long menu closed") })
		s.logf("long menu opened (30 items, should run past the window's bottom edge where the desktop allows)")
	})
	opts := make([]string, 25)
	for i := range opts {
		opts[i] = fmt.Sprintf("Option %d", i+1)
	}
	dd := named(widget.NewDropdown(opts, 0, func(i int) { s.logf("dropdown: %s", opts[i]) }), "Dropdown")
	return page(
		widget.NewHeading("Clipboard"),
		row("Source", widget.Grow(src, 1)),
		row("Copy and read",
			widget.NewButton("Copy to clipboard", func() { s.root.SetClipboard(src.Text()); s.logf("clipboard set: %q", src.Text()) }),
			widget.NewButton("Read clipboard", func() { s.logf("clipboard read: %q", s.root.Clipboard()) }),
			widget.NewButton("Read primary selection", func() { s.logf("primary selection: %q", s.root.PrimarySelection()) }),
		),
		widget.NewParagraph("Copy here and paste into another app (and back with Primary+V in the field). "+
			"Primary selection is Linux only: select text in another app, then read it here."),
		widget.NewSeparator(),
		widget.NewHeading("Menus and popups"),
		row("Popup past the edge", edgeBtn),
		row("Dropdown (25 options)", dd),
		row("Context menu", widget.NewLabel("Right-click anywhere, also near the bottom-right corner of the window")),
		widget.NewParagraph("Make the window small and move it near the bottom of the screen before opening the long menu: "+
			"it must flip or slide to stay on screen, never cut off by the screen edge."),
	)
}

func (s *smoke) filesPage() widget.Widget {
	drop := &dropZone{s: s}
	drop.Label = "Drop target"
	drop.MinH = 120
	drop.AlignSelf = widget.AlignStretch
	return page(
		widget.NewHeading("File dialogs"),
		row("Open", widget.NewButton("Open file…", func() { s.fileDialog(window.OpenFile) }),
			widget.NewButton("Open files…", func() { s.fileDialog(window.OpenFiles) }),
			widget.NewButton("Open folder…", func() { s.fileDialog(window.OpenFolder) })),
		row("Save", widget.NewButton("Save as…", func() { s.fileDialog(window.SaveFile) })),
		widget.NewParagraph("Each dialog must belong to this window (it stays on top of it), show the filters Text and All files, "+
			"and log the chosen path. Cancel must log \"cancelled\"."),
		widget.NewSeparator(),
		widget.NewHeading("Drag and drop"),
		drop,
	)
}

func (s *smoke) lookPage() widget.Widget {
	s.lookLbl = widget.NewLabel("")
	s.lookLbl.Wrap = true
	s.docs = widget.NewTabBar()
	for _, n := range []string{"one.txt", "two.txt", "three.txt"} {
		s.docs.Add(n)
	}
	s.docs.OnClose = func(i int) { s.logf("document tab closed: %s", s.docs.Title(i)); s.docs.Remove(i) }
	s.docs.Label = "Documents"
	spin := named(widget.NewSpinBox(0, 10, 3, 1, func(v float64) { s.logf("spin box: %v", v) }), "Copies")
	chk := named(widget.NewCheckbox("A checkbox", func(v bool) { s.logf("checkbox: %v", v) }), "A checkbox")
	exp := widget.NewExpander("An expander", widget.NewLabel("Expanded content"))
	return page(
		widget.NewHeading("Appearance"),
		row("Desktop says", widget.Grow(s.lookLbl, 1)),
		row("Theme by hand",
			widget.NewButton("Light", func() { s.setScheme(widget.Light) }),
			widget.NewButton("Dark", func() { s.setScheme(widget.Dark) }),
			widget.NewButton("Follow desktop", func() { s.root.FollowSystem = true; s.logf("following the desktop again") }),
		),
		widget.NewSeparator(),
		widget.NewHeading("Accessibility"),
		widget.NewParagraph("Every control here has a name. With a screen reader on (VoiceOver, Orca), each must be read with its role and value."),
		row("Spin button", spin),
		row("Checkbox", chk),
		row("Expander", exp),
		row("Announcement", widget.NewButton("Show a toast", func() {
			s.root.ShowToast(widget.Toast{Text: "Toast: this should be announced"})
			s.logf("toast shown")
		})),
		widget.NewSeparator(),
		widget.NewHeading("Documents (Primary+W closes one; on the last, the window)"),
		s.docs,
	)
}

func (s *smoke) setScheme(sc widget.Scheme) {
	s.root.FollowSystem = false
	t, err := widget.NewTheme(sc)
	if err != nil {
		s.logf("theme: %v", err)
		return
	}
	s.root.SetTheme(t)
}

// closeDoc closes the selected document tab, or the window when none
// is left: what an app with HandleCloseKey must do (issue #19).
func (s *smoke) closeDoc() {
	if s.docs.Len() == 0 {
		s.logf("Primary+W: no documents left, closing the window")
		s.win.Close()
		return
	}
	i := max(s.docs.Selected(), 0)
	s.logf("Primary+W: closing document %s", s.docs.Title(i))
	s.docs.Remove(i)
}

func (s *smoke) longMenu(name string, n int) []*widget.MenuItem {
	items := make([]*widget.MenuItem, n)
	for i := range items {
		label := fmt.Sprintf("%s item %d", name, i+1)
		items[i] = &widget.MenuItem{Label: label, Action: func() { s.logf("chosen: %s", label) }}
	}
	return items
}

func (s *smoke) fileDialog(mode window.FileDialogMode) {
	names := map[window.FileDialogMode]string{window.OpenFile: "open file", window.OpenFiles: "open files", window.OpenFolder: "open folder", window.SaveFile: "save"}
	d := window.FileDialog{Mode: mode, Title: "desktop-smoke: " + names[mode]}
	if mode != window.OpenFolder {
		d.Filters = []window.FileFilter{
			{Name: "Text", Patterns: []string{"*.txt", "*.md"}, MIMEs: []string{"text/plain"}},
			{Name: "All files", Patterns: []string{"*"}},
		}
	}
	if mode == window.SaveFile {
		d.Name = "smoke-test.txt"
	}
	s.logf("file dialog (%s) shown", names[mode])
	s.root.ShowFileDialog(d, func(e window.FileDialogEvent) {
		switch {
		case errors.Is(e.Err, window.ErrDialogCancelled):
			s.logf("file dialog (%s): cancelled", names[mode])
		case e.Err != nil:
			s.logf("file dialog (%s): error: %v", names[mode], e.Err)
		default:
			s.logf("file dialog (%s): %q (filter %d)", names[mode], e.Paths, e.Filter)
		}
	})
}

// poll refreshes the readouts twice a second and logs every change, so
// size, scale, state, focus and appearance show up in the log without
// reading raw window events (widget.Run keeps those).
func (s *smoke) poll() {
	var r readout
	r.w, r.h = s.win.Size()
	r.fw, r.fh = s.win.FramebufferSize()
	r.x, r.y = s.win.Position()
	r.scale = s.win.Scale()
	r.state = s.win.State()
	r.look = s.app.Appearance()
	r.focused = s.win.Focused()
	r.theme = s.root.Theme().Scheme
	first := s.last == readout{}
	if first || r.w != s.last.w || r.h != s.last.h || r.fw != s.last.fw || r.fh != s.last.fh {
		s.logf("size: %d×%d logical, %d×%d device pixels", r.w, r.h, r.fw, r.fh)
	}
	if first || r.scale != s.last.scale {
		s.logf("scale: %.3g (%d%%)", r.scale, int(r.scale*100+0.5))
	}
	if first || r.state != s.last.state {
		s.logf("state: %s", stateName(r.state))
	}
	if first || r.focused != s.last.focused {
		s.logf("window focused: %v", r.focused)
	}
	if first || r.look != s.last.look {
		s.logf("appearance: %s", lookName(r.look))
	}
	if !first && (r.x != s.last.x || r.y != s.last.y) {
		s.logf("position: %d,%d", r.x, r.y)
	}
	s.last = r
	s.sizeLbl.SetText(fmt.Sprintf("%d × %d logical, %d × %d device pixels", r.w, r.h, r.fw, r.fh))
	s.scaleLbl.SetText(fmt.Sprintf("%.3g (%d%%)", r.scale, int(r.scale*100+0.5)))
	s.stateLbl.SetText(stateName(r.state))
	s.focusLbl.SetText(fmt.Sprint(r.focused))
	s.lookLbl.SetText(lookName(r.look) + "; the app's theme is " + schemeName(r.theme))
	if !s.win.Closed() {
		s.root.After(500*time.Millisecond, s.poll)
	}
}

// runAuto runs the checks that need no person and logs PASS or FAIL.
func (s *smoke) runAuto() {
	result := func(name string, ok bool, detail string) {
		v := "PASS"
		if !ok {
			v = "FAIL"
		}
		s.logf("auto %s: %s %s", v, name, detail)
	}
	sz, sy := s.win.Size()
	fw, fh := s.win.FramebufferSize()
	sc := s.win.Scale()
	result("framebuffer = size × scale", abs(float64(fw)-float64(sz)*sc) <= 1 && abs(float64(fh)-float64(sy)*sc) <= 1,
		fmt.Sprintf("(%d×%d × %.3g → %d×%d)", sz, sy, sc, fw, fh))
	t := "radui ✓ é 日本 " + time.Now().Format("150405")
	s.win.SetTitle(t)
	result("title round trip", s.win.Title() == t, fmt.Sprintf("%q", s.win.Title()))
	clip := "radui-auto-clip ✓ " + time.Now().Format("150405.000")
	s.root.SetClipboard(clip)
	s.root.After(300*time.Millisecond, func() {
		got := s.root.Clipboard()
		result("clipboard round trip", got == clip, fmt.Sprintf("(read %q)", got))
		before := s.win.State().Maximized
		s.win.SetMaximized(!before)
		s.root.After(800*time.Millisecond, func() {
			st := s.win.State()
			if st.Maximized == before && st.Tiled {
				s.logf("auto SKIP: maximize toggles state (the window is tiled; tiling desktops refuse maximize)")
			} else {
				result("maximize toggles state", st.Maximized != before, fmt.Sprintf("(maximized %v → %v)", before, st.Maximized))
			}
			s.win.SetMaximized(before)
			s.tabs.Select(2)
			s.root.After(300*time.Millisecond, func() {
				w, h := s.win.Size()
				s.root.PopupMenuAt(s.longMenu("auto menu", 30), gfx.Rect{X: float64(w) - 120, Y: float64(h) - 60, W: 100, H: 24}, window.PopupBelow, nil)
				s.logf("auto: long menu opened near the bottom-right corner; look at it, then press Escape")
			})
		})
	})
}

// keyPad is a focusable box that logs every key and text event it gets.
type keyPad struct {
	widget.Base
	s    *smoke
	last string
	// refused is the offer last logged as refused. AcceptDrop runs on every
	// mouse move, so a refused offer is logged once, until something is
	// accepted or dropped.
	refused string
}

func (k *keyPad) Measure(c widget.Constraints) widget.Size {
	return c.Clamp(widget.Size{W: 420, H: 56})
}

func (k *keyPad) Paint(p *widget.Painter) {
	t := k.Theme()
	r := k.Bounds()
	p.FillRound(r, t.Radius, t.Field)
	p.StrokeRound(r, t.Radius, t.BorderWidth, t.BorderStrong)
	if k.Focused() {
		p.FocusRing(r, t.Radius)
	}
	msg := "Click here, then press keys (Esc leaves)"
	if k.last != "" {
		msg = "Last: " + k.last
	}
	p.DrawText(t.Body(), msg, 12, (r.H-t.FontSize*1.3)/2, t.Text)
}

func (k *keyPad) Event(e widget.Event) bool {
	switch e := e.(type) {
	case *widget.KeyEvent:
		if !e.Pressed {
			return false
		}
		if e.Key == window.KeyEscape || e.Key == window.KeyTab {
			return false
		}
		k.last = keyName(e.Key, e.Mods)
		if e.Repeat {
			k.last += " (repeat)"
		}
		k.s.logf("key tester: %s code=%d", k.last, e.Code)
		k.Invalidate()
		return true
	case *widget.TextEvent:
		k.s.logf("key tester text: %q", e.Text)
		return true
	case *widget.FocusEvent:
		k.Invalidate()
	}
	return false
}

func (k *keyPad) Access(c *widget.AccessContext) {
	c.Node.Role = a11y.RoleGroup
	c.Node.Description = k.last
}

// dropZone takes dropped text, URIs and files and logs what it got.
type dropZone struct {
	widget.Base
	s    *smoke
	last string
	// refused is the offer last logged as refused. AcceptDrop runs on every
	// mouse move, so a refused offer is logged once, until something is
	// accepted or dropped.
	refused string
}

func (d *dropZone) AcceptDrop(mimes []string, _ gfx.Point) string {
	for _, want := range []string{"text/uri-list", "text/plain;charset=utf-8", "text/plain", "UTF8_STRING"} {
		for _, m := range mimes {
			if m == want {
				d.refused = ""
				return m
			}
		}
	}
	if offer := strings.Join(mimes, "\x00"); offer != d.refused {
		d.refused = offer
		d.s.logf("drop zone: nothing it takes in %q", mimes)
	}
	return ""
}

func (d *dropZone) Drop(mime string, data []byte, _ gfx.Point) {
	d.refused = ""
	text := string(data)
	if len(text) > 200 {
		text = text[:200] + "…"
	}
	d.last = fmt.Sprintf("%s, %d bytes", mime, len(data))
	d.s.logf("drop zone: dropped %s (%d bytes): %q", mime, len(data), text)
	d.Invalidate()
}

func (d *dropZone) Measure(c widget.Constraints) widget.Size {
	return c.Clamp(widget.Size{W: 400, H: 120})
}

func (d *dropZone) Paint(p *widget.Painter) {
	t := d.Theme()
	r := d.Bounds()
	bg := t.Field
	if d.Root() != nil && d.Root().DropTarget() == widget.Widget(d) {
		bg = widget.Mix(t.Field, t.Accent, 0.25)
	}
	p.FillRound(r, t.Radius*2, bg)
	p.StrokeRound(r, t.Radius*2, 2, t.BorderStrong)
	msg := "Drop a file or text from another app here"
	if d.last != "" {
		msg = "Last drop: " + d.last
	}
	p.DrawText(t.Body(), msg, 16, r.H/2-t.FontSize*0.65, t.Text)
}

func (d *dropZone) Access(c *widget.AccessContext) {
	c.Node.Role = a11y.RoleGroup
	c.Node.Description = d.last
}

func keyName(k window.Key, m window.Mods) string {
	var b strings.Builder
	for _, x := range []struct {
		m window.Mods
		n string
	}{{window.ModCtrl, "Ctrl"}, {window.ModAlt, "Alt"}, {window.ModShift, "Shift"}, {window.ModSuper, superName()}} {
		if m.Has(x.m) {
			b.WriteString(x.n + "+")
		}
	}
	b.WriteString(k.String())
	if m.Has(window.ModCapsLock) {
		b.WriteString(" [CapsLock]")
	}
	return b.String()
}

func superName() string {
	switch runtime.GOOS {
	case "darwin":
		return "Cmd"
	case "windows":
		return "Win"
	}
	return "Super"
}

func stateName(st window.WindowState) string {
	var parts []string
	if st.Maximized {
		parts = append(parts, "maximized")
	}
	if st.Fullscreen {
		parts = append(parts, "fullscreen")
	}
	if st.Tiled {
		parts = append(parts, "tiled")
	}
	if st.Minimized {
		parts = append(parts, "minimized")
	}
	if len(parts) == 0 {
		return "normal"
	}
	return strings.Join(parts, ", ")
}

func lookName(a window.AppearanceEvent) string {
	s := map[window.ColorScheme]string{window.NoPreference: "no light/dark preference", window.PreferDark: "prefers dark", window.PreferLight: "prefers light"}[a.Scheme]
	if a.HighContrast {
		s += ", high contrast"
	}
	if a.HasAccent {
		s += fmt.Sprintf(", accent #%02x%02x%02x", a.Accent.R, a.Accent.G, a.Accent.B)
	} else {
		s += ", no accent colour"
	}
	return s
}

func schemeName(s widget.Scheme) string {
	if s == widget.Dark {
		return "dark"
	}
	return "light"
}

func abs(f float64) float64 {
	if f < 0 {
		return -f
	}
	return f
}

func init() {
	log.SetFlags(0)
	log.SetOutput(os.Stderr)
}
