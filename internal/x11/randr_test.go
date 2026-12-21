package x11

import (
	"errors"
	"io"
	"math"
	"slices"
	"testing"
	"time"
)

func TestModeRefresh(t *testing.T) {
	for _, c := range []struct {
		clock        uint32
		htotal, vtot uint16
		flags        uint32
		want         float64
	}{
		{148500000, 2200, 1125, 0, 60},                      // 1920x1080@60
		{135000000, 1688, 1066, 0, 135e6 / (1688.0 * 1066)}, // 1280x1024@75
		{74250000, 2200, 1125, rrInterlace, 60},             // 1080i: 30 frames, 60 fields
		{25175000, 800, 525, rrDoubleScan, 25175000.0 / (800 * 1050)},
		{25175000, 800, 525, rrDoubleScan | rrInterlace, 25175000.0 / (800 * 525)},
		{0, 2200, 1125, 0, 0}, // Xvfb's modes
		{148500000, 0, 1125, 0, 0},
		{148500000, 2200, 0, 0, 0},
		{148500000, 2200, 1, rrInterlace, 148500000 / 1100.0},
	} {
		if got := ModeRefresh(c.clock, c.htotal, c.vtot, c.flags); math.Abs(got-c.want) > 1e-9 {
			t.Errorf("ModeRefresh(%d, %d, %d, %#x) = %v, want %v", c.clock, c.htotal, c.vtot, c.flags, got, c.want)
		}
	}
}

// rrReply builds a reply with body after the 32-byte header.
func rrReply(seq uint16, hdr func(r []byte), body []byte) []byte {
	r := make([]byte, 32, 32+len(body))
	r[0] = 1
	le.PutUint16(r[2:], seq)
	if hdr != nil {
		hdr(r)
	}
	r = append(r, body...)
	le.PutUint32(r[4:], uint32((len(r)-32)/4))
	return r
}

type fakeMon struct {
	name    uint32
	primary bool
	x, y    int16
	w, h    uint16
	outputs []uint32
}

func monitorsReply(seq uint16, ms ...fakeMon) []byte {
	var b []byte
	for _, m := range ms {
		b = le.AppendUint32(b, m.name)
		p := byte(0)
		if m.primary {
			p = 1
		}
		b = append(b, p, 0)
		b = le.AppendUint16(b, uint16(len(m.outputs)))
		b = le.AppendUint16(b, uint16(m.x))
		b = le.AppendUint16(b, uint16(m.y))
		b = le.AppendUint16(b, m.w)
		b = le.AppendUint16(b, m.h)
		b = le.AppendUint32(b, 300)
		b = le.AppendUint32(b, 200)
		for _, o := range m.outputs {
			b = le.AppendUint32(b, o)
		}
	}
	return rrReply(seq, func(r []byte) { le.PutUint32(r[12:], uint32(len(ms))) }, b)
}

type fakeMode struct {
	id, clock      uint32
	htotal, vtotal uint16
	flags          uint32
}

func resourcesReply(seq uint16, config uint32, crtcs, outputs []uint32, modes ...fakeMode) []byte {
	var b []byte
	for _, c := range crtcs {
		b = le.AppendUint32(b, c)
	}
	for _, o := range outputs {
		b = le.AppendUint32(b, o)
	}
	for _, m := range modes {
		mi := make([]byte, 32)
		le.PutUint32(mi, m.id)
		le.PutUint32(mi[8:], m.clock)
		le.PutUint16(mi[16:], m.htotal)
		le.PutUint16(mi[24:], m.vtotal)
		le.PutUint32(mi[28:], m.flags)
		b = append(b, mi...)
	}
	return rrReply(seq, func(r []byte) {
		le.PutUint32(r[12:], config)
		le.PutUint16(r[16:], uint16(len(crtcs)))
		le.PutUint16(r[18:], uint16(len(outputs)))
		le.PutUint16(r[20:], uint16(len(modes)))
	}, b)
}

type fakeCrtc struct {
	status  uint8
	x, y    int16
	w, h    uint16
	mode    uint32
	outputs []uint32
}

