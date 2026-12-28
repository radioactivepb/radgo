package widget

import (
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget/internal/videohook"
	"git.radon.win/radon/radgo/radui/window"
)

// The hooks package widget/videoview uses for its controls (#721).
func init() {
	videohook.Fade = func(w any, fade float64) { w.(Widget).WidgetBase().setFade(fade) }
	videohook.Menu = func(owner, items any, anchor gfx.Rect, side window.PopupSide, onClose func()) (close func()) {
		w := owner.(Widget)
		return w.WidgetBase().root.popupMenu(w, items.([]*MenuItem), anchor, side, onClose)
	}
}
