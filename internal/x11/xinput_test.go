package x11

import (
	"errors"
	"io"
	"math"
	"testing"
)

// fp returns v as FP3232 bytes.
func fp(v float64) []byte {
	raw := int64(math.Round(v * (1 << 32)))
	return rawFP(raw)
}

func rawFP(raw int64) []byte {
	b := le.AppendUint32(nil, uint32(uint64(raw)>>32))
	return le.AppendUint32(b, uint32(raw))
}

type xiVal struct {
	n   uint16
	raw int64
}

// xiDeviceEvent builds an XI2 device event as the server sends it.
func xiDeviceEvent(opcode uint8, typ uint16, dev, src uint16, detail, win uint32, x, y float64, flags, buttons, mods uint32, vals ...xiVal) []byte {
	ev := make([]byte, 80)
	ev[0], ev[1] = GenericEvent, opcode
	le.PutUint16(ev[8:], typ)
	le.PutUint16(ev[10:], dev)
	le.PutUint32(ev[12:], 1234)
	le.PutUint32(ev[16:], detail)
	le.PutUint32(ev[20:], 0x100)
	le.PutUint32(ev[24:], win)
	le.PutUint32(ev[32:], uint32(int32((x+100)*65536)))
	le.PutUint32(ev[36:], uint32(int32((y+200)*65536)))
	le.PutUint32(ev[40:], uint32(int32(x*65536)))
	le.PutUint32(ev[44:], uint32(int32(y*65536)))
	le.PutUint16(ev[48:], 1) // buttons_len
	maxN := uint16(0)
	for _, v := range vals {
		maxN = max(maxN, v.n)
	}
	vl := 0
	if len(vals) > 0 {
		vl = int(maxN)/32 + 1
	}
	le.PutUint16(ev[50:], uint16(vl))
	le.PutUint16(ev[52:], src)
	le.PutUint32(ev[56:], flags)
	le.PutUint32(ev[72:], mods)
	ev[79] = 1 // group
	ev = le.AppendUint32(ev, buttons)
	mask := make([]byte, 4*vl)
	for _, v := range vals {
		mask[v.n/8] |= 1 << (v.n % 8)
	}
	ev = append(ev, mask...)
	// Values go in valuator order whatever order vals is in.
	for n := uint16(0); n <= maxN && len(vals) > 0; n++ {
		for _, v := range vals {
			if v.n == n {
				ev = append(ev, rawFP(v.raw)...)
			}
		}
	}
	le.PutUint32(ev[4:], uint32((len(ev)-32)/4))
	return ev
}

func valuatorClass(n uint16, value float64) []byte {
	c := make([]byte, 0, 44)
	c = le.AppendUint16(c, xiValuatorClass)
	c = le.AppendUint16(c, 11)
	c = le.AppendUint16(c, 6) // source
	c = le.AppendUint16(c, n)
	c = le.AppendUint32(c, 0) // label
	c = append(c, fp(-1)...)
	c = append(c, fp(-1)...)
	c = append(c, fp(value)...)
	c = le.AppendUint32(c, 0)
	return append(c, 0, 0, 0, 0)
}

func scrollClass(n, typ uint16, inc float64) []byte {
	c := make([]byte, 0, 24)
	c = le.AppendUint16(c, xiScrollClass)
	c = le.AppendUint16(c, 6)
	c = le.AppendUint16(c, 6)
	c = le.AppendUint16(c, n)
	c = le.AppendUint16(c, typ)
	c = le.AppendUint16(c, 0)
	c = le.AppendUint32(c, 0)
	return append(c, fp(inc)...)
}

// buttonClass is a class the decoder skips.
func buttonClass() []byte {
	c := le.AppendUint16(nil, 1)
	c = le.AppendUint16(c, 3)
	c = le.AppendUint16(c, 6)
	c = le.AppendUint16(c, 1) // one button
	c = le.AppendUint32(c, 0) // state
	return c
}

func xiDeviceChanged(opcode uint8, dev uint16, classes ...[]byte) []byte {
	ev := make([]byte, 32)
	ev[0], ev[1] = GenericEvent, opcode
	le.PutUint16(ev[8:], XIDeviceChanged)
	le.PutUint16(ev[10:], dev)
	le.PutUint16(ev[16:], uint16(len(classes)))
	le.PutUint16(ev[18:], 6)
	ev[20] = 1
	for _, c := range classes {
		ev = append(ev, c...)
	}
	le.PutUint32(ev[4:], uint32((len(ev)-32)/4))
	return ev
}

