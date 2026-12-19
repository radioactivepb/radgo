//go:build linux

package widget

import (
	"path/filepath"
	"testing"

	"git.radon.win/radon/radui-go/v2/internal/x11/x11test"
	"git.radon.win/radon/radui-go/v2/window"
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
