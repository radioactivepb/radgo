package x11

import (
	"errors"
	"slices"
)

// Requests that change the RandR configuration. The backend never
// changes it; the end-to-end tests use these to give Xvfb, whose modes
// have no timings, a mode with a refresh rate.

const (
	rrSetCrtcConfig    = 21
	rrCreateMode       = 16
	rrDestroyMode      = 17
	rrAddOutputMode    = 18
	rrDeleteOutputMode = 19
)

// ModeInfo is a RandR mode: its size in pixels, pixel clock in Hz,
// timings in pixels and lines, and flags.
type ModeInfo struct {
	Width, Height                uint16
	DotClock                     uint32
	HSyncStart, HSyncEnd, HTotal uint16
	VSyncStart, VSyncEnd, VTotal uint16
	Flags                        uint32
	Name                         string
}

// SwapCrtcMode puts a new mode m on the first enabled CRTC (keeping its
// position and outputs) and returns that CRTC's outputs and a function
// that puts the old mode back and removes m. It is for tests.
func (rr *RandR) SwapCrtcMode(m ModeInfo) (outputs []uint32, restore func() error, err error) {
	res, err := rr.screenResources()
	if err != nil {
		return nil, nil, err
	}
	infos, err := rr.crtcInfos(res)
	if err != nil {
		return nil, nil, err
	}
	i := slices.IndexFunc(infos, func(ci crtcInfo) bool { return ci.mode != 0 && len(ci.outputs) > 0 })
	if i < 0 {
		return nil, nil, errors.New("x11: no enabled CRTC")
	}
	old, crtc := infos[i], res.crtcs[i]
	op := rr.ext.MajorOpcode
	var e enc
	e.u32(rr.c.Screen().Root)
	e.u32(0)
	e.u16(m.Width)
	e.u16(m.Height)
	e.u32(m.DotClock)
	e.u16(m.HSyncStart)
	e.u16(m.HSyncEnd)
	e.u16(m.HTotal)
	e.u16(0)
	e.u16(m.VSyncStart)
	e.u16(m.VSyncEnd)
	e.u16(m.VTotal)
	e.u16(uint16(len(m.Name)))
	e.u32(m.Flags)
	e.bytes([]byte(m.Name))
	ck, err := rr.c.sendReply(op, rrCreateMode, e)
	if err != nil {
		return nil, nil, err
	}
	r, err := rr.c.reply(ck)
	if err != nil {
		return nil, nil, err
	}
	mode := le.Uint32(r[8:])
	outMode := func(req byte) error {
		var e enc
		e.u32(old.outputs[0])
		e.u32(mode)
		return rr.c.checked(rr.c.send(op, req, e))
	}
	destroy := func() error {
		var e enc
		e.u32(mode)
		return rr.c.checked(rr.c.send(op, rrDestroyMode, e))
	}
	if err := outMode(rrAddOutputMode); err != nil {
		destroy()
		return nil, nil, err
	}
	if err := rr.setCrtc(crtc, old, mode); err != nil {
		outMode(rrDeleteOutputMode)
		destroy()
		return nil, nil, err
	}
	restore = func() error {
		return errors.Join(rr.setCrtc(crtc, old, old.mode), outMode(rrDeleteOutputMode), destroy())
	}
	return old.outputs, restore, nil
}

// setCrtc sets a CRTC's mode, keeping the rest of ci.
func (rr *RandR) setCrtc(crtc uint32, ci crtcInfo, mode uint32) error {
	res, err := rr.screenResources()
	if err != nil {
		return err
	}
	var e enc
	e.u32(crtc)
	e.u32(0) // CurrentTime
	e.u32(res.config)
	e.i16(ci.x)
	e.i16(ci.y)
	e.u32(mode)
	e.u16(ci.rotation)
	e.pad(2)
	for _, o := range ci.outputs {
		e.u32(o)
	}
	ck, err := rr.c.sendReply(rr.ext.MajorOpcode, rrSetCrtcConfig, e)
	if err != nil {
		return err
	}
	r, err := rr.c.reply(ck)
	if err != nil {
		return err
	}
	if r[1] != 0 {
		return errors.New("x11: RRSetCrtcConfig failed")
	}
	return nil
}
