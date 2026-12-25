package widget

import (
	"math/rand/v2"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"

	"git.radon.win/radon/radgo/radlib/encoding/urilist"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/window"
	"time"
)

// Drag is a drag and drop of items between widgets: rows of a List,
// Table or Tree, tiles of a GridView, or a widget of your own that calls
// Root.BeginDrag. While the pointer stays in the window the drag runs
// inside the app: the items travel as Go values (Items), a drag image
// follows the pointer, and targets (DragTarget) show where the items
// would go. When the pointer leaves the window the drag is handed to the
// desktop, carrying Files, Text and Data for other applications, and
// Items again if it comes back to a window of this process.
//
// A drop moves the items unless the user holds the copy key (Control;
// Option on macOS), as file managers do; a target may choose otherwise
// (DragTarget.DragOver). Over another window the copy key is known as far
// as the system tells it (window.DropEvent.ModsKnown).
//
// A drag that comes from another application is a Drag too, with no
// Source and no Items, also when that application uses this package:
// Mimes says what it offers, and at the drop Files, Text and Data hold
// what was dropped.
type Drag struct {
	// Source is the widget the drag started from (for a Tree, the Tree);
	// nil for a drag from another application.
	Source Widget
	// Items is what is dragged, for targets in this process. When
	// OnDragStart leaves it nil the views set it: List and GridView to
	// the dragged indices ([]int: rows or tiles), ListOf to the dragged
	// items ([]T) and Tree (so TreeTable) to the dragged nodes ([]N).
	// Set it to your own values (the tracks, the files) otherwise.
	Items any
	// Count is how many items are dragged, shown on the drag image when
	// over 1; the views set it.
	Count int
	// Label and Icon make the drag image: the views set Label to the
	// first dragged item's label when it is empty.
	Label string
	Icon  Icon
	// Files, Text and Data are offered to other applications once the
	// drag leaves the window: Files as text/uri-list (absolute paths),
	// Text as text/plain;charset=utf-8, and Data as further types by
	// MIME type. For a drag from another application they hold what was
	// dropped (Files: the local files of a text/uri-list; at most
	// urilist.DefaultMaxURIs).
	Files []string
	Text  string
	Data  map[string][]byte
	// OnEnd, if set, is called once the drag is over with what the
	// target did: window.DragNone (cancelled or refused), DragCopy or
	// DragMove. A drag handed to the desktop ends when the desktop says
	// so; another application may report a move where the user did not
	// ask for one (see window.DragEndEvent). A drag that reorders the
	// items of a Reorderable view within it (OnMove) ends with DragNone:
	// they moved already, and the source must not delete them. A drag
	// whose source window
	// closes first ends then, with what a drop in this process did, or
	// DragNone. One that was dropped on a program that never answers ends
	// with DragNone when the window begins another (Root.BeginDrag).
	OnEnd func(action window.DragAction)

	mimes   []string // offered types of a drag from outside
	mime    string   // the type a drop from outside is taken in
	copyKey bool
	root    *Root // the Root running it inside the window
	pos     gfx.Point
	out     bool              // handed to the desktop
	noOut   bool              // the desktop refused it
	id      uint64            // its session (dragSession)
	action  window.DragAction // what the target under it would do
	done    window.DragAction // what a drop in this process did
	dropped bool
	waiting bool // let go on a window of this process, the data still to come
	// reordered is set when the source view took the drop as a reorder of
	// its own items, which OnEnd must not count as a move away.
	reordered bool
	img       *text.Layout
	imgRect   gfx.Rect // where the image was painted, window coordinates
	endHook   func()   // the source view's own end, before OnEnd
	// endKind, endX, endY and endOK are what the desktop said about the
	// end of a drag handed to it (window.DragEndEvent).
	endKind    window.DragEndKind
	endX, endY int
	endOK      bool
	endOwn     bool // the end point is on a window of this process
	// overOwn is set while the drag, handed to the desktop, is over a
	// window of this process, and leftAt is when it last left one: where
	// the desktop gives no end point (Wayland), they tell a drop on one
	// of our windows that nothing took from one outside them.
	overOwn bool
	leftAt  time.Time
	outAt   time.Time // when the drag was handed to the desktop
}