func crtcReply(seq uint16, c fakeCrtc) []byte {
	var b []byte
	for _, o := range c.outputs {
		b = le.AppendUint32(b, o)
	}
	return rrReply(seq, func(r []byte) {
		r[1] = c.status
		le.PutUint16(r[12:], uint16(c.x))
		le.PutUint16(r[14:], uint16(c.y))
		le.PutUint16(r[16:], c.w)
		le.PutUint16(r[18:], c.h)
		le.PutUint32(r[20:], c.mode)
		le.PutUint16(r[24:], 1)
		le.PutUint16(r[28:], uint16(len(c.outputs)))
	}, b)
}

// rrServer is a fake server with RandR at the given version, two CRTCs
// (one disabled) and, from 1.5, two monitors.
type rrServer struct {
	minor      uint32
	present    bool
	stale      int // CRTC answers still to fail with a stale config time
	resOp      []byte
	selected   []byte
	crtcAsks   int
	setMonitor []byte
}

const rrOpcode = 140

func (s *rrServer) serve(req []byte, seq uint16, w io.Writer) {
	r := make([]byte, 32)
	r[0] = 1
	le.PutUint16(r[2:], seq)
	switch req[0] {
	case opQueryExtension:
		if s.present && string(req[8:8+le.Uint16(req[4:])]) == "RANDR" {
			r[8], r[9], r[10], r[11] = 1, rrOpcode, 89, 147
		}
		w.Write(r)
	case opGetInputFocus:
		w.Write(r)
	case rrOpcode:
		switch req[1] {
		case rrQueryVersion:
			le.PutUint32(r[8:], 1)
			le.PutUint32(r[12:], min(s.minor, le.Uint32(req[8:])))
			w.Write(r)
		case rrSelectInput:
			s.selected = append([]byte(nil), req...)
		case rrSetMonitor, rrDeleteMonitor:
			s.setMonitor = append([]byte(nil), req...)
		case rrGetMonitors:
			w.Write(monitorsReply(seq,
				fakeMon{name: 500, x: 1920, w: 1280, h: 1024, outputs: []uint32{71}},
				fakeMon{name: 501, primary: true, w: 1920, h: 1080, outputs: []uint32{70, 99}}))
		case rrGetScreenResources, rrGetScreenResourcesCurrent:
			s.resOp = append(s.resOp, req[1])
			w.Write(resourcesReply(seq, 77, []uint32{60, 61, 62}, []uint32{70, 71},
				fakeMode{id: 80, clock: 148500000, htotal: 2200, vtotal: 1125},
				fakeMode{id: 81, clock: 135000000, htotal: 1688, vtotal: 1066}))
		case rrGetCrtcInfo:
			s.crtcAsks++
			c := fakeCrtc{}
			switch le.Uint32(req[4:]) {
			case 60:
				c = fakeCrtc{w: 1920, h: 1080, mode: 80, outputs: []uint32{70}}
			case 61:
				c = fakeCrtc{x: 1920, w: 1280, h: 1024, mode: 81, outputs: []uint32{71}}
			}
			if le.Uint32(req[8:]) != 77 {
				c.status = 1
			}
			if s.stale > 0 {
				s.stale--
				c.status = 1
			}
			w.Write(crtcReply(seq, c))
		case rrGetOutputPrimary:
			le.PutUint32(r[8:], 71)
			w.Write(r)
		}
	}
}

