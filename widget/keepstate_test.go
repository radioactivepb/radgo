package widget

import (
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"

	"git.radon.win/radon/radlib-go/v2/app/settings"
	"git.radon.win/radon/radlib-go/v2/encoding/toml"
	"git.radon.win/radon/radlib-go/v2/sys/dirs"
	"git.radon.win/radon/radui-go/v2/gfx"
	"git.radon.win/radon/radui-go/v2/window"
)

// keepFakeWindow stands in for a *window.Window: SetSize, SetMaximized
// and SetFullscreen take effect at once, as a window manager would
// grant them.
type keepFakeWindow struct {
	w, h    int
	state   window.WindowState
	mon     window.Monitor
	monOK   bool
	sizeSet int
	// pos is the frame's top left when posOK (not on Wayland); sets
	// counts SetScreenPosition calls and setOn is the last one's
	// monitor.
	x, y  int
	posOK bool
	sets  int
	setOn window.Monitor
}

func (f *keepFakeWindow) Size() (int, int)                 { return f.w, f.h }
func (f *keepFakeWindow) State() window.WindowState        { return f.state }
func (f *keepFakeWindow) SetSize(w, h int) error           { f.w, f.h = w, h; f.sizeSet++; return nil }
func (f *keepFakeWindow) SetMaximized(on bool)             { f.state.Maximized = on }
func (f *keepFakeWindow) SetFullscreen(on bool)            { f.state.Fullscreen = on }
func (f *keepFakeWindow) Monitor() (window.Monitor, bool)  { return f.mon, f.monOK }
func (f *keepFakeWindow) ScreenPosition() (int, int, bool) { return f.x, f.y, f.posOK }
func (f *keepFakeWindow) setScreenPositionOn(x, y int, m window.Monitor) bool {
	if !f.posOK {
		return false
	}
	f.x, f.y, f.setOn = x, y, m
	f.sets++
	return true
}

func TestKeepStateWindow(t *testing.T) {
	r, _ := newTestRoot(t, 200, 100, nil)
	fw := &keepFakeWindow{w: 640, h: 480}
	k := NewStateKeeper(SavedState{Window: SavedWindow{Width: 900, Height: 700, Maximized: true}})
	k.attachWindow(r, fw)
	if fw.w != 900 || fw.h != 700 || !fw.state.Maximized {
		t.Fatalf("restored %dx%d %+v, want 900x700 maximized", fw.w, fw.h, fw.state)
	}
	// While maximized, resizes are the window manager's and not kept.
	fw.w, fw.h = 1920, 1080
	r.Handle(window.ResizeEvent{Width: 1920, Height: 1080})
	if got := k.State().Window; got != (SavedWindow{Width: 900, Height: 700, Maximized: true}) {
		t.Errorf("maximized: %+v", got)
	}
	// Restored and resized by the user: the new normal size is kept.
	fw.state = window.WindowState{}
	r.Handle(window.StateEvent{State: fw.state})
	fw.w, fw.h = 800, 600
	r.Handle(window.ResizeEvent{Width: 800, Height: 600})
	if got := k.State().Window; got != (SavedWindow{Width: 800, Height: 600}) {
		t.Errorf("normal: %+v", got)
	}
	fw.state.Fullscreen = true
	fw.w, fw.h = 1920, 1080
	r.Handle(window.ResizeEvent{Width: 1920, Height: 1080})
	if got := k.State().Window; got != (SavedWindow{Width: 800, Height: 600, Fullscreen: true}) {
		t.Errorf("fullscreen: %+v", got)
	}
}

func TestKeepStateWindowFitsMonitor(t *testing.T) {
	r, _ := newTestRoot(t, 200, 100, nil)
	fw := &keepFakeWindow{w: 640, h: 480, monOK: true,
		mon: window.Monitor{WorkArea: gfx.Rect{W: 1366, H: 740}}}
	NewStateKeeper(SavedState{Window: SavedWindow{Width: 2400, Height: 1300}}).attachWindow(r, fw)
	if fw.w != 1366 || fw.h != 740 {
		t.Errorf("size %dx%d, want the work area 1366x740", fw.w, fw.h)
	}
	// The saved size already matches: no request.
	fw = &keepFakeWindow{w: 640, h: 480}
	NewStateKeeper(SavedState{Window: SavedWindow{Width: 640, Height: 480}}).attachWindow(r, fw)
	if fw.sizeSet != 0 {
		t.Errorf("SetSize called %d times for the size the window has", fw.sizeSet)
	}
}

