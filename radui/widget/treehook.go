package widget

import (
	"slices"

	"git.radon.win/radon/radgo/radui/widget/internal/treehook"
)

// The hooks of package treehook: parked widgets, which a container holds
// out of the tree without taking them from the user (a dock's background
// tab), and moving widgets within a tree without detaching them.

// parkState is where a widget out of the tree is parked, and by what.
type parkState struct {
	by   any
	root *Root
}

func init() {
	treehook.Park = func(w, by, root any) { park(w.(Widget), by, root.(*Root)) }
	treehook.WorkRoot = func(w any) any { return workRoot(w.(Widget).WidgetBase()) }
	treehook.OnPark = func(w any, changed func()) { w.(Widget).WidgetBase().onPark = changed }
	treehook.Move = func(ws []any, fn func()) {
		kept := make([]Widget, len(ws))
		for i, w := range ws {
			kept[i] = w.(Widget)
		}
		moveWithin(kept, fn)
	}
	treehook.Focus = func(root, w any) { root.(*Root).userFocus(w.(Widget), false) }
}

// park is treehook.Park.
func park(w Widget, by any, r *Root) {
	b := w.WidgetBase()
	switch {
	case r == nil:
		if b.parked == nil || b.parked.by != by {
			return
		}
		b.parked = nil
	case b.parent != nil || b.root != nil:
		return // shown
	case b.parked != nil && b.parked.by == by && b.parked.root == r:
		return
	default:
		b.parked = &parkState{by, r}
	}
	tellParked(w)
}

// workRoot is treehook.WorkRoot.
func workRoot(b *Base) *Root {
	for {
		switch {
		case b.root != nil:
			return b.root
		case b.parent != nil:
			b = b.parent.WidgetBase()
		case b.parked != nil:
			return b.parked.root
		default:
			return nil
		}
	}
}

// tellParked calls the OnPark functions of w's subtree, which is out of
// the tree. A subtree that never was in one gets its self and parent
// pointers first, so that workRoot finds the way up.
func tellParked(w Widget) {
	var told []func()
	var walk func(Widget)
	walk = func(w Widget) {
		b := w.WidgetBase()
		b.self = w
		if b.onPark != nil {
			told = append(told, b.onPark)
		}
		for _, c := range b.children {
			c.WidgetBase().parent = w
			walk(c)
		}
	}
	walk(w)
	for _, f := range told {
		f()
	}
}

// moveWithin is treehook.Move. The widgets leave their parents at once
// (not the tree), so that a container that goes does not take them along.
func moveWithin(ws []Widget, fn func()) {
	for _, w := range ws {
		b := w.WidgetBase()
		b.moving = true
		if b.root != nil && b.parent != nil {
			b.parent.WidgetBase().Remove(w)
		}
	}
	defer func() {
		for _, w := range ws {
			b := w.WidgetBase()
			b.moving = false
			r := b.root
			switch {
			case r == nil:
			case b.parent == nil || b.parent.WidgetBase().root != r:
				dropMoved(w, r) // fn left it out
				b.parent = nil
			default:
				// The pointer chain was cut at the containers that
				// went; the next frame finds it again.
				Walk(w, func(x Widget) bool {
					if xb := x.WidgetBase(); xb.hovered && !slices.Contains(r.hover, x) {
						xb.hovered = false
						xb.Invalidate()
					}
					return true
				})
				r.hoverMoved = true
			}
		}
	}()
	fn()
}

// dropMoved detaches w, which left r's tree after all.
func dropMoved(w Widget, r *Root) {
	r.hold()
	defer r.release()
	detach(w, r)
}
