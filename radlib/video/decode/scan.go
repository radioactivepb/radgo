package decode

import (
	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/video"
	"git.radon.win/radon/radgo/radlib/video/internal/h264"
)

// scanner finds out from the packets which frames are interlaced, where the
// system's decoder doesn't say it in a way to rely on. Only H.264 has such
// frames among what those decode; for other tracks it is nil, and says no.
type scanner struct{ s *h264.Scanner }

func newScanner(t media.Track) *scanner {
	if t.Codec != media.CodecH264 {
		return nil
	}
	s, err := h264.NewScanner(t.CodecPrivate)
	if err != nil {
		return nil // the decoder may still like it
	}
	return &scanner{s}
}

func (s *scanner) scan(p media.Packet) h264.Scan {
	if s == nil {
		return h264.Scan{}
	}
	return s.s.Scan(p.Data)
}

func (s *scanner) reset() {
	if s != nil {
		s.s.Reset()
	}
}

func setScan(f *video.Frame, s h264.Scan) {
	f.Interlaced, f.TopFirst = s.Interlaced, s.Interlaced && s.TopFirst
}