// DroppedOutside reports, from OnEnd, that the user let go of the drag
// outside every window of this process and no application took it.
// It is false for a drag dropped on a window of this process (taken
// by a target or not, where the platform tells the end point), for a
// cancelled one, and where the platform cannot tell a drop from a
// cancel (window.DragEndUnknown, as on Wayland when the compositor does
// not report the drop). Whether the end point is on one of the
// process's windows is estimated from each window's position and size,
// so a drop just outside a window's edge may count as on it. Where the
// platform gives no end point (Wayland), a drop counts as on one of
// them when the drag was over one at the end, or left one within a
// moment of it.
func (d *Drag) DroppedOutside() bool {
	return d.out && !d.dropped && !d.endOwn && d.endKind == window.DragEndDropped && d.done == window.DragNone
}

// DropPoint returns, from OnEnd, where on the desktop a drag that left
// its window ended, in the coordinates of window.Window.ScreenPosition;
// ok is false for a drag that ended inside its window and where the
// platform does not say (Wayland).
func (d *Drag) DropPoint() (x, y int, ok bool) {
	return d.endX, d.endY, d.endOK
}

// finish reports the end of the drag to its source.
func (d *Drag) finish(act window.DragAction) {
	if h := d.endHook; h != nil {
		d.endHook = nil
		h()
	}
	if d.OnEnd != nil {
		d.OnEnd(act)
	}
}

// CopyKey reports whether the user holds the copy key (Control; Option
// on macOS): targets that can move or copy should copy. For a drag through
// the desktop it is what window.DropEvent.Mods says, where it says.
func (d *Drag) CopyKey() bool { return d.copyKey }

// Mimes returns the MIME types a drag from another application offers,
// without those private to this package's drags; nil for a drag from
// this process.
func (d *Drag) Mimes() []string { return d.mimes }

// DragTarget is implemented by widgets that take a Drag. The Root asks
// the widgets under the pointer, innermost first, and the first that
// answers other than DragNone is the target.
type DragTarget interface {
	// DragOver returns what dropping d at pos (the widget's own
	// coordinates) would do, window.DragMove or DragCopy, and shows
	// where it would go; DragNone refuses and shows nothing. It is
	// called as the pointer moves, the copy key changes, or the widget
	// scrolls under the pointer.
	DragOver(d *Drag, pos gfx.Point) window.DragAction
	// DragLeave tells a target that accepted d that the pointer left it
	// or the drag ended, and comes before DragDrop: it stops showing
	// where the items would go.
	DragLeave(d *Drag)
	// DragDrop drops d at pos; action is what DragOver last returned.
	DragDrop(d *Drag, pos gfx.Point, action window.DragAction)
}

// DropAt says where a drag would drop in a List, Table, Tree or
// GridView: onto item Index (a folder row, a playlist) when On is set,
// else into the gap before item Index (Count for after the last).
type DropAt struct {
	// Index is the item a drop goes onto, or the one whose gap before
	// it a drop goes into.
	Index int
	// On says the drop goes onto item Index rather than into the gap.
	On bool
}

// A drag handed to the desktop offers a type of its process's own,
// ownDragMime, so that it is known when it comes back; its data is the
// session. The types of other programs using this package (dragPrefix, and
// dragMime in older versions) are nothing a target here can use.
const (
	dragMime = "application/x-radui-drag"
	// dragPrefix sorts after the ordinary types: an older version of this
	// package, which takes the first type it is offered when it knows
	// none, takes the drag's data and not this.
	dragPrefix = "x-radui/drag-"
)