func TestDecodeDeviceEvent(t *testing.T) {
	ev := xiDeviceEvent(131, XIMotion, 2, 6, 0, 0x400001, 10.75, -3.5, XIPointerEmulated, 1<<1|1<<3, 0x05,
		xiVal{3, 7 << 32}, xiVal{0, 10<<32 | 1<<31}, xiVal{40, -1})
	d, err := DecodeDeviceEvent(ev)
	if err != nil {
		t.Fatal(err)
	}
	if d.Type != XIMotion || d.Device != 2 || d.Source != 6 || d.Event != 0x400001 || d.Time != 1234 ||
		d.EventX != 10.75 || d.EventY != -3.5 || d.RootX != 110.75 || d.Flags != XIPointerEmulated {
		t.Fatalf("decoded %+v", d)
	}
	for _, c := range []struct {
		n    uint16
		want int64
		ok   bool
	}{{0, 10<<32 | 1<<31, true}, {3, 7 << 32, true}, {40, -1, true}, {1, 0, false}, {2, 0, false}} {
		if v, ok := d.Valuator(c.n); v != c.want || ok != c.ok {
			t.Errorf("valuator %d = %d %v", c.n, v, ok)
		}
	}
	// Shift and Control, buttons 1 and 3 held, group 1.
	if s := d.CoreState(); s != 0x05|1<<8|1<<10|1<<13 {
		t.Errorf("core state %#x", s)
	}
	ie := d.Input()
	if ie.X != 10 || ie.Y != -4 || ie.Window != 0x400001 || ie.RootX != 110 {
		t.Errorf("input %+v", ie)
	}
	// Every truncation fails cleanly; none panics.
	for n := 0; n < len(ev); n++ {
		if _, err := DecodeDeviceEvent(ev[:n]); err == nil {
			t.Fatalf("decoded %d of %d bytes", n, len(ev))
		}
	}
	// A valuator mask that claims more values than the event holds.
	bad := xiDeviceEvent(131, XIMotion, 2, 6, 0, 1, 0, 0, 0, 0, 0, xiVal{0, 1})
	bad[80+4] = 0xff
	if _, err := DecodeDeviceEvent(bad); err == nil {
		t.Error("decoded missing valuator values")
	}
}

func TestDecodeDeviceChanged(t *testing.T) {
	ev := xiDeviceChanged(131, 2, valuatorClass(0, 5), buttonClass(), valuatorClass(2, 30.5), scrollClass(2, XIScrollVertical, 15))
	d, err := DecodeDeviceChanged(ev)
	if err != nil {
		t.Fatal(err)
	}
	if d.Device != 2 || d.Source != 6 || d.Reason != 1 || len(d.Valuators) != 2 || len(d.Scroll) != 1 {
		t.Fatalf("decoded %+v", d)
	}
	if v := d.Valuators[1]; v.Number != 2 || v.Value != 30.5 || v.Min != -1 {
		t.Errorf("valuator %+v", v)
	}
	if s := d.Scroll[0]; s.Number != 2 || s.Type != XIScrollVertical || s.Increment != 15 {
		t.Errorf("scroll %+v", s)
	}
	for n := 32; n < len(ev); n++ {
		if _, err := DecodeDeviceChanged(ev[:n]); err == nil {
			t.Fatalf("decoded %d of %d bytes", n, len(ev))
		}
	}
	// A class with a zero length must not loop or panic.
	z := xiDeviceChanged(131, 2, make([]byte, 8))
	if _, err := DecodeDeviceChanged(z); err == nil {
		t.Error("zero-length class decoded")
	}
	many := xiDeviceChanged(131, 2)
	le.PutUint16(many[16:], maxClasses+1)
	if _, err := DecodeDeviceChanged(many); err == nil {
		t.Error("too many classes decoded")
	}
}

