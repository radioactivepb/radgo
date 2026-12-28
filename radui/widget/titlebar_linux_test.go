//go:build linux

package widget

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"git.radon.win/radon/radgo/internal/x11/x11test"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// titleBarX11App opens an App on the fake X server.
func titleBarX11App(t *testing.T) *window.App {
	s := x11test.New(t, x11test.Options{})
	t.Setenv("DISPLAY", s.Display)
	t.Setenv("XAUTHORITY", filepath.Join(t.TempDir(), "none"))
	t.Setenv("RADUI_BACKEND", "x11")
	t.Setenv("RADUI_X11_NOSHM", "")
	app := window.NewApp()
	if app.Err() != nil {
		t.Fatal(app.Err())
	}
	t.Cleanup(app.Close)
	return app
}

func TestTitleBarAreasAndButtons(t *testing.T) {
	app := titleBarX11App(t)
	w, err := app.NewWindow(window.Options{Title: "T", Width: 400, Height: 300, CustomTitleBar: true})
	if err != nil {
		t.Fatal(err)
	}
	r := NewRoot(w, testTheme(t, Light))
	title := NewLabel("Notes")
	search := NewSearchField("Search", nil)
	search.MinW, search.MaxW = 120, 120
	bar := NewTitleBar(title, NewSpacer(), search, NewSpacer())
	r.SetContent(Column(bar, NewLabel("body")))
	r.Layout()

	if bar.buttons.Hidden() {
		t.Fatal("window buttons hidden on Linux")
	}
	br := bar.WindowRect()
	if br.H < titleBarHeight || br.W != 400 || br.Y != 0 {
		t.Errorf("bar at %v, want the top of a 400-wide window, %d high", br, titleBarHeight)
	}
	cr := bar.close.WindowRect()
	if cr.X+cr.W != 400 || bar.max.WindowRect().X+bar.max.WindowRect().W != cr.X || bar.minimize.WindowRect().X+46 != bar.max.WindowRect().X {
		t.Errorf("buttons not minimize, maximize, close at the right end: %v %v %v",
			bar.minimize.WindowRect(), bar.max.WindowRect(), cr)
	}
	areas := w.TitleBarAreas()
	want := []window.TitleBarArea{
		{Rect: br, Part: window.TitleBarDrag},
		{Rect: search.WindowRect(), Part: window.TitleBarClient},
		{Rect: bar.minimize.WindowRect(), Part: window.TitleBarClient},
		{Rect: bar.max.WindowRect(), Part: window.TitleBarMaximize},
		{Rect: cr, Part: window.TitleBarClient},
	}
	if len(areas) != len(want) {
		t.Fatalf("areas %v, want %v", areas, want)
	}
	for i := range want {
		if areas[i] != want[i] {
			t.Errorf("area %d = %v, want %v", i, areas[i], want[i])
		}
	}
	if bar.close.Label != "Close" || bar.max.Label != "Maximize" || bar.minimize.Tooltip != "Minimize" {
		t.Errorf("button names %q %q %q", bar.minimize.Label, bar.max.Label, bar.close.Label)
	}
	r.SetStrings(Strings{Close: "Schließen"})
	if bar.close.Label != "Schließen" {
		t.Errorf("close button %q after SetStrings", bar.close.Label)
	}

	// The close button asks OnClose.
	asked := false
	r.OnClose = func() bool { asked = true; return false }
	bar.close.Click()
	if !asked || w.Closed() {
		t.Errorf("close: OnClose asked %v, window closed %v", asked, w.Closed())
	}

	// A UI scale maps the areas to window coordinates.
	r.SetUIScale(2)
	r.Layout()
	if a := w.TitleBarAreas()[0]; a.Rect.W != 400 || a.Rect.H != 2*bar.WindowRect().H {
		t.Errorf("drag area at UI scale 2: %v, bar %v", a.Rect, bar.WindowRect())
	}
}