// dragToken tells this process from every other. It is random: two
// sandboxed programs may have the same process ID.
var dragToken = rand.Uint64()

// ownDragMime is this process's type. Windows registers each name and
// keeps it until the user logs off, in a table of 16384 for everything, so
// there it is one of 1024; the whole token in the data still tells the
// drops apart.
var ownDragMime = func() string {
	n := dragToken
	if runtime.GOOS == "windows" {
		n %= 1024
	}
	return dragPrefix + strconv.FormatUint(n, 16)
}()

// isDragMime reports whether m is private to a drag of this package.
func isDragMime(m string) bool {
	return m == dragMime || strings.HasPrefix(m, dragPrefix)
}

// dragSession is the drag of this process, if any: one pointer drags one
// thing at a time, even across windows.
var dragSession struct {
	sync.Mutex
	d    *Drag
	next uint64
}

// nextDragID numbers the drags, those from other applications too.
func nextDragID() uint64 {
	dragSession.Lock()
	defer dragSession.Unlock()
	dragSession.next++
	return dragSession.next
}

func sessionDrag(id []byte) *Drag {
	dragSession.Lock()
	defer dragSession.Unlock()
	if d := dragSession.d; d != nil && (id == nil || string(id) == d.sessionID()) {
		return d
	}
	return nil
}

// sessionID names d's session to the desktop: the process and the
// drag's number, so an earlier drag is not taken for this one.
func (d *Drag) sessionID() string {
	return strconv.FormatUint(dragToken, 16) + "-" + strconv.FormatUint(d.id, 10)
}

// isSession reports whether data, dropped as ownDragMime, names d's
// session. It may end in NULs: Windows hands over the whole memory block
// of a private format, which may be larger than what was put in it.
func (d *Drag) isSession(data []byte) bool {
	return strings.TrimRight(string(data), "\x00") == d.sessionID()
}

// osData returns what the desktop carries for d.
func (d *Drag) osData() map[string][]byte {
	m := make(map[string][]byte, len(d.Data)+3)
	for k, v := range d.Data {
		m[k] = v
	}
	var uris []string
	for _, f := range d.Files {
		if u, err := urilist.FileURI(f); err == nil {
			uris = append(uris, u)
		}
	}
	if len(uris) > 0 {
		if b, err := urilist.Format(uris); err == nil {
			m[urilist.MIMEType] = b
		}
	}
	if d.Text != "" {
		m["text/plain;charset=utf-8"] = []byte(d.Text)
	}
	m[ownDragMime] = []byte(d.sessionID())
	return m
}

// offers returns the types d offers a DropTarget in this process: what
// it would carry to the desktop, best first.
func (d *Drag) offers() []string {
	var out []string
	for m := range d.osData() {
		if m != ownDragMime {
			out = append(out, m)
		}
	}
	slices.SortFunc(out, func(a, b string) int {
		ia, ib := slices.Index(dropMimePref, a), slices.Index(dropMimePref, b)
		if ia < 0 {
			ia = len(dropMimePref)
		}
		if ib < 0 {
			ib = len(dropMimePref)
		}
		if ia != ib {
			return ia - ib
		}
		return strings.Compare(a, b)
	})
	return out
}

// dropMimePref is the order a drop from outside is taken in.
var dropMimePref = []string{urilist.MIMEType, "text/plain;charset=utf-8", "text/plain"}

// pickDropMime returns the type a drop from outside is taken in: the
// first of dropMimePref offered, else the first offered, "" for none.
func pickDropMime(offered []string) string {
	for _, m := range dropMimePref {
		if slices.Contains(offered, m) {
			return m
		}
	}
	if len(offered) > 0 {
		return offered[0]
	}
	return ""
}