// FuzzXIDecode decodes ev and cl as device events, device-changed events
// and XIQueryDevice replies, and drives a Scroller with what decodes: the
// classes of cl, then the events of ev (for their own device and for the
// devices that have classes).
func FuzzXIDecode(f *testing.F) {
	ev := xiDeviceEvent(131, XIMotion, 2, 6, 0, 1, 1, 1, 0, 0, 0, xiVal{2, 15 << 32})
	dc := xiDeviceChanged(131, 2, valuatorClass(2, 0), scrollClass(2, XIScrollVertical, 15))
	f.Add(ev, dc)
	f.Add(dc, ev)
	f.Fuzz(func(t *testing.T, ev, cl []byte) {
		s := scroller()
		devs := []uint16{2}
		for _, b := range [][]byte{cl, ev} {
			if d, err := DecodeDeviceChanged(b); err == nil {
				s.SetDevice(d.Device, d.DeviceClasses)
				devs = append(devs, d.Device)
			}
			r := make([]byte, 32, 32+len(b))
			le.PutUint16(r[8:], 3)
			if ds, err := parseQueryDevice(append(r, b...)); err == nil {
				for _, d := range ds {
					s.SetDevice(d.ID, d.DeviceClasses)
					devs = append(devs, d.ID)
				}
			}
		}
		for _, b := range [][]byte{ev, cl} {
			de, err := DecodeDeviceEvent(b)
			if err != nil {
				continue
			}
			for _, id := range append([]uint16{de.Device}, devs...) {
				de.Device = id
				for range 2 { // the first may only set baselines
					dx, dy, ok := s.Scroll(&de)
					if math.IsNaN(dx) || math.IsNaN(dy) || math.IsInf(dx, 0) || math.IsInf(dy, 0) || !ok && (dx != 0 || dy != 0) {
						t.Fatalf("device %d: %v %v %v", id, dx, dy, ok)
					}
				}
			}
		}
	})
}

// scroller returns a Scroller for device 2 with a vertical scroll valuator
// 2 (increment 15, at 30) and a horizontal one 3 (increment -1, at 0).
func scroller() *Scroller {
	var s Scroller
	s.SetDevice(2, DeviceClasses{
		Valuators: []Valuator{{Number: 0}, {Number: 2, raw: 30 << 32}, {Number: 3}},
		Scroll:    []ScrollClass{{Number: 2, Type: XIScrollVertical, Increment: 15}, {Number: 3, Type: XIScrollHorizontal, Increment: -1}},
	})
	return &s
}

func motion(dev uint16, flags uint32, vals ...xiVal) *DeviceEvent {
	d, err := DecodeDeviceEvent(xiDeviceEvent(131, XIMotion, dev, 6, 0, 1, 0, 0, flags, 0, 0, vals...))
	if err != nil {
		panic(err)
	}
	return &d
}

func TestScroller(t *testing.T) {
	s := scroller()
	if !s.Active(2) || s.Active(9) {
		t.Fatal("Active(2) false or Active(9) true")
	}
	type step struct {
		ev     *DeviceEvent
		dx, dy float64
		ok     bool
		why    string
		before func()
	}
	for i, c := range []step{
		{ev: motion(2, 0, xiVal{2, 45 << 32}), dy: 1, ok: true, why: "one notch down from the class value"},
		{ev: motion(2, 0, xiVal{2, 37<<32 | 1<<31}), dy: -0.5, ok: true, why: "half a notch up"},
		{ev: motion(2, 0, xiVal{3, 2 << 32}), dx: -2, ok: true, why: "negative increment"},
		{ev: motion(2, 0, xiVal{2, 52<<32 | 1<<31}, xiVal{3, 3 << 32}), dx: -1, dy: 1, ok: true, why: "both axes"},
		{ev: motion(2, 0, xiVal{0, 5 << 32}), why: "pointer motion only"},
		{ev: motion(9, 0, xiVal{2, 99 << 32}), why: "unknown device"},
		{ev: motion(2, XIPointerEmulated, xiVal{2, 67<<32 | 1<<31}), why: "emulated from a button: baseline only"},
		{ev: motion(2, 0, xiVal{2, 82<<32 | 1<<31}), dy: 1, ok: true, why: "after the emulated change"},
		{ev: motion(2, 0, xiVal{2, 1e6 << 32}), why: "a jump past MaxScrollStep: baseline only"},
		{ev: motion(2, 0, xiVal{2, (1e6 + 30) << 32}), dy: 2, ok: true, why: "from the jump's baseline"},
		{before: s.Reset, ev: motion(2, 0, xiVal{2, 5 << 32}), why: "after Reset: baseline only"},
		{ev: motion(2, 0, xiVal{2, 20 << 32}), dy: 1, ok: true, why: "after Reset's baseline"},
		// The server's 32-bit integral part wraps from 2^31-1 to -2^31.
		{ev: motion(2, 0, xiVal{2, (1<<31 - 8) << 32}), why: "far away: baseline only"},
		{ev: motion(2, 0, xiVal{2, int64(-1<<31+7) << 32}), dy: 1, ok: true, why: "wraparound past 2^31"},
		{ev: motion(2, 0, xiVal{2, (1<<31 - 8) << 32}), dy: -1, ok: true, why: "wraparound back"},
	} {
		if c.before != nil {
			c.before()
		}
		dx, dy, ok := s.Scroll(c.ev)
		if dx != c.dx || dy != c.dy || ok != c.ok {
			t.Errorf("%d (%s): %v %v %v, want %v %v %v", i, c.why, dx, dy, ok, c.dx, c.dy, c.ok)
		}
	}
}

