//go:build darwin

package window

import "git.radon.win/radon/radgo/radui/platform/darwin"

// See-through and blurred windows on macOS (#279).
//
// The layer's IOSurface always has its alpha, so a window shows what is
// behind it once it is not opaque and has no background of its own. The blur
// is an NSVisualEffectView under the app's view. The app draws into its
// view's own layer, and a subview would lie on top of that, so the first
// blur puts both views into a new content view, and it stays that way: the
// app's view keeps its size, events, input methods and accessibility.
// Windows that are never translucent are left alone.

// cocoaEffects is what the window has been given.
type cocoaEffects struct {
	translucent, blur bool
	background        darwin.ID // the window's own colour, retained
	holder, effect    darwin.ID // the new content view and the effect in it, retained
}

const (
	materialUnderWindow = 21 // NSVisualEffectMaterialUnderWindowBackground, for this very use
	effectStateActive   = 1  // NSVisualEffectStateActive
	resizeWithSuperview = 2 | 16
)

func (fx *cocoaEffects) release() {
	for _, id := range []darwin.ID{fx.background, fx.effect, fx.holder} {
		if id != 0 {
			id.Release()
		}
	}
	*fx = cocoaEffects{}
}

// applyEffects brings the window up to date with the frame that is about to
// be shown, inside its transaction, and reports whether it changed anything.
func (cw *cocoaWindow) applyEffects() bool {
	fx, w := &cw.fx, cw.w
	on, blur := w.translucent, w.translucent && w.blur
	if cw.parent != nil || fx.translucent == on && fx.blur == blur {
		return false
	}
	pool := darwin.PoolPush()
	defer darwin.PoolPop(pool)
	if fx.translucent != on {
		if fx.background == 0 {
			fx.background = cw.win.Send("backgroundColor").Retain()
		}
		bg := fx.background
		if on {
			// Not clearColor, with which the shadow of a blurred window
			// breaks (seen by the Zed editor's authors).
			bg = darwin.Class("NSColor").Send("colorWithWhite:alpha:", 0.0, 0.0001)
			// Said once, the window takes clicks on clear pixels too, as
			// on the other platforms.
			cw.win.Send("setIgnoresMouseEvents:", false)
		}
		cw.win.Send("setOpaque:", !on)
		cw.win.Send("setBackgroundColor:", bg)
	}
	if blur && fx.effect == 0 {
		cw.addEffectView()
	}
	if fx.effect != 0 {
		fx.effect.Send("setHidden:", !blur)
	}
	// AppKit makes the shadow from the pixels and does not make it anew for
	// each frame: old text would stay behind as a shadow. With the blur the
	// window is a full shape again.
	cw.win.Send("setHasShadow:", !on || blur)
	fx.translucent, fx.blur = on, blur
	return true
}

// addEffectView makes the content view that holds the effect and, over it,
// the app's view.
func (cw *cocoaWindow) addEffectView() {
	fx := &cw.fx
	first := cw.win.Send("firstResponder") == cw.view
	bounds := cw.view.SendRect("bounds")
	fx.holder = darwin.Class("NSView").Send("alloc").Send("initWithFrame:", bounds)
	fx.effect = darwin.Class("NSVisualEffectView").Send("alloc").Send("initWithFrame:", bounds)
	fx.effect.Send("setAutoresizingMask:", uint64(resizeWithSuperview))
	fx.effect.Send("setMaterial:", int64(materialUnderWindow))
	fx.effect.Send("setBlendingMode:", int64(0)) // behind the window
	// Not only while the window is active: a terminal beside the one in use
	// would lose its look, and other desktops don't do that either.
	fx.effect.Send("setState:", int64(effectStateActive))
	fx.holder.Send("setWantsLayer:", true)
	fx.holder.Send("addSubview:", fx.effect)

	cw.win.Send("setContentView:", fx.holder) // cw.view stays alive: cw holds it
	cw.view.Send("setFrame:", fx.holder.SendRect("bounds"))
	cw.view.Send("setAutoresizingMask:", uint64(resizeWithSuperview))
	fx.holder.Send("addSubview:", cw.view) // over the effect
	if first {
		cw.win.Send("makeFirstResponder:", cw.view)
	}
	if l := cw.view.Send("layer"); l != cw.layer {
		cw.layer = l
		l.Send("setContentsGravity:", darwin.String("topLeft"))
		if cw.gpu.bright {
			cw.applyBright()
		}
	}
}

// blurChanged reports whether macOS blurs: not while the user has Reduce
// transparency on.
func (cw *cocoaWindow) blurChanged() bool {
	defer darwin.PoolPop(darwin.PoolPush())
	cw.translucentChanged()
	return !darwin.Class("NSWorkspace").Send("sharedWorkspace").
		SendBool("accessibilityDisplayShouldReduceTransparency")
}

func (cw *cocoaWindow) translucentChanged() {
	if w := cw.w; cw.fx.translucent != w.translucent || cw.fx.blur != (w.translucent && w.blur) {
		w.wantFrame()
	}
}

var _ effectsBackend = (*cocoaWindow)(nil)
