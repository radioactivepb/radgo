//go:build linux && (amd64 || arm64)

package present

import (
	"git.radon.win/radon/radgo/internal/yuv"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
	"git.radon.win/radon/radgo/radui/platform/wayland"
)

// The compositor is told what the numbers of a wide picture mean with the same
// commit that has the picture, and for every other one that the surface has no
// colours of its own. There are two kinds of numbers.
//
// Light itself, with the primaries of sRGB, is the better one. KWin has a
// setting that makes colours without a description, or with these primaries,
// more intense. It doesn't tell anybody, so only with them a window looks the
// same with HDR as without.
//
// The other one is HDR10, light as SMPTE ST 2084 writes it, with the primaries
// of BT.2020. Compositors that know no light beyond white in the first have that.

const (
	// The light that the compositor shows as it does the white of other
	// windows, in cd/m²: what the protocol says of the two.
	whiteLinear, whitePQ = 80, 203
	// A screen that is hardly brighter than white isn't worth it.
	leastHeadroom = 1.2
)

// Encoding says what wide pictures have for what is on a canvas. Its curve is
// the one that KWin takes for a surface without colours of its own, and
// Mutter and wlroots too: not that of sRGB, but the 2.2nd power.
func (c *Chain) Encoding() device.Encoding {
	if c.d.colors.linear() {
		return device.Encoding{Output: device.LinearSRGB, Curve: device.Gamma22, White: 1}
	}
	return device.Encoding{Output: device.PQ2020, Curve: device.Gamma22, White: whitePQ / 10000.}
}

// primaries2020 are those of BT.2020, for SetMasteringPrimaries.
var primaries2020 = [8]int32{708000, 292000, 170000, 797000, 131000, 46000, 312700, 329000}

// colorManager is what a compositor can do with colours.
type colorManager struct {
	proxy    *wayland.ColorManager // nil without color-management-v1
	features struct{ parametric, mastering, beyond, perceptual, pq, bt2020, light, srgb, done bool }
}

func (m *colorManager) bind(reg *wayland.Registry) error {
	g, ok := reg.Find("wp_color_manager_v1")
	if !ok {
		return nil
	}
	m.listen()
	return reg.Bind(g, 1, &m.proxy.Proxy, m.proxy)
}

func (m *colorManager) listen() {
	m.proxy = &wayland.ColorManager{}
	h := &m.features
	m.proxy.OnIntent = func(v uint32) { h.perceptual = h.perceptual || v == wayland.ColorPerceptual }
	m.proxy.OnFeature = func(v uint32) {
		h.parametric = h.parametric || v == wayland.ColorFeatureParametric
		h.mastering = h.mastering || v == wayland.ColorFeatureMastering
		h.beyond = h.beyond || v == wayland.ColorFeatureBeyond
	}
	m.proxy.OnTransfer = func(v uint32) {
		h.pq = h.pq || v == wayland.ColorTransferPQ
		h.light = h.light || v == wayland.ColorTransferLinear
	}
	m.proxy.OnPrimaries = func(v uint32) {
		h.bt2020 = h.bt2020 || v == wayland.ColorPrimaries2020
		h.srgb = h.srgb || v == wayland.ColorPrimariesSRGB
	}
	m.proxy.OnDone = func() { h.done = true }
}

// can reports whether the compositor can show wide pictures.
func (m *colorManager) can() bool {
	h := m.features
	return m.proxy != nil && h.done && h.perceptual && h.parametric && (h.pq && h.bt2020 || m.linear())
}

// linear reports whether wide pictures have light itself.
func (m *colorManager) linear() bool {
	h := m.features
	return h.light && h.srgb && h.mastering && h.beyond
}

func (m *colorManager) close() {
	if m.proxy != nil {
		m.proxy.Destroy()
		m.proxy = nil
	}
}

// colors are those of a chain's surface.
type colors struct {
	asked    bool // what the screen can do
	feedback *wayland.ColorFeedback
	coming   *wayland.ColorDescription // the screen's, until it has said all
	screen   float64                   // its headroom, or 1

	making   *wayland.ColorDescription // ours, until the compositor has it ready
	makingOf float64
	made     *wayland.ColorDescription // ours, for a screen with the headroom
	headroom float64

	surface *wayland.ColorSurface
	set     *wayland.ColorDescription // what the surface has
}