func TestKeepStateWindowBadValues(t *testing.T) {
	r, _ := newTestRoot(t, 200, 100, nil)
	for _, s := range []SavedWindow{{Width: -5, Height: 300}, {Width: 300}, {Width: 1 << 20, Height: 400}} {
		fw := &keepFakeWindow{w: 640, h: 480}
		NewStateKeeper(SavedState{Window: s}).attachWindow(r, fw)
		if fw.sizeSet != 0 || fw.w != 640 {
			t.Errorf("%+v: resized to %dx%d", s, fw.w, fw.h)
		}
		o := window.Options{Width: 10, Height: 20}
		s.Apply(&o)
		if o.Width != 10 || o.Height != 20 {
			t.Errorf("%+v: Apply set %dx%d", s, o.Width, o.Height)
		}
	}
	o := window.Options{}
	SavedWindow{Width: 1000, Height: 800}.Apply(&o)
	if o.Width != 1000 || o.Height != 800 {
		t.Errorf("Apply: %dx%d", o.Width, o.Height)
	}
}

func TestKeepStateWidgets(t *testing.T) {
	split := NewSplitView(Horizontal, NewLabel("a"), NewLabel("b"))
	tabs := NewTabs().AddTab("One", NewLabel("1")).AddTab("Two", NewLabel("2")).AddTab("Three", NewLabel("3"))
	table := NewTable([]TableColumn{{Title: "Name"}, {Title: "Size"}}, 3, func(r, c int) string { return "" })
	var sorted []int
	table.OnSort = func(col int, asc bool) { sorted = append(sorted, col) }

	saved := SavedState{
		Splits: map[string]float64{"main": 0.25, "gone": 0.9},
		Tabs:   map[string]int{"pages": 2},
		Tables: map[string]SavedTable{"files": {Widths: []float64{120, 0}, Sorted: true, SortColumn: 1}},
	}
	k := NewStateKeeper(saved)
	saved.Splits["main"] = 0.75 // the keeper has its own copy
	k.Split("main", split)
	k.Tabs("pages", tabs)
	k.Table("files", table)
	if split.Ratio != 0.25 || tabs.Selected() != 2 {
		t.Errorf("ratio %v, tab %d", split.Ratio, tabs.Selected())
	}
	if table.Columns[0].Width != 120 || table.Columns[1].Width != 0 {
		t.Errorf("widths %+v", table.Columns)
	}
	if col, asc := table.SortColumn(); col != 1 || asc || !reflect.DeepEqual(sorted, []int{1}) {
		t.Errorf("sort %d %v, OnSort %v", col, asc, sorted)
	}

	split.SetRatio(0.4)
	tabs.Select(0)
	table.Columns[1].Width = 80
	table.SetSortColumn(0, true)
	got := k.State()
	want := SavedState{
		Splits: map[string]float64{"main": 0.4, "gone": 0.9},
		Tabs:   map[string]int{"pages": 0},
		Tables: map[string]SavedTable{"files": {Widths: []float64{120, 80}, Shown: []bool{true, true}, Sorted: true, SortColumn: 0, Ascending: true}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("State:\n got %+v\nwant %+v", got, want)
	}
}

func TestKeepStateBadWidgetValues(t *testing.T) {
	split := NewSplitView(Vertical, NewLabel("a"), NewLabel("b"))
	tabs := NewTabs().AddTab("One", NewLabel("1"))
	table := NewTable([]TableColumn{{Title: "A", Width: 50}, {Title: "B", Width: 60}}, 0, func(r, c int) string { return "" })
	table.OnSort = func(int, bool) { t.Error("OnSort called for a bad column") }
	k := NewStateKeeper(SavedState{
		Splits: map[string]float64{"s": math.NaN()},
		Tabs:   map[string]int{"t": 7},
		Tables: map[string]SavedTable{"tb": {Widths: []float64{-1, math.Inf(1)}, Sorted: true, SortColumn: 9}},
	})
	k.Split("s", split)
	k.Tabs("t", tabs)
	k.Table("tb", table)
	if split.Ratio != 0.5 || tabs.Selected() != 0 || table.Columns[0].Width != 50 || table.Columns[1].Width != 60 {
		t.Errorf("bad values applied: ratio %v tab %d cols %+v", split.Ratio, tabs.Selected(), table.Columns)
	}
	if col, _ := table.SortColumn(); col != -1 {
		t.Errorf("sort column %d", col)
	}
	// A column count that does not match leaves the widths alone.
	k = NewStateKeeper(SavedState{Tables: map[string]SavedTable{"tb": {Widths: []float64{10}}}})
	k.Table("tb", table)
	if table.Columns[0].Width != 50 {
		t.Errorf("width %v from a one-column save", table.Columns[0].Width)
	}
	split2 := NewSplitView(Vertical, NewLabel("a"), NewLabel("b"))
	NewStateKeeper(SavedState{Splits: map[string]float64{"s": 7}}).Split("s", split2)
	if split2.Ratio != 1 {
		t.Errorf("ratio %v, want clamped to 1", split2.Ratio)
	}
}

// keepTreeKids is a small file tree; "loop" lists its own parent, a
// cycle restoring must survive.
var keepTreeKids = map[string][]string{
	"/":            {"/home", "/etc"},
	"/home":        {"/home/a", "/home/b"},
	"/home/a":      {"/home/a/docs"},
	"/home/a/docs": nil,
	"/etc":         {"/etc/loop"},
	"/etc/loop":    {"/etc"},
}

func TestKeepStateTree(t *testing.T) {
	tree := NewTree([]string{"/"}, func(n string) []string { return keepTreeKids[n] }, func(n string) string { return n })
	var expanded []string
	tree.OnExpand = func(n string, open bool) { expanded = append(expanded, n) }
	id := func(n string) string { return "id:" + n }
	k := NewStateKeeper(SavedState{Trees: map[string][]string{
		// /home/a is not restored: its parent /home was collapsed.
		"files": {"id:/", "id:/home/a", "id:/etc", "id:/etc/loop", "id:/missing"},
	}})
	KeepTree(k, "files", tree, id)
	for n, want := range map[string]bool{"/": true, "/etc": true, "/etc/loop": true, "/home": false, "/home/a": false} {
		if tree.Expanded(n) != want {
			t.Errorf("Expanded(%q) = %v, want %v", n, !want, want)
		}
	}
	if len(expanded) != 3 {
		t.Errorf("OnExpand for %v, want 3 nodes", expanded)
	}
	if len(tree.flat) != 5 { // /, /home, /etc, /etc/loop, and /etc again as a leaf
		t.Error("rows not rebuilt")
	}
	tree.SetExpanded("/etc/loop", false)
	tree.SetExpanded("/home", true)
	if got, want := k.State().Trees["files"], []string{"id:/", "id:/etc", "id:/home"}; !reflect.DeepEqual(got, want) {
		t.Errorf("State: %v, want %v", got, want)
	}
}

func TestKeepStateTreeCap(t *testing.T) {
	kids := func(n int) []int {
		if n == 0 {
			out := make([]int, MaxSavedTreeNodes+10)
			for i := range out {
				out[i] = i + 1
			}
			return out
		}
		return []int{-n}
	}
	tree := NewTree([]int{0}, kids, nil)
	k := NewStateKeeper(SavedState{})
	KeepTree(k, "big", tree, strconv.Itoa)
	for i := 0; i <= MaxSavedTreeNodes+10; i++ {
		tree.expanded[i] = true
	}
	if n := len(k.State().Trees["big"]); n != MaxSavedTreeNodes {
		t.Errorf("%d ids saved, want %d", n, MaxSavedTreeNodes)
	}
}

// TestKeepStateSettings saves a SavedState with radlib's app/settings in
// a temporary folder and reads it back, as an app would between
// launches.
func TestKeepStateSettings(t *testing.T) {
	type prefs struct {
		Theme  string     `toml:"theme"`
		Layout SavedState `toml:"layout"`
	}
	path := filepath.Join(t.TempDir(), "settings.toml")
	opt := &settings.Options{Path: path, System: []string{}}
	want := SavedState{
		Window: SavedWindow{Width: 1024, Height: 700, Maximized: true, Positioned: true, X: -20, Y: 40, Monitor: "DP-1"},
		Splits: map[string]float64{"main": 0.3},
		Tabs:   map[string]int{"pages": 1},
		Tables: map[string]SavedTable{
			"files": {Widths: []float64{200, 0, 90.5}, Shown: []bool{true, false, true}, Sorted: true, SortColumn: 2},
			"old":   {Widths: []float64{50}}, // saved before 2.1: no shown key
		},
		Trees: map[string][]string{"nav": {"/home", "/home/a"}},
	}
	st, err := settings.Open(dirs.App{}, prefs{Theme: "light"}, opt)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Update(func(p *prefs) { p.Layout = want }); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	st, err = settings.Open(dirs.App{}, prefs{Theme: "light"}, opt)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if got := st.Get().Layout; !reflect.DeepEqual(got, want) {
		b, _ := os.ReadFile(path)
		t.Errorf("read back\n got %+v\nwant %+v\nfile:\n%s", got, want, b)
	}
}

// TestKeepStateTOML decodes a hand-edited file with values of the wrong
// kind for some keys: decoding fails as a whole (settings then moves
// the file aside), it never panics.
func TestKeepStateTOML(t *testing.T) {
	var s SavedState
	in := "[window]\nwidth = 800\nheight = 600\n[splits]\nmain = 0.5\n[tables.files]\nwidths = [1, 2]\nsorted = true\nsort-column = 1\n"
	if err := toml.Unmarshal([]byte(in), &s); err != nil {
		t.Fatal(err)
	}
	if s.Window.Width != 800 || s.Splits["main"] != 0.5 || s.Tables["files"].SortColumn != 1 || s.Tables["files"].Shown != nil {
		t.Errorf("decoded %+v", s)
	}
	if err := toml.Unmarshal([]byte("[tabs]\npages = \"two\"\n"), &s); err == nil {
		t.Error("a string tab index decoded")
	}
}

// keepDeferredWindow is a keepFakeWindow whose SetSize is only recorded,
// as a real window manager answers it later with a ResizeEvent.
type keepDeferredWindow struct {
	keepFakeWindow
	askW, askH int
}

func (f *keepDeferredWindow) SetSize(w, h int) error { f.askW, f.askH = w, h; f.sizeSet++; return nil }

func TestKeepStateWindowDeferredSize(t *testing.T) {
	r, _ := newTestRoot(t, 200, 100, nil)
	fw := &keepDeferredWindow{keepFakeWindow: keepFakeWindow{w: 640, h: 480}}
	want := SavedWindow{Width: 900, Height: 700, Maximized: true}
	k := NewStateKeeper(SavedState{Window: want})
	k.attachWindow(r, fw)
	if fw.askW != 900 || fw.askH != 700 {
		t.Fatalf("asked %dx%d, want 900x700", fw.askW, fw.askH)
	}
	// Maximize is granted before the size request: the window still
	// reports its old size.
	r.Handle(window.StateEvent{State: fw.state})
	if got := k.State().Window; got != want {
		t.Fatalf("before any resize: %+v, want %+v", got, want)
	}
	fw.w, fw.h = 1920, 1080
	r.Handle(window.ResizeEvent{Width: 1920, Height: 1080})
	if got := k.State().Window; got != want {
		t.Fatalf("maximized: %+v, want %+v", got, want)
	}
	// Unmaximized: the state arrives before the resize to the size asked.
	fw.state = window.WindowState{}
	r.Handle(window.StateEvent{State: fw.state})
	if got := k.State().Window; got != (SavedWindow{Width: 900, Height: 700}) {
		t.Fatalf("restored, before resize: %+v", got)
	}
	fw.w, fw.h = 900, 700
	r.Handle(window.ResizeEvent{Width: 900, Height: 700})
	if got := k.State().Window; got != (SavedWindow{Width: 900, Height: 700}) {
		t.Fatalf("restored: %+v", got)
	}
}

// A state change with no resize still updates the kept size: here a
// window opened tiled becomes normal at the same size.
func TestKeepStateWindowStateOnly(t *testing.T) {
	r, _ := newTestRoot(t, 200, 100, nil)
	fw := &keepFakeWindow{w: 640, h: 480, state: window.WindowState{Tiled: true}}
	k := NewStateKeeper(SavedState{})
	k.attachWindow(r, fw)
	if got := k.State().Window; got != (SavedWindow{}) {
		t.Fatalf("tiled: %+v", got)
	}
	fw.state = window.WindowState{}
	r.Handle(window.StateEvent{State: fw.state})
	if got := k.State().Window; got != (SavedWindow{Width: 640, Height: 480}) {
		t.Errorf("after StateEvent: %+v, want 640x480", got)
	}
}

// Some window managers send the resize to the maximized size before the
// state that explains it; the normal size from before is kept.
func TestKeepStateWindowResizeBeforeState(t *testing.T) {
	r, _ := newTestRoot(t, 200, 100, nil)
	fw := &keepFakeWindow{w: 800, h: 600}
	k := NewStateKeeper(SavedState{})
	k.attachWindow(r, fw)
	fw.w, fw.h = 1920, 1080
	r.Handle(window.ResizeEvent{Width: 1920, Height: 1080})
	fw.state.Maximized = true
	r.Handle(window.StateEvent{State: fw.state})
	if got := k.State().Window; got != (SavedWindow{Width: 800, Height: 600, Maximized: true}) {
		t.Errorf("%+v, want 800x600 maximized", got)
	}
}

// TestKeepStateTableHidden keeps which columns are hidden, and the
// width a hidden column comes back at.
func TestKeepStateTableHidden(t *testing.T) {
	cols := func() []TableColumn {
		return []TableColumn{{Title: "Name", NoHide: true}, {Title: "Size", Width: 80}, {Title: "Kind", Width: 100, Hidden: true}}
	}
	table := NewTable(cols(), 3, func(r, c int) string { return "" })
	k := NewStateKeeper(SavedState{})
	k.Table("files", table)
	table.ShowColumn(1, false)
	table.ShowColumn(2, true)
	table.Columns[2].Width = 120
	got := k.State().Tables["files"]
	want := SavedTable{Widths: []float64{0, 80, 120}, Shown: []bool{true, false, true}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("saved %+v, want %+v", got, want)
	}

	// The next launch: Size hidden at 80, Kind shown at 120.
	table = NewTable(cols(), 3, func(r, c int) string { return "" })
	NewStateKeeper(SavedState{Tables: map[string]SavedTable{"files": got}}).Table("files", table)
	if c := table.Columns; c[0].Hidden || !c[1].Hidden || c[1].Width != 80 || c[2].Hidden || c[2].Width != 120 {
		t.Errorf("restored %+v", c)
	}

	// State saved before 2.1 (no Shown), of the wrong length, hiding
	// every column, or hiding a NoHide column leaves the app's choice.
	for _, shown := range [][]bool{nil, {true}, {false, false, false}, {false, true, false}} {
		table = NewTable(cols(), 3, func(r, c int) string { return "" })
		NewStateKeeper(SavedState{Tables: map[string]SavedTable{"files": {Shown: shown}}}).Table("files", table)
		if c := table.Columns; c[0].Hidden || c[1].Hidden != false || c[2].Hidden != (shown == nil || len(shown) != 3 || !shown[2]) {
			t.Errorf("Shown %v: hidden %v %v %v", shown, c[0].Hidden, c[1].Hidden, c[2].Hidden)
		}
	}
}

// #330: a saved size over window's 16384 cap is not restored.
func TestSavedWindowApplyCap330(t *testing.T) {
	o := window.Options{Width: 640, Height: 480}
	SavedWindow{Width: 16385, Height: 900}.Apply(&o)
	if o.Width != 640 || o.Height != 480 {
		t.Errorf("a 16385 wide saved window was applied: %dx%d", o.Width, o.Height)
	}
	SavedWindow{Width: 16384, Height: 900}.Apply(&o)
	if o.Width != 16384 || o.Height != 900 {
		t.Errorf("a 16384 wide saved window was not applied: %dx%d", o.Width, o.Height)
	}
}