func TestScrollerDeviceChanged(t *testing.T) {
	s := scroller()
	s.Scroll(motion(2, 0, xiVal{2, 45 << 32}))
	// Another slave drives the master: its scroll valuator is 3, at 100,
	// with increment 10, and the old valuator 2 is gone.
	dc, err := DecodeDeviceChanged(xiDeviceChanged(131, 2, valuatorClass(3, 100), scrollClass(3, XIScrollVertical, 10)))
	if err != nil {
		t.Fatal(err)
	}
	s.SetDevice(dc.Device, dc.DeviceClasses)
	if dx, dy, ok := s.Scroll(motion(2, 0, xiVal{2, 60 << 32})); ok || dx != 0 || dy != 0 {
		t.Errorf("old valuator still scrolls: %v %v", dx, dy)
	}
	if _, dy, ok := s.Scroll(motion(2, 0, xiVal{3, 125 << 32})); !ok || dy != 2.5 {
		t.Errorf("new valuator from the class value: %v %v", dy, ok)
	}
	// A class without a valuator class gives no baseline, and a zero
	// increment is ignored.
	s.SetDevice(2, DeviceClasses{Scroll: []ScrollClass{{Number: 4, Type: XIScrollHorizontal, Increment: 1}, {Number: 5, Type: XIScrollVertical}}})
	if _, _, ok := s.Scroll(motion(2, 0, xiVal{4, 3 << 32}, xiVal{5, 9 << 32})); ok {
		t.Error("scrolled without a baseline")
	}
	if dx, dy, ok := s.Scroll(motion(2, 0, xiVal{4, 5 << 32}, xiVal{5, 20 << 32})); !ok || dx != 2 || dy != 0 {
		t.Errorf("after the baseline: %v %v %v", dx, dy, ok)
	}
	// No scroll classes at all.
	s.SetDevice(2, DeviceClasses{})
	if s.Active(2) {
		t.Error("active without scroll classes")
	}
}

