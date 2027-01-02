package mpeg4

import (
	"slices"
	"testing"
)

// TestPushFailing: the frames of damaged packets don't stay in memory when
// every call fails.
func TestPushFailing(t *testing.T) {
	key := clip(t, "simple.m4v")[0]
	packet := slices.Concat(key, []byte{0, 0, 1, codePicture}) // a cut picture header
	for _, call := range []func(*Decoder) ([]*Frame, error){
		func(d *Decoder) ([]*Frame, error) { return d.Push(packet, 0) },
		func(d *Decoder) ([]*Frame, error) { return d.Decode(packet) },
	} {
		d := Decoder{Threads: 2}
		shown := 0
		for range 50 {
			frames, err := call(&d)
			if err == nil {
				t.Fatal("no error")
			}
			shown += len(frames)
			if len(d.outputs) > 8 {
				t.Fatalf("%d frames are kept", len(d.outputs))
			}
		}
		frames, err := d.Drain()
		if shown += len(frames); err != nil || shown != 50 {
			t.Fatalf("%d frames, want 50: %v", shown, err)
		}
	}
}
