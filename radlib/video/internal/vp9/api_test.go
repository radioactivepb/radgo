package vp9

import (
	"encoding/binary"
	"errors"
	"math/rand/v2"
	"path/filepath"
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radlib/video/internal/streamtest"
)

// TestHold holds every shown picture for a while: no later picture may
// decode into a held slot.
func TestHold(t *testing.T) {
	packets, _ := synthStream(3, 200)
	d := Decoder{Extra: 4}
	if n := d.Slots(); n != NumSlots+4 {
		t.Fatalf("%d slots", n)
	}
	var held []int
	for n, packet := range packets {
		pics, err := d.Decode(packet)
		if err != nil {
			t.Fatalf("packet %d: %v", n, err)
		}
		for _, p := range pics {
			if p.Slot >= 0 && slices.Contains(held, p.Slot) {
				t.Fatalf("packet %d decodes into held slot %d", n, p.Slot)
			}
		}
		// Hold the last picture shown, release the oldest of four.
		if last := pics[len(pics)-1]; last.Show {
			d.Hold(last.ShownSlot)
			held = append(held, last.ShownSlot)
		}
		if len(held) > 3 {
			d.Release(held[0])
			held = held[1:]
		}
	}
}

func TestNoSlot(t *testing.T) {
	packets, _ := synthStream(1, 3)
	var d Decoder
	if _, err := d.Decode(packets[0]); err != nil {
		t.Fatal(err)
	}
	for i := range d.Slots() {
		d.Hold(i)
	}
	if _, err := d.Decode(packets[0]); !errors.Is(err, ErrNoSlot) {
		t.Fatalf("got %v", err)
	}
	d.Reset()
	if _, err := d.Decode(packets[0]); !errors.Is(err, ErrNoSlot) {
		t.Fatalf("Reset released the holds: %v", err)
	}
	d.Release(4)
	pics, err := d.Decode(packets[0])
	if err != nil || pics[0].Slot != 4 {
		t.Fatal(pics, err)
	}
	d.Release(-1)
	d.Release(1000)
	d.Hold(-1)
	d.Hold(1000)
}

func TestStartNeedsKeyFrame(t *testing.T) {
	packets := streamtest.ReadIVF(t, "testdata/altref.ivf")
	var d Decoder
	if _, err := d.Decode(packets[3]); !errors.Is(err, ErrInvalid) {
		t.Fatalf("an inter frame first gave %v", err)
	}
	if _, err := d.Decode(packets[0]); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Decode(packets[1]); err != nil {
		t.Fatal(err)
	}
	d.Reset()
	if _, err := d.Decode(packets[2]); !errors.Is(err, ErrInvalid) {
		t.Fatalf("after Reset: %v", err)
	}
	if pics, err := d.Decode(nil); err != nil || len(pics) != 0 {
		t.Fatalf("empty packet: %v %v", pics, err)
	}
}

// TestBadFrameKeepsState cuts a frame short: the decoder must be as before,
// so that the whole frame then reads the same.
func TestBadFrameKeepsState(t *testing.T) {
	packets := streamtest.ReadIVF(t, "testdata/roi.ivf")
	want, err := describeStream(t, packets)
	if err != nil {
		t.Fatal(err)
	}
	var d Decoder
	got := ""
	for n, packet := range packets {
		for _, cut := range []int{1, 3, 9, 11} {
			if _, err := d.Decode(packet[:cut]); err == nil {
				t.Fatalf("packet %d cut to %d bytes passed", n, cut)
			}
		}
		pics, err := d.Decode(packet)
		if err != nil {
			t.Fatal(err)
		}
		for i := range pics {
			got += "packet " + string(rune('0'+n)) + ": " + describe(&pics[i]) + "\n"
		}
	}
	if got != want {
		t.Error("the cut frames changed the state")
	}
}

func TestSplit(t *testing.T) {
	for _, c := range []struct {
		name string
		in   []byte
		want []Range
		bad  bool
	}{
		{name: "empty", in: nil},
		{name: "one byte", in: []byte{0x88}, want: []Range{{0, 1}}},
		{name: "marker only", in: []byte{1, 2, 0xc1}, want: []Range{{0, 3}}},
		{name: "two", in: []byte{9, 8, 8, 0xc1, 1, 2, 0xc1}, want: []Range{{0, 1}, {1, 2}}},
		{name: "one in an index", in: []byte{9, 9, 0xc0, 2, 0xc0}, want: []Range{{0, 2}}},
		{name: "zero size", in: []byte{9, 0xc0, 0, 0xc0}, bad: true},
		{name: "too long", in: []byte{9, 0xc0, 2, 0xc0}, bad: true},
		{name: "huge", in: []byte{9, 0xd8, 0xff, 0xff, 0xff, 0xff, 0xd8}, bad: true},
	} {
		got, err := Split(c.in)
		if (err != nil) != c.bad || !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, %v", c.name, got, err)
		}
	}
}

// join packs packets for the fuzzer: each with its length before it.
func join(packets [][]byte) []byte {
	var b []byte
	for _, p := range packets {
		b = binary.BigEndian.AppendUint16(b, uint16(len(p)))
		b = append(b, p...)
	}
	return b
}

// FuzzDecode feeds streams of mutated packets to one decoder, holding slots
// along the way: it may fail but must not panic, and what it returns must
// stay inside the packet and the slots.
func FuzzDecode(f *testing.F) {
	clips, _ := filepath.Glob("testdata/*.ivf")
	for _, clip := range clips {
		f.Add(join(streamtest.ReadIVF(f, clip)), uint64(1))
	}
	for seed := range uint64(8) {
		packets, _ := synthStream(seed, 6)
		f.Add(join(packets), seed)
	}
	f.Fuzz(func(t *testing.T, data []byte, seed uint64) {
		r := rand.New(rand.NewPCG(seed, 1))
		d := Decoder{Extra: int(seed % 3)}
		for len(data) >= 2 {
			n := min(int(binary.BigEndian.Uint16(data)), len(data)-2)
			packet := data[2 : 2+n]
			data = data[2+n:]
			pics, _ := d.Decode(packet)
			if len(pics) > 8 {
				t.Fatalf("%d pictures in a packet", len(pics))
			}
			for _, p := range pics {
				checkBounds(t, d.Slots(), len(packet), &p)
				if p.Show && r.IntN(4) == 0 {
					d.Hold(p.ShownSlot)
				}
			}
			switch r.IntN(8) {
			case 0:
				d.Release(r.IntN(d.Slots()))
			case 1:
				d.Reset()
			}
		}
	})
}

func checkBounds(t *testing.T, slots, size int, p *Picture) {
	inSlots := func(s int) bool { return s >= -1 && s < slots }
	if p.Offset < 0 || p.Size < 0 || p.Offset+p.Size > size || !inSlots(p.Slot) || (p.Show && (p.ShownSlot < 0 || !inSlots(p.ShownSlot))) {
		t.Fatalf("out of bounds: %+v", p)
	}
	for _, s := range p.RefSlots {
		if !inSlots(s) || (s >= 0 && s == p.Slot) {
			t.Fatalf("bad reference slot %d, decoding into %d", s, p.Slot)
		}
	}
	for _, tile := range p.Tiles {
		if tile.Offset < p.Offset || tile.Size < 0 || tile.Offset+tile.Size > p.Offset+p.Size {
			t.Fatalf("tile outside the frame: %+v", tile)
		}
	}
}