// The window buttons are at the end of a bar that has nothing to push them
// there, in both directions; Justify and a growing item keep their layout,
// and a bar too narrow for its items does not put the buttons over them.
func TestTitleBarButtonsAtEnd(t *testing.T) {
	app := titleBarX11App(t)
	const width, buttons = 400.0, 3 * 46.0
	for _, c := range []struct {
		name  string
		width float64 // of the item
		set   func(bar *TitleBar, item *Spacer)
		x     float64 // of the buttons
	}{
		{"no spacer", 50, func(*TitleBar, *Spacer) {}, width - buttons},
		{"end padding", 50, func(b *TitleBar, _ *Spacer) { b.Padding.Right = 10 }, width - buttons - 10},
		{"right to left", 50, func(b *TitleBar, _ *Spacer) { b.SetDirection(DirRTL) }, 0},
		{"right to left, end padding", 50, func(b *TitleBar, _ *Spacer) { b.SetDirection(DirRTL); b.Padding.Right = 10 }, 10},
		{"growing item", 50, func(_ *TitleBar, i *Spacer) { i.Grow = 1 }, width - buttons},
		{"centred", 50, func(b *TitleBar, _ *Spacer) { b.Justify = JustifyCenter }, 8 + (width-8-(4+50+4+buttons))/2 + 4 + 50 + 4},
		{"too narrow", 390, func(*TitleBar, *Spacer) {}, 8 + 4 + 390 + 4},
	} {
		t.Run(c.name, func(t *testing.T) {
			w, err := app.NewWindow(window.Options{Title: "T", Width: width, Height: 100, CustomTitleBar: true})
			if err != nil {
				t.Fatal(err)
			}
			r := NewRoot(w, testTheme(t, Light))
			item := WithSize(&Spacer{}, c.width, 20)
			bar := NewTitleBar(item)
			c.set(bar, item)
			r.SetContent(Column(bar, NewLabel("body")))
			r.Layout()
			got := bar.buttons.WindowRect()
			if got.X != c.x || got.W != buttons {
				t.Errorf("buttons at %v, want x %v and width %v", got, c.x, buttons)
			}
			cl := bar.close.WindowRect()
			if a := w.TitleBarAreas(); len(a) == 0 || a[len(a)-1].Rect != cl {
				t.Errorf("areas %v, want the close button's last, %v", a, cl)
			}
		})
	}
}

// An app's own window buttons take the place of the bar's, in the app's
// order, and the one named as maximize gets the area for Snap Layouts.
func TestTitleBarSetWindowButtons(t *testing.T) {
	app := titleBarX11App(t)
	w, err := app.NewWindow(window.Options{Title: "T", Width: 400, Height: 100, CustomTitleBar: true})
	if err != nil {
		t.Fatal(err)
	}
	r := NewRoot(w, testTheme(t, Light))
	bar := NewTitleBar(NewLabel("Notes"))
	r.SetContent(Column(bar, NewLabel("body")))
	own := func() *Button { return WithSize(NewIconButton(closeIcon, "Own", nil), 30, 30) }
	check := func(maximize Widget, buttons ...*Button) {
		t.Helper()
		kids := make([]Widget, len(buttons))
		for i, b := range buttons {
			kids[i] = b
		}
		bar.SetWindowButtons(maximize, kids...)
		r.Layout()
		areas := w.TitleBarAreas()
		if len(areas) != 1+len(buttons) {
			t.Fatalf("areas %v, want the bar's and %d buttons'", areas, len(buttons))
		}
		end := 400.0
		for i := len(buttons) - 1; i >= 0; i-- {
			rc := buttons[i].WindowRect()
			if rc.W <= 0 || rc.X+rc.W != end {
				t.Errorf("button %d at %v, want its right end at %v", i, rc, end)
			}
			end = rc.X
			want := window.TitleBarArea{Rect: rc, Part: window.TitleBarClient}
			if Widget(buttons[i]) == maximize {
				want.Part = window.TitleBarMaximize
			}
			if areas[i+1] != want {
				t.Errorf("button %d's area %v, want %v", i, areas[i+1], want)
			}
		}
	}
	mini, maxi, closer := bar.WindowButtons()
	a, b, c := own(), own(), own()
	check(b, a, b, c)
	if closer.Root() != nil {
		t.Error("the bar's own close button is still in the Root")
	}
	check(nil, a, c)
	check(nil)
	if !bar.buttons.Hidden() {
		t.Error("the empty row of buttons still takes a gap")
	}
	check(maxi, closer, a, maxi) // some of each, in another order
	check(maxi, mini, maxi, closer)

	bar.SetWindowButtons(b, a, b, c)
	bar.SetChildren(NewLabel("Other")) // keeps them
	r.Layout()
	if b.Root() != r || b.WindowRect().X+b.WindowRect().W != c.WindowRect().X {
		t.Errorf("SetChildren lost the app's buttons: %v %v", b.WindowRect(), c.WindowRect())
	}
	r.SetStrings(Strings{Close: "Schließen"})
	if c.Label != "Own" || closer.Label != "Schließen" {
		t.Errorf("after SetStrings: own button %q, the bar's %q", c.Label, closer.Label)
	}
}