// fill puts dropped data from another application into d.
func (d *Drag) fill(mime string, data []byte) {
	d.Data = map[string][]byte{mime: data}
	switch mime {
	case urilist.MIMEType:
		uris, _ := urilist.Parse(data, nil)
		for _, u := range uris {
			if p, err := urilist.FilePath(u); err == nil {
				d.Files = append(d.Files, p)
			}
		}
	case "text/plain;charset=utf-8", "text/plain":
		d.Text = string(data)
	}
}

// abandonAfter is how long after a drag left the window the next one may
// end it (Root.BeginDrag). Nobody lets go of a drag and starts another in
// less, but a busy app is given both at once.
const abandonAfter = time.Second

// BeginDrag starts dragging d inside the window; call it from a
// PointerMove while a button is held, as StartDrag. Unlike StartDrag,
// which hands raw data to the desktop at once, the drag stays in the
// app while the pointer is in the window (see Drag). The widget that
// had the press gets a PointerCancel. It reports whether the drag began:
// false with no button held or a drag already running. A drag a finger
// started ends with DragNone when a second finger or a long press takes
// the touch, or the finger turns out to pan; the views start none before
// the finger has moved as far as it does to pan.
//
// A drag that left the window and was let go is over when a later one
// begins, even if the program it was dropped on has not said what it did
// with it (Wayland sets no time limit for that): its OnEnd gets DragNone,
// so a source that moves keeps its data. While its end may still be on its
// way, BeginDrag returns false instead.
func (r *Root) BeginDrag(d *Drag) bool {
	if d == nil || r.buttons == 0 {
		return false
	}
	if old := r.drag; old != nil {
		// While the desktop runs a drag it sends the window no presses, so
		// with a button held here the old one has been let go. An app that
		// was busy gets the release, the drop and the next press at once,
		// before the end: wait for it (abandonAfter). It surely comes after
		// a drop in this process, also one that waits for its data, and may
		// be a move, whose rows the source deletes only then: d would hold
		// the old row numbers.
		if !old.out || old == d || old.dropped || old.waiting || r.now().Sub(old.outAt) < abandonAfter {
			return false
		}
		r.abandonDrag()
		if r.drag != nil || r.buttons == 0 || r.hostClosed() { // OnEnd began a drag or closed the window
			return false
		}
	}
	d.id = nextDragID()
	dragSession.Lock()
	dragSession.d = d
	dragSession.Unlock()
	d.root, d.out, d.dropped, d.done, d.reordered = r, false, false, window.DragNone, false
	d.endKind, d.endX, d.endY, d.endOK, d.endOwn = window.DragEndUnknown, 0, 0, false, false
	d.overOwn, d.leftAt = false, time.Time{}
	if d.Label != "" || d.Icon != nil || d.Count > 1 {
		face := r.theme.Body()
		d.img = face.Layout(d.Label, text.Options{MaxWidth: 240, Truncate: true, Align: text.AlignLeft})
	}
	if c := r.capture; c != nil {
		r.capture = nil
		c.Event(&PointerEvent{Kind: PointerCancel})
		c.WidgetBase().pressed = false
		c.WidgetBase().Invalidate()
	}
	r.drag = d
	r.dragMove(r.pointer)
	return true
}

// Dragging returns the drag running in or over the window, or nil. A drag
// that was let go is no longer one, also while its files are still to come
// (window.DropEvent.Released).
func (r *Root) Dragging() *Drag {
	if r.drag != nil && !r.drag.out {
		return r.drag
	}
	return r.over
}

// dragMove follows the pointer during a drag inside the window.
func (r *Root) dragMove(p gfx.Point) {
	d := r.drag
	r.pointer = p
	r.damageDragImage(d)
	d.pos = p
	if !r.windowRect().Contains(p) && !d.noOut {
		r.dragOut()
		return
	}
	r.dragOver(d, p)
	r.damageDragImage(d)
}

// refreshDrag asks the target again, as a view scrolls or expands under
// a pointer that stands still.
func (r *Root) refreshDrag() {
	switch {
	case r.drag != nil && !r.drag.out:
		r.dragMove(r.drag.pos)
	case r.over != nil:
		r.dropMove(r.over.pos)
	}
}

