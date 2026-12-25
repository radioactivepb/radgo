package widget

import (
	"time"

	"git.radon.win/radon/radgo/radui/widget/internal/testhook"
)

// The hooks package widgettest uses to drive a Root (#223).
func init() {
	testhook.SetClock = func(root any, now func() time.Time) { root.(*Root).clock = now }
	testhook.AccessWidget = func(root any, id uint64) any {
		r := root.(*Root)
		if w := r.accessWidgets[uint32(id>>32)]; w != nil && w.WidgetBase().root == r {
			return w
		}
		return nil
	}
	testhook.DropMime = func(root any) string { return root.(*Root).dropMime }
	testhook.Animating = func(root any) bool { return root.(*Root).animating() }
}
