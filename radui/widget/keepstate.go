package widget

import (
	"math"
	"slices"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/screenpos"
	"git.radon.win/radon/radgo/radui/window"
)

// SavedState is a window's placement and the layout of chosen widgets,
// as a StateKeeper captures and restores them, to keep between launches.
// It is plain data with toml tags, so it can be a field of an app's
// settings struct and saved with radlib's app/settings (see
// ExampleStateKeeper). The zero SavedState restores nothing.
//
// The maps are keyed by the names the app gives its widgets
// (StateKeeper.Split, StateKeeper.Panes and the rest). A file is user
// input: restoring ignores what does not fit (an unknown key, a tab
// past the last one, a width that is not a positive number) rather
// than failing.
type SavedState struct {
	// Window is the top-level window's placement.
	Window SavedWindow `toml:"window"`
	// Splits holds SplitView ratios, from 0 to 1.
	Splits map[string]float64 `toml:"splits"`
	// Tabs holds the index of each Tabs' shown page.
	Tabs map[string]int `toml:"tabs"`
	// Tables holds Table column widths and sorting.
	Tables map[string]SavedTable `toml:"tables"`
	// Trees holds the ids of each Tree's expanded nodes, sorted.
	Trees map[string][]string `toml:"trees"`
	// Panes holds Panes sizes and collapsed panes.
	Panes map[string]SavedPanes `toml:"panes"`
}

// SavedWindow is a top-level window's placement. The position and
// monitor are kept on X11, Windows and macOS; Wayland lets no app learn
// or choose where its window is, so there Positioned stays false and the
// compositor places the window.
type SavedWindow struct {
	// Width and Height are the content size in logical pixels while the
	// window was last normal (not maximized, fullscreen, tiled or
	// minimized), so a window closed maximized still comes back to its
	// normal size when the user restores it. Zero means unknown.
	Width  int `toml:"width"`
	Height int `toml:"height"`
	// Maximized and Fullscreen are the window's state.
	Maximized  bool `toml:"maximized"`
	Fullscreen bool `toml:"fullscreen"`
	// Positioned says X, Y and Monitor are known. X and Y are the top
	// left of the window's frame in desktop coordinates
	// (window.Window.ScreenPosition) while it was last normal; Monitor
	// is the name of the monitor it was on (window.Monitor.Name), which
	// may be empty. State saved before radui 2.1 has none of them.
	Positioned bool   `toml:"positioned,omitempty"`
	X          int    `toml:"x,omitempty"`
	Y          int    `toml:"y,omitempty"`
	Monitor    string `toml:"monitor,omitempty"`
}

// SavedTable is a Table's column widths, sorting, shown columns and
// column order.
type SavedTable struct {
	// Widths are TableColumn.Width, in logical pixels, one per column;
	// 0 is a column that shares the free room. Hidden columns are
	// included with the width they come back at when shown again.
	Widths []float64 `toml:"widths"`
	// Shown says which columns were shown (not TableColumn.Hidden), one
	// per column. It is empty in state saved before radui 2.1, which
	// leaves the columns as the app set them.
	Shown []bool `toml:"shown,omitempty"`
	// Sorted says the table showed a sort column; false means none.
	Sorted bool `toml:"sorted"`
	// SortColumn and Ascending are Table.SortColumn's, when Sorted.
	SortColumn int  `toml:"sort-column"`
	Ascending  bool `toml:"ascending"`
	// Order is Table.ColumnOrder, when the user has moved a column;
	// empty when the columns are in their own order, and in state
	// saved before radui 2.1.
	Order []int `toml:"order,omitempty"`
}

// SavedPanes is a Panes' layout.
type SavedPanes struct {
	// Sizes are Panes.Sizes, one per pane.
	Sizes []float64 `toml:"sizes"`
	// Collapsed says which panes were collapsed, one per pane.
	Collapsed []bool `toml:"collapsed"`
}