// The bar has the window buttons that KDE's settings name, where they name
// them, and an app can override that.
func TestTitleBarButtonSide(t *testing.T) {
	const width = 400.0
	for _, c := range []struct {
		name, kwinrc string
		own          bool
		side         ButtonSide
		show         []window.TitleButton
		pad          float64
		rtl          bool
		left, right  string // m, M, x and an app's a, b
	}{
		{name: "KDE as it comes", right: "mMx", pad: 8},
		{name: "left", kwinrc: "ButtonsOnLeft=XIA\nButtonsOnRight=\n", left: "xmM", pad: 8},
		{name: "both", kwinrc: "ButtonsOnLeft=X\nButtonsOnRight=IA\n", left: "x", right: "mM", pad: 8},
		{name: "close only", kwinrc: "ButtonsOnLeft=\nButtonsOnRight=X\n", right: "x", pad: 8},
		{name: "none", kwinrc: "ButtonsOnLeft=M\nButtonsOnRight=H\n", pad: 8},
		{name: "left, right to left", kwinrc: "ButtonsOnLeft=XIA\nButtonsOnRight=\n", rtl: true, right: "Mmx", pad: 8},
		{name: "left, padded bar", kwinrc: "ButtonsOnLeft=XIA\nButtonsOnRight=\n", left: "xmM", pad: 20},
		{name: "own on KDE as it comes", own: true, right: "ab", pad: 8},
		{name: "own at the left", kwinrc: "ButtonsOnLeft=X\nButtonsOnRight=IA\n", own: true, left: "ab", pad: 8},
		{name: "own forced to the end", kwinrc: "ButtonsOnLeft=X\n", own: true, side: ButtonsAtEnd, right: "ab", pad: 8},
		{name: "forced to the start", side: ButtonsAtStart, left: "xmM", pad: 8},
		{name: "forced to the end", kwinrc: "ButtonsOnLeft=X\nButtonsOnRight=\n", side: ButtonsAtEnd, right: "mMx", pad: 8},
		{name: "two of them", show: []window.TitleButton{window.TitleButtonClose, window.TitleButtonMinimize}, right: "mx", pad: 8},
		{name: "two, left", kwinrc: "ButtonsOnLeft=X\nButtonsOnRight=IA\n", show: []window.TitleButton{window.TitleButtonMinimize, window.TitleButtonClose}, left: "xm", pad: 8},
		{name: "one the desktop has not", kwinrc: "ButtonsOnRight=X\n", show: []window.TitleButton{window.TitleButtonMaximize}, right: "M", pad: 8},
		{name: "fixed look", kwinrc: "ButtonsOnRight=X\n", side: ButtonsAtStart, show: []window.TitleButton{window.TitleButtonMinimize, window.TitleButtonClose}, left: "xm", pad: 8},
		{name: "chosen none", show: []window.TitleButton{}, pad: 8},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("XDG_CURRENT_DESKTOP", "KDE")
			t.Setenv("XDG_CONFIG_HOME", dir)
			t.Setenv("XDG_CONFIG_DIRS", dir)
			if err := os.WriteFile(filepath.Join(dir, "kwinrc"), []byte("[org.kde.kdecoration2]\n"+c.kwinrc), 0o600); err != nil {
				t.Fatal(err)
			}
			app := titleBarX11App(t)
			w, err := app.NewWindow(window.Options{Title: "T", Width: width, Height: 100, CustomTitleBar: true})
			if err != nil {
				t.Fatal(err)
			}
			r := NewRoot(w, testTheme(t, Light))
			label := NewLabel("Notes")
			bar := NewTitleBar(label)
			bar.ButtonSide, bar.Buttons, bar.Padding.Left = c.side, c.show, c.pad
			if c.rtl {
				bar.SetDirection(DirRTL)
			}
			names := map[byte]*Button{}
			names['m'], names['M'], names['x'] = bar.WindowButtons()
			if c.own {
				names['a'], names['b'] = WithSize(NewIconButton(closeIcon, "a", nil), 30, 30), WithSize(NewIconButton(closeIcon, "b", nil), 30, 30)
				bar.SetWindowButtons(names['b'], names['a'], names['b'])
			}
			r.SetContent(Column(bar, NewLabel("body")))
			r.Layout()
			if r.needLayout {
				r.Layout()
				if r.needLayout {
					t.Error("the layout does not settle")
				}
			}
			var want []window.TitleBarArea
			row := func(x float64, buttons string) float64 {
				for i := range len(buttons) {
					b := names[buttons[i]]
					rc := b.WindowRect()
					if b.Root() != r || rc.X != x || rc.W <= 0 {
						t.Errorf("button %c at %v, want x %v", buttons[i], rc, x)
					}
					part := window.TitleBarClient
					if buttons[i] == 'M' || buttons[i] == 'b' {
						part = window.TitleBarMaximize
					}
					want = append(want, window.TitleBarArea{Rect: rc, Part: part})
					x += rc.W
				}
				return x
			}
			end := row(c.pad-8, c.left)
			if lr := label.WindowRect(); !c.rtl && (lr.X < end || c.left != "" && lr.X != end+8) {
				t.Errorf("label at %v, buttons end at %v", lr, end)
			}
			total := 0.0
			for i := range len(c.right) {
				total += names[c.right[i]].WindowRect().W
			}
			row(width-total, c.right)
			got := w.TitleBarAreas()
			if len(got) != 1+len(want) {
				t.Fatalf("areas %v, want the bar and %v", got, want)
			}
			for _, a := range want {
				if !slices.Contains(got[1:], a) {
					t.Errorf("no area %v in %v", a, got)
				}
			}
		})
	}
}

