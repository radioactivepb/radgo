package av1hdr

import (
	"encoding/binary"
	"errors"
	"math/rand/v2"
	"path/filepath"
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radlib/video/internal/streamtest"
)

// av1C wraps OBUs in an av1C box's payload.
func av1C(obus []byte) []byte { return append([]byte{0x81, 0, 0x0c, 0}, obus...) }

// takeSequence splits the sequence header OBU off a temporal unit.
func takeSequence(t *testing.T, packet []byte) (seq, rest []byte) {
	t.Helper()
	for pos := 0; pos < len(packet); {
		o, err := readOBU(packet, pos)
		if err != nil {
			t.Fatal(err)
		}
		if o.typ == obuSequenceHeader {
			seq = packet[o.start:o.end]
		} else {
			rest = append(rest, packet[o.start:o.end]...)
		}
		pos = o.end
	}
	return seq, rest
}

// TestConfigure decodes a stream whose sequence header only the container
// has, as MP4 files may be.
func TestConfigure(t *testing.T) {
	packets := streamtest.ReadIVF(t, "testdata/altref.ivf")
	seq, first := takeSequence(t, packets[0])
	var d Decoder
	if _, err := d.Decode(first); !errors.Is(err, ErrInvalid) {
		t.Fatalf("without a sequence header: %v", err)
	}
	if err := d.Configure(av1C(seq)); err != nil {
		t.Fatal(err)
	}
	if pics, err := d.Decode(first); err != nil || len(pics) != 1 {
		t.Fatal(pics, err)
	}
	// Reset keeps it.
	d.Reset()
	if pics, err := d.Decode(first); err != nil || len(pics) != 1 {
		t.Fatal(pics, err)
	}
	for _, bad := range [][]byte{nil, {1, 2, 3}, {0x81, 0, 0, 0, 0x0a, 0x7f}} {
		if err := d.Configure(bad); err == nil {
			t.Errorf("Configure(%x) passed", bad)
		}
	}
}

func TestStartNeedsKeyFrame(t *testing.T) {
	packets := streamtest.ReadIVF(t, "testdata/altref.ivf")
	var d Decoder
	if _, err := d.Decode(packets[0]); err != nil {
		t.Fatal(err)
	}
	d.Reset()
	if _, err := d.Decode(packets[3]); !errors.Is(err, ErrInvalid) {
		t.Fatalf("after Reset: %v", err)
	}
	if pics, err := d.Decode(nil); err != nil || len(pics) != 0 {
		t.Fatalf("empty packet: %v %v", pics, err)
	}
}

// TestOperatingPoint drops the enhancement layer of a two-layer stream.
func TestOperatingPoint(t *testing.T) {
	packets := streamtest.ReadIVF(t, "testdata/svc.ivf")
	for op, want := range []int{2, 1} {
		d := Decoder{OperatingPoint: op}
		for n, p := range packets {
			pics, err := d.Decode(p)
			if err != nil || len(pics) != want {
				t.Fatalf("operating point %d packet %d: %d pictures, %v", op, n, len(pics), err)
			}
		}
	}
}

// TestCutFrame cuts packets short: the decoder must be as before, so that the
// whole packet then reads the same.
func TestCutFrame(t *testing.T) {
	packets := streamtest.ReadIVF(t, "testdata/tiles.ivf")
	want, err := describeStream(packets)
	if err != nil {
		t.Fatal(err)
	}
	var d Decoder
	for n, packet := range packets {
		// Only the sequence header of a cut packet may be taken.
		for _, cut := range []int{len(packet) - 1, len(packet) / 2} {
			if pics, err := d.Decode(packet[:cut]); err == nil || len(pics) != 0 {
				t.Fatalf("packet %d cut to %d bytes: %d pictures, %v", n, cut, len(pics), err)
			}
		}
		if _, err := d.Decode(packet); err != nil {
			t.Fatal(err)
		}
	}
	got, _ := describeStream(packets)
	if got != want {
		t.Error("reading the stream twice differs")
	}
}

