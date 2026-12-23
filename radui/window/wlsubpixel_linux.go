//go:build linux

package window

import "git.radon.win/radon/radgo/radui/platform/wayland"

// wl_output's subpixel values (wl_output.subpixel).
const (
	wlSubpixelUnknown = iota
	wlSubpixelNone
	wlSubpixelHorizontalRGB
	wlSubpixelHorizontalBGR
	wlSubpixelVerticalRGB
	wlSubpixelVerticalBGR
)

// wlOutputSubpixel is the subpixel order of one output as seen by the
// windows on it: its geometry names the order of the panel, before the
// output's transform.
func wlOutputSubpixel(o wayland.OutputInfo) Subpixel {
	swap := false
	switch o.Transform {
	case wayland.Transform90, wayland.Transform270, wayland.TransformFlipped90, wayland.TransformFlipped270:
		return SubpixelNone
	case wayland.Transform180, wayland.TransformFlipped:
		// TransformFlipped180 is both, which cancel: it mirrors top
		// to bottom and leaves left and right.
		swap = true
	}
	switch o.Subpixel {
	case wlSubpixelUnknown:
		return SubpixelUnknown
	case wlSubpixelHorizontalRGB:
		if swap {
			return SubpixelBGR
		}
		return SubpixelRGB
	case wlSubpixelHorizontalBGR:
		if swap {
			return SubpixelRGB
		}
		return SubpixelBGR
	}
	return SubpixelNone
}

func (ww *wlWindow) subpixel() Subpixel {
	// Without fractional scale the buffer has a whole scale, which the
	// compositor may resample to the output's.
	if (ww.viewport == nil || ww.scale120 == 0) && ww.w.scale != 1 {
		return SubpixelNone
	}
	on := ww
	for len(on.entered) == 0 && on.parent != nil {
		on = on.parent
	}
	res, found := SubpixelUnknown, false
	outScale := int32(0)
	for id := range on.entered {
		o := ww.b.outputs[id]
		if o == nil {
			continue
		}
		s := wlOutputSubpixel(o.Info)
		if found && (s != res || o.Info.Scale != outScale) {
			return SubpixelNone
		}
		res, outScale, found = s, o.Info.Scale, true
	}
	if !found {
		return on.subpix // on none, such as minimized: as before
	}
	return res
}

// updateSubpixel asks for a redraw when the answer of Window.Subpixel
// has changed.
func (ww *wlWindow) updateSubpixel() {
	if s := ww.subpixel(); s != ww.subpix {
		ww.subpix = s
		ww.w.frameReady = true
	}
	for _, p := range ww.b.windows {
		if p.parent == ww && len(p.entered) == 0 {
			p.updateSubpixel() // it takes ours
		}
	}
}