// dragOver finds the target under p for d and returns what it would do.
func (r *Root) dragOver(d *Drag, p gfx.Point) window.DragAction {
	d.copyKey = r.mods.Has(dragCopyMod)
	d.pos = p
	var target Widget
	act := window.DragNone
	d.mime = ""
	for w := r.hitTest(p); w != nil; w = w.WidgetBase().parent {
		if w.WidgetBase().Disabled() {
			continue
		}
		if dt, ok := w.(DragTarget); ok {
			if a := dt.DragOver(d, w.WidgetBase().ToLocal(p)); a != window.DragNone {
				target, act = w, a
				break
			}
		}
		// A text field takes the drag's text or files, as it would from
		// another application.
		if dt, ok := w.(DropTarget); ok {
			if m := dt.AcceptDrop(d.offers(), w.WidgetBase().ToLocal(p)); m != "" {
				target, act, d.mime = w, window.DragCopy, m
				break
			}
		}
	}
	r.setDragTarget(d, target)
	d.action = act
	return act
}

// setDragTarget makes w the target of d, telling the one before.
func (r *Root) setDragTarget(d *Drag, w Widget) {
	if old := r.dropTarget; old != w {
		if dt, ok := old.(DragTarget); ok && old.WidgetBase().root == r {
			dt.DragLeave(d)
		}
		if old != nil {
			old.WidgetBase().Invalidate()
		}
		r.dropTarget = w
		if w != nil {
			w.WidgetBase().Invalidate()
		}
	}
}

// dragOut hands the drag to the desktop as the pointer leaves the
// window. If the host takes no part in drag and drop the drag stays in
// the app, with no target, until the pointer comes back.
func (r *Root) dragOut() {
	d := r.drag
	r.setDragTarget(d, nil)
	d.action = window.DragNone
	d.copyKey = r.mods.Has(dragCopyMod) // for a system that says no more
	dr, ok := r.host.(Dragger)
	if !ok || !dr.StartDrag(d.osData()) {
		d.noOut = true
		return
	}
	r.handed = append(r.handed, d)
	r.damageDragImage(d)
	d.out, d.outAt = true, r.now()
	r.buttons = 0
}

// abandonDrag ends the Root's drag before the desktop has: OnEnd gets what
// a drop in this process did, if one happened, and DragNone otherwise.
func (r *Root) abandonDrag() {
	d := r.drag
	act := window.DragNone
	if d.dropped {
		act = d.done
	}
	r.endDrag()
	d.finish(act)
}

// dragRelease drops the drag running inside the window.
func (r *Root) dragRelease(p gfx.Point) {
	d := r.drag
	act := window.DragNone
	if !r.windowRect().Contains(p) {
		r.setDragTarget(d, nil)
	} else {
		act = r.dragOver(d, p)
	}
	t := r.dropTarget
	r.setDragTarget(d, nil)
	r.endDrag() // the image goes before the drop runs
	if act != window.DragNone {
		if dt, ok := t.(DragTarget); ok {
			dt.DragDrop(d, t.WidgetBase().ToLocal(p), act)
		} else if dt, ok := t.(DropTarget); ok {
			dt.Drop(d.mime, d.osData()[d.mime], t.WidgetBase().ToLocal(p))
		}
	}
	if d.reordered {
		act = window.DragNone
	}
	d.finish(act)
}

// cancelDrag ends the drag running inside the window with nothing
// dropped.
func (r *Root) cancelDrag() {
	d := r.drag
	if d == nil || d.out {
		return
	}
	r.setDragTarget(d, nil)
	r.endDrag()
	d.finish(window.DragNone)
}