// TestHold holds shown pictures: no later picture may decode into one.
func TestHold(t *testing.T) {
	packets := streamtest.ReadIVF(t, "testdata/fwdkf.ivf")
	d := Decoder{Extra: 3}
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
	packets := streamtest.ReadIVF(t, "testdata/altref.ivf")
	var d Decoder
	for i := range d.Slots() {
		d.Hold(i)
	}
	if _, err := d.Decode(packets[0]); !errors.Is(err, ErrNoSlot) {
		t.Fatal(err)
	}
	d.Release(5)
	pics, err := d.Decode(packets[0])
	if err != nil || pics[0].Slot != 5 {
		t.Fatal(pics, err)
	}
	d.Release(-1)
	d.Release(1000)
	d.Hold(-1)
	d.Hold(1000)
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
		packets := streamtest.ReadIVF(f, clip)
		f.Add(join(packets[:min(len(packets), 6)]), uint64(1))
	}
	f.Fuzz(func(t *testing.T, data []byte, seed uint64) {
		r := rand.New(rand.NewPCG(seed, 1))
		d := Decoder{Extra: int(seed % 3), OperatingPoint: int(seed % 5)}
		for len(data) >= 2 {
			n := min(int(binary.BigEndian.Uint16(data)), len(data)-2)
			packet := data[2 : 2+n]
			data = data[2+n:]
			pics, _ := d.Decode(packet)
			if len(pics) > maxPictures {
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

// FuzzHeaders feeds bytes as the payloads of a sequence header and of the
// frames after it, so that mutation reaches the header syntax without having
// to keep OBU sizes right.
func FuzzHeaders(f *testing.F) {
	clips, _ := filepath.Glob("testdata/*.ivf")
	for _, clip := range clips {
		var seq []byte
		var frames [][]byte
		for _, packet := range streamtest.ReadIVF(f, clip) {
			for pos := 0; pos < len(packet); {
				o, err := readOBU(packet, pos)
				if err != nil {
					f.Fatal(err)
				}
				switch o.typ {
				case obuSequenceHeader:
					seq = packet[o.payload:o.end]
				case obuFrame, obuFrameHeader:
					frames = append(frames, packet[o.payload:o.end])
				}
				pos = o.end
			}
		}
		f.Add(seq, join(frames[:min(len(frames), 8)]))
	}
	f.Fuzz(func(t *testing.T, seq, data []byte) {
		var d Decoder
		if d.sequence(seq) != nil {
			return
		}
		for len(data) >= 2 {
			n := min(int(binary.BigEndian.Uint16(data)), len(data)-2)
			payload := data[2 : 2+n]
			data = data[2+n:]
			packet := appendOBU(nil, obuFrame, payload)
			pics, _ := d.Decode(packet)
			for _, p := range pics {
				checkBounds(t, d.Slots(), len(packet), &p)
			}
		}
	})
}

// appendOBU appends an OBU of the given type with its size.
func appendOBU(b []byte, typ int, payload []byte) []byte {
	b = append(b, byte(typ<<3|2))
	n := uint64(len(payload))
	for n >= 0x80 {
		b = append(b, byte(n)|0x80)
		n >>= 7
	}
	b = append(b, byte(n))
	return append(b, payload...)
}

func checkBounds(t *testing.T, slots, size int, p *Picture) {
	inSlots := func(s int) bool { return s >= -1 && s < slots }
	if p.Offset < 0 || p.Size < 0 || p.Offset+p.Size > size || p.HeaderOffset+p.HeaderSize > size ||
		!inSlots(p.Slot) || (p.Show && (p.ShownSlot < 0 || !inSlots(p.ShownSlot))) {
		t.Fatalf("out of bounds: %+v", p)
	}
	for _, s := range p.RefSlots {
		if !inSlots(s) || (s >= 0 && s == p.Slot) {
			t.Fatalf("bad reference slot %d, decoding into %d", s, p.Slot)
		}
	}
	if p.Slot >= 0 && len(p.Tiles) != p.Header.TileInfo.TileCols*p.Header.TileInfo.TileRows {
		t.Fatalf("%d tiles", len(p.Tiles))
	}
	for _, tile := range p.Tiles {
		if tile.Offset < p.Offset || tile.Size <= 0 || tile.Offset+tile.Size > p.Offset+p.Size {
			t.Fatalf("tile outside the frame: %+v", tile)
		}
	}
}