// The desktop's buttons may be known only later: the bar is laid out again.
func TestTitleBarButtonsEvent(t *testing.T) {
	app := titleBarX11App(t)
	w, err := app.NewWindow(window.Options{Title: "T", Width: 300, Height: 100, CustomTitleBar: true})
	if err != nil {
		t.Fatal(err)
	}
	r := NewRoot(w, testTheme(t, Light))
	r.SetContent(Column(NewTitleBar(NewLabel("Notes")), NewLabel("body")))
	r.Layout()
	told := false
	r.OnEvent = func(e window.Event) { _, told = e.(window.TitleButtonsEvent) }
	r.Handle(window.TitleButtonsEvent{})
	if !r.needLayout || !told {
		t.Errorf("layout asked for %v, app told %v", r.needLayout, told)
	}
}

func TestTitleBarWithoutCustomTitleBar(t *testing.T) {
	app := titleBarX11App(t)
	w, err := app.NewWindow(window.Options{Title: "T", Width: 300, Height: 200})
	if err != nil {
		t.Fatal(err)
	}
	r := NewRoot(w, testTheme(t, Light))
	bar := NewTitleBar(NewLabel("Plain"))
	r.SetContent(Column(bar, NewLabel("body")))
	r.Layout()
	if !bar.buttons.Hidden() || len(w.TitleBarAreas()) != 0 {
		t.Errorf("an ordinary window: buttons hidden %v, areas %v", bar.buttons.Hidden(), w.TitleBarAreas())
	}
	if got := bar.Items(); len(got) != 1 {
		t.Errorf("Items %v", got)
	}
	bar.Add(NewButton("x", nil))
	if got := bar.Items(); len(got) != 2 || bar.Children()[len(bar.Children())-1] != Widget(bar.buttons) {
		t.Errorf("Add did not keep the buttons last: %v", bar.Children())
	}
}

