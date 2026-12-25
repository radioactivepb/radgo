//go:build unix

package wayland

// Bindings for presentation-time: when a frame was on the screen.

// Presentation is wp_presentation.
//
// Experimental: only a test program of this module uses it yet.
type Presentation struct {
	Proxy
	// OnClockID names the clock of the times, as clock_gettime does.
	OnClockID func(id uint32)
}

// Dispatch decodes event op for the Presentation (Object).
func (p *Presentation) Dispatch(op uint16, m *Decoder) error {
	if op == 0 {
		if v := m.Uint(); p.OnClockID != nil {
			p.OnClockID(v)
		}
	}
	return nil
}

// Destroy destroys the object. Feedback asked for before still comes.
func (p *Presentation) Destroy() error { return p.destroy(0) }

// Feedback asks when the next commit of s is on the screen.
func (p *Presentation) Feedback(s *Surface) (*PresentationFeedback, error) {
	f := &PresentationFeedback{}
	p.NewChild(&f.Proxy, f)
	return f, p.Send(1, func(e *Encoder) { e.Uint(s.id); e.Uint(f.id) })
}

// Presented says how a frame got on the screen.
//
// Experimental: only a test program of this module uses it yet.
type Presented struct {
	Sec     uint64 // the time, on the clock of Presentation.OnClockID
	Nsec    uint32
	Refresh uint32 // nanoseconds until the next refresh, 0 if unknown
	Seq     uint64 // count of the output's refreshes
	Flags   PresentedFlags
}

// PresentedFlags are details of a [Presented].
//
// Experimental: only a test program of this module uses it yet.
type PresentedFlags uint32

const (
	PresentedVsync        PresentedFlags = 1 << iota // shown without tearing
	PresentedHwClock                                 // the display hardware gave the time
	PresentedHwCompletion                            // the display hardware told that it was shown
	PresentedZeroCopy                                // the buffer itself is on the screen, not a copy
)

// PresentationFeedback is wp_presentation_feedback. One of its functions is
// called once, and then the object is gone.
//
// Experimental: only a test program of this module uses it yet.
type PresentationFeedback struct {
	Proxy
	OnPresented func(p Presented)
	OnDiscarded func() // the frame was never on the screen
}

// Dispatch decodes event op for the PresentationFeedback (Object).
func (f *PresentationFeedback) Dispatch(op uint16, m *Decoder) error {
	switch op {
	case 1:
		var p Presented
		hi := m.Uint()
		p.Sec = uint64(hi)<<32 | uint64(m.Uint())
		p.Nsec, p.Refresh = m.Uint(), m.Uint()
		hi = m.Uint()
		p.Seq = uint64(hi)<<32 | uint64(m.Uint())
		p.Flags = PresentedFlags(m.Uint())
		f.conn.destroyed(f.id)
		if f.OnPresented != nil {
			f.OnPresented(p)
		}
	case 2:
		f.conn.destroyed(f.id)
		if f.OnDiscarded != nil {
			f.OnDiscarded()
		}
	}
	return nil
}