// endDrag clears the Root's drag; it does not call OnEnd.
func (r *Root) endDrag() {
	d := r.drag
	r.damageDragImage(d)
	r.drag = nil
	d.img = nil // a program may keep d: not the font of its label too
	dragSession.Lock()
	if dragSession.d == d {
		dragSession.d = nil
	}
	dragSession.Unlock()
	r.updateHover()
}

// endDragClosed ends the Root's drag when its window closes (#331): the
// desktop sends a closed window no DragEndEvent, and a loop no longer
// serves its root. OnEnd gets what a drop in this process did, if one
// happened, and DragNone otherwise. Safe to call more than once.
func (r *Root) endDragClosed() {
	if r.over != nil && r.over.Source != nil && r.over.overOwn {
		r.over.overOwn, r.over.leftAt = false, r.now() // a window under it closed
	}
	if h, ok := r.lateTarget.(dropHolder); ok {
		h.freeDrop(r.late)
	}
	if r.late != nil {
		r.late.waiting = false
	}
	r.over, r.late, r.lateTarget, r.handed = nil, nil, nil, nil
	d := r.drag
	if d == nil {
		return
	}
	if !d.out {
		r.setDragTarget(d, nil)
	}
	r.abandonDrag()
}

// leaveSlack is how soon after the drag left one of this process's
// windows an end without an end point still counts as on that window:
// at a drop that nothing takes, the desktop sends the leave and the end
// together.
const leaveSlack = 150 * time.Millisecond

// dragEnded handles the desktop's end of a drag this Root handed out,
// reporting whether the event was for one of BeginDrag. The event does not
// say which drag it ends, but they end in the order they began (Dragger).
func (r *Root) dragEnded(e window.DragEndEvent) bool {
	d := r.drag
	if len(r.handed) > 0 {
		h := r.handed[0]
		r.handed = r.handed[1:]
		if h == nil {
			return false // of StartDrag, for Root.OnEvent
		}
		if h != d {
			return true // abandoned before
		}
	}
	if d == nil || !d.out {
		return false
	}
	act := e.Action
	if d.dropped {
		act = d.done // a drop in this process knows what it did
	} else {
		d.done = act // what another application did, for DroppedOutside
	}
	d.endKind = e.Kind
	d.endX, d.endY, d.endOK = e.ScreenX, e.ScreenY, e.ScreenKnown
	// A drop that no target took may still have landed on one of this
	// process's windows (Windows reports a drop there that nothing
	// accepted as dropped).
	// Without an end point (Wayland), a drop is on one of our windows
	// when the drag was over one at the end: the desktop tells that
	// window the drag left just before it ends the drag.
	if e.ScreenKnown {
		d.endOwn = r.ownWindowAt(e.ScreenX, e.ScreenY)
	} else {
		d.endOwn = d.overOwn || !d.leftAt.IsZero() && r.now().Sub(d.leftAt) < leaveSlack
	}
	r.endDrag()
	d.finish(act)
	return true
}

// dragImageRect returns where d's image goes, in window coordinates.
func (r *Root) dragImageRect(d *Drag) gfx.Rect {
	if d.img == nil {
		return gfx.Rect{}
	}
	t := r.theme
	h := max(d.img.Height, 16) + t.Padding
	w := d.img.Width + t.Padding
	if d.Icon != nil {
		w += 16 + t.Padding/2
	}
	if d.Count > 1 {
		w += h*0.8 + t.Padding/2
	}
	return gfx.Rect{X: d.pos.X + 12, Y: d.pos.Y + 6, W: w + t.Padding, H: h}
}

// dragShadowBlur is the blur of the drag image's shadow.
const dragShadowBlur = 6

// dragImageReach returns all that the image at b draws on: its shadow
// reaches further than the box and the copy sign at its corner.
func (r *Root) dragImageReach(b gfx.Rect) gfx.Rect {
	return shadowBounds(b, dragShadowBlur, r.scale())
}