// The bar becomes an ordinary row and a title bar again with the window's
// decorations, by the TitleBarEvent alone.
func TestTitleBarFollowsDecorations(t *testing.T) {
	app := titleBarX11App(t)
	w, err := app.NewWindow(window.Options{Title: "T", Width: 300, Height: 200, CustomTitleBar: true, Undecorated: true})
	if err != nil {
		t.Fatal(err)
	}
	r := NewRoot(w, testTheme(t, Light))
	bar := NewTitleBar(NewLabel("Notes"))
	r.SetContent(Column(bar, NewLabel("body")))
	var seen []bool
	r.OnEvent = func(ev window.Event) {
		if e, ok := ev.(window.TitleBarEvent); ok {
			seen = append(seen, e.Custom)
		}
	}
	check := func(what string, custom bool) {
		t.Helper()
		for ev := range app.PollTimeout(0) {
			r.Handle(ev)
		}
		r.Layout()
		// The areas may stay while they count for nothing.
		if bar.buttons.Hidden() == custom || custom && len(w.TitleBarAreas()) == 0 {
			t.Errorf("%s: buttons hidden %v, areas %v", what, bar.buttons.Hidden(), w.TitleBarAreas())
		}
	}
	check("opened without", false)
	w.SetDecorated(true)
	check("on", true)
	w.SetDecorated(false)
	check("off", false)
	if len(seen) != 2 || !seen[0] || seen[1] {
		t.Errorf("OnEvent got %v, want on and off", seen)
	}
}

// A layer drawn inside the window over the bar (a toast, an in-window
// dialog or menu) is a client area after the bar's own, so presses on
// it reach it; it leaves the areas when popped, and a layer away from
// the bar is not listed.
func TestTitleBarAreasLayers(t *testing.T) {
	app := titleBarX11App(t)
	w, err := app.NewWindow(window.Options{Title: "T", Width: 400, Height: 300, CustomTitleBar: true})
	if err != nil {
		t.Fatal(err)
	}
	r := NewRoot(w, testTheme(t, Light))
	bar := NewTitleBar(NewLabel("Notes"))
	r.SetContent(Column(bar, NewLabel("body")))
	r.Layout()
	n := len(w.TitleBarAreas())

	over := &Layer{Widget: NewLabel("Saved"), Pos: gfx.Point{X: 100, Y: 4}, Overlay: true}
	below := &Layer{Widget: NewLabel("Below"), Pos: gfx.Point{X: 100, Y: 200}, Overlay: true}
	r.Push(over)
	r.Push(below)
	r.Layout()
	areas := w.TitleBarAreas()
	if len(areas) != n+1 {
		t.Fatalf("%d areas with a layer over the bar, want %d: %v", len(areas), n+1, areas)
	}
	if a := areas[n]; a.Part != window.TitleBarClient || a.Rect != over.Widget.WidgetBase().WindowRect() {
		t.Errorf("layer area %v, want client %v", a, over.Widget.WidgetBase().WindowRect())
	}
	r.Pop(over)
	if got := len(w.TitleBarAreas()); got != n {
		t.Errorf("%d areas after Pop, want %d", got, n)
	}
}

