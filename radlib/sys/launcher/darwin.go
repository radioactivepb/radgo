//go:build darwin

package launcher

import (
	"context"
	"strconv"

	"git.radon.win/radon/radgo/radlib/sys/objc"
)

// dock shows the state on the application's dock tile. It runs on the
// main thread, as AppKit requires.
type dock struct {
	app     objc.ID // NSApp
	view    objc.ID // the dock tile's content view while a bar shows
	bar     objc.ID // its NSProgressIndicator
	request int64   // requestUserAttention:'s id, 0 for none
}

const (
	nsInformationalRequest = 10 // NSRequestUserAttentionType
	barHeight              = 12 // points, on a 128-point tile
	barInset               = 8
)

func newBackend(context.Context, *Options) (backend, error) {
	if objc.Load() != nil || objc.Framework("AppKit") != nil {
		return nil, ErrUnavailable
	}
	pool := objc.PoolPush()
	defer objc.PoolPop(pool)
	app := objc.Class("NSApplication").Send("sharedApplication")
	if app == 0 || app.Send("dockTile") == 0 {
		return nil, ErrUnavailable
	}
	return &dock{app: app}, nil
}

func (d *dock) apply(st state, what field) error {
	pool := objc.PoolPush()
	defer objc.PoolPop(pool)
	tile := d.app.Send("dockTile")
	if what&fieldCount != 0 {
		label := objc.ID(0) // nil: no badge
		if st.count > 0 {
			label = objc.String(strconv.Itoa(st.count))
		}
		tile.Send("setBadgeLabel:", label)
	}
	if what&fieldProgress != 0 {
		d.progress(tile, st.progress)
	}
	if what&fieldUrgent != 0 {
		if d.request != 0 {
			d.app.Send("cancelUserAttentionRequest:", d.request)
			d.request = 0
		}
		if st.urgent {
			d.request = int64(d.app.Send("requestUserAttention:", int64(nsInformationalRequest)))
		}
	}
	return nil
}

// progress draws the application's icon with a bar p full over its
// bottom as the dock tile's content, or puts the plain icon back for
// p < 0. AppKit has no dock progress bar of its own.
//
// Each value gets a new view and bar: the Dock goes on showing the first
// drawing of a progress bar, whatever value it is given later.
func (d *dock) progress(tile objc.ID, p float64) {
	view, bar := d.view, d.bar
	d.view, d.bar = 0, 0
	if p >= 0 {
		size := tile.SendSize("size")
		d.view = objc.Class("NSImageView").Send("alloc").Send("initWithFrame:", objc.Rect{Size: size})
		d.view.Send("setImage:", d.app.Send("applicationIconImage"))
		frame := objc.Rect{Origin: objc.Point{X: barInset, Y: barInset}, Size: objc.Size{W: size.W - 2*barInset, H: barHeight}}
		d.bar = objc.Class("NSProgressIndicator").Send("alloc").Send("initWithFrame:", frame)
		d.bar.Send("setIndeterminate:", false)
		d.bar.Send("setMinValue:", 0.0)
		d.bar.Send("setMaxValue:", 1.0)
		d.bar.Send("setDoubleValue:", p)
		d.view.Send("addSubview:", d.bar)
		tile.Send("setContentView:", d.view)
	} else if view != 0 {
		// Only a view this Entry set is taken away.
		tile.Send("setContentView:", objc.ID(0))
	}
	tile.Send("display")
	if view != 0 {
		bar.Release()
		view.Release()
	}
}

func (d *dock) close(st state) error {
	return d.apply(initialState(), st.set())
}
