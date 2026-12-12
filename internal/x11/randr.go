package x11

import (
	"errors"
	"slices"
)

// RandR: the monitors of the screen and their refresh rates.
//
// RandR 1.5 lists monitors (RRGetMonitors), which may be a CRTC, a
// client-defined area (RRSetMonitor) or several CRTCs of one tiled
// display. RandR 1.2 to 1.4 have no monitors; there each enabled CRTC is
// one. The refresh rate of a monitor is that of the mode of the CRTC
// driving its first output that has one.

// RandR requests.
const (
	rrQueryVersion              = 0
	rrSelectInput               = 4
	rrGetScreenResources        = 8
	rrGetCrtcInfo               = 20
	rrGetScreenResourcesCurrent = 25
	rrGetOutputPrimary          = 31
	rrGetMonitors               = 42
)

// RandR event masks for RandR.SelectInput.
const (
	RRScreenChangeNotifyMask = 1 << 0
	RRCrtcChangeNotifyMask   = 1 << 1
	RROutputChangeNotifyMask = 1 << 2
)

// RandR mode flags that change the refresh rate.
const (
	rrInterlace  = 1 << 4
	rrDoubleScan = 1 << 5
)

// Limits on what a RandR reply may list. Real servers have a handful of
// each; a reply past them is from a broken or hostile server and is
// refused (errRandRTooMany), so the work Monitors does stays bounded.
const (
	maxCrtcs    = 256 // CRTCs in RRGetScreenResources
	maxMonitors = 256 // monitors in RRGetMonitors
	maxOutputs  = 64  // outputs of one monitor or one CRTC
)

var errRandRTooMany = errors.New("x11: RandR reply lists too many CRTCs, monitors or outputs")

var errConfigChanged = errors.New("x11: RandR configuration changed")

// ErrNoRandR is returned by NewRandR when the server has no RandR 1.2.
var ErrNoRandR = errors.New("x11: no RandR 1.2")

// RandR is the RandR extension at version 1.2 or later.
type RandR struct {
	c            *Conn
	ext          Extension
	Major, Minor uint32 // the version the server agreed to
}

// NewRandR announces RandR 1.5 support and returns the extension if the
// server has 1.2 or later.
func (c *Conn) NewRandR() (*RandR, error) {
	x, err := c.QueryExtension("RANDR")
	if err != nil {
		return nil, err
	}
	if !x.Present {
		return nil, ErrNoRandR
	}
	var e enc
	e.u32(1)
	e.u32(5)
	ck, err := c.sendReply(x.MajorOpcode, rrQueryVersion, e)
	if err != nil {
		return nil, err
	}
	r, err := c.reply(ck)
	if err != nil {
		return nil, err
	}
	maj, mnr := le.Uint32(r[8:]), le.Uint32(r[12:])
	if maj != 1 || mnr < 2 {
		return nil, ErrNoRandR
	}
	return &RandR{c: c, ext: x, Major: maj, Minor: mnr}, nil
}

func (rr *RandR) atLeast(minor uint32) bool { return rr.Minor >= minor }

// SelectInput selects the RandR events in mask (RR...NotifyMask) on win.
func (rr *RandR) SelectInput(win uint32, mask uint16) error {
	var e enc
	e.u32(win)
	e.u16(mask)
	e.pad(2)
	_, err := rr.c.send(rr.ext.MajorOpcode, rrSelectInput, e)
	return err
}

// IsEvent reports whether ev is a RandR event (RRScreenChangeNotify or
// RRNotify).
func (rr *RandR) IsEvent(ev []byte) bool {
	code := Code(ev)
	return rr.ext.FirstEvent != 0 && (code == rr.ext.FirstEvent || code == rr.ext.FirstEvent+1)
}

// Monitor is a monitor in root window coordinates.
type Monitor struct {
	X, Y    int16
	W, H    uint16
	Primary bool
	// Name is the monitor's name atom (RandR 1.5), or 0.
	Name uint32
	// Refresh is the refresh rate in Hz, or 0 if unknown.
	Refresh float64
	// Outputs are the RandR outputs that show it.
	Outputs []uint32
}

