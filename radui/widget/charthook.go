package widget

import (
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget/internal/charthook"
)

// The hooks package widget/chart uses (radgo #40): a live tooltip with
// widget content at a point.
func init() {
	charthook.ShowTip = func(owner, content any, at gfx.Point) {
		o, c := owner.(Widget), content.(Widget)
		if r := o.WidgetBase().root; r != nil {
			r.showLiveContent(o, c, at)
		}
	}
	charthook.HideTip = func(owner any) {
		o := owner.(Widget)
		if r := o.WidgetBase().root; r != nil {
			r.hideLiveTip(o)
		}
	}
}