func TestRandRFake(t *testing.T) {
	// No extension.
	s := &rrServer{minor: 5}
	c := fakeServer(t, s.serve)
	if _, err := c.NewRandR(); !errors.Is(err, ErrNoRandR) {
		t.Fatalf("no RandR: %v", err)
	}
	// RandR 1.1: too old.
	s = &rrServer{minor: 1, present: true}
	c = fakeServer(t, s.serve)
	if _, err := c.NewRandR(); !errors.Is(err, ErrNoRandR) {
		t.Fatalf("RandR 1.1: %v", err)
	}

	for _, minor := range []uint32{2, 3, 4, 5} {
		s = &rrServer{minor: minor, present: true, stale: 1}
		c = fakeServer(t, s.serve)
		rr, err := c.NewRandR()
		if err != nil || rr.Minor != minor {
			t.Fatalf("1.%d: %+v %v", minor, rr, err)
		}
		ms, err := rr.Monitors()
		if err != nil {
			t.Fatalf("1.%d: %v", minor, err)
		}
		if s.crtcAsks != 6 {
			t.Errorf("1.%d: %d CRTC queries, want 6 (one stale round, then again)", minor, s.crtcAsks)
		}
		wantRes := byte(rrGetScreenResourcesCurrent)
		if minor == 2 {
			wantRes = rrGetScreenResources // no -Current before 1.3
		}
		if s.resOp[0] != wantRes {
			t.Errorf("1.%d: resources request %d, want %d", minor, s.resOp[0], wantRes)
		}
		var want []Monitor
		if minor == 5 {
			want = []Monitor{
				{Name: 500, X: 1920, W: 1280, H: 1024, Refresh: ModeRefresh(135000000, 1688, 1066, 0), Outputs: []uint32{71}},
				{Name: 501, Primary: true, W: 1920, H: 1080, Refresh: 60, Outputs: []uint32{70, 99}},
			}
		} else {
			want = []Monitor{
				{W: 1920, H: 1080, Refresh: 60, Outputs: []uint32{70}},
				{X: 1920, W: 1280, H: 1024, Refresh: ModeRefresh(135000000, 1688, 1066, 0), Outputs: []uint32{71}, Primary: minor >= 3},
			}
		}
		if !slices.EqualFunc(ms, want, monEqual) {
			t.Errorf("1.%d: monitors\n%+v\nwant\n%+v", minor, ms, want)
		}
		if err := rr.SelectInput(0x100, RRScreenChangeNotifyMask|RROutputChangeNotifyMask); err != nil {
			t.Fatal(err)
		}
		c.Sync()
		if len(s.selected) != 12 || s.selected[0] != rrOpcode || le.Uint32(s.selected[4:]) != 0x100 || le.Uint16(s.selected[8:]) != 5 {
			t.Errorf("RRSelectInput % x", s.selected)
		}
		ev := make([]byte, 32)
		for code, want := range map[byte]bool{89: true, 90: true, 91: false, 88: false} {
			ev[0] = code
			if rr.IsEvent(ev) != want {
				t.Errorf("IsEvent(%d) = %v", code, !want)
			}
		}
		ev[0] = 89 | 0x80 // sent with SendEvent
		if !rr.IsEvent(ev) {
			t.Error("synthetic RRScreenChangeNotify not recognised")
		}
		err = rr.SetMonitor(Monitor{Name: 9, X: -5, Y: 6, W: 7, H: 8, Primary: true, Outputs: []uint32{70}})
		if minor < 5 {
			if err == nil {
				t.Errorf("1.%d: SetMonitor worked", minor)
			}
			continue
		}
		if err != nil || len(s.setMonitor) != 36 || s.setMonitor[1] != rrSetMonitor || le.Uint32(s.setMonitor[8:]) != 9 || s.setMonitor[12] != 1 ||
			int16(le.Uint16(s.setMonitor[16:])) != -5 || le.Uint16(s.setMonitor[22:]) != 8 || le.Uint32(s.setMonitor[32:]) != 70 {
			t.Errorf("RRSetMonitor % x %v", s.setMonitor, err)
		}
	}
}

// TestRandRAlwaysStale checks that Monitors gives up on a server whose
// configuration changes on every read, keeping RandR 1.5's list.
func TestRandRAlwaysStale(t *testing.T) {
	for _, minor := range []uint32{4, 5} {
		s := &rrServer{minor: minor, present: true, stale: 1 << 30}
		c := fakeServer(t, s.serve)
		rr, err := c.NewRandR()
		if err != nil {
			t.Fatal(err)
		}
		ms, err := rr.Monitors()
		if minor == 4 {
			if !errors.Is(err, errConfigChanged) {
				t.Errorf("1.4: %v %v", ms, err)
			}
		} else if err != nil || len(ms) != 2 || ms[0].Refresh != 0 {
			t.Errorf("1.5: %+v %v", ms, err)
		}
		if s.crtcAsks != 9 {
			t.Errorf("1.%d: %d CRTC queries, want 9", minor, s.crtcAsks)
		}
	}
}

func monEqual(a, b Monitor) bool {
	return a.X == b.X && a.Y == b.Y && a.W == b.W && a.H == b.H && a.Primary == b.Primary && a.Name == b.Name &&
		math.Abs(a.Refresh-b.Refresh) < 1e-9 && slices.Equal(a.Outputs, b.Outputs)
}

