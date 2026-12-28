package vp9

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
	var d Decoder
	var frames []*Frame
	for i, p := range streamtest.ReadIVF(t, "../internal/vp9/testdata/444p10.ivf") {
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
	if len(frames) != 3 {
		t.Fatalf("%d frames, want 3", len(frames))
	}
	for i, f := range frames {
		if f.Width != 96 || f.Height != 64 || f.RenderWidth != 96 || f.RenderHeight != 64 || f.BitDepth != 10 ||
			f.SubsamplingX != 0 || f.SubsamplingY != 0 || f.Tag != int64(100+i) {
			t.Fatalf("frame %d is %+v", i, *f)
		}
		if want := (media.ColorInfo{Primaries: 9, Transfer: 14, Matrix: 9, FullRange: true, BitDepth: 10}); f.Color != want {
			t.Fatalf("color %+v, want %+v", f.Color, want)
		}
		for p := range f.Planes {
			if f.Strides[p] != 192 || len(f.Planes[p]) != 192*64 {
				t.Fatalf("plane %d: %d bytes in rows of %d", p, len(f.Planes[p]), f.Strides[p])
			}
		}
	}
}

func TestMaxPixels(t *testing.T) {
	key := streamtest.ReadIVF(t, "testdata/fine.ivf")[0] // 128x96
	for limit, ok := range map[int]bool{0: true, -1: true, 128 * 96: true, 128*96 - 1: false} {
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
	for _, name := range []string{"testdata/tiles.ivf", "testdata/compound.ivf", "../internal/vp9/testdata/resize.ivf"} {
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
