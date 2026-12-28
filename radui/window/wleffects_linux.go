package window

import (
	"encoding/binary"
	"image"
	"math"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/platform/wayland"
	"git.radon.win/radon/radgo/radui/platform/wayland/staging"
)

// Opaque regions and blur on Wayland (#279).
//
// Both are regions of the surface that take effect with its next commit, so
// they are sent with a frame (sendRegions), and only when they have changed.

// wlEffects is what the compositor offers.
type wlEffects struct {
	// ext-background-effect-v1. Its compositor says at any time whether it
	// blurs (Capabilities).
	ext     *staging.BackgroundEffectManager
	extName uint32
	// KDE's own protocol, which has no such event: KWin takes the global
	// away while its Blur effect is off.
	kwin     *staging.KWinBlurManager
	kwinName uint32
}

// wlWinEffects is what a window's surface has.
type wlWinEffects struct {
	// opaque says whether the frame that is being shown is; pixels whether
	// the last frame's pixels, of size, were found to be so.
	opaque, pixels bool
	size           image.Point
	sent           [4]image.Rectangle // the opaque region
	ext            *staging.BackgroundEffect
	kwin           *staging.KWinBlur
	blurred        image.Rectangle // the region that ext or kwin has
	blurRound      wlRadii         // and its corners
}

// effectGlobal takes a global that offers blur, also one that comes later.
func (b *wlBackend) effectGlobal(g wayland.Global) {
	fx := &b.effects
	switch {
	case g.Interface == "ext_background_effect_manager_v1" && fx.ext == nil:
		m := &staging.BackgroundEffectManager{}
		m.OnCapabilities = func(uint32) { b.blurOffered() }
		if b.reg.Bind(g, 1, &m.Proxy, m) == nil {
			fx.ext, fx.extName = m, g.Name
		}
	case g.Interface == "org_kde_kwin_blur_manager" && fx.kwin == nil:
		m := &staging.KWinBlurManager{}
		if b.reg.Bind(g, 1, &m.Proxy, m) == nil {
			fx.kwin, fx.kwinName = m, g.Name
			b.blurOffered()
		}
	}
}

// effectRemoved is called for each global that goes away.
func (b *wlBackend) effectRemoved(name uint32) {
	fx := &b.effects
	switch {
	case fx.ext != nil && name == fx.extName:
		for _, ww := range b.windows {
			ww.dropBlur()
		}
		fx.ext.Destroy()
		fx.ext = nil
	case fx.kwin != nil && name == fx.kwinName:
		for _, ww := range b.windows {
			ww.dropBlur()
		}
		fx.kwin = nil // it has no destructor
	default:
		return
	}
	b.blurOffered()
}

// blurOffered has the windows that want blur draw a frame after the
// compositor's answer has changed.
func (b *wlBackend) blurOffered() {
	for _, ww := range b.windows {
		if ww.w.blur {
			ww.w.wantFrame()
		}
	}
}

func (fx *wlEffects) extBlurs() bool {
	return fx.ext != nil && fx.ext.Capabilities&staging.BackgroundEffectBlur != 0
}

func (ww *wlWindow) blurChanged() bool {
	fx := &ww.b.effects
	can := fx.extBlurs() || fx.kwin != nil
	if on := ww.effects.ext != nil || ww.effects.kwin != nil; on != (ww.w.blur && can) {
		ww.w.wantFrame()
	}
	return can
}

func (ww *wlWindow) translucentChanged() { ww.w.wantFrame() }

// judge notes whether the frame that present shows is opaque. surf is the
// CPU renderer's picture, nil for a Renderer's.
func (ww *wlWindow) judge(surf *gfx.Surface, damage []gfx.Rect) {
	fx, w := &ww.effects, ww.w
	switch {
	case w.translucent:
		fx.opaque, fx.pixels = false, false
	case w.opaque || surf == nil:
		// A Renderer makes a window without Translucent opaque.
		fx.opaque, fx.pixels = true, false
	default:
		size := image.Pt(surf.W, surf.H)
		if damage == nil || size != fx.size {
			fx.pixels = opaquePixels(surf, image.Rectangle{Max: size})
		} else if fx.pixels {
			for _, r := range deviceRects(damage, w.scale, image.Rectangle{Max: size}) {
				if !opaquePixels(surf, r) {
					fx.pixels = false
					break
				}
			}
		}
		fx.opaque, fx.size = fx.pixels, size
	}
}

// opaquePixels reports whether all pixels of s in r are opaque.
func opaquePixels(s *gfx.Surface, r image.Rectangle) bool {
	const two = 0xff000000_ff000000 // the alpha of two pixels
	for y := r.Min.Y; y < r.Max.Y; y++ {
		row := s.Pix[y*s.Stride+r.Min.X*4 : y*s.Stride+r.Max.X*4]
		for len(row) >= 32 {
			q := row[:32]
			row = row[32:]
			if binary.LittleEndian.Uint64(q)&binary.LittleEndian.Uint64(q[8:])&
				binary.LittleEndian.Uint64(q[16:])&binary.LittleEndian.Uint64(q[24:])&two != two {
				return false
			}
		}
		for ; len(row) >= 4; row = row[4:] {
			if row[3] != 0xff {
				return false
			}
		}
	}
	return true
}