func TestXInputFake(t *testing.T) {
	const opcode = 131
	version := [2]uint16{2, 0}
	var selected []byte
	c := fakeServer(t, func(req []byte, seq uint16, w io.Writer) {
		r := make([]byte, 32)
		r[0] = 1
		le.PutUint16(r[2:], seq)
		switch req[0] {
		case opQueryExtension:
			if string(req[8:8+le.Uint16(req[4:])]) == "XInputExtension" {
				r[8], r[9], r[10], r[11] = 1, opcode, 66, 129
			}
			w.Write(r)
		case opGetInputFocus:
			w.Write(r)
		case opcode:
			switch req[1] {
			case xiQueryVersion:
				le.PutUint16(r[8:], version[0])
				le.PutUint16(r[10:], version[1])
				w.Write(r)
			case xiSelectEvents:
				selected = append([]byte(nil), req...)
			case xiQueryDevice:
				var b []byte
				name := "Virtual core pointer"
				b = le.AppendUint16(b, 2)
				b = le.AppendUint16(b, XIMasterPointer)
				b = le.AppendUint16(b, 3)
				b = le.AppendUint16(b, 3) // classes
				b = le.AppendUint16(b, uint16(len(name)))
				b = append(b, 1, 0)
				b = append(b, name...)
				b = append(b, make([]byte, pad4(len(name)))...)
				b = append(b, valuatorClass(2, 30)...)
				b = append(b, buttonClass()...)
				b = append(b, scrollClass(2, XIScrollVertical, 15)...)
				le.PutUint16(r[8:], 1)
				le.PutUint32(r[4:], uint32(len(b)/4))
				w.Write(append(r, b...))
			}
		}
	})
	if _, err := c.NewXInput(); !errors.Is(err, ErrNoXInput2) {
		t.Fatalf("XI 2.0: %v", err)
	}
	version = [2]uint16{2, 2}
	xi, err := c.NewXInput()
	if err != nil || xi.Major != 2 || xi.Minor != 2 || xi.Opcode() != opcode {
		t.Fatalf("XI 2.2: %+v %v", xi, err)
	}
	ds, err := xi.QueryDevice(XIAllMasterDevices)
	if err != nil || len(ds) != 1 {
		t.Fatalf("devices %+v %v", ds, err)
	}
	if d := ds[0]; d.Name != "Virtual core pointer" || !d.Enabled || d.Attachment != 3 || len(d.Valuators) != 1 || len(d.Scroll) != 1 || d.Scroll[0].Increment != 15 {
		t.Fatalf("device %+v", d)
	}
	if err := xi.SelectEvents(0x400001, XIAllMasterDevices, XIMask(XIButtonPress, XIMotion)); err != nil {
		t.Fatal(err)
	}
	c.Sync()
	if len(selected) != 20 || selected[1] != xiSelectEvents || le.Uint32(selected[4:]) != 0x400001 || le.Uint16(selected[8:]) != 1 ||
		le.Uint16(selected[12:]) != XIAllMasterDevices || le.Uint16(selected[14:]) != 1 || le.Uint32(selected[16:]) != 1<<4|1<<6 {
		t.Fatalf("XISelectEvents % x", selected)
	}
	ev := xiDeviceEvent(opcode, XIMotion, 2, 6, 0, 1, 0, 0, 0, 0, 0)
	if typ, ok := xi.IsXIEvent(ev); !ok || typ != XIMotion {
		t.Error("XI event not recognised")
	}
	ev[1] = opcode + 1
	if _, ok := xi.IsXIEvent(ev); ok {
		t.Error("another extension's GenericEvent taken")
	}
}

func TestXIMask(t *testing.T) {
	if m := XIMask(XIDeviceChanged, XIButtonPress, XIButtonRelease, XIMotion); m != 1<<1|1<<4|1<<5|1<<6 {
		t.Errorf("mask %#x", m)
	}
}

// TestScrollerStop: a scroll valuator that has not changed since the last
// event's is the end of a finger scroll (radgo #282); one that equals a
// queried value is not.
func TestScrollerStop(t *testing.T) {
	s := scroller()
	for i, c := range []struct {
		ev   *DeviceEvent
		stop bool
		why  string
	}{
		{motion(2, 0, xiVal{2, 30 << 32}), false, "the queried value"},
		{motion(2, 0, xiVal{2, 30 << 32}), true, "the last event's value"},
		{motion(2, 0, xiVal{2, 45 << 32}), false, "a scroll"},
		{motion(2, 0, xiVal{2, 45 << 32}, xiVal{3, 0}), false, "an axis that no event has moved"},
		{motion(2, 0, xiVal{2, 45 << 32}, xiVal{3, 0}), true, "both as before"},
		{motion(2, 0, xiVal{2, 45 << 32}, xiVal{3, 2 << 32}), false, "one of them moved"},
		{motion(2, 0, xiVal{0, 5 << 32}), false, "no scroll valuator"},
		{motion(9, 0, xiVal{2, 45 << 32}), false, "unknown device"},
		{motion(2, XIPointerEmulated, xiVal{2, 45 << 32}), false, "emulated from a button"},
	} {
		if got := s.Stop(c.ev); got != c.stop {
			t.Errorf("%d (%s): Stop = %v", i, c.why, got)
		}
		s.Scroll(c.ev)
	}
	s.Reset()
	if s.Stop(motion(2, 0, xiVal{2, 45 << 32})) {
		t.Error("a stop after Reset")
	}
}
