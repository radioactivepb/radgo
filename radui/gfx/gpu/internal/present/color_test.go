//go:build linux && (amd64 || arm64)

package present

import (
	"errors"
	"image"
	"math"
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/vulkan"
)

// colored gives the fixture's compositor color-management-v1, but for the
// events that lacking has, with a value each: 0 is an intent, 1 a feature, 2 a
// transfer function, 3 primaries.
func colored(lacking ...[2]uint32) func(*fixture, *Display) {
	return func(f *fixture, d *Display) {
		d.colors.listen()
		m := d.colors.proxy
		d.conn.Register(&m.Proxy, m)
		for _, e := range [][2]uint32{{0, 0}, {0, 1}, {1, 1}, {1, 5}, {1, 6}, {2, 2}, {2, 5}, {2, 11}, {3, 1}, {3, 6}} {
			if !slices.Contains(lacking, e) {
				f.event(m.ID(), uint16(e[0]), le.AppendUint32(nil, e[1]))
			}
		}
		f.event(m.ID(), 4, nil)
	}
}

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
	f := newFixture(t, true, false, colored())
	size := image.Pt(100, 50)
	if e := f.chain.Encoding(); e != (device.Encoding{Output: device.LinearSRGB, Curve: device.Gamma22, White: 1}) {
		t.Errorf("wide pictures have %+v", e)
	}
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
	// Light with the primaries of sRGB, as KWin has for other windows, or its
	// setting for the intensity of colours changes the window.
	f.described(d, 5, 1, 2000, 4*80)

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

// described looks at what the description with the number says: a transfer
// function, primaries, and the light of what the picture has.
func (f *fixture) described(d, transfer, primaries, least, most uint32) {
	f.t.Helper()
	params := uint32(0)
	f.count(d, 0) // all has arrived
	f.mu.Lock()
	for _, r := range f.sent {
		if r.op == 0 && len(r.args) == 1 && r.args[0] == d {
			params = r.id
		}
	}
	f.mu.Unlock()
	if tf, pr := f.wait(params, 1), f.wait(params, 3); tf.args[0] != transfer || pr.args[0] != primaries {
		f.t.Errorf("transfer %v, primaries %v", tf.args, pr.args)
	}
	if c := f.wait(params, 6); c.args[0] != 708000 || c.args[7] != 329000 {
		f.t.Errorf("colours %v", c.args)
	}
	if m, l := f.wait(params, 7), f.wait(params, 8); m.args[0] != least || m.args[1] > most || m.args[1] < most*97/100 || l.args[0] != m.args[1] {
		f.t.Errorf("luminance %v, %v; want %d, %d", m.args, l.args, least, most)
	}
}

// A compositor that knows no light beyond white but in PQ gets that.
func TestWidePQ(t *testing.T) {
	for _, lacking := range [][2]uint32{{1, 6}, {2, 5}, {3, 1}} {
		f := newFixture(t, true, false, colored(lacking))
		f.feedback(f.chain, wideTable, wantTranche{11, []uint16{0, 1, 2, 3}})
		if e := f.chain.Encoding(); e.Output != device.PQ2020 || e.Curve != device.Gamma22 || e.White != 0.0203 {
			t.Errorf("wide pictures have %+v", e)
		}
		f.headroom(1)
		f.screen(200, 1000, 800)
		f.described(f.chain.color.making.ID(), 11, 6, 50, 4*203)
	}
	// And one that has only the first kind gets that.
	f := newFixture(t, true, false, colored([2]uint32{2, 11}, [2]uint32{3, 6}))
	f.feedback(f.chain, wideTable, wantTranche{11, []uint16{0, 1, 2, 3}})
	f.headroom(1)
}

// Systems that can't show wide pictures, or refuse them in the end, keep the
// usual ones.
func TestWideRefused(t *testing.T) {
	size := image.Pt(30, 20)
	for _, e := range [][][2]uint32{{{0, 0}}, {{1, 1}}, {{2, 11}, {2, 5}}, {{3, 6}, {3, 1}}, {{3, 6}, {1, 5}}} {
		f := newFixture(t, true, false, colored(e...))
		f.feedback(f.chain, wideTable, wantTranche{11, []uint16{0, 1, 2, 3}})
		f.headroom(0)
		f.commit(f.get(size))
	}
	f := newFixture(t, true, false)
	f.feedback(f.chain, wideTable, wantTranche{11, []uint16{0, 1}})
	f.headroom(0)

	f = newFixture(t, true, true, colored()) // translucent: no usual layout
	f.feedback(f.chain, wideTable, wantTranche{11, []uint16{3}})
	if _, err := f.chain.Next(size); err == nil {
		t.Error("a chain with nothing but wide pictures")
	}

	f = newFixture(t, true, false, colored([2]uint32{1, 5})) // it can do without the luminance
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

// fullCard has no memory for wide pictures.
type fullCard struct{ *fakeCard }

func (c fullCard) NewShared(f device.Format, w, h int, mods []uint64) (*vulkan.Shared, error) {
	if f == device.RGBA16F {
		return nil, errors.New("no memory")
	}
	return c.fakeCard.NewShared(f, w, h, mods)
}

func TestWideNoMemory(t *testing.T) {
	f := newFixture(t, true, false, colored())
	f.feedback(f.chain, wideTable, wantTranche{11, []uint16{0, 1, 2, 3}})
	size := image.Pt(30, 20)
	f.commit(f.get(size))
	f.chain.card = fullCard{f.card}
	f.chain.SetWide(true)
	if p, err := f.chain.Next(size); p != nil || err != nil {
		t.Fatalf("Next = %v, %v", p, err)
	}
	f.headroom(0)
	f.chain.SetWide(false)
	f.commit(f.get(size))
}

// The screen goes to another light and back before there is a description for
// that.
func TestWideAndBack(t *testing.T) {
	f := newFixture(t, true, false, colored())
	f.feedback(f.chain, wideTable, wantTranche{11, []uint16{0, 1, 2, 3}})
	f.headroom(1)
	f.screen(200, 800, 0)
	f.event(f.chain.color.making.ID(), 1, numbers(2))
	f.headroom(4)
	f.event(f.chain.color.feedback.ID(), 0, numbers(3))
	f.screen(100, 1000, 0)
	other := f.chain.color.making.ID()
	f.event(f.chain.color.feedback.ID(), 0, numbers(4))
	f.screen(200, 800, 0)
	f.event(other, 1, numbers(3))
	f.headroom(4)
	if f.chain.color.making != nil || f.count(other, 0) != 1 {
		t.Error("the other description stays")
	}
}
