//go:build linux && (amd64 || arm64)

package present

import (
	"image"
	"math"
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// colored gives the fixture's compositor color-management-v1, but for the
// event of lacking that says a value: 0 an intent, 1 a feature, 2 a transfer
// function, 3 primaries.
func colored(lacking uint16, value uint32) func(*fixture, *Display) {
	return func(f *fixture, d *Display) {
		d.colors.listen()
		m := d.colors.proxy
		d.conn.Register(&m.Proxy, m)
		for _, e := range [][2]uint32{{0, 0}, {0, 1}, {1, 1}, {1, 5}, {2, 2}, {2, 11}, {3, 1}, {3, 6}} {
			if e != [2]uint32{uint32(lacking), value} {
				f.event(m.ID(), uint16(e[0]), le.AppendUint32(nil, e[1]))
			}
		}
		f.event(m.ID(), 4, nil)
	}
}

const all = 9 // lacking nothing

var wideTable = []format{{fourccXR24, 100}, {fourccXB4H, 101}, {fourccXB4H, 102}, {fourccAB4H, 103}}

// numbers are the arguments of an event.
func numbers(v ...uint32) (b []byte) {
	for _, x := range v {
		b = le.AppendUint32(b, x)
	}
	return b
}

// screen answers what the chain has asked about the surface's screen.
func (f *fixture) screen(white, most, target uint32) {
	f.t.Helper()
	d := f.chain.color.coming
	if d == nil {
		f.t.Fatal("the chain hasn't asked")
	}
	f.event(d.ID(), 1, numbers(1))
	info := f.wait(d.ID(), 1).args[0]
	f.event(info, 3, numbers(6))
	f.event(info, 6, numbers(50, most, white))
	if target > 0 {
		f.event(info, 8, numbers(50, target))
	}
	f.event(info, 0, nil)
}

func (f *fixture) headroom(want float64) {
	f.t.Helper()
	if got := f.chain.Headroom(); math.Abs(got-want) > want*0.022 || got > want {
		f.t.Errorf("headroom %v, want %v", got, want)
	}
}

// commit shows a new picture and returns how often the surface's colours were
// set and unset until then.
func (f *fixture) commit(p *Picture) (set, unset int) {
	f.t.Helper()
	f.show(p)
	p.release()
	if s := f.chain.color.surface; s != nil {
		return f.count(s.ID(), 1), f.count(s.ID(), 2)
	}
	return 0, 0
}

func TestWide(t *testing.T) {
	f := newFixture(t, true, false, colored(all, 0))
	size := image.Pt(100, 50)
	f.headroom(0) // nothing is known of the layouts yet
	f.feedback(f.chain, wideTable, wantTranche{11, []uint16{0, 1, 2, 3}})
	if !slices.Equal(f.chain.usual.mods, []uint64{100}) || !slices.Equal(f.chain.wide.mods, []uint64{101, 102}) {
		t.Fatalf("layouts %v and %v", f.chain.usual.mods, f.chain.wide.mods)
	}
	a := f.get(size)
	if set, unset := f.commit(a); set+unset > 0 || f.chain.color.asked {
		t.Error("a chain that isn't asked for it has to do with colours")
	}

	f.headroom(1)
	f.headroom(1)
	if n := f.count(f.chain.color.feedback.ID(), 2); n != 1 {
		t.Errorf("asked %d times", n)
	}
	f.screen(200, 1000, 800)
	f.headroom(1) // our description isn't ready
	p, d := f.chain.color.making, f.chain.color.making.ID()
	f.event(d, 1, numbers(2))
	f.headroom(4)
	if f.chain.color.made != p {
		t.Error("another description is used")
	}
	// What it says: PQ, BT.2020, and what the picture has at most.
	params := uint32(0)
	f.count(d, 0) // all has arrived
	f.mu.Lock()
	for _, r := range f.sent {
		if r.op == 0 && len(r.args) == 1 && r.args[0] == d {
			params = r.id
		}
	}
	f.mu.Unlock()
	if tf, pr := f.wait(params, 1), f.wait(params, 3); tf.args[0] != 11 || pr.args[0] != 6 {
		t.Errorf("transfer %v, primaries %v", tf.args, pr.args)
	}
	if m, l := f.wait(params, 7), f.wait(params, 8); m.args[0] != 50 || m.args[1] < 795 || m.args[1] > 812 || l.args[0] != m.args[1] {
		t.Errorf("luminance %v, %v", m.args, l.args)
	}

	// Wide pictures, which the compositor is told of with the first one.
	f.chain.SetWide(true)
	if q := f.next(size); q != nil {
		t.Error("a picture of the other kind")
	}
	if !a.Texture.Texture.(*fakeTexture).freed {
		t.Error("the picture of the other kind stays")
	}
	b := f.get(size)
	if x := b.Texture.Texture; x.Format() != device.RGBA16F || b.Texture.Modifier != 101 {
		t.Errorf("a picture of format %v in layout %d", x.Format(), b.Texture.Modifier)
	}
	if set, unset := f.commit(b); set != 1 || unset != 0 {
		t.Errorf("the colours were set %d times and unset %d times", set, unset)
	}
	if r := f.wait(f.chain.color.surface.ID(), 1); r.args[0] != d || r.args[1] != 0 {
		t.Errorf("set_image_description %v, want %d and 0", r.args, d)
	}
	if set, _ := f.commit(f.get(size)); set != 1 {
		t.Error("the colours are set for each picture")
	}

	// The screen gets darker: the former numbers hold until there are others.
	f.event(f.chain.color.feedback.ID(), 0, numbers(3))
	f.headroom(4)
	f.screen(400, 1000, 0)
	f.headroom(4)
	if set, _ := f.commit(f.get(size)); set != 1 {
		t.Error("a description is used before it is ready")
	}
	f.event(f.chain.color.making.ID(), 1, numbers(3))
	f.headroom(2.5)
	if set, _ := f.commit(f.get(size)); set != 2 || f.count(d, 0) != 1 {
		t.Errorf("set %d times; the old one was destroyed %d times", set, f.count(d, 0))
	}
	// Questions that overtake each other: only the last answer counts.
	old := f.chain.color.coming
	f.event(f.chain.color.feedback.ID(), 0, numbers(4))
	first := f.chain.color.coming
	f.event(f.chain.color.feedback.ID(), 0, numbers(5))
	if old != nil || first == f.chain.color.coming || f.count(first.ID(), 0) != 1 {
		t.Error("the first question stays")
	}
	f.screen(100, 100, 100) // a screen without HDR
	f.headroom(1)

	f.chain.SetWide(false)
	c := f.get(size)
	if c.Texture.Texture.Format() != device.BGRA8 {
		t.Error("a wide picture")
	}
	if set, unset := f.commit(c); set != 2 || unset != 1 {
		t.Errorf("set %d times, unset %d times", set, unset)
	}

	s, fb := f.chain.color.surface.ID(), f.chain.color.feedback.ID()
	f.chain.Close()
	if f.count(s, 0) != 1 || f.count(fb, 0) != 1 {
		t.Error("the colours stay after Close")
	}
}

// Systems that can't show wide pictures, or refuse them in the end, keep the
// usual ones.
func TestWideRefused(t *testing.T) {
	size := image.Pt(30, 20)
	for _, e := range [][2]uint32{{0, 0}, {1, 1}, {2, 11}, {3, 6}} {
		f := newFixture(t, true, false, colored(uint16(e[0]), e[1]))
		f.feedback(f.chain, wideTable, wantTranche{11, []uint16{0, 1, 2, 3}})
		f.headroom(0)
		f.commit(f.get(size))
	}
	f := newFixture(t, true, false)
	f.feedback(f.chain, wideTable, wantTranche{11, []uint16{0, 1}})
	f.headroom(0)

	f = newFixture(t, true, true, colored(all, 0)) // translucent: no usual layout
	f.feedback(f.chain, wideTable, wantTranche{11, []uint16{3}})
	if _, err := f.chain.Next(size); err == nil {
		t.Error("a chain with nothing but wide pictures")
	}

	f = newFixture(t, true, false, colored(1, 5)) // it can do without the luminance
	f.feedback(f.chain, wideTable, wantTranche{11, []uint16{0, 1, 2}})
	f.commit(f.get(size))
	f.headroom(1)
	f.event(f.chain.color.coming.ID(), 0, append(numbers(3, 4), "off\x00"...)) // the surface has no screen
	f.headroom(1)
	f.event(f.chain.color.feedback.ID(), 0, numbers(3))
	f.screen(100, 1000, 0)
	f.event(f.chain.color.making.ID(), 1, numbers(3))
	f.headroom(10)
	f.chain.SetWide(true)
	for range 2 {
		f.next(size)
		f.event(f.chain.making.params.ID(), 1, nil)
	}
	f.headroom(0)
	if p, err := f.chain.Next(size); p != nil || err != nil {
		t.Errorf("Next = %v, %v", p, err)
	}
	f.chain.SetWide(false)
	if p := f.get(size); p.Texture.Texture.Format() != device.BGRA8 {
		t.Error("a wide picture")
	}
}
