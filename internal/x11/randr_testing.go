package x11

import (
	"errors"
	"fmt"
	"math"
	"slices"
)

// Tests only. Everything in this file changes the server's RandR
// configuration (modes, CRTCs, monitors). The backend never changes it,
// and no non-test code may call anything here: it lives in a non-test
// file only because the window package's end-to-end tests use it too.
// The linker drops it from programs.

const (
	rrGetOutputInfo    = 9
	rrCreateMode       = 16
	rrDestroyMode      = 17
	rrAddOutputMode    = 18
	rrDeleteOutputMode = 19
	rrSetCrtcConfig    = 21
	rrSetMonitor       = 43
	rrDeleteMonitor    = 44
)

// SetMonitor adds or replaces (by name) a RandR 1.5 monitor on the
// screen: a client-defined area, as xrandr --setmonitor makes. Tests
// only.
func (rr *RandR) SetMonitor(m Monitor) error {
	if !rr.atLeast(5) {
		return errors.New("x11: RandR older than 1.5")
	}
	var e enc
	e.u32(rr.c.Screen().Root)
	e.u32(m.Name)
	var primary uint8
	if m.Primary {
		primary = 1
	}
	e.u8(primary)
	e.u8(0) // not automatic
	e.u16(uint16(len(m.Outputs)))
	e.i16(m.X)
	e.i16(m.Y)
	e.u16(m.W)
	e.u16(m.H)
	e.u32(0) // width in mm
	e.u32(0) // height in mm
	for _, o := range m.Outputs {
		e.u32(o)
	}
	return rr.c.checked(rr.c.send(rr.ext.MajorOpcode, rrSetMonitor, e))
}

// DeleteMonitor removes the RandR 1.5 monitor with the name atom name.
// Tests only.
func (rr *RandR) DeleteMonitor(name uint32) error {
	if !rr.atLeast(5) {
		return errors.New("x11: RandR older than 1.5")
	}
	var e enc
	e.u32(rr.c.Screen().Root)
	e.u32(name)
	return rr.c.checked(rr.c.send(rr.ext.MajorOpcode, rrDeleteMonitor, e))
}

// The names of the modes and monitors the end-to-end tests of this
// package and of window put on the server.
const (
	E2EModeX11      = "radui-x11-e2e-75"
	E2EModeWindow   = "radui-window-e2e-75"
	E2EMonitorX11   = "RADUI-RANDR-E2E"
	E2EMonitorLeft  = "RADUI-E2E-LEFT"
	E2EMonitorRight = "RADUI-E2E-RIGHT"
)

// RemoveE2ELeftovers undoes what an end-to-end test run of this package
// or of window that was killed before its cleanups may have left on the
// server (RemoveLeftovers with the E2E names). Tests only.
func (rr *RandR) RemoveE2ELeftovers() error {
	return rr.RemoveLeftovers([]string{E2EModeX11, E2EModeWindow}, []string{E2EMonitorX11, E2EMonitorLeft, E2EMonitorRight})
}

// RemoveLeftovers deletes the RandR 1.5 monitors with the given names,
// and the modes with the given names, first putting any CRTC showing one
// back on another mode of its output (the preferred one if there is
// one). Tests only.
func (rr *RandR) RemoveLeftovers(modes, monitors []string) error {
	if rr.atLeast(5) && len(monitors) > 0 {
		ms, err := rr.getMonitors()
		if err != nil {
			return err
		}
		for _, n := range monitors {
			a, err := rr.c.InternAtom(n, true)
			if err != nil {
				return err
			}
			if a != 0 && slices.ContainsFunc(ms, func(m Monitor) bool { return m.Name == a }) {
				if err := rr.DeleteMonitor(a); err != nil {
					return fmt.Errorf("x11: deleting leftover monitor %s: %w", n, err)
				}
			}
		}
	}
	r, err := rr.screenResourcesReply()
	if err != nil {
		return err
	}
	ids, outputs, err := modesNamed(r, modes)
	if err != nil || len(ids) == 0 {
		return err
	}
	res, err := parseScreenResources(r)
	if err != nil {
		return err
	}
	infos, err := rr.crtcInfos(res)
	if err != nil {
		return err
	}
	for _, id := range ids {
		for i, ci := range infos {
			if ci.mode != id || len(ci.outputs) == 0 {
				continue
			}
			modes, err := rr.outputModes(ci.outputs[0])
			if err != nil {
				return err
			}
			j := slices.IndexFunc(modes, func(m uint32) bool { return !slices.Contains(ids, m) })
			if j < 0 {
				return fmt.Errorf("x11: no mode to put CRTC %d back on", res.crtcs[i])
			}
			if err := rr.setCrtc(res.crtcs[i], ci, modes[j]); err != nil {
				return err
			}
		}
		for _, o := range outputs {
			modes, err := rr.outputModes(o)
			if err != nil {
				return err
			}
			if slices.Contains(modes, id) {
				if err := rr.outputMode(rrDeleteOutputMode, o, id); err != nil {
					return err
				}
			}
		}
		if err := rr.destroyMode(id); err != nil {
			return err
		}
	}
	return nil
}

