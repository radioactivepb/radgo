package opus

import (
	"bytes"
	"errors"
	"io"
	"testing"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/audio"
)

// TestLongGaps: a jump in the times is filled in, but not one after another
// without end: 1 MB of packets 22 s apart was 9 days of sound.
func TestLongGaps(t *testing.T) {
	const channels, jump = 255, 1 << 20
	_, ps := packets(t, file(t, "a.opus"))
	// One stereo stream in the first 2 of 255 channels, so that the second
	// jump is over the limit already.
	head := []byte("OpusHead\x01\xff\x00\x00\x80\xbb\x00\x00\x00\x00\xff\x01\x01\x00\x01")
	head = append(head, bytes.Repeat([]byte{255}, channels-2)...)
	d := &demuxer{track: media.Track{ID: 1, Kind: media.KindAudio, Codec: media.CodecOpus, Channels: channels, SampleRate: SampleRate, Timescale: SampleRate, CodecPrivate: head}}
	for i := range 4 {
		p := ps[i]
		p.Track, p.PTS, p.Pos = 1, int64(i)*jump, -1
		d.packets = append(d.packets, p)
	}
	r, err := NewTrackReader(d, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]float32, 960*channels)
	frames, tooLarge := 0, 0
	for {
		n, err := r.ReadFloat32(buf)
		frames += n / channels
		if err == io.EOF {
			break
		}
		if errors.Is(err, audio.ErrDamaged) && errors.Is(err, ErrTooLarge) && errors.Is(err, media.ErrTooLarge) {
			tooLarge++
		} else if err != nil {
			t.Fatal(err)
		}
	}
	// The first gap is filled in, the two after it are left out. All four
	// packets are heard.
	size := int(ps[0].Duration)
	if want := jump + 3*size; tooLarge != 2 || frames != want {
		t.Errorf("%d gaps left out and %d frames, want 2 and %d", tooLarge, frames, want)
	}
}