// Headroom returns how many times as bright as white the surface's screen can
// be, as far as a wide picture can make use of it. It is 1 on a screen that
// can't, and while the compositor is asked, which the first call does; and 0
// if the chain can't have wide pictures, or not any more.
func (c *Chain) Headroom() float64 {
	m := &c.d.colors
	if len(c.wide.mods) == 0 || !m.can() {
		return 0
	}
	if !c.color.asked {
		c.color.asked = true
		if err := c.color.watch(m, c.surface); err != nil {
			c.fail(err)
		}
	}
	if c.color.screen <= 1 {
		return 1
	}
	return max(c.color.headroom, 1) // the former one until the new one's description is ready
}

// SetWide says whether Next returns pictures of device.RGBA16F, with numbers as
// Encoding says, or the usual ones of device.BGRA8.
func (c *Chain) SetWide(wide bool) {
	if c.kind = &c.usual; wide {
		c.kind = &c.wide
	}
}

func (c *colors) watch(m *colorManager, s *wayland.Surface) (err error) {
	if c.feedback, err = m.proxy.GetFeedback(s); err != nil {
		return err
	}
	c.feedback.OnChanged = func() { c.ask(m) }
	return c.ask(m)
}

// ask asks what the screen can show. An error is the connection's, which
// everything else finds out too.
func (c *colors) ask(m *colorManager) error {
	drop(&c.coming)
	d, err := c.feedback.GetPreferred()
	if err != nil {
		return err
	}
	c.coming = d
	d.OnFailed = func(uint32, string) { c.found(m, 1) } // such as when the surface has just lost its screen
	d.OnReady = func() {
		i, err := d.GetInformation()
		if err != nil {
			return
		}
		paper, most := uint32(0), uint32(0)
		i.OnLuminances = func(_, high, white uint32) {
			if paper = white; most == 0 {
				most = high
			}
		}
		i.OnTargetLuminance = func(_, high uint32) { most = high }
		i.OnDone = func() {
			if c.coming != d {
				return // asked again since
			}
			h := 1.
			if paper > 0 {
				h = yuv.Headroom(float64(most) / float64(paper))
			}
			if h < leastHeadroom {
				h = 1
			}
			c.found(m, h)
		}
	}
	return nil
}

func drop(d **wayland.ColorDescription) {
	if *d != nil {
		(*d).Destroy()
	}
	*d = nil
}

// found has a description made for a screen with the headroom.
func (c *colors) found(m *colorManager, headroom float64) {
	drop(&c.coming)
	c.screen = headroom
	if headroom == 1 || c.making != nil && headroom == c.makingOf {
		return
	}
	drop(&c.making) // also if the screen has gone back to what we have one for
	if headroom == c.headroom {
		return
	}
	p, err := m.proxy.CreateParams()
	if err != nil {
		return
	}
	// The most is cut, so that it is no more than the screen has.
	most, least := uint32(headroom*whitePQ), uint32(50)
	if m.linear() {
		p.SetTransfer(wayland.ColorTransferLinear)
		p.SetPrimaries(wayland.ColorPrimariesSRGB)
		most, least = uint32(headroom*whiteLinear), 2000 // what 0 stands for, as in other windows
	} else {
		p.SetTransfer(wayland.ColorTransferPQ)
		p.SetPrimaries(wayland.ColorPrimaries2020)
	}
	if m.features.mastering {
		p.SetMasteringPrimaries(primaries2020)
		p.SetMasteringLuminance(least, most)
	}
	p.SetMaxCLL(most)
	d, err := p.Create()
	if err != nil {
		return
	}
	c.making, c.makingOf = d, headroom
	d.OnFailed = func(uint32, string) { drop(&c.making) } // Headroom stays 1
	d.OnReady = func() {
		c.making = nil
		if c.made != nil {
			c.made.Destroy() // a surface that has it keeps it
		}
		c.made, c.headroom = d, headroom
	}
}

// attach has the surface's next commit say what the numbers of its picture
// mean.
func (c *colors) attach(m *colorManager, s *wayland.Surface, wide bool) (err error) {
	want := c.made
	if !wide {
		want = nil
	}
	if want == c.set {
		return nil
	}
	if c.surface == nil {
		if c.surface, err = m.proxy.GetSurface(s); err != nil {
			return err
		}
	}
	c.set = want
	if want == nil {
		return c.surface.UnsetImageDescription()
	}
	return c.surface.SetImageDescription(want, wayland.ColorPerceptual)
}

func (c *colors) close() {
	for _, d := range []**wayland.ColorDescription{&c.coming, &c.making, &c.made} {
		drop(d)
	}
	if c.feedback != nil {
		c.feedback.Destroy()
	}
	if c.surface != nil {
		c.surface.Destroy()
	}
	*c = colors{asked: true}
}