func (r *Root) damageDragImage(d *Drag) {
	if d == nil {
		return
	}
	if !d.imgRect.Empty() {
		r.damage(r.dragImageReach(d.imgRect))
	}
	d.imgRect = gfx.Rect{}
	if r.drag == d && !d.out {
		d.imgRect = r.dragImageRect(d)
		if !d.imgRect.Empty() {
			r.damage(r.dragImageReach(d.imgRect))
		}
	}
}

// paintDragImage draws the image of the drag running in the window over
// everything else.
func (r *Root) paintDragImage(c gfx.Canvas, region gfx.Rect) {
	d := r.drag
	if d == nil || d.out || d.img == nil {
		return
	}
	b := r.dragImageRect(d)
	if r.dragImageReach(b).Intersect(region).Empty() {
		return
	}
	scale := r.scale()
	p := &Painter{Canvas: c, Text: r.textRenderer(c, r.textLook), Theme: r.theme, Scale: scale, shadows: &r.shadows}
	c.Save()
	c.ResetClip()
	c.SetTransform(gfx.Scale(scale, scale))
	c.ClipRect(region)
	defer c.Restore()
	t := r.theme
	p.Shadow(b, t.Radius, dragShadowBlur, gfx.Color{A: 60})
	p.FillRound(b, t.Radius, t.Field.WithAlpha(235))
	p.StrokeRound(b, t.Radius, 1, t.Border)
	x := b.X + t.Padding
	if d.Icon != nil {
		d.Icon(p, gfx.Rect{X: x, Y: b.Y + (b.H-16)/2, W: 16, H: 16}, t.Text)
		x += 16 + t.Padding/2
	}
	p.DrawLayout(d.img, x, b.Y+(b.H-d.img.Height)/2, t.Text)
	if d.action == window.DragCopy {
		// A plus at the corner: the drop copies.
		cx, cy := b.X, b.Y
		p.FillCircle(cx, cy, 6, t.Accent)
		p.Line(cx-3, cy, cx+3, cy, 1.5, t.AccentText)
		p.Line(cx, cy-3, cx, cy+3, 1.5, t.AccentText)
	}
	if d.Count > 1 {
		s := b.H * 0.8
		cx, cy := b.X+b.W-t.Padding-s/2, b.Y+b.H/2
		bg, on := accentLabel(t)
		p.FillCircle(cx, cy, s/2, bg)
		n := t.Face(Bold, t.FontSize*0.8).Layout(strconv.Itoa(d.Count), text.Options{})
		p.DrawLayout(n, cx-n.Width/2, cy-n.Height/2, on)
	}
}

// titleBarSlack is how far below a window's content size its frame is
// taken to reach, for ownWindowAt: the frame's position includes the
// title bar, its size here does not.
const titleBarSlack = 40

// ownWindowAt reports whether desktop point x, y (ScreenPosition's
// coordinates) is on a shown window of this process that r can reach:
// the windows of the loop that serves r (Run, RunWith, an App), or r's
// alone, with their dialog and tool windows. A window's area is an
// estimate: its frame's position and its content size, plus
// titleBarSlack; other applications' windows over it are not seen.
func (r *Root) ownWindowAt(x, y int) bool {
	top := r
	for o := top.ownerRoot(); o != nil; o = top.ownerRoot() {
		top = o
	}
	roots := []*Root{top}
	if top.set != nil {
		roots = top.set.roots
	}
	var hit func(rs []*Root) bool
	hit = func(rs []*Root) bool {
		for _, c := range rs {
			if w, ok := c.host.(*window.Window); ok && w.Visible() {
				if wx, wy, ok := w.ScreenPosition(); ok {
					ww, wh := w.Size()
					if x >= wx && y >= wy && x < wx+ww && y < wy+wh+titleBarSlack {
						return true
					}
				}
			}
			if hit(c.ownedRoots()) {
				return true
			}
		}
		return false
	}
	return hit(roots)
}
