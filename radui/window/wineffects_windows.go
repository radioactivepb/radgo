//go:build windows

package window

import (
	"context"

	"git.radon.win/radon/radgo/radlib/sys/power"
	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// See-through and blurred windows on Windows (#279).
//
// The desktop ignores the alpha of a GDI window until it is asked to take it
// (DwmSetClientAlpha); BitBlt then hands it the framebuffer's, which is
// premultiplied as it wants it. The blur is the acrylic backdrop of Windows
// 11 22H2: DWM draws it as part of the frame, so the frame is extended over
// the whole client area while it is on. Windows that are never translucent
// make none of these calls.

// winEffects is what the desktop has been told; UI thread only.
type winEffects struct {
	translucent, blur bool
	noTitle           bool // of a blurred window: Windows draws it no title bar
}

// blurMargins extends the frame over the whole client area. Margins of -1 do
// that too, but DWM then draws its caption buttons, which show through under
// the app's own title bar. It draws none in the frame's lower edge, here as
// high as any window.
func (fx winEffects) blurMargins() win32.Margins {
	switch {
	case !fx.blur:
		return win32.Margins{}
	case fx.noTitle:
		return win32.Margins{Bottom: 1 << 15}
	}
	return win32.Margins{Left: -1, Right: -1, Top: -1, Bottom: -1}
}

// wantedEffects is what the desktop is to be told; UI thread only.
func (ww *winWindow) wantedEffects() winEffects {
	blur := ww.w.translucent && ww.w.blur
	return winEffects{ww.w.translucent, blur, blur && (ww.custom || ww.bare)}
}

// applyEffects brings the desktop up to date before a frame is shown, and
// reports whether that frame has to be copied in full: the parts of the
// window that GDI filled have no alpha of their own.
func (ww *winWindow) applyEffects() (changed bool) {
	fx := &ww.fx
	want := ww.wantedEffects()
	if *fx == want {
		return false
	}
	if want.translucent != fx.translucent {
		_ = win32.DwmSetClientAlpha(ww.hwnd, want.translucent)
	}
	if want.blur != fx.blur || want.noTitle != fx.noTitle {
		kind := uint32(win32.DWMSBT_AUTO)
		if want.blur {
			kind = win32.DWMSBT_TRANSIENTWINDOW
		}
		if win32.DwmSetWindowAttribute(ww.hwnd, win32.DWMWA_SYSTEMBACKDROP_TYPE, kind) == nil || !want.blur {
			_ = win32.DwmExtendFrameIntoClientArea(ww.hwnd, want.blurMargins())
		}
	}
	*fx = want
	ww.applyCorners() // they can go by translucent
	return true
}

// canBlur reports whether Windows draws acrylic now: it knows the attribute
// (setting it to what it is changes nothing), the user has not turned
// Transparency effects off, and battery saver is off, which puts a plain
// colour in its place.
func (ww *winWindow) canBlur() bool {
	if v, err := win32.RegDWORD(win32.HKEY_CURRENT_USER, personalizeKey, "EnableTransparency"); err == nil && v == 0 {
		return false
	}
	if st, err := power.Read(context.Background()); err == nil && st.PowerSaver {
		return false
	}
	kind := uint32(win32.DWMSBT_AUTO)
	if ww.fx.blur {
		kind = win32.DWMSBT_TRANSIENTWINDOW
	}
	return win32.DwmSetWindowAttribute(ww.hwnd, win32.DWMWA_SYSTEMBACKDROP_TYPE, kind) == nil
}

func (h winWin) blurChanged() (can bool) {
	h.call(func() { can = h.ww.canBlur() })
	h.translucentChanged()
	return can
}

func (h winWin) translucentChanged() {
	changed := false
	h.call(func() { changed = h.ww.fx != h.ww.wantedEffects() })
	if changed {
		h.ww.w.wantFrame()
	}
}

var _ effectsBackend = winWin{}