// modesNamed returns the ids of the modes with one of the names in an
// RRGetScreenResources reply, and the reply's outputs.
func modesNamed(r []byte, names []string) (ids, outputs []uint32, err error) {
	short := errors.New("x11: short RRGetScreenResources reply")
	if len(r) < 32 {
		return nil, nil, short
	}
	nc, no, nm, nb := int(le.Uint16(r[16:])), int(le.Uint16(r[18:])), int(le.Uint16(r[20:])), int(le.Uint16(r[22:]))
	b := r[32:]
	if len(b) < 4*nc+4*no+32*nm+nb {
		return nil, nil, short
	}
	for i := range no {
		outputs = append(outputs, le.Uint32(b[4*nc+4*i:]))
	}
	modes := b[4*nc+4*no:]
	nameBytes := modes[32*nm : 32*nm+nb]
	for i := range nm {
		m := modes[32*i:]
		l := int(le.Uint16(m[26:]))
		if l > len(nameBytes) {
			return nil, nil, short
		}
		if slices.Contains(names, string(nameBytes[:l])) {
			ids = append(ids, le.Uint32(m))
		}
		nameBytes = nameBytes[l:]
	}
	return ids, outputs, nil
}

// outputModes returns the modes of an output, the preferred ones first.
func (rr *RandR) outputModes(output uint32) ([]uint32, error) {
	var e enc
	e.u32(output)
	e.u32(0) // CurrentTime
	ck, err := rr.c.sendReply(rr.ext.MajorOpcode, rrGetOutputInfo, e)
	if err != nil {
		return nil, err
	}
	r, err := rr.c.reply(ck)
	if err != nil {
		return nil, err
	}
	if len(r) < 36 {
		return nil, errors.New("x11: short RRGetOutputInfo reply")
	}
	nc, nm := int(le.Uint16(r[26:])), int(le.Uint16(r[28:]))
	if len(r) < 36+4*nc+4*nm {
		return nil, errors.New("x11: short RRGetOutputInfo reply")
	}
	modes := make([]uint32, nm)
	for i := range modes {
		modes[i] = le.Uint32(r[36+4*nc+4*i:])
	}
	return modes, nil
}

func (rr *RandR) outputMode(req byte, output, mode uint32) error {
	var e enc
	e.u32(output)
	e.u32(mode)
	return rr.c.checked(rr.c.send(rr.ext.MajorOpcode, req, e))
}

func (rr *RandR) destroyMode(mode uint32) error {
	var e enc
	e.u32(mode)
	return rr.c.checked(rr.c.send(rr.ext.MajorOpcode, rrDestroyMode, e))
}

// SwapCrtcMode creates a mode called name with the size of the first
// enabled CRTC and a refresh rate of about hz, puts it on that CRTC
// (keeping its position and outputs), and returns the CRTC's outputs,
// the mode's exact refresh rate (ModeRefresh) and a function that puts
// the old mode back and removes the new one. Since the size does not
// change, a mode left behind by a killed run changes only the rate.
// Creating the mode fails (BadName) if one called name exists: call
// RemoveE2ELeftovers first. Tests only.
func (rr *RandR) SwapCrtcMode(name string, hz float64) (outputs []uint32, refresh float64, restore func() error, err error) {
	res, err := rr.screenResources()
	if err != nil {
		return nil, 0, nil, err
	}
	infos, err := rr.crtcInfos(res)
	if err != nil {
		return nil, 0, nil, err
	}
	i := slices.IndexFunc(infos, func(ci crtcInfo) bool { return ci.mode != 0 && len(ci.outputs) > 0 })
	if i < 0 {
		return nil, 0, nil, errors.New("x11: no enabled CRTC")
	}
	old, crtc := infos[i], res.crtcs[i]
	// Blanking a little wider than VESA's, so any size gets a sane mode.
	const hBlank, vBlank = 400, 42
	if old.w > math.MaxUint16-hBlank || old.h > math.MaxUint16-vBlank {
		return nil, 0, nil, errors.New("x11: CRTC too large for a test mode")
	}
	hTotal, vTotal := old.w+hBlank, old.h+vBlank
	clock := math.Round(hz * float64(hTotal) * float64(vTotal))
	if !(clock > 0 && clock <= math.MaxUint32) {
		return nil, 0, nil, fmt.Errorf("x11: no test mode for %v Hz", hz)
	}
	const flags = 5 // +HSync +VSync
	op := rr.ext.MajorOpcode
	var e enc
	e.u32(rr.c.Screen().Root)
	e.u32(0) // id, set by the server
	e.u16(old.w)
	e.u16(old.h)
	e.u32(uint32(clock))
	e.u16(old.w + 48)  // hsync start
	e.u16(old.w + 160) // hsync end
	e.u16(hTotal)
	e.u16(0)         // hskew
	e.u16(old.h + 1) // vsync start
	e.u16(old.h + 4) // vsync end
	e.u16(vTotal)
	e.u16(uint16(len(name)))
	e.u32(flags)
	e.bytes([]byte(name))
	ck, err := rr.c.sendReply(op, rrCreateMode, e)
	if err != nil {
		return nil, 0, nil, err
	}
	r, err := rr.c.reply(ck)
	if err != nil {
		return nil, 0, nil, fmt.Errorf("x11: RRCreateMode %q: %w", name, err)
	}
	mode := le.Uint32(r[8:])
	if err := rr.outputMode(rrAddOutputMode, old.outputs[0], mode); err != nil {
		rr.destroyMode(mode)
		return nil, 0, nil, err
	}
	if err := rr.setCrtc(crtc, old, mode); err != nil {
		rr.outputMode(rrDeleteOutputMode, old.outputs[0], mode)
		rr.destroyMode(mode)
		return nil, 0, nil, err
	}
	restore = func() error {
		return errors.Join(rr.setCrtc(crtc, old, old.mode), rr.outputMode(rrDeleteOutputMode, old.outputs[0], mode), rr.destroyMode(mode))
	}
	return old.outputs, ModeRefresh(uint32(clock), hTotal, vTotal, flags), restore, nil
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
