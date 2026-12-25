package vorbis

import (
	"errors"
	"io"
	"testing"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/audio"
)

// TestLongGaps: a jump in the times is filled with silence, but not one after
// another without end: 1 MB of them was most of a day.
func TestLongGaps(t *testing.T) {
	const jumps = 400 // of maxGap samples of stereo each
	track, ps := packetsOf(t, "stereo.ogg")
	var all []media.Packet
	data := int64(0)
	for i := range jumps {
		// The first packet after a jump gives no sound, the second one has
		// the silence before it.
		for k, p := range ps[10:12] {
			p.PTS, p.Pos = int64(i)<<21+int64(k)*p.Duration, -1
			p.Data = p.Data[:8] // cut short, which is not damage
			all = append(all, p)
			data += int64(len(p.Data))
		}
	}
	r := trackReader(t, &packets{track: track, ps: all}, nil)
	buf := make([]float32, 1<<15)
	frames, tooLarge := int64(0), 0
	for {
		n, err := r.ReadFloat32(buf)
		frames += int64(n / 2)
		if err == io.EOF {
			break
		}
		if errors.Is(err, ErrTooLarge) && errors.Is(err, media.ErrTooLarge) && errors.Is(err, audio.ErrDamaged) {
			tooLarge++
		} else if err != nil && !errors.Is(err, audio.ErrDamaged) {
			t.Fatal(err)
		}
	}
	// 2^28 samples over both channels and 8,192 for each byte of the packets
	// may be filled in, and the sound of the packets comes on top.
	most := (1<<28+8192*data)/2 + maxGap
	if tooLarge == 0 || tooLarge > jumps-128 || frames < 128*maxGap || frames > most {
		t.Errorf("%d gaps left out and %d frames, at most %d", tooLarge, frames, most)
	}
}
