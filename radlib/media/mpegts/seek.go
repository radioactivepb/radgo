package mpegts

import (
	"errors"
	"io"
	"math"
	"slices"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/internal/seekat"
)

// reset drops everything that is half read, and continues at off.
func (rd *Reader) reset(off int64) error {
	if err := rd.in.jump(off); err != nil {
		return err
	}
	rd.queue, rd.eof, rd.fail, rd.firstTrack = rd.queue[:0], false, nil, 0
	for _, s := range rd.order {
		s.open, s.cc, s.hasLast, s.seenPES = false, -1, false, false
		s.sound.Reset()
		if s.video != nil {
			s.video.Reset()
		}
		s.pes = s.pes[:0]
	}
	return nil
}

// timeAfter returns the time of the first PES packet of s that begins at or
// after off and before end, and where it begins.
func (rd *Reader) timeAfter(s *stream, off, end int64) (ts, at int64, ok bool, err error) {
	if err := rd.in.jump(off); err != nil {
		return 0, 0, false, err
	}
	for rd.in.pos() < end {
		b, pos, err := rd.packet()
		if err == io.EOF {
			break
		}
		if err != nil {
			return 0, 0, false, err
		}
		if int(b[1]&0x1f)<<8|int(b[2]) != s.pid || b[1]&0x40 == 0 {
			continue
		}
		payload, _, _ := split(b)
		if _, _, dts, timed, ok := parsePES(payload); ok && timed {
			return dts, pos, true, nil
		}
	}
	return 0, 0, false, nil
}

// measure finds how long the stream is from its last timestamps.
func (rd *Reader) measure() error {
	const tail = 2 << 20
	saved := rd.save()
	defer rd.restore(saved)
	off := max(rd.begin, rd.size-tail)
	off -= (off - rd.begin) % int64(rd.pktSize)
	if err := rd.in.jump(off); err != nil {
		return err
	}
	var last int64
	for {
		b, _, err := rd.packet()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		s := rd.streams[int(b[1]&0x1f)<<8|int(b[2])]
		if s == nil || b[1]&0x40 == 0 {
			continue
		}
		payload, _, _ := split(b)
		if _, pts, _, timed, ok := parsePES(payload); ok && timed {
			last = max(last, diff(pts, rd.start)+s.duration)
		}
	}
	rd.duration = media.ToDuration(last, clock)
	return nil
}

// state is what measure and a failed search must not lose.
type state struct {
	off     int64
	queue   []media.Packet
	streams []stream
	eof     bool
}

func (rd *Reader) save() state {
	st := state{off: rd.in.pos(), queue: append([]media.Packet(nil), rd.queue...), eof: rd.eof}
	for _, s := range rd.order {
		c := *s
		c.pes = append([]byte(nil), s.pes...)
		c.sound = s.sound.Clone()
		if s.video != nil {
			c.video = s.video.Clone()
		}
		st.streams = append(st.streams, c)
	}
	return st
}

func (rd *Reader) restore(st state) {
	if rd.in.jump(st.off) != nil {
		rd.eof = true
		return
	}
	rd.queue, rd.eof = st.queue, st.eof
	for i, s := range rd.order {
		*s = st.streams[i]
	}
}

// Seek moves to the last packet at or before t on the given track that
// decoding can begin with (0: the first video track, else the first track).
// The next ReadPacket returns it; packets of other tracks that end after it
// follow. It needs an io.ReadSeeker.
func (rd *Reader) Seek(track int, t time.Duration) error {
	if rd.in.rs == nil {
		return errors.New("mpegts: Seek needs an io.ReadSeeker")
	}
	var s *stream
	if track == 0 {
		s = rd.order[0]
		for _, x := range rd.order {
			if rd.tracks[x.idx].Kind == media.KindVideo {
				s = x
				break
			}
		}
	} else if s = rd.streams[track&0xffff]; s == nil || track != s.pid && !slices.Contains(s.also, track) {
		return errors.New("mpegts: no such track")
	}
	target := media.FromDuration(seekat.Before(t, 0), clock) // from start
	// Search for the place where the times pass the target.
	lo, hi := rd.begin, rd.size
	align := func(off int64) int64 { return off - (off-rd.begin)%int64(rd.pktSize) }
	for hi-lo > 256<<10 {
		mid := align(lo + (hi-lo)/2)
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
	id := rd.tracks[s.idx].ID
	if track != 0 {
		id = track // one of a stream's tracks
	}
	for back := int64(1 << 20); ; back *= 4 {
		from := max(rd.begin, align(lo-back))
		if err := rd.reset(from); err != nil {
			return err
		}
		// Unwrap times as those near the target.
		rd.ref = rd.start + max(target, 0)
		pos, pts, found := int64(0), int64(0), false
		past := false
		for !past {
			for _, p := range rd.queue {
				if p.Track != id {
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
			if rd.eof {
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
			rd.firstTrack, rd.from = id, pts
			return nil
		}
		if from == rd.begin {
			// Before the first place to begin: the first one.
			if err := rd.reset(rd.begin); err != nil {
				return err
			}
			rd.ref = rd.start
			rd.firstTrack, rd.from = id, math.MinInt64
			return nil
		}
	}
}