func TestRandRParseTruncated(t *testing.T) {
	full := [][]byte{
		monitorsReply(1, fakeMon{name: 1, w: 10, h: 10, outputs: []uint32{1, 2}}, fakeMon{name: 2, w: 5, h: 5}),
		resourcesReply(1, 5, []uint32{1, 2}, []uint32{3}, fakeMode{id: 4, clock: 1, htotal: 1, vtotal: 1}),
		crtcReply(1, fakeCrtc{w: 1, h: 1, mode: 4, outputs: []uint32{3, 4}}),
	}
	parse := []func([]byte) error{
		func(r []byte) error { _, err := parseMonitors(r); return err },
		func(r []byte) error { _, err := parseScreenResources(r); return err },
		func(r []byte) error { _, err := parseCrtcInfo(r); return err },
	}
	for i, r := range full {
		if err := parse[i](r); err != nil {
			t.Fatalf("parser %d: whole reply: %v", i, err)
		}
		for n := 0; n < len(r); n++ {
			if err := parse[i](r[:n]); err == nil {
				t.Errorf("parser %d: %d of %d bytes accepted", i, n, len(r))
			}
		}
	}
	// A monitor count far past the reply is refused before allocating.
	r := monitorsReply(1)
	le.PutUint32(r[12:], 0xffffffff)
	if _, err := parseMonitors(r); err == nil {
		t.Error("huge monitor count accepted")
	}
}

// TestRandRLimits checks that replies listing more monitors, CRTCs or
// outputs than the limits are refused, and that the limits themselves
// are accepted.
func TestRandRLimits(t *testing.T) {
	outs := func(n int) []uint32 {
		o := make([]uint32, n)
		for i := range o {
			o[i] = uint32(i + 1)
		}
		return o
	}
	mons := func(n, outputs int) []fakeMon {
		ms := make([]fakeMon, n)
		for i := range ms {
			ms[i] = fakeMon{name: uint32(i + 1), w: 1, h: 1, outputs: outs(outputs)}
		}
		return ms
	}
	for _, c := range []struct {
		what    string
		ms      []fakeMon
		tooMany bool
	}{
		{"256 monitors", mons(maxMonitors, 1), false},
		{"257 monitors", mons(maxMonitors+1, 0), true},
		{"64 outputs", mons(1, maxOutputs), false},
		{"65 outputs", mons(1, maxOutputs+1), true},
		{"65535 outputs", mons(1, 65535), true},
	} {
		ms, err := parseMonitors(monitorsReply(1, c.ms...))
		if c.tooMany != errors.Is(err, errRandRTooMany) || !c.tooMany && (err != nil || len(ms) != len(c.ms)) {
			t.Errorf("%s: %d monitors, %v", c.what, len(ms), err)
		}
	}
	for _, n := range []int{maxOutputs, maxOutputs + 1, 65535} {
		_, err := parseCrtcInfo(crtcReply(1, fakeCrtc{w: 1, h: 1, mode: 1, outputs: outs(n)}))
		if (n > maxOutputs) != errors.Is(err, errRandRTooMany) || n <= maxOutputs && err != nil {
			t.Errorf("CRTC with %d outputs: %v", n, err)
		}
	}
	for _, n := range []int{maxCrtcs, maxCrtcs + 1, 65535} {
		res, err := parseScreenResources(resourcesReply(1, 1, outs(n), nil))
		if (n > maxCrtcs) != errors.Is(err, errRandRTooMany) || n <= maxCrtcs && (err != nil || len(res.crtcs) != n) {
			t.Errorf("%d CRTCs: %v", n, err)
		}
	}
}

// TestSetRefreshBounded runs setRefresh at the limits (256 monitors of 64
// outputs, 256 CRTCs of 64 outputs, none matching), which took longer
// than a minute when it searched every CRTC for every output.
func TestSetRefreshBounded(t *testing.T) {
	ms := make([]Monitor, maxMonitors)
	for i := range ms {
		for j := range maxOutputs {
			ms[i].Outputs = append(ms[i].Outputs, uint32(1_000_000+i*maxOutputs+j))
		}
	}
	crtcs := make([]crtcInfo, maxCrtcs)
	for i := range crtcs {
		crtcs[i].mode = 1
		for j := range maxOutputs {
			crtcs[i].outputs = append(crtcs[i].outputs, uint32(i*maxOutputs+j))
		}
	}
	ms[7].Outputs[63] = crtcs[200].outputs[5]
	start := time.Now()
	setRefresh(ms, crtcs, map[uint32]float64{1: 144})
	if d := time.Since(start); d > time.Second {
		t.Errorf("setRefresh took %v", d)
	}
	for i, m := range ms {
		if want := map[bool]float64{true: 144}[i == 7]; m.Refresh != want {
			t.Fatalf("monitor %d at %v Hz, want %v", i, m.Refresh, want)
		}
	}
}