// Limits on what a StateKeeper restores from a SavedState: window sides
// column widths and pane sizes above these are ignored, and at most
// MaxSavedTreeNodes expanded nodes are captured per Tree.
const (
	MaxSavedWindowSide = 1 << 14 // logical pixels, window.Options' cap (#330)
	MaxSavedColumn     = 1 << 15 // logical pixels
	MaxSavedPane       = 1 << 15 // logical pixels, or a Fill pane's share
	MaxSavedTreeNodes  = 4096
	// MaxSavedWindowPos bounds a saved window position's coordinates,
	// in logical pixels either side of 0; MaxSavedMonitorName bounds a
	// saved monitor name, in bytes. Beyond either, the position is
	// ignored.
	MaxSavedWindowPos   = 1 << 14
	MaxSavedMonitorName = 256
)

// Apply sets o's Width and Height to the saved size, so the window opens
// at it, when the size is known and within MaxSavedWindowSide. Use it on
// the Options passed to window.App.NewWindow or AppOptions.Window, then
// StateKeeper.Window once the Root exists, which also restores the
// position: Options has no position, so the window opens where the
// window manager puts it and is then moved.
func (s SavedWindow) Apply(o *window.Options) {
	if s.sizeOK() {
		o.Width, o.Height = s.Width, s.Height
	}
}

// placement returns where to put a window of content size w×h saved
// as s, given the current monitors, and the monitor that is on, or ok
// false to leave the placement
// to the window manager. The saved position is used on the monitor of
// the saved name (the first such that the window overlaps, else the
// first), else on the monitor the window overlaps most; it is moved as
// little as needed to bring the window's top left, and as much of the
// window as fits, inside that monitor's work area, so a window saved on
// a monitor that has since shrunk or moved stays reachable (a top left
// up to frameSlack outside it, as Windows' invisible frame border puts
// it, is kept). A position
// on no current monitor, with no monitor of the saved name, is dropped.
func (s SavedWindow) placement(w, h int, ms []window.Monitor) (x, y int, m window.Monitor, ok bool) {
	if !s.Positioned || len(s.Monitor) > MaxSavedMonitorName ||
		s.X < -MaxSavedWindowPos || s.X > MaxSavedWindowPos || s.Y < -MaxSavedWindowPos || s.Y > MaxSavedWindowPos {
		return 0, 0, window.Monitor{}, false
	}
	r := gfx.Rect{X: float64(s.X), Y: float64(s.Y), W: float64(max(w, 1)), H: float64(max(h, 1))}
	var target *window.Monitor
	if s.Monitor != "" {
		for i := range ms {
			if ms[i].Name != s.Monitor {
				continue
			}
			if target == nil {
				target = &ms[i]
			}
			if overlap(r, ms[i].WorkArea) > 0 {
				target = &ms[i]
				break
			}
		}
	}
	if target == nil {
		best := 0.0
		for i := range ms {
			if a := overlap(r, ms[i].WorkArea); a > best {
				best, target = a, &ms[i]
			}
		}
	}
	if target == nil {
		return 0, 0, window.Monitor{}, false
	}
	wa := target.WorkArea
	clamp := func(v int, lo, size, span float64) int {
		hi := lo + size - min(span, size)
		// The frame's top left may lie a little outside the work area
		// without the visible window doing so: Windows 10 and later
		// count an invisible resize border of about 7 device pixels,
		// so a window snapped to the left edge reports x = -7/scale.
		// Leave such a position alone, or each restore would shift
		// the window by the border; one further out goes to the edge.
		f := float64(v)
		if f < lo && f >= lo-frameSlack && lo <= hi {
			return v
		}
		return int(math.Round(min(max(f, lo), hi)))
	}
	return clamp(s.X, wa.X, wa.W, r.W), clamp(s.Y, wa.Y, wa.H, r.H), *target, true
}

