package h264

import (
	"bytes"
	"encoding/binary"
	"errors"
	"slices"
	"testing"
)

// play decodes packets and returns those whose frames are shown, counted from
// base, and the errors.
func play(t testing.TB, d *Decoder, packets [][]byte, base int) (order []int, errs []error) {
	of := map[uint64]int{}
	take := func(show []Output) {
		for _, o := range show {
			n := o.Frame
			i, ok := of[n]
			if !ok {
				t.Fatalf("frame %d is shown twice or was never decoded", n)
			}
			delete(of, n)
			if !o.Hidden {
				order = append(order, i)
			}
		}
	}
	for i, p := range packets {
		pics, show, err := d.Decode(p)
		if err != nil {
			errs = append(errs, err)
		}
		for _, p := range pics {
			check(t, &p)
			if _, ok := of[p.Frame]; !ok {
				of[p.Frame] = base + i
			}
		}
		take(show)
	}
	take(d.Drain())
	if len(of) > 0 {
		t.Fatalf("frames that nobody hears of again: %v", of)
	}
	return order, errs
}

func clipData(t testing.TB, name string) (config []byte, packets [][]byte) {
	track, ps := readClip(t, "testdata/"+name+".mp4")
	for _, p := range ps {
		packets = append(packets, p.Data)
	}
	return track.CodecPrivate, packets
}

// TestStart starts at every packet. What is shown is then the end of what
// would be shown from the start, without gaps.
func TestStart(t *testing.T) {
	for _, name := range []string{"opengop", "refresh", "pyramid", "tff", "refs"} {
		t.Run(name, func(t *testing.T) {
			config, packets := clipData(t, name)
			d, err := New(config)
			if err != nil {
				t.Fatal(err)
			}
			full, _ := play(t, d, packets, 0)
			starts := 0
			for i := range packets {
				order, errs := play(t, d, packets[i:], i)
				if len(order) > 0 && !slices.Equal(order, full[len(full)-len(order):]) {
					t.Fatalf("from packet %d: %v, not the end of %v", i, order, full)
				}
				if len(errs) == 0 {
					starts++
				}
				if name == "refresh" && len(order) > 0 && i > 0 && order[0] == i {
					t.Errorf("packet %d is shown before the picture is whole", i)
				}
				// The packets before the first good one are errors, and only they.
				for _, e := range errs {
					if !errors.Is(e, ErrData) {
						t.Errorf("packet %d: %v", i, e)
					}
				}
			}
			if one := name == "pyramid" || name == "tff"; starts < 2 && !one {
				t.Errorf("only %d packets to start at", starts)
			}
		})
	}
}

// TestAnnexB reads the streams with start codes in place of lengths.
func TestAnnexB(t *testing.T) {
	for _, c := range clips {
		config, packets := clipData(t, c.name)
		a, err := New(config)
		if err != nil {
			t.Fatal(err)
		}
		want, _ := play(t, a, packets, 0)

		code := []byte{0, 0, 0, 1}
		var head []byte
		for b := config[6:]; len(head) == 0 || len(b) > 2; {
			n := int(binary.BigEndian.Uint16(b))
			head = append(append(head, code...), b[2:2+n]...)
			if b = b[2+n:]; len(b) > 0 && b[0] == 1 {
				b = b[1:]
			}
			if len(b) > 0 && b[0]&^3 == 0xfc { // the fields of High profiles
				break
			}
		}
		inside, err := New(nil)
		if err != nil {
			t.Fatal(err)
		}
		outside, err := New(head)
		if err != nil {
			t.Fatal(err)
		}
		var converted [][]byte
		for _, p := range packets {
			var out []byte
			a.units(p, func(nal []byte) { out = append(append(out, code...), nal...) })
			converted = append(converted, out)
		}
		if got, errs := play(t, outside, converted, 0); len(errs) > 0 || !slices.Equal(got, want) {
			t.Errorf("%s: %v %v, want %v", c.name, got, errs, want)
		}
		converted[0] = append(head, converted[0]...)
		if got, errs := play(t, inside, converted, 0); len(errs) > 0 || !slices.Equal(got, want) {
			t.Errorf("%s, parameter sets in the first packet: %v %v, want %v", c.name, got, errs, want)
		}
	}
}

// TestLost leaves out every packet in turn: an error at most, and all others
// are still shown or, where they can't be, reported.
func TestLost(t *testing.T) {
	config, packets := clipData(t, "refs")
	d, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	reported := 0
	for i := 1; i < len(packets); i++ {
		order, errs := play(t, d, slices.Delete(slices.Clone(packets), i, i+1), 0)
		if len(order) != len(packets)-1 {
			t.Errorf("without packet %d: %d frames of %d", i, len(order), len(packets)-1)
		}
		if len(errs) > 0 {
			reported++
		}
	}
	if reported == 0 {
		t.Error("no missing reference was noticed")
	}
}

// TestChange plays a stream after another of a different size without a break,
// as when a broadcast changes.
func TestChange(t *testing.T) {
	configA, a := clipData(t, "crop")
	_, b := clipData(t, "pyramid")
	d, err := New(configA)
	if err != nil {
		t.Fatal(err)
	}
	other, _ := clipDataConfig(t, "pyramid")
	var sets []byte
	for _, nal := range other {
		sets = append(binary.BigEndian.AppendUint32(sets, uint32(len(nal))), nal...)
	}
	b[0] = append(sets, b[0]...)
	order, errs := play(t, d, append(slices.Clone(a), b...), 0)
	if len(errs) > 0 || len(order) != len(a)+len(b) {
		t.Fatalf("%d frames of %d, %v", len(order), len(a)+len(b), errs)
	}
	for i, n := range order {
		if (i < len(a)) != (n < len(a)) {
			t.Fatalf("the streams are mixed: %v", order)
		}
	}
}

// clipDataConfig returns the parameter sets of a clip.
func clipDataConfig(t testing.TB, name string) (nals [][]byte, d *Decoder) {
	config, _ := clipData(t, name)
	d, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	for _, nal := range d.spsNAL {
		if nal != nil {
			nals = append(nals, nal)
		}
	}
	for id := range 256 {
		if nal := d.pps[uint8(id)]; nal != nil {
			nals = append(nals, nal)
		}
	}
	return nals, d
}

// FuzzDecode takes a stream in the form of Annex B, cut into packets at
// access unit delimiters.
func FuzzDecode(f *testing.F) {
	add := func(config []byte, packets [][]byte, n int) {
		d, err := New(config)
		if err != nil {
			f.Fatal(err)
		}
		var out []byte
		for _, nal := range d.spsNAL {
			if nal != nil {
				out = append(append(out, 0, 0, 1), nal...)
			}
		}
		for _, nal := range d.pps {
			out = append(append(out, 0, 0, 1), nal...)
		}
		for _, p := range packets[:min(n, len(packets))] {
			out = append(out, 0, 0, 1, 9)
			d.units(p, func(nal []byte) {
				// The pixels don't matter.
				out = append(append(out, 0, 0, 1), nal[:min(len(nal), 60)]...)
			})
		}
		f.Add(out)
	}
	for _, c := range clips {
		config, packets := clipData(f, c.name)
		add(config, packets, 12)
	}
	for seed := range uint64(20) {
		m := newMaker(seed)
		m.stream(20)
		add(m.config(), m.packets, 20)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		d, err := New(nil)
		if err != nil {
			t.Fatal(err)
		}
		play(t, d, bytes.Split(b, []byte{0, 0, 1, 9}), 0)
		New(b)
	})
}