// sendRegions sends the regions that have changed, before the commit of a
// buffer of bw x bh pixels with the content at at.
func (ww *wlWindow) sendRegions(at image.Rectangle, bw, bh int) {
	fx := &ww.effects
	m, t := ww.marginW(), ww.titleH()
	content := surfaceRect(at, bw, bh, ww.w.width+2*m, ww.w.height+t+2*m)

	round := ww.corners()
	below := round // the content's
	if t > 0 {
		below.top = 0
	}
	var opaque [4]image.Rectangle
	if fx.opaque {
		p := opaqueParts(content, below)
		copy(opaque[:], p[:])
		if t > 0 {
			// The title bar needs two, and the content one less.
			p := opaqueParts(ww.opaqueTitle(at, bw, bh), wlRadii{top: round.top})
			opaque[0], opaque[3] = p[0], p[1]
		}
	}
	if opaque != fx.sent && ww.setOpaque(opaque) == nil {
		fx.sent = opaque
	}
	ww.sendBlur(content, below)
}

// opaqueTitle returns the part of RadUI's own title bar that is opaque.
func (ww *wlWindow) opaqueTitle(at image.Rectangle, bw, bh int) image.Rectangle {
	m, t, s := float64(ww.marginW()), float64(ww.titleH()), ww.w.scale
	const e = 1e-6
	return surfaceRect(image.Rect(
		int(math.Ceil(m*s-e)), int(math.Ceil(m*s-e)),
		int(math.Floor((m+float64(ww.w.width))*s+e)), min(at.Min.Y, int(math.Floor((m+t)*s+e))),
	), bw, bh, ww.w.width+int(2*m), ww.w.height+int(t+2*m))
}

// surfaceRect converts r, pixels of a buffer of bw x bh, to the units of a
// surface of w x h. It leaves out units that r covers only partly.
func surfaceRect(r image.Rectangle, bw, bh, w, h int) image.Rectangle {
	x, y := float64(w)/float64(bw), float64(h)/float64(bh)
	const e = 1e-6
	return image.Rectangle{
		Min: image.Pt(int(math.Ceil(float64(r.Min.X)*x-e)), int(math.Ceil(float64(r.Min.Y)*y-e))),
		Max: image.Pt(int(math.Floor(float64(r.Max.X)*x+e)), int(math.Floor(float64(r.Max.Y)*y+e))),
	}
}

func (ww *wlWindow) setOpaque(rs [4]image.Rectangle) error {
	if rs == ([4]image.Rectangle{}) {
		return ww.surface.SetOpaqueRegion(nil)
	}
	r, err := ww.region(rs[:]...)
	if err != nil {
		return err
	}
	defer r.Destroy()
	return ww.surface.SetOpaqueRegion(r)
}

func (ww *wlWindow) region(rs ...image.Rectangle) (*wayland.Region, error) {
	r, err := ww.b.comp.CreateRegion()
	if err != nil {
		return nil, err
	}
	for _, q := range rs {
		if !q.Empty() {
			r.Add(int32(q.Min.X), int32(q.Min.Y), int32(q.Dx()), int32(q.Dy()))
		}
	}
	return r, nil
}

// sendBlur gives the surface the blur that the app asked for, behind at
// without its round corners.
func (ww *wlWindow) sendBlur(at image.Rectangle, round wlRadii) {
	fx, has := &ww.b.effects, &ww.effects
	ext := ww.w.blur && fx.extBlurs()
	kwin := ww.w.blur && !ext && fx.kwin != nil
	if has.ext != nil && !ext || has.kwin != nil && !kwin {
		ww.dropBlur()
	}
	if !ext && !kwin || (has.ext != nil || has.kwin != nil) && has.blurred == at && has.blurRound == round {
		return
	}
	r, err := ww.region(roundedRows(at, round)...)
	if err != nil {
		return
	}
	defer r.Destroy()
	has.blurred, has.blurRound = at, round
	if ext {
		if has.ext == nil {
			if has.ext, err = fx.ext.GetBackgroundEffect(ww.surface); err != nil {
				has.ext = nil
				return
			}
		}
		has.ext.SetBlurRegion(r)
		return
	}
	// KWin takes a new region only from a new object.
	n, err := fx.kwin.Create(ww.surface)
	if err != nil {
		return
	}
	n.SetRegion(r)
	n.Commit()
	if has.kwin != nil {
		has.kwin.Release()
	}
	has.kwin = n
}

// dropBlur takes the blur off the surface from its next commit on.
func (ww *wlWindow) dropBlur() {
	has := &ww.effects
	if has.ext != nil {
		has.ext.Destroy()
		has.ext = nil
	}
	if has.kwin != nil {
		ww.b.effects.kwin.Unset(ww.surface)
		has.kwin.Release()
		has.kwin = nil
	}
}
