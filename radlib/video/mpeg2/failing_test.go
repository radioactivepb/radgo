package mpeg2

import (
	"errors"
	"slices"
	"testing"
)

// TestPushFailing: the frames of damaged packets don't stay in memory when
// every call fails.
func TestPushFailing(t *testing.T) {
	key := clip(t, "progressive.m2v")[0]
	packet := slices.Concat(key, []byte{0, 0, 1, codePicture}) // a cut picture header
	for _, call := range []func(*Decoder) ([]*Frame, error){
		func(d *Decoder) ([]*Frame, error) { return d.Push(packet, 0) },
		func(d *Decoder) ([]*Frame, error) { return d.Decode(packet) },
	} {
		var d Decoder
		shown := 0
		for range 50 {
			frames, err := call(&d)
			if err == nil {
				t.Fatal("no error")
			}
			shown += len(frames)
			if len(d.outputs) > maxWork {
				t.Fatalf("%d frames are kept", len(d.outputs))
			}
		}
		frames, err := d.Drain()
		if shown += len(frames); err != nil || shown != 50 {
			t.Fatalf("%d frames, want 50: %v", shown, err)
		}
	}
}

// TestManyFrames: a packet can't ask for the memory of any number of frames.
func TestManyFrames(t *testing.T) {
	key := slices.Clone(clip(t, "progressive.m2v")[0])
	key[4], key[5], key[6] = 0xff, 0x0f, 0xf0 // 4080x4080
	var d Decoder
	if _, err := d.Push(slices.Repeat(key, 9), 0); !errors.Is(err, ErrInvalid) || len(d.outputs) > maxStarted {
		t.Errorf("%d frames are kept, %v", len(d.outputs), err)
	}
}
