package vp8

import (
	"errors"
	"math/rand"
	"testing"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/video/internal/streamtest"
)

func TestErrUnsupportedWrapsStd(t *testing.T) {
	if !errors.Is(ErrUnsupported, errors.ErrUnsupported) {
		t.Fatal("ErrUnsupported does not match errors.ErrUnsupported")
	}
}

// TestFrame checks what comes with the samples.
func TestFrame(t *testing.T) {
	packets := streamtest.ReadIVF(t, "testdata/segments.ivf")
	// Upscaling by 5/3 and by 2, which encoders hardly offer.
	packets[0][7] |= 2 << 6
	packets[0][9] |= 3 << 6
	var d Decoder
	var frames []*Frame
	for i, p := range packets {
		fs, err := d.Push(p, int64(100+i))
		if err != nil {
			t.Fatal(err)
		}
		frames = append(frames, fs...)
	}
	fs, err := d.Drain()
	if err != nil {
		t.Fatal(err)
	}
	frames = append(frames, fs...)
	if len(frames) != 12 {
		t.Fatalf("%d frames, want 12", len(frames))
	}
	for i, f := range frames {
		if f.Width != 161 || f.Height != 121 || f.RenderWidth != 268 || f.RenderHeight != 242 || f.Tag != int64(100+i) {
			t.Fatalf("frame %d is %+v", i, *f)
		}
		if want := (media.ColorInfo{Matrix: 5, BitDepth: 8}); f.Color != want {
			t.Fatalf("color %+v, want %+v", f.Color, want)
		}
		if f.Strides != [3]int{161, 81, 81} || len(f.Planes[0]) != 161*121 || len(f.Planes[1]) != 81*61 || len(f.Planes[2]) != 81*61 {
			t.Fatalf("strides %v, planes of %d, %d and %d bytes", f.Strides, len(f.Planes[0]), len(f.Planes[1]), len(f.Planes[2]))
		}
	}
}

// TestHeaders gives packets that can't be decoded from their first bytes on.
func TestHeaders(t *testing.T) {
	packets := streamtest.ReadIVF(t, "testdata/fine.ivf")
	key, inter := packets[0], packets[1]
	change := func(at int, v byte) []byte {
		p := append([]byte(nil), key...)
		p[at] = v
		return p
	}
	for name, c := range map[string]struct {
		data []byte
		want error
	}{
		"empty":            {nil, ErrInvalid},
		"short":            {key[:9], ErrInvalid},
		"cut":              {key[:40], ErrInvalid},
		"start code":       {change(3, 0), ErrInvalid},
		"version 4":        {change(0, key[0]&^0xe|4<<1), ErrUnsupported},
		"no key frame":     {inter, ErrInvalid},
		"size not in data": {change(7, 0x3f), ErrInvalid},
	} {
		var d Decoder
		if _, err := d.Push(c.data, 0); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
		if _, err := d.Decode(inter); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: then an inter frame: %v", name, err)
		}
		if frames, err := d.Decode(key); err != nil || len(frames) != 1 {
			t.Errorf("%s: then a key frame: %d frames, %v", name, len(frames), err)
		}
	}
}

func TestMaxPixels(t *testing.T) {
	key := streamtest.ReadIVF(t, "testdata/fine.ivf")[0] // 130x98
	for limit, ok := range map[int]bool{0: true, -1: true, 130 * 98: true, 130*98 - 1: false} {
		d := Decoder{MaxPixels: limit}
		frames, err := d.Decode(key)
		if ok && (err != nil || len(frames) != 1) || !ok && !errors.Is(err, ErrTooLarge) {
			t.Fatalf("MaxPixels %d: %d frames, %v", limit, len(frames), err)
		}
	}
}

// TestDamage damages packets: that gives errors, and the decoder is right
// again from the next key frame on.
func TestDamage(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	for _, name := range []string{"testdata/altref.ivf", "testdata/partitions.ivf", "testdata/version1.ivf"} {
		packets := streamtest.ReadIVF(t, name)
		var good Decoder
		want, err := good.Decode(packets[0])
		if err != nil {
			t.Fatal(err)
		}
		failed := 0
		for i := range 60 {
			d := Decoder{Threads: 1 + i%4}
			for _, p := range packets {
				p = append([]byte(nil), p...)
				switch r.Intn(6) {
				case 0:
					p = p[:r.Intn(len(p)+1)]
				case 1:
					p[r.Intn(len(p))] ^= 1 << r.Intn(8)
				case 2:
					continue // lost
				}
				frames, err := d.Push(p, 0)
				if err != nil {
					failed++
				}
				for _, f := range frames {
					f.Release()
				}
			}
			for {
				if _, err := d.Drain(); err == nil {
					break
				}
				failed++
			}
			got, err := d.Decode(packets[0])
			if err != nil || len(got) != 1 || frameSum(got[0]) != frameSum(want[0]) {
				t.Fatalf("%s: a key frame after the damage: %d frames, %v", name, len(got), err)
			}
		}
		if failed == 0 {
			t.Fatalf("%s: no damage was noticed", name)
		}
	}
}
