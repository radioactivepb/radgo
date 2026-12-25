//go:build unix

package wayland

// Bindings for linux-drm-syncobj-v1: the app and the compositor tell each
// other with points on a DRM timeline when they are done with a buffer.

// SyncobjManager is wp_linux_drm_syncobj_manager_v1.
//
// Experimental: made for package gfx/gpu, and may change with it.
type SyncobjManager struct{ Proxy }

// Dispatch decodes event op for the SyncobjManager (Object). It has no
// events.
func (*SyncobjManager) Dispatch(uint16, *Decoder) error { return nil }

// Destroy destroys the manager. What was made from it stays valid.
func (m *SyncobjManager) Destroy() error { return m.destroy(0) }

// GetSurface turns explicit synchronization on for a surface. From then on
// every commit with a new buffer needs both points. A surface can have
// only one such object: a second one is a protocol error (surface_exists).
func (m *SyncobjManager) GetSurface(s *Surface) (*SyncobjSurface, error) {
	o := &SyncobjSurface{}
	m.NewChild(&o.Proxy, o)
	return o, m.Send(1, func(e *Encoder) { e.Uint(o.id); e.Uint(s.id) })
}

// ImportTimeline gives the compositor a DRM syncobj. It gets a copy of fd.
func (m *SyncobjManager) ImportTimeline(fd int) (*SyncobjTimeline, error) {
	o := &SyncobjTimeline{}
	m.NewChild(&o.Proxy, o)
	return o, m.Send(2, func(e *Encoder) { e.Uint(o.id); e.FD(fd) })
}

// SyncobjTimeline is wp_linux_drm_syncobj_timeline_v1.
//
// Experimental: made for package gfx/gpu, and may change with it.
type SyncobjTimeline struct{ Proxy }

// Dispatch decodes event op for the SyncobjTimeline (Object). It has no
// events.
func (*SyncobjTimeline) Dispatch(uint16, *Decoder) error { return nil }

// Destroy destroys the object. Points that were set stay in force.
func (t *SyncobjTimeline) Destroy() error { return t.destroy(0) }

// SyncobjSurface is wp_linux_drm_syncobj_surface_v1.
//
// Experimental: made for package gfx/gpu, and may change with it.
type SyncobjSurface struct{ Proxy }

// Dispatch decodes event op for the SyncobjSurface (Object). It has no
// events.
func (*SyncobjSurface) Dispatch(uint16, *Decoder) error { return nil }

// Destroy turns explicit synchronization off again.
func (s *SyncobjSurface) Destroy() error { return s.destroy(0) }

// SetAcquirePoint names the point that is signalled when the buffer of the
// next commit may be read.
func (s *SyncobjSurface) SetAcquirePoint(t *SyncobjTimeline, point uint64) error {
	return s.point(1, t, point)
}

// SetReleasePoint names the point that the compositor signals when it is
// done with the buffer of the next commit.
func (s *SyncobjSurface) SetReleasePoint(t *SyncobjTimeline, point uint64) error {
	return s.point(2, t, point)
}

func (s *SyncobjSurface) point(op uint16, t *SyncobjTimeline, point uint64) error {
	return s.Send(op, func(e *Encoder) { e.Uint(t.id); e.Uint(uint32(point >> 32)); e.Uint(uint32(point)) })
}
