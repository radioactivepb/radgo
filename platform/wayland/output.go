//go:build unix

package wayland

// Output transforms, from wl_output.transform.
const (
	TransformNormal = iota
	Transform90
	Transform180
	Transform270
	TransformFlipped
	TransformFlipped90
	TransformFlipped180
	TransformFlipped270
)

// Output mode flags.
const (
	ModeCurrent   = 1
	ModePreferred = 2
)

// OutputInfo is the state of a wl_output. Updates arrive as a batch that
// ends with done (v2+); Output.Info holds the latest complete batch.
type OutputInfo struct {
	X, Y                      int32
	PhysWidthMM, PhysHeightMM int32
	Subpixel                  int32
	Make, Model               string
	Transform                 int32
	Width, Height             int32 // current mode, in pixels
	RefreshMilliHz            int32
	Scale                     int32
	Name, Description         string
}

// Output is wl_output, a monitor.
type Output struct {
	Proxy
	Info    OutputInfo
	pending OutputInfo
	started bool
	// OnDone is called when a batch of updates is complete and in Info.
	OnDone func()
}

// Dispatch decodes event op for the Output (Object).
func (o *Output) Dispatch(op uint16, m *Decoder) error {
	if !o.started {
		o.pending = o.Info
		if o.pending.Scale == 0 {
			o.pending.Scale = 1
		}
		o.started = true
	}
	p := &o.pending
	switch op {
	case 0:
		p.X, p.Y, p.PhysWidthMM, p.PhysHeightMM = m.Int(), m.Int(), m.Int(), m.Int()
		p.Subpixel, p.Make, p.Model, p.Transform = m.Int(), m.String(), m.String(), m.Int()
	case 1:
		flags, w, h, r := m.Uint(), m.Int(), m.Int(), m.Int()
		if flags&ModeCurrent != 0 {
			p.Width, p.Height, p.RefreshMilliHz = w, h, r
		}
	case 2:
		o.done()
		return nil
	case 3:
		p.Scale = m.Int()
	case 4:
		p.Name = m.String()
	case 5:
		p.Description = m.String()
	}
	if o.ver < 2 { // no done event before v2: every event completes a batch
		o.done()
	}
	return nil
}

func (o *Output) done() {
	o.Info = o.pending
	o.started = false
	if o.OnDone != nil {
		o.OnDone()
	}
}

// Release destroys the output object (v3+); events still on their way are
// dropped.
func (o *Output) Release() error {
	if o.ver < 3 {
		return nil
	}
	return o.destroy(0)
}
