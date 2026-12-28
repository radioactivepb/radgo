package hls

import (
	"bytes"
	"fmt"
	"io"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/internal/frames"
)

// packed reads a segment of "packed audio" (RFC 8216, section 3.4): AAC
// with ADTS headers, MPEG audio or AC-3 frames after an ID3 tag, with no
// container and so no times but the playlist's.
type packed struct {
	data    []byte
	parse   frames.Parser
	track   media.Track
	start   int64 // the segment's place, in samples
	samples int64
}

// id3 returns b without the ID3v2 tags it begins with.
func id3(b []byte) []byte {
	for len(b) >= 10 && string(b[:3]) == "ID3" {
		n := 10 + (int(b[6]&0x7f)<<21 | int(b[7]&0x7f)<<14 | int(b[8]&0x7f)<<7 | int(b[9]&0x7f))
		if b[5]&0x10 != 0 {
			n += 10 // a footer
		}
		b = b[min(n, len(b)):]
	}
	return b
}

func newPacked(data []byte, start time.Duration) (*packed, error) {
	data = id3(data)
	for _, c := range []struct {
		codec string
		parse frames.Parser
	}{{media.CodecAAC, frames.ADTS}, {media.CodecMP3, frames.MPEG}, {media.CodecAC3, frames.AC3}} {
		f, _, ok := c.parse(data)
		if !ok {
			continue
		}
		t := media.Track{ID: 1, Kind: media.KindAudio, Codec: c.codec, Timescale: int64(f.Rate), SampleRate: f.Rate, Channels: f.Channels}
		if c.codec == media.CodecAAC {
			t.CodecPrivate = bytes.Clone(f.Config[:])
		}
		if c.codec == media.CodecAC3 && len(data) > 5 && data[5]>>3 > 10 {
			t.Codec = media.CodecEAC3
		}
		return &packed{data: data, parse: c.parse, track: t, start: media.FromDuration(start, t.Timescale)}, nil
	}
	return nil, fmt.Errorf("%w: a segment of no known kind", ErrUnsupported)
}

func (p *packed) Tracks() []media.Track { return []media.Track{p.track} }

func (p *packed) ReadPacket() (media.Packet, error) {
	for len(p.data) > 0 {
		f, _, ok := p.parse(p.data)
		if !ok || f.Size > len(p.data) {
			// Look for the next frame.
			p.data = p.data[1:]
			continue
		}
		at := p.start + p.samples
		out := media.Packet{Track: 1, PTS: at, DTS: at, Duration: int64(f.Samples), Key: true, Pos: -1, Data: p.data[f.Header:f.Size]}
		p.data = p.data[f.Size:]
		p.samples += int64(f.Samples)
		return out, nil
	}
	return media.Packet{}, io.EOF
}
