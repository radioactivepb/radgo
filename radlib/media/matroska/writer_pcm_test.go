package matroska

import (
	"errors"
	"io"
	"testing"

	"git.radon.win/radon/radgo/radlib/media"
)

// Matroska has no signed 8-bit samples.
func TestWriterSignedBytes(t *testing.T) {
	track := media.Track{Kind: media.KindAudio, Codec: media.CodecPCM, SampleRate: 8000, Channels: 1, PCM: media.PCMFormat{BitsPerSample: 8, Signed: true}}
	if _, err := NewWriter(io.Discard).AddTrack(track); !errors.Is(err, media.ErrUnsupported) {
		t.Fatal(err)
	}
	track.PCM.Signed = false
	if _, err := NewWriter(io.Discard).AddTrack(track); err != nil {
		t.Fatal(err)
	}
	track.PCM = media.PCMFormat{BitsPerSample: 16, Signed: true}
	if _, err := NewWriter(io.Discard).AddTrack(track); err != nil {
		t.Fatal(err)
	}
}
