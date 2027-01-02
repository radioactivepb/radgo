//go:build unix

package wayland

// Bindings for color-management-v1 at version 1: what the numbers of a
// surface's pixels mean, which is how HDR gets to a screen. Of the protocol's
// ways to say it only the one with parameters is here, not ICC profiles.

// Numbers that [ColorManager] has for what a compositor can do.
//
// Experimental: made for package gfx/gpu, and may change with it.
const (
	// An intent, for ColorSurface.SetImageDescription.
	ColorPerceptual uint32 = 0
	// Features: ColorManager.CreateParams, the two SetMastering methods of
	// ColorParams, and that these can go beyond the primaries and the light
	// that the numbers 0 to 1 have.
	ColorFeatureParametric uint32 = 1
	ColorFeatureMastering  uint32 = 5
	ColorFeatureBeyond     uint32 = 6
	// Transfer functions: numbers that are light itself, below 0 and above 1
	// too, and SMPTE ST 2084.
	ColorTransferLinear uint32 = 5
	ColorTransferPQ     uint32 = 11
	// Primaries: those of sRGB, and of ITU-R BT.2020.
	ColorPrimariesSRGB uint32 = 1
	ColorPrimaries2020 uint32 = 6
)

// ColorManager is wp_color_manager_v1. After the bind the compositor says
// what it can do, and then calls OnDone. Asking for anything else is a
// protocol error.
//
// Experimental: made for package gfx/gpu, and may change with it.
type ColorManager struct {
	Proxy
	OnIntent    func(intent uint32)
	OnFeature   func(feature uint32)
	OnTransfer  func(transfer uint32)
	OnPrimaries func(primaries uint32)
	OnDone      func()
}

// Dispatch decodes event op for the ColorManager (Object).
func (c *ColorManager) Dispatch(op uint16, m *Decoder) error {
	if op == 4 {
		if c.OnDone != nil {
			c.OnDone()
		}
		return nil
	}
	if fs := [...]func(uint32){c.OnIntent, c.OnFeature, c.OnTransfer, c.OnPrimaries}; int(op) < len(fs) {
		if v := m.Uint(); fs[op] != nil && m.Err == nil {
			fs[op](v)
		}
	}
	return nil
}

// Destroy destroys the manager. What was made from it stays valid.
func (c *ColorManager) Destroy() error { return c.destroy(0) }

// GetSurface returns what sets the colours of a surface. A surface can have
// only one such object: a second one is a protocol error (surface_exists).
func (c *ColorManager) GetSurface(s *Surface) (*ColorSurface, error) {
	o := &ColorSurface{}
	c.NewChild(&o.Proxy, o)
	return o, c.Send(2, func(e *Encoder) { e.Uint(o.id); e.Uint(s.id) })
}

// GetFeedback returns what tells which colours suit a surface best.
func (c *ColorManager) GetFeedback(s *Surface) (*ColorFeedback, error) {
	o := &ColorFeedback{}
	c.NewChild(&o.Proxy, o)
	return o, c.Send(3, func(e *Encoder) { e.Uint(o.id); e.Uint(s.id) })
}

// CreateParams starts a description (ColorFeatureParametric).
func (c *ColorManager) CreateParams() (*ColorParams, error) {
	o := &ColorParams{}
	c.NewChild(&o.Proxy, o)
	return o, c.Send(5, func(e *Encoder) { e.Uint(o.id) })
}

// ColorSurface is wp_color_management_surface_v1.
//
// Experimental: made for package gfx/gpu, and may change with it.
type ColorSurface struct{ Proxy }

// Dispatch decodes event op for the ColorSurface (Object). It has no events.
func (*ColorSurface) Dispatch(uint16, *Decoder) error { return nil }

// Destroy destroys the object. From the next commit on the surface has the
// colours of one that never had any set.
func (c *ColorSurface) Destroy() error { return c.destroy(0) }

// SetImageDescription sets what the numbers of the buffers mean from the next
// commit on. The description must be ready, and can be destroyed after this.
func (c *ColorSurface) SetImageDescription(d *ColorDescription, intent uint32) error {
	return c.Send(1, func(e *Encoder) { e.Uint(d.id); e.Uint(intent) })
}

// UnsetImageDescription has the surface look from the next commit on as one
// that never had a description.
func (c *ColorSurface) UnsetImageDescription() error { return c.Send(2, nil) }

// ColorFeedback is wp_color_management_surface_feedback_v1. OnChanged is
// called when the answer to GetPreferred is another one.
//
// Experimental: made for package gfx/gpu, and may change with it.
type ColorFeedback struct {
	Proxy
	OnChanged func()
}

// Dispatch decodes event op for the ColorFeedback (Object).
func (c *ColorFeedback) Dispatch(op uint16, _ *Decoder) error {
	if op == 0 && c.OnChanged != nil {
		c.OnChanged()
	}
	return nil
}

// Destroy destroys the object.
func (c *ColorFeedback) Destroy() error { return c.destroy(0) }

// GetPreferred returns the description that suits the surface best where it
// is now, such as that of its screen. It is one with parameters, which
// needs ColorFeatureParametric.
func (c *ColorFeedback) GetPreferred() (*ColorDescription, error) {
	o := &ColorDescription{}
	c.NewChild(&o.Proxy, o)
	return o, c.Send(2, func(e *Encoder) { e.Uint(o.id) })
}