// frameSlack is how far, in logical pixels, a saved frame's top left
// may lie above or left of the work area and still be restored as it
// is (Windows' invisible resize border is 7 device pixels wide).
const frameSlack = 8

// overlap returns the area a and b share.
func overlap(a, b gfx.Rect) float64 {
	w := min(a.X+a.W, b.X+b.W) - max(a.X, b.X)
	h := min(a.Y+a.H, b.Y+b.H) - max(a.Y, b.Y)
	if w <= 0 || h <= 0 {
		return 0
	}
	return w * h
}

func (s SavedWindow) sizeOK() bool {
	return s.Width > 0 && s.Height > 0 && s.Width <= MaxSavedWindowSide && s.Height <= MaxSavedWindowSide
}

// keptWindow is the part of *window.Window a StateKeeper uses, so tests
// can stand in for a window.
type keptWindow interface {
	Size() (w, h int)
	State() window.WindowState
	SetSize(w, h int) error
	SetMaximized(bool)
	SetFullscreen(bool)
	Monitor() (window.Monitor, bool)
	ScreenPosition() (x, y int, ok bool)
	// setScreenPositionOn is window.Window.SetScreenPosition for a
	// position on monitor m (see internal/screenpos).
	setScreenPositionOn(x, y int, m window.Monitor) bool
}

// keptWin is a *window.Window as a keptWindow.
type keptWin struct{ *window.Window }

func (w keptWin) setScreenPositionOn(x, y int, m window.Monitor) bool {
	return screenpos.SetOn != nil && screenpos.SetOn(w.Window, m, x, y)
}

// StateKeeper restores a SavedState to a window and to widgets the app
// names, and captures their current state with State, typically when the
// window closes, to save for the next launch.
//
// Register each widget once it is built and filled (a Tabs after its
// pages are added, a Tree after its roots are set): registering
// restores its saved state at once. Use a StateKeeper on the UI
// goroutine.
//
// Make one with NewStateKeeper.
type StateKeeper struct {
	saved SavedState

	win      keptWindow
	monitors func() []window.Monitor // the desktop's monitors, for placing win
	normalW  int                     // last size seen while the window was normal
	normalH  int
	prevW    int // normalW and normalH before the last change to them
	prevH    int
	normal   bool // the window's state was normal at the last event
	// pending is set while a SetSize request from Window has not been
	// answered by a ResizeEvent at a normal state: until then the
	// requested size stands, as the window still reports its old one.
	pending bool
	// pos is the window's position and monitor while last normal
	// (Positioned false when unknown), and prevPos pos before the last
	// size change, put back with the size when that change turns out to
	// be the window manager's maximize or fullscreen.
	pos, prevPos SavedWindow

	splits map[string]*SplitView
	tabs   map[string]*Tabs
	tables map[string]*Table
	trees  map[string]func() []string
	panes  map[string]*Panes
}

// NewStateKeeper returns a keeper that restores saved. It keeps its own
// copy of the maps.
func NewStateKeeper(saved SavedState) *StateKeeper {
	return &StateKeeper{
		saved: SavedState{
			Window: saved.Window,
			Splits: cloneMap(saved.Splits),
			Tabs:   cloneMap(saved.Tabs),
			Tables: cloneMap(saved.Tables),
			Trees:  cloneMap(saved.Trees),
			Panes:  cloneMap(saved.Panes),
		},
		splits: map[string]*SplitView{},
		tabs:   map[string]*Tabs{},
		tables: map[string]*Table{},
		trees:  map[string]func() []string{},
		panes:  map[string]*Panes{},
	}
}

