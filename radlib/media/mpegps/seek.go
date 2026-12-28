package mpegps

import (
	"errors"
	"io"
	"math"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/internal/seekat"
)

// jump continues at off, where a packet begins.
func (rd *Reader) jump(off int64) error {
	if _, err := rd.rs.Seek(off, io.SeekStart); err != nil {
		return err
	}
	rd.br.Reset(rd.r)
	rd.off = off
	return nil
}

// find continues at the first pack header at or after off.
func (rd *Reader) find(off int64) error {
	if err := rd.jump(off); err != nil {
		return err
	}
	if err := rd.findPack(); err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return err
	}
	return nil
}

// reset drops everything that is half read, and continues at off.
func (rd *Reader) reset(off int64) error {
	if err := rd.jump(off); err != nil {
		return err
	}
	rd.queue, rd.eof, rd.fail, rd.firstTrack = rd.queue[:0], false, nil, 0
	for _, s := range rd.streams {
		s.seen, s.hasLast = false, false
		s.sound.Reset()
		s.spu, s.rest, s.synced = s.spu[:0], nil, false
		if s.video != nil {
			s.video.Reset()
		}
	}
	return nil
}

// timeAfter returns the time of the first timed packet of s that begins at
// or after off and before end, and where it begins.
func (rd *Reader) timeAfter(s *stream, off, end int64) (ts, at int64, ok bool, err error) {
	if err := rd.find(off); err != nil {
		return 0, 0, false, err
	}
	for rd.off < end {
		b, pos, err := rd.next()
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			break
		}
		if err != nil {
			return 0, 0, false, err
		}
		if b == nil || !belongs(b, s.id) {
			continue
		}
		if p, ok := parse(b); ok && p.timed {
			return p.dts, pos, true, nil
		}
	}
	return 0, 0, false, nil
}

// belongs reports whether the PES packet is of the stream with that ID.
func belongs(b []byte, id int) bool {
	if id <= 0xff {
		return int(b[3]) == id
	}
	p, ok := parse(b)
	return ok && int(b[3]) == id>>8 && len(p.data) > 0 && int(p.data[0]) == id&0xff
}

// measure finds how long the stream is from its last timestamps. It leaves
// the reader where it was: at the end of what probe has read.
func (rd *Reader) measure() error {
	const tail = 2 << 20
	resume := rd.off
	if err := rd.find(max(rd.begin, rd.size-tail)); err != nil {
		return err
	}
	var last int64
	for {
		b, _, err := rd.next()
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			break
		}
		if err != nil {
			return err
		}
		if b == nil {
			continue
		}
		var s *stream
		p, ok := parse(b)
		switch {
		case !ok || !p.timed || len(p.data) == 0:
			continue
		case b[3] == codePrivate:
			s = rd.streams[codePrivate<<8|int(p.data[0])]
		default:
			s = rd.streams[int(b[3])]
		}
		if s != nil && s.kind != kindSubpicture {
			last = max(last, diff(p.pts, rd.start)+s.duration)
		}
	}
	rd.duration = media.ToDuration(last, clock)
	return rd.jump(resume)
}

// Seek moves to the last packet at or before t on the given track that
// decoding can begin with (0: the first video track, else the first track).
// The next ReadPacket returns it; packets of other tracks that are in the
// file from there on follow. It needs an io.ReadSeeker.
func (rd *Reader) Seek(track int, t time.Duration) error {
	if rd.rs == nil {
		return errors.New("mpegps: Seek needs an io.ReadSeeker")
	}
	s := rd.streams[track]
	if track == 0 {
		s = rd.streams[rd.tracks[0].ID] // video is first
	}
	if s == nil {
		return errors.New("mpegps: no such track")
	}
	target := media.FromDuration(seekat.Before(t, 0), clock) // from start
	// Search for the place where the times pass the target.
	lo, hi := rd.begin, rd.size
	for hi-lo > 256<<10 {
		mid := lo + (hi-lo)/2
		ts, at, ok, err := rd.timeAfter(s, mid, hi)
		if err != nil {
			return err
		}
		if !ok || diff(ts, rd.start) > target {
			hi = mid
		} else {
			lo = at
		}
	}
	// Read on from before it to the last place to begin at; while there is
	// none, begin further back.
	for back := int64(1 << 20); ; back *= 4 {
		from := max(rd.begin, lo-back)
		if err := rd.reset(from); err != nil {
			return err
		}
		if from > rd.begin {
			if err := rd.find(from); err != nil {
				return err
			}
		}
		// Unwrap times as those near the target.
		rd.ref = rd.start + max(target, 0)
		pos, pts, found := int64(0), int64(0), false
		past := false
		for !past {
			for _, p := range rd.queue {
				if p.Track != s.id {
					continue
				}
				if p.DTS-rd.start > target {
					past = true
					break
				}
				if p.Key && p.PTS-rd.start <= target {
					pos, pts, found = p.Pos, p.PTS-rd.start, true
				}
			}
			rd.queue = rd.queue[:0]
			if rd.eof || rd.fail != nil && errors.Is(rd.fail, ErrEncrypted) {
				break
			}
			if err := rd.step(); err != nil {
				return err
			}
		}
		if found {
			if err := rd.reset(pos); err != nil {
				return err
			}
			rd.ref = rd.start + pts
			rd.firstTrack, rd.from = s.id, pts
			return nil
		}
		if from == rd.begin {
			// Before the first place to begin: the first one.
			if err := rd.reset(rd.begin); err != nil {
				return err
			}
			rd.ref = rd.start
			rd.firstTrack, rd.from = s.id, math.MinInt64
			return nil
		}
	}
}