// Monitors returns the active monitors of the screen: RRGetMonitors with
// RandR 1.5, the enabled CRTCs before it. Refresh rates come from the
// CRTCs' modes; if those can't be read, they are 0.
func (rr *RandR) Monitors() ([]Monitor, error) {
	var ms []Monitor
	if rr.atLeast(5) {
		var err error
		if ms, err = rr.getMonitors(); err != nil {
			return nil, err
		}
	}
	// A CRTC query fails when the configuration changed since the
	// resources were read; read them again. Any other X error (say a
	// CRTC removed between the two requests) is not retried: the RandR
	// event that comes with such a change makes the backend ask again.
	var res screenResources
	var crtcs []crtcInfo
	var err error
	for range 3 {
		if res, err = rr.screenResources(); err != nil {
			break
		}
		if crtcs, err = rr.crtcInfos(res); !errors.Is(err, errConfigChanged) {
			break
		}
	}
	if err != nil {
		if ms != nil {
			return ms, nil
		}
		return nil, err
	}
	if ms == nil && !rr.atLeast(5) {
		var primary uint32
		if rr.atLeast(3) {
			primary, _ = rr.outputPrimary()
		}
		ms = crtcMonitors(crtcs, res.rates, primary)
	} else {
		setRefresh(ms, crtcs, res.rates)
	}
	return ms, nil
}

func (rr *RandR) getMonitors() ([]Monitor, error) {
	var e enc
	e.u32(rr.c.Screen().Root)
	e.u8(1) // active monitors only
	e.pad(3)
	ck, err := rr.c.sendReply(rr.ext.MajorOpcode, rrGetMonitors, e)
	if err != nil {
		return nil, err
	}
	r, err := rr.c.reply(ck)
	if err != nil {
		return nil, err
	}
	return parseMonitors(r)
}

func (rr *RandR) outputPrimary() (uint32, error) {
	var e enc
	e.u32(rr.c.Screen().Root)
	ck, err := rr.c.sendReply(rr.ext.MajorOpcode, rrGetOutputPrimary, e)
	if err != nil {
		return 0, err
	}
	r, err := rr.c.reply(ck)
	if err != nil {
		return 0, err
	}
	return le.Uint32(r[8:]), nil
}

// screenResources reads the current configuration (without probing the
// hardware, from RandR 1.3).
func (rr *RandR) screenResources() (screenResources, error) {
	r, err := rr.screenResourcesReply()
	if err != nil {
		return screenResources{}, err
	}
	return parseScreenResources(r)
}

func (rr *RandR) screenResourcesReply() ([]byte, error) {
	op := byte(rrGetScreenResources)
	if rr.atLeast(3) {
		op = rrGetScreenResourcesCurrent
	}
	var e enc
	e.u32(rr.c.Screen().Root)
	ck, err := rr.c.sendReply(rr.ext.MajorOpcode, op, e)
	if err != nil {
		return nil, err
	}
	return rr.c.reply(ck)
}

// crtcInfos asks about every CRTC at once and reads the answers.
func (rr *RandR) crtcInfos(res screenResources) ([]crtcInfo, error) {
	if len(res.crtcs) > maxCrtcs {
		return nil, errRandRTooMany
	}
	cks := make([]cookie, len(res.crtcs))
	for i, id := range res.crtcs {
		var e enc
		e.u32(id)
		e.u32(res.config)
		ck, err := rr.c.sendReply(rr.ext.MajorOpcode, rrGetCrtcInfo, e)
		if err != nil {
			return nil, err // the connection is gone
		}
		cks[i] = ck
	}
	out := make([]crtcInfo, 0, len(cks))
	var first error
	for _, ck := range cks {
		r, err := rr.c.reply(ck)
		if err == nil {
			var ci crtcInfo
			if ci, err = parseCrtcInfo(r); err == nil {
				out = append(out, ci)
			}
		}
		if err != nil && first == nil {
			first = err
		}
	}
	return out, first
}

// screenResources is the part of an RRGetScreenResources reply used here.
type screenResources struct {
	config uint32
	crtcs  []uint32
	rates  map[uint32]float64 // mode id to refresh rate in Hz
}

func parseScreenResources(r []byte) (screenResources, error) {
	short := errors.New("x11: short RRGetScreenResources reply")
	if len(r) < 32 {
		return screenResources{}, short
	}
	nc, no, nm := int(le.Uint16(r[16:])), int(le.Uint16(r[18:])), int(le.Uint16(r[20:]))
	if nc > maxCrtcs {
		return screenResources{}, errRandRTooMany
	}
	b := r[32:]
	if len(b) < 4*nc+4*no+32*nm {
		return screenResources{}, short
	}
	res := screenResources{config: le.Uint32(r[12:]), crtcs: make([]uint32, nc), rates: make(map[uint32]float64, nm)}
	for i := range res.crtcs {
		res.crtcs[i] = le.Uint32(b[4*i:])
	}
	b = b[4*nc+4*no:]
	for i := 0; i < nm; i++ {
		m := b[32*i:]
		res.rates[le.Uint32(m)] = ModeRefresh(le.Uint32(m[8:]), le.Uint16(m[16:]), le.Uint16(m[24:]), le.Uint32(m[28:]))
	}
	return res, nil
}

