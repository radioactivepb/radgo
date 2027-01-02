//go:build linux && (amd64 || arm64)

package vkvideo

import (
	"path/filepath"
	"testing"

	"git.radon.win/radon/radgo/radlib/video/internal/hwpic/hwtest"
)

// TestReferenceOrder follows decode and display events without a GPU.
// Use -v to relate a failing TestCards output index to its prediction inputs.
// A valid event sequence says nothing about the pixels a driver returned.
func TestReferenceOrder(t *testing.T) {
	for _, tc := range []struct {
		path  string
		shown int
	}{
		{"testdata/cards/big-av1.mp4", 24},
		{"../av1hdr/testdata/sframe.ivf", 10},
		{sharedClips + "vp9-10.mp4", 24},
		{sharedClips + "vp9.webm", 40},
	} {
		t.Run(filepath.Base(tc.path), func(t *testing.T) {
			track, packets := hwtest.ReadFile(t, tc.path)
			c, _, err := newCodec(track)
			if err != nil {
				t.Fatal(err)
			}
			live := make(map[int]uint64)
			slots := make(map[uint64]int)
			shown := 0
			for i, p := range packets {
				steps, err := c.next(p)
				if err != nil {
					t.Fatalf("packet %d: %v", i, err)
				}
				for _, s := range steps {
					if pic := s.Pic; pic != nil {
						var inputs []uint64
						for _, r := range pic.refs {
							id, ok := live[r.slot]
							if !ok {
								t.Fatalf("packet %d: reference slot %d is empty", i, r.slot)
							}
							inputs = append(inputs, id)
						}
						if old, ok := live[pic.slot]; ok {
							t.Fatalf("packet %d: slot %d still holds frame %d", i, pic.slot, old)
						}
						live[pic.slot] = pic.frame
						slots[pic.frame] = pic.slot
						t.Logf("packet %d: decode %d into slot %d from frames %v", i, pic.frame, pic.slot, inputs)
					}
					for _, e := range s.Events {
						slot, ok := slots[e.Frame]
						if !ok {
							t.Fatalf("packet %d: event for missing frame %d", i, e.Frame)
						}
						if e.Show {
							t.Logf("output %d: frame %d from slot %d", shown, e.Frame, slot)
							shown++
						}
						if e.Last {
							delete(slots, e.Frame)
							delete(live, slot)
						}
					}
				}
			}
			if shown != tc.shown {
				t.Errorf("showed %d frames, want %d", shown, tc.shown)
			}
		})
	}
}
