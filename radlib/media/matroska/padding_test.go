package matroska

import (
	"bytes"
	"testing"

	"git.radon.win/radon/radgo/radlib/media"
)

// TestDiscardPadding has the last block of an Opus track as FFmpeg writes it,
// with DiscardPadding only, and as mkvmerge and GStreamer do, with a
// BlockDuration that is without the padding already (#418).
func TestDiscardPadding(t *testing.T) {
	const ms = 1000000 // ns
	for _, c := range []struct {
		name     string
		scale    uint64 // TimestampScale
		duration int64  // BlockDuration, -1 for none
		padding  int64  // ns
		packet   byte   // the first byte, which says the length
		want     int64  // ns
	}{
		{"ffmpeg", ms, -1, 13500000, 0xfc, 6500000},
		{"mkvmerge", 1, 6499584, 13500000, 0xfc, 6500000},
		{"mkvmerge, a little padding", 1, 16500000, 3500000, 0xfc, 16500000},
		{"mkvmerge, 60 ms", 1, 32000000, 28000000, 0x18, 32000000},
		{"gstreamer", ms, 6, 13500000, 0xfc, 6500000},
		{"not taken off", ms, 20, 13500000, 0xfc, 6500000},
		{"no padding", ms, 20, 0, 0xfc, 20000000},
	} {
		var w ElementWriter
		w.Master(idEBML, func(w *ElementWriter) { w.String(idDocType, "matroska") })
		w.Master(idSegment, func(w *ElementWriter) {
			w.Master(idInfo, func(w *ElementWriter) { w.Uint(idTimestampScale, c.scale) })
			w.Master(idTracks, func(w *ElementWriter) {
				w.Master(idTrackEntry, func(w *ElementWriter) {
					w.Uint(idTrackNumber, 1)
					w.Uint(idTrackType, 2)
					w.String(idCodecID, "A_OPUS")
					w.Bytes(idCodecPrivate, []byte("OpusHead\x01\x02\x38\x01\x80\xbb\x00\x00\x00\x00\x00"))
				})
			})
			w.Master(idCluster, func(w *ElementWriter) {
				w.Uint(idTimestamp, 0)
				w.Master(idBlockGroup, func(w *ElementWriter) {
					w.Bytes(idBlock, []byte{0x81, 0, 0, 0, c.packet, 0xff, 0xfe})
					if c.duration >= 0 {
						w.Uint(idBlockDuration, uint64(c.duration))
					}
					if c.padding > 0 {
						w.Int(idDiscardPadding, c.padding)
					}
				})
			})
		})
		r, err := NewReader(bytes.NewReader(w.Buf))
		if err != nil {
			t.Fatal(err)
		}
		ps := readAll(t, r)
		if len(ps) != 1 {
			t.Fatalf("%s: %d packets", c.name, len(ps))
		}
		// Up to one unit of the file's times more is rounding.
		got := int64(media.ToDuration(ps[0].Duration, r.Tracks()[0].Timescale))
		if got < c.want || got > c.want+int64(c.scale) {
			t.Errorf("%s: the packet has %d ns, want %d", c.name, got, c.want)
		}
	}
}