// ColorParams is wp_image_description_creator_params_v1: a description in
// the making. The transfer function and the primaries must be set, and nothing
// twice.
//
// Experimental: made for package gfx/gpu, and may change with it.
type ColorParams struct{ Proxy }

// Dispatch decodes event op for the ColorParams (Object). It has no events.
func (*ColorParams) Dispatch(uint16, *Decoder) error { return nil }

// Create makes the description and ends the ColorParams.
func (c *ColorParams) Create() (*ColorDescription, error) {
	o := &ColorDescription{}
	c.NewChild(&o.Proxy, o)
	return o, c.SendDestructor(0, func(e *Encoder) { e.Uint(o.id) })
}

// SetTransfer sets one of the transfer functions that the manager named.
func (c *ColorParams) SetTransfer(transfer uint32) error {
	return c.Send(1, func(e *Encoder) { e.Uint(transfer) })
}

// SetPrimaries sets one of the primaries that the manager named.
func (c *ColorParams) SetPrimaries(primaries uint32) error {
	return c.Send(3, func(e *Encoder) { e.Uint(primaries) })
}

// SetMasteringPrimaries says which colours the picture has at most: the x and y
// of red, green, blue and white, times a million (ColorFeatureMastering).
func (c *ColorParams) SetMasteringPrimaries(xy [8]int32) error {
	return c.Send(6, func(e *Encoder) {
		for _, v := range xy {
			e.Int(v)
		}
	})
}

// SetMasteringLuminance sets how dark the picture can be, in 1/10000 cd/m²,
// and how bright, in cd/m² (ColorFeatureMastering).
func (c *ColorParams) SetMasteringLuminance(low, high uint32) error {
	return c.Send(7, func(e *Encoder) { e.Uint(low); e.Uint(high) })
}

// SetMaxCLL sets the brightest light of any pixel, in cd/m².
func (c *ColorParams) SetMaxCLL(light uint32) error {
	return c.Send(8, func(e *Encoder) { e.Uint(light) })
}

// ColorDescription is wp_image_description_v1. OnReady or OnFailed is called
// once. It is of no use before, nor after OnFailed.
//
// Experimental: made for package gfx/gpu, and may change with it.
type ColorDescription struct {
	Proxy
	OnFailed func(cause uint32, message string)
	OnReady  func()
}

// Dispatch decodes event op for the ColorDescription (Object).
func (c *ColorDescription) Dispatch(op uint16, m *Decoder) error {
	switch op {
	case 0:
		cause, message := m.Uint(), m.String()
		if c.OnFailed != nil && m.Err == nil {
			c.OnFailed(cause, message)
		}
	case 1:
		if c.OnReady != nil {
			c.OnReady()
		}
	}
	return nil
}

// Destroy destroys the object. A surface that has the description keeps it.
func (c *ColorDescription) Destroy() error { return c.destroy(0) }

// GetInformation asks what a description from GetPreferred says.
func (c *ColorDescription) GetInformation() (*ColorInformation, error) {
	o := &ColorInformation{}
	c.NewChild(&o.Proxy, o)
	return o, c.Send(1, func(e *Encoder) { e.Uint(o.id) })
}

// ColorInformation is wp_image_description_info_v1. It ends with OnDone.
//
// Experimental: made for package gfx/gpu, and may change with it.
type ColorInformation struct {
	Proxy
	OnDone func()
	// OnTransfer and OnPrimaries give numbers as of ColorManager.
	OnTransfer  func(transfer uint32)
	OnPrimaries func(primaries uint32)
	// OnLuminances is what the numbers can say, and OnTargetLuminance what the
	// screen can show. The units are those of ColorParams.SetMasteringLuminance.
	OnLuminances      func(low, high, white uint32)
	OnTargetLuminance func(low, high uint32)
}

// Dispatch decodes event op for the ColorInformation (Object).
func (c *ColorInformation) Dispatch(op uint16, m *Decoder) error {
	switch op {
	case 0:
		c.conn.destroyed(c.id)
		if c.OnDone != nil {
			c.OnDone()
		}
	case 1:
		fd := m.FD()
		if m.Uint(); m.Err == nil {
			closeFD(fd) // an ICC profile
		}
	case 3:
		if v := m.Uint(); c.OnPrimaries != nil {
			c.OnPrimaries(v)
		}
	case 5:
		if v := m.Uint(); c.OnTransfer != nil {
			c.OnTransfer(v)
		}
	case 6:
		if low, high, white := m.Uint(), m.Uint(), m.Uint(); c.OnLuminances != nil && m.Err == nil {
			c.OnLuminances(low, high, white)
		}
	case 8:
		if low, high := m.Uint(), m.Uint(); c.OnTargetLuminance != nil && m.Err == nil {
			c.OnTargetLuminance(low, high)
		}
	}
	return nil
}

// eventFDs counts the descriptors of event op (fdEventer).
func (*ColorInformation) eventFDs(op uint16) int {
	if op == 1 {
		return 1
	}
	return 0
}