func TestCrtcMonitors(t *testing.T) {
	rates := map[uint32]float64{1: 60, 2: 144}
	crtcs := []crtcInfo{
		{w: 100, h: 100, mode: 0, outputs: []uint32{9}},            // disabled
		{x: 10, w: 0, h: 100, mode: 1},                             // empty
		{x: 100, w: 200, h: 100, mode: 2, outputs: []uint32{5, 6}}, // on
		{x: 300, w: 200, h: 100, mode: 3, outputs: []uint32{7}},    // mode with no rate
	}
	ms := crtcMonitors(crtcs, rates, 6)
	if len(ms) != 2 || ms[0].X != 100 || ms[0].Refresh != 144 || !ms[0].Primary || ms[1].Refresh != 0 || ms[1].Primary {
		t.Fatalf("monitors %+v", ms)
	}
	mons := []Monitor{{Outputs: []uint32{8, 7, 5}}, {Outputs: []uint32{9}}, {}}
	setRefresh(mons, crtcs, rates)
	if mons[0].Refresh != 144 || mons[1].Refresh != 0 || mons[2].Refresh != 0 {
		t.Fatalf("refresh %+v", mons)
	}
}

// FuzzRandRDecode feeds arbitrary replies to the RandR parsers and the
// monitor building on them.
func FuzzRandRDecode(f *testing.F) {
	f.Add(monitorsReply(1, fakeMon{name: 1, w: 10, h: 10, outputs: []uint32{1, 2}}),
		resourcesReply(1, 5, []uint32{1}, []uint32{3}, fakeMode{id: 4, clock: 148500000, htotal: 2200, vtotal: 1125, flags: rrInterlace}),
		crtcReply(1, fakeCrtc{w: 1, h: 1, mode: 4, outputs: []uint32{3}}))
	f.Add([]byte{}, []byte{1}, make([]byte, 32))
	f.Fuzz(func(t *testing.T, mon, res, crtc []byte) {
		ms, err1 := parseMonitors(mon)
		sr, err2 := parseScreenResources(res)
		ci, err3 := parseCrtcInfo(crtc)
		if err1 == nil && len(ms) > len(mon)/24 {
			t.Fatalf("%d monitors from %d bytes", len(ms), len(mon))
		}
		if err2 != nil || err3 != nil {
			return
		}
		for _, r := range sr.rates {
			if r < 0 || math.IsNaN(r) || math.IsInf(r, 0) {
				t.Fatalf("rate %v", r)
			}
		}
		crtcs := []crtcInfo{ci}
		for _, m := range crtcMonitors(crtcs, sr.rates, 0) {
			if m.W == 0 || m.H == 0 {
				t.Fatalf("empty monitor %+v", m)
			}
		}
		if err1 == nil {
			setRefresh(ms, crtcs, sr.rates)
		}
	})
}

func TestBackMode(t *testing.T) {
	sizes := map[uint32][2]uint16{1: {1024, 768}, 2: {1920, 1080}, 3: {1920, 1080}, 9: {1920, 1080}}
	for _, tc := range []struct {
		modes, ids []uint32
		want       uint32
		ok         bool
	}{
		{[]uint32{1, 2, 9}, []uint32{9}, 2, true}, // same size, not the first
		{[]uint32{9, 3, 2}, []uint32{9}, 3, true}, // test mode skipped
		{[]uint32{1, 9}, []uint32{9}, 1, true},    // no mode of that size: the first
		{[]uint32{2, 3}, []uint32{2, 3}, 0, false},
		{nil, nil, 0, false},
	} {
		got, ok := backMode(tc.modes, tc.ids, sizes, 1920, 1080)
		if got != tc.want || ok != tc.ok {
			t.Errorf("backMode(%v, %v) = %d, %v, want %d, %v", tc.modes, tc.ids, got, ok, tc.want, tc.ok)
		}
	}
}