// cloneMap copies m, keeping nil as nil; slice values are shared, as
// nothing changes them in place.
func cloneMap[V any](m map[string]V) map[string]V {
	if m == nil {
		return nil
	}
	out := make(map[string]V, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// Window restores the saved placement to r's window and follows its
// size and state from then on. The saved size is applied when it
// differs from the window's (use SavedWindow.Apply as well, so the
// window opens at it), shrunk to fit the work area of the window's
// monitor where that is known. Where the platform can place windows
// (X11, Windows and macOS; not Wayland) the saved position is restored
// too, on the saved monitor when it is still connected, and moved as
// little as needed to keep the window inside a monitor's work area (see
// SavedWindow); a position on no current monitor is dropped. Then the
// window is maximized or made fullscreen as saved, on the monitor it
// was moved to. Each is a request the window manager may refuse. It
// does nothing when r's host is not a *window.Window. A second call
// replaces the first.
func (k *StateKeeper) Window(r *Root) {
	w, ok := r.host.(*window.Window)
	if !ok {
		return
	}
	k.monitors = func() []window.Monitor {
		ms, _ := w.App().Monitors()
		return ms
	}
	k.attachWindow(r, keptWin{w})
}

func (k *StateKeeper) attachWindow(r *Root, w keptWindow) {
	k.win = w
	r.keepWindow = k.windowChanged
	k.normalW, k.normalH, k.prevW, k.prevH = 0, 0, 0, 0
	k.normal, k.pending = false, false
	k.pos, k.prevPos = SavedWindow{}, SavedWindow{}
	s := k.saved.Window
	var ms []window.Monitor
	if k.monitors != nil {
		ms = k.monitors()
	}
	width, height := w.Size()
	if s.sizeOK() {
		width, height = s.Width, s.Height
	}
	m, monOK := w.Monitor()
	x, y, target, placed := s.placement(width, height, ms)
	if placed {
		m, monOK = target, true
	}
	if s.sizeOK() {
		if monOK && m.WorkArea.W > 0 && m.WorkArea.H > 0 {
			width = min(width, int(m.WorkArea.W))
			height = min(height, int(m.WorkArea.H))
		}
		if cw, ch := w.Size(); cw != width || ch != height {
			// A request: the new size comes later in a ResizeEvent, if
			// at all, so keep the requested one until then.
			k.pending = w.SetSize(width, height) == nil
		}
		k.normalW, k.normalH = width, height
	}
	if placed && !w.setScreenPositionOn(x, y, target) {
		placed = false
	}
	k.windowChanged(false)
	if placed {
		// The move, like the resize, may be answered later.
		k.pos = SavedWindow{Positioned: true, X: x, Y: y, Monitor: target.Name}
	}
	if s.Maximized {
		w.SetMaximized(true)
	}
	if s.Fullscreen {
		w.SetFullscreen(true)
	}
}

// windowChanged records the window's size and position while it is
// normal. The Root calls it on each ResizeEvent (resize true) and
// StateEvent of its window.
//
// Some window managers (seen with X11 and Wayland compositors) send the
// resize to the maximized or fullscreen size before the state that
// explains it, so that size is first taken for a normal one. When a
// state change from normal finds the window at the size just recorded,
// the size and position from before that resize are put back.
func (k *StateKeeper) windowChanged(resize bool) {
	if k.win == nil {
		return
	}
	st := k.win.State()
	wasNormal := k.normal
	k.normal = !(st.Maximized || st.Fullscreen || st.Tiled || st.Minimized)
	if !k.normal {
		if !resize && wasNormal && k.prevW > 0 {
			if w, h := k.win.Size(); w == k.normalW && h == k.normalH {
				k.normalW, k.normalH = k.prevW, k.prevH
				k.prevW, k.prevH = 0, 0
				k.pos, k.prevPos = k.prevPos, SavedWindow{}
			}
		}
		return
	}
	if k.pending && !resize {
		return
	}
	if w, h := k.win.Size(); w > 0 && h > 0 {
		k.pending = false
		if w != k.normalW || h != k.normalH {
			k.prevW, k.prevH = k.normalW, k.normalH
			k.normalW, k.normalH = w, h
			k.prevPos = k.pos
		}
	}
	if p, ok := k.readPos(); ok {
		k.pos = p
	}
}

// readPos returns the window's position and monitor now, or false where
// the platform does not say (Wayland).
func (k *StateKeeper) readPos() (SavedWindow, bool) {
	x, y, ok := k.win.ScreenPosition()
	if !ok {
		return SavedWindow{}, false
	}
	p := SavedWindow{Positioned: true, X: x, Y: y}
	if m, ok := k.win.Monitor(); ok && len(m.Name) <= MaxSavedMonitorName {
		p.Monitor = m.Name
	}
	return p, true
}

// Split restores s's saved ratio, if any, and keeps it under key.
// OnChange is not called.
func (k *StateKeeper) Split(key string, s *SplitView) {
	k.splits[key] = s
	if r, ok := k.saved.Splits[key]; ok && !math.IsNaN(r) {
		s.SetRatio(r)
	}
}

// Panes restores p's pane sizes and collapsed panes, if any, and keeps
// them under key. Each is restored only when the saved number of panes
// matches p's; a size that is not a number from 0 to MaxSavedPane
// leaves its pane as it is. OnChange is not called.
func (k *StateKeeper) Panes(key string, p *Panes) {
	k.panes[key] = p
	s, ok := k.saved.Panes[key]
	if !ok {
		return
	}
	if len(s.Sizes) == p.Len() {
		sizes := p.Sizes()
		for i, v := range s.Sizes {
			if v >= 0 && v <= MaxSavedPane { // false for NaN
				sizes[i] = v
			}
		}
		p.SetSizes(sizes)
	}
	if len(s.Collapsed) == p.Len() {
		for i, c := range s.Collapsed {
			p.SetCollapsed(i, c)
		}
	}
}

// Tabs restores the page t showed, if any, and keeps it under key.
// OnChange is not called. Register t after its pages are added.
func (k *StateKeeper) Tabs(key string, t *Tabs) {
	k.tabs[key] = t
	if i, ok := k.saved.Tabs[key]; ok {
		t.Select(i) // ignores an index out of range
	}
}

// Table restores t's column widths, shown and hidden columns, column
// order and sort column, if any, and keeps them under key. Widths,
// shown columns and the order are each restored only when their saved
// number of columns matches t's, and the order only when it lists each
// column once; a width that is not a number from 0 to MaxSavedColumn leaves its
// column as it is. A hidden column's width is saved and restored like
// any other, so it comes back at its width when shown. Saved state
// never hides a NoHide column or every column. A restored sort column
// calls t.OnSort, when set, so the app sorts its rows to match, also
// when that column is hidden.
func (k *StateKeeper) Table(key string, t *Table) {
	k.tables[key] = t
	s, ok := k.saved.Tables[key]
	if !ok {
		return
	}
	if len(s.Widths) == len(t.Columns) {
		for i, w := range s.Widths {
			if w >= 0 && w <= MaxSavedColumn { // false for NaN
				t.Columns[i].Width = w
			}
		}
		t.Relayout()
	}
	if len(s.Shown) == len(t.Columns) && slices.Contains(s.Shown, true) {
		for i, on := range s.Shown {
			if !t.Columns[i].NoHide || on {
				t.ShowColumn(i, on)
			}
		}
	}
	t.SetColumnOrder(s.Order) // checks it
	if s.Sorted && s.SortColumn >= 0 && s.SortColumn < len(t.Columns) {
		t.SetSortColumn(s.SortColumn, s.Ascending)
		if t.OnSort != nil {
			t.OnSort(s.SortColumn, s.Ascending)
		}
	}
}

// KeepTree restores which of t's nodes are expanded and keeps that under
// key. id names a node for the saved state; it must be stable between
// launches (such as a path) and unique within the tree. Restoring walks
// down from the roots through saved nodes only, so a node is expanded
// again only when its ancestors are too; nodes that no longer exist are
// dropped. OnExpand is called for each node expanded. Register t after
// its roots are set.
//
// It is a function, not a method, because Go methods cannot have type
// parameters.
func KeepTree[N comparable](k *StateKeeper, key string, t *Tree[N], id func(N) string) {
	k.trees[key] = func() []string {
		ids := make([]string, 0, min(len(t.expanded), MaxSavedTreeNodes))
		for n, open := range t.expanded {
			if open {
				ids = append(ids, id(n))
			}
		}
		slices.Sort(ids)
		return ids[:min(len(ids), MaxSavedTreeNodes)]
	}
	saved := k.saved.Trees[key]
	if len(saved) == 0 {
		return
	}
	want := make(map[string]bool, min(len(saved), MaxSavedTreeNodes))
	for _, s := range saved[:min(len(saved), MaxSavedTreeNodes)] {
		want[s] = true
	}
	// Walk with a stack; done makes each id expand once, so a cycle in
	// the data ends.
	var opened []N
	stack := slices.Clone(t.roots)
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		s := id(n)
		if !want[s] {
			continue
		}
		delete(want, s)
		if !t.expanded[n] {
			t.expanded[n] = true
			opened = append(opened, n)
		}
		stack = append(stack, t.Children(n)...)
	}
	if len(opened) == 0 {
		return
	}
	t.Refresh()
	if t.OnExpand != nil {
		for _, n := range opened {
			t.OnExpand(n, true)
		}
	}
}

// State returns the current state: the window's (from the last call to
// Window), and that of every registered widget under its key. Keys
// saved but not registered in this run are kept as they were, so a
// panel the user did not open this time keeps its layout.
func (k *StateKeeper) State() SavedState {
	out := SavedState{
		Window: k.saved.Window,
		Splits: cloneMap(k.saved.Splits),
		Tabs:   cloneMap(k.saved.Tabs),
		Tables: cloneMap(k.saved.Tables),
		Trees:  cloneMap(k.saved.Trees),
		Panes:  cloneMap(k.saved.Panes),
	}
	if k.win != nil {
		st := k.win.State()
		pos := k.pos
		if !(st.Maximized || st.Fullscreen || st.Tiled || st.Minimized) {
			// A move with no resize sends no event: read it now.
			if p, ok := k.readPos(); ok {
				pos = p
			}
		}
		out.Window = SavedWindow{Width: k.normalW, Height: k.normalH,
			Maximized: st.Maximized, Fullscreen: st.Fullscreen,
			Positioned: pos.Positioned, X: pos.X, Y: pos.Y, Monitor: pos.Monitor}
	}
	for key, s := range k.splits {
		out.Splits = setKey(out.Splits, key, s.Ratio)
	}
	for key, t := range k.tabs {
		out.Tabs = setKey(out.Tabs, key, t.Selected())
	}
	for key, t := range k.tables {
		st := SavedTable{Widths: make([]float64, len(t.Columns)), Shown: make([]bool, len(t.Columns))}
		for i, c := range t.Columns {
			st.Widths[i], st.Shown[i] = c.Width, !c.Hidden
		}
		if col, asc := t.SortColumn(); col >= 0 {
			st.Sorted, st.SortColumn, st.Ascending = true, col, asc
		}
		if o := t.ColumnOrder(); !slices.IsSorted(o) {
			st.Order = o
		}
		out.Tables = setKey(out.Tables, key, st)
	}
	for key, p := range k.panes {
		sp := SavedPanes{Sizes: p.Sizes(), Collapsed: make([]bool, p.Len())}
		for i := range sp.Collapsed {
			sp.Collapsed[i] = p.Collapsed(i)
		}
		out.Panes = setKey(out.Panes, key, sp)
	}
	for key, ids := range k.trees {
		out.Trees = setKey(out.Trees, key, ids())
	}
	return out
}

func setKey[V any](m map[string]V, k string, v V) map[string]V {
	if m == nil {
		m = map[string]V{}
	}
	m[k] = v
	return m
}