// A hidden bar (itself or through an ancestor) and a bar taken out of
// the Root take their areas off the window; shown again, the bar gives
// them back (#312).
func TestTitleBarHiddenOrRemovedDropsAreas(t *testing.T) {
	app := titleBarX11App(t)
	w, err := app.NewWindow(window.Options{Title: "T", Width: 400, Height: 300, CustomTitleBar: true})
	if err != nil {
		t.Fatal(err)
	}
	r := NewRoot(w, testTheme(t, Light))
	bar := NewTitleBar(NewLabel("Notes"), NewSpacer())
	body := NewButton("top button", nil)
	box := Column(bar)
	r.SetContent(Column(box, body))
	r.Layout()
	if len(w.TitleBarAreas()) == 0 {
		t.Fatal("no areas from the shown bar")
	}
	bar.SetHidden(true) // the app hides its bar in fullscreen
	r.Layout()
	if a := w.TitleBarAreas(); len(a) != 0 {
		t.Errorf("hidden bar: window still has areas %v", a)
	}
	bar.SetHidden(false)
	r.Layout()
	if len(w.TitleBarAreas()) == 0 {
		t.Error("shown again: no areas")
	}
	box.SetHidden(true)
	r.Layout()
	if a := w.TitleBarAreas(); len(a) != 0 {
		t.Errorf("hidden ancestor: window still has areas %v", a)
	}
	box.SetHidden(false)
	r.Layout()
	if len(w.TitleBarAreas()) == 0 {
		t.Error("ancestor shown again: no areas")
	}
	r.SetContent(Column(body)) // bar removed
	r.Layout()
	if a := w.TitleBarAreas(); len(a) != 0 {
		t.Errorf("removed bar: window still has areas %v", a)
	}
}

// TestTitleBarMovedToOtherRoot: a bar moved from Root A to Root B keeps
// its areas when A next lays out, so B's window still follows layers
// over it (#336).
func TestTitleBarMovedToOtherRoot(t *testing.T) {
	app := titleBarX11App(t)
	wa, err := app.NewWindow(window.Options{Title: "A", Width: 400, Height: 300, CustomTitleBar: true})
	if err != nil {
		t.Fatal(err)
	}
	wb, err := app.NewWindow(window.Options{Title: "B", Width: 400, Height: 300, CustomTitleBar: true})
	if err != nil {
		t.Fatal(err)
	}
	ra, rb := NewRoot(wa, testTheme(t, Light)), NewRoot(wb, testTheme(t, Light))
	bar := NewTitleBar(NewLabel("Notes"))
	ra.SetContent(Column(bar, NewLabel("a")))
	ra.Layout()
	if len(wa.TitleBarAreas()) == 0 {
		t.Fatal("A: no title bar areas")
	}
	rb.SetContent(Column(bar, NewLabel("b"))) // the bar moves to B
	rb.Layout()
	n := len(wb.TitleBarAreas())
	over := &Layer{Widget: NewLabel("Saved"), Pos: gfx.Point{X: 100, Y: 4}, Overlay: true}
	rb.Push(over)
	rb.Layout()
	if got := len(wb.TitleBarAreas()); got != n+1 {
		t.Fatalf("B: %d areas with the layer over the bar, want %d", got, n+1)
	}
	ra.Layout() // A's first layout since the bar left
	if got := len(wa.TitleBarAreas()); got != 0 {
		t.Errorf("A: %d areas after the bar left, want 0", got)
	}
	rb.Pop(over)
	if got := len(wb.TitleBarAreas()); got != n {
		t.Errorf("B: %d areas after Pop, want %d", got, n)
	}
}
