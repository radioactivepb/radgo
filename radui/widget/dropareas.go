package widget

import (
	"slices"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/droparea"
)

// Where a drag from another application may be taken, told to package
// window beforehand (internal/droparea). macOS asks for an answer before
// the Root has heard of the drag's new place (#273).
//
// The areas are those of the widgets under which dropMove would find a
// DropTarget or DragTarget that has not refused this drag. The widgets are
// not asked, since they may answer by the place or show something: a widget
// that then refuses is one no more until the drag has gone, so that the
// pointer promises a drop there for no longer than the answer takes.
// Such a widget is no area, so a fast drop onto a part of it that would take
// the drag, after another part refused it, can still be lost: a List whose
// OnDragOver takes folders only, coming from a file row to a folder row.

// dropRefuser is implemented by the package's own drop targets that know
// without being asked that they take no part of a drag from another
// application, at any place. An embedding widget that takes it all the same
// does so when it is asked.
type dropRefuser interface {
	refusesDrop(mimes []string) bool
}

func (f *TextField) refusesDrop(mimes []string) bool  { return f.AcceptDrop(mimes, gfx.Point{}) == "" }
func (a *TextArea) refusesDrop(mimes []string) bool   { return a.AcceptDrop(mimes, gfx.Point{}) == "" }
func (c *CodeEditor) refusesDrop(mimes []string) bool { return c.AcceptDrop(mimes, gfx.Point{}) == "" }
func (l *List) refusesDrop([]string) bool             { return l.OnDragOver == nil }
func (g *GridView) refusesDrop([]string) bool         { return g.OnDragOver == nil }
func (t *TabBar) refusesDrop([]string) bool           { return t.OnDragOver == nil }

// noteDropAnswer keeps w's answer to the drag over the window.
func (r *Root) noteDropAnswer(w Widget, takes bool) {
	switch {
	case droparea.Set == nil:
	case takes:
		delete(r.refused, w)
	default:
		if r.refused == nil {
			r.refused = map[Widget]bool{}
		}
		r.refused[w] = true
	}
}

// sendDropAreas tells the host's window where the drag over it may be
// taken.
func (r *Root) sendDropAreas() {
	if droparea.Set == nil || r.over == nil {
		return
	}
	areas := r.dropAreas()
	// The app has answered for the place where the drag is. Where that
	// was a no, the widgets' boxes say too much, as with a HitTester.
	if r.dropTarget == nil {
		for i := range areas {
			if contains(areas[i].Rect, r.over.pos) {
				areas[i].Takes = false
			}
		}
	}
	for i := range areas {
		areas[i].Rect = r.toHost(areas[i].Rect)
	}
	droparea.Set(r.host, areas)
}

// dropAreas returns the areas of the widgets that may take the drag, in
// window coordinates and paint order, with those that cover them.
func (r *Root) dropAreas() (areas []droparea.Area) {
	if r.over.Source != nil {
		return nil // ours: dropMove decides by more than its types
	}
	full := r.fullRect()
	if r.content != nil {
		areas = r.addDropAreas(areas, r.content, full, gfx.Point{})
	}
	for _, l := range r.layers {
		if l.passive {
			continue
		}
		if l.Modal {
			areas = nil // the pointer reaches nothing below it
		}
		areas = r.addDropAreas(areas, l.Widget, full, gfx.Point{})
	}
	return areas
}

// addDropAreas adds the areas of w and what is in it: off is the origin of
// w's parent, and clip what shows of it.
func (r *Root) addDropAreas(areas []droparea.Area, w Widget, clip gfx.Rect, off gfx.Point) []droparea.Area {
	b := w.WidgetBase()
	if b.hidden {
		return areas
	}
	rc := gfx.Rect{X: off.X + b.rect.X, Y: off.Y + b.rect.Y, W: b.rect.W, H: b.rect.H}
	off = gfx.Point{X: rc.X, Y: rc.Y}
	if rc = rc.Intersect(clip); rc.Empty() {
		return areas
	}
	if r.mayTakeDrop(w) {
		// Also over the widgets in it, whose drops go to it.
		return append(areas, droparea.Area{Rect: rc, Takes: true})
	}
	if slices.ContainsFunc(areas, func(a droparea.Area) bool { return a.Takes && !a.Rect.Intersect(rc).Empty() }) {
		areas = append(areas, droparea.Area{Rect: rc})
	}
	c := childOffset(w)
	off.X, off.Y = off.X+c.X, off.Y+c.Y
	for _, ch := range b.children {
		areas = r.addDropAreas(areas, ch, rc, off)
	}
	return areas
}

// mayTakeDrop reports whether dropMove would ask w for the drag over the
// window and could get a yes.
func (r *Root) mayTakeDrop(w Widget) bool {
	if w.WidgetBase().Disabled() || r.refused[w] {
		return false
	}
	_, drop := w.(DropTarget)
	if _, ok := w.(DragTarget); !drop && (!ok || r.over.mime == "") {
		return false
	}
	if f, ok := w.(dropRefuser); ok && f.refusesDrop(r.dropMimes) {
		return false
	}
	return droparea.InApp == nil || !droparea.InApp(w)
}
