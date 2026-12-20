package tags

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

// TestTagsWriteOpusR128: Opus gains are written as R128_*_GAIN (Q7.8,
// relative to the output gain), never as REPLAYGAIN_ comments, which
// RFC 7845 section 5.2.1 says an Opus file should not have (#573).
func TestTagsWriteOpusR128(t *testing.T) {
	in := tagsFile(t, "t.opus")
	tg := tagsMust(tagsRead(t, in, nil))
	tg.Fields = append(tg.Fields, Field{Key: "R128_TRACK_GAIN", Value: "-512"})
	b, err := tagsWrite(t, in, tg, nil)
	if err != nil {
		t.Fatal(err)
	}
	tg = tagsMust(tagsRead(t, b, nil))
	// t.opus has REPLAYGAIN_TRACK_GAIN=-6.50 dB (FFmpeg), which wins.
	if rg := tg.ReplayGain; !rg.HasTrack || rg.TrackGain != -6.5 {
		t.Fatalf("read %+v", rg)
	}
	tg.ReplayGain.TrackGain = 1.5
	tg.ReplayGain.HasAlbum, tg.ReplayGain.AlbumGain = true, -2.25
	tg.ReplayGain.TrackPeak = 0.5 // not written to Opus
	if b, err = tagsWrite(t, b, tg, nil); err != nil {
		t.Fatal(err)
	}
	back := tagsMust(tagsRead(t, b, nil))
	for _, f := range back.Fields {
		if strings.HasPrefix(strings.ToUpper(f.Key), "REPLAYGAIN_") {
			t.Errorf("Opus file got %s=%s", f.Key, f.Value)
		}
	}
	for _, kv := range []string{"R128_TRACK_GAIN=-896", "R128_ALBUM_GAIN=-1856"} {
		if !bytes.Contains(b, []byte(kv)) {
			t.Errorf("no %s in the file", kv)
		}
	}
	if rg := back.ReplayGain; !rg.HasTrack || rg.TrackGain != 1.5 || !rg.HasAlbum || rg.AlbumGain != -2.25 || rg.TrackPeak != 0 {
		t.Errorf("read back %+v", rg)
	}
	// A file with REPLAYGAIN_ gains (against the RFC) gets R128 ones
	// when a gain changes; an unchanged peak is kept as it is.
	in = tagsWriteOpus(t, 0, "TITLE=x", "REPLAYGAIN_TRACK_GAIN=-3.00 dB", "REPLAYGAIN_TRACK_PEAK=0.900000")
	tg = tagsMust(tagsRead(t, in, nil))
	tg.ReplayGain.TrackGain = -4
	if b, err = tagsWrite(t, in, tg, nil); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(b, []byte("REPLAYGAIN_TRACK_GAIN")) || !bytes.Contains(b, []byte("R128_TRACK_GAIN=-2304")) ||
		!bytes.Contains(b, []byte("REPLAYGAIN_TRACK_PEAK=0.900000")) {
		t.Errorf("REPLAYGAIN_ file rewritten wrongly")
	}
	// Gains rounded to 1/256 dB; out of the Q7.8 range is ErrInvalid.
	tg.ReplayGain.TrackGain = 1.001
	if b, err = tagsWrite(t, in, tg, nil); err != nil || !bytes.Contains(b, []byte("R128_TRACK_GAIN=-1024")) {
		t.Errorf("1.001 dB: %v", err)
	}
	tg.ReplayGain.TrackGain = 200
	if _, err = tagsWrite(t, in, tg, nil); !errors.Is(err, ErrInvalid) {
		t.Errorf("200 dB: %v, want ErrInvalid", err)
	}
	// Vorbis and FLAC still get REPLAYGAIN_ comments.
	for _, name := range []string{"t.ogg", "t.flac"} {
		in := tagsFile(t, name)
		tg := tagsMust(tagsRead(t, in, nil))
		tg.ReplayGain = ReplayGain{TrackGain: 1.5, HasTrack: true}
		b, err := tagsWrite(t, in, tg, nil)
		if err != nil || !bytes.Contains(b, []byte("REPLAYGAIN_TRACK_GAIN=1.50 dB")) {
			t.Errorf("%s: no REPLAYGAIN_TRACK_GAIN (%v)", name, err)
		}
	}
}