// ModeRefresh returns a mode's refresh rate in Hz from its pixel clock
// (Hz), total width and height (pixels and lines, blanking included) and
// mode flags: a double-scan mode shows each line twice and an interlaced
// one half the lines per field. xrandr halves an interlaced vTotal as an
// integer; this halves it exactly, so 1080i (vTotal 1125) gives 60.00 Hz
// here and 60.05 Hz in xrandr. It returns 0 when the mode doesn't say.
func ModeRefresh(dotClock uint32, hTotal, vTotal uint16, flags uint32) float64 {
	v := float64(vTotal)
	if flags&rrDoubleScan != 0 {
		v *= 2
	}
	if flags&rrInterlace != 0 {
		v /= 2
	}
	if dotClock == 0 || hTotal == 0 || v == 0 {
		return 0
	}
	return float64(dotClock) / (float64(hTotal) * v)
}

// crtcInfo is the part of an RRGetCrtcInfo reply used here.
type crtcInfo struct {
	x, y     int16
	w, h     uint16
	mode     uint32
	rotation uint16
	outputs  []uint32
}

func parseCrtcInfo(r []byte) (crtcInfo, error) {
	if len(r) < 32 {
		return crtcInfo{}, errors.New("x11: short RRGetCrtcInfo reply")
	}
	if r[1] != 0 {
		return crtcInfo{}, errConfigChanged
	}
	n := int(le.Uint16(r[28:]))
	if n > maxOutputs {
		return crtcInfo{}, errRandRTooMany
	}
	if len(r) < 32+4*n {
		return crtcInfo{}, errors.New("x11: short RRGetCrtcInfo reply")
	}
	ci := crtcInfo{x: int16(le.Uint16(r[12:])), y: int16(le.Uint16(r[14:])), w: le.Uint16(r[16:]), h: le.Uint16(r[18:]),
		mode: le.Uint32(r[20:]), rotation: le.Uint16(r[24:]), outputs: make([]uint32, n)}
	for i := range ci.outputs {
		ci.outputs[i] = le.Uint32(r[32+4*i:])
	}
	return ci, nil
}

func parseMonitors(r []byte) ([]Monitor, error) {
	short := errors.New("x11: short RRGetMonitors reply")
	if len(r) < 32 {
		return nil, short
	}
	n := le.Uint32(r[12:])
	// Each monitor takes 24 bytes at least: a count past that is a lie,
	// and is refused before anything is allocated for it.
	if uint64(n) > uint64(len(r)-32)/24 {
		return nil, short
	}
	if n > maxMonitors {
		return nil, errRandRTooMany
	}
	out := make([]Monitor, 0, n)
	b := r[32:]
	for i := uint32(0); i < n; i++ {
		if len(b) < 24 {
			return nil, short
		}
		outs := int(le.Uint16(b[6:]))
		if outs > maxOutputs {
			return nil, errRandRTooMany
		}
		if len(b) < 24+4*outs {
			return nil, short
		}
		m := Monitor{Name: le.Uint32(b), X: int16(le.Uint16(b[8:])), Y: int16(le.Uint16(b[10:])),
			W: le.Uint16(b[12:]), H: le.Uint16(b[14:]), Primary: b[4] != 0, Outputs: make([]uint32, outs)}
		for j := range m.Outputs {
			m.Outputs[j] = le.Uint32(b[24+4*j:])
		}
		out = append(out, m)
		b = b[24+4*outs:]
	}
	return out, nil
}

// crtcMonitors makes a monitor of each enabled CRTC (RandR before 1.5).
func crtcMonitors(crtcs []crtcInfo, rates map[uint32]float64, primary uint32) []Monitor {
	var out []Monitor
	for _, ci := range crtcs {
		if ci.mode == 0 || ci.w == 0 || ci.h == 0 {
			continue
		}
		out = append(out, Monitor{X: ci.x, Y: ci.y, W: ci.w, H: ci.h, Refresh: rates[ci.mode],
			Primary: primary != 0 && slices.Contains(ci.outputs, primary), Outputs: ci.outputs})
	}
	return out
}

// setRefresh gives each monitor the rate of the CRTC of its first output
// that has one. An output on several CRTCs takes the first one's rate.
// The work is linear in the CRTCs' outputs plus the monitors' outputs.
func setRefresh(ms []Monitor, crtcs []crtcInfo, rates map[uint32]float64) {
	byOutput := make(map[uint32]float64)
	for _, ci := range crtcs {
		r := rates[ci.mode]
		if ci.mode == 0 || r <= 0 {
			continue
		}
		for _, o := range ci.outputs {
			if _, ok := byOutput[o]; !ok {
				byOutput[o] = r
			}
		}
	}
	for i := range ms {
		for _, o := range ms[i].Outputs {
			if r := byOutput[o]; r > 0 {
				ms[i].Refresh = r
				break
			}
		}
	}
}
