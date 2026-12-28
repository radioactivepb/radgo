package frames

import "bytes"

// Clock is the rate of the timestamps of MPEG streams.
const Clock = 90000

// Sounds cuts a stream of sound that arrives in pieces, as PES packets carry
// it, into its frames. The zero value with Parse and Sync set is ready.
type Sounds struct {
	Parse Parser
	Sync  byte // the first byte of a frame

	// The start of a frame that the next piece ends, and the time of the
	// frame after the last: since samples after since. Counting samples
	// keeps the rounding of frame lengths from adding up.
	rest    []byte
	restPos int64
	since   int64
	samples int64
}

// Cut is one frame.
type Cut struct {
	Frame         Frame
	Data          []byte // the whole frame, its header included; a copy
	PTS, Duration int64  // in Clock units
	Pos           int64  // where the piece that the frame begins in lies
	// Join marks a dependent E-AC-3 frame, which belongs to the frame
	// before it of the same piece.
	Join bool
}

// Reset forgets the frame that is half there.
func (s *Sounds) Reset() { s.rest = nil }

// Clone returns a copy that does not share what is half there.
func (s Sounds) Clone() Sounds {
	s.rest = bytes.Clone(s.rest)
	return s
}

// Push takes the next piece, which lies at pos. When timed, pts is the time
// of the first frame that begins in it.
func (s *Sounds) Push(data []byte, pos, pts int64, timed bool, emit func(Cut)) {
	old := len(s.rest)
	buf, restPos := data, pos
	if old > 0 {
		buf, restPos = append(s.rest, data...), s.restPos
	}
	held, stamped := false, false
	at := 0
	for at < len(buf) {
		f, more, ok := s.Parse(buf[at:])
		if !ok {
			if more {
				break
			}
			i := bytes.IndexByte(buf[at+1:], s.Sync)
			if i < 0 {
				at = len(buf)
				break
			}
			at += 1 + i
			continue
		}
		if f.Size > len(buf)-at {
			break
		}
		c := Cut{Frame: f, Data: bytes.Clone(buf[at : at+f.Size]), Pos: pos}
		if f.Dependent && held {
			c.Join = true
			emit(c)
			at += f.Size
			continue
		}
		if at < old {
			c.Pos = restPos
		} else if !stamped && timed {
			s.since, s.samples, stamped = pts, 0, true
		}
		rate := int64(max(f.Rate, 1))
		clock := func(samples int64) int64 { return s.since + (samples*Clock+rate/2)/rate }
		c.PTS = clock(s.samples)
		s.samples += int64(f.Samples)
		c.Duration = clock(s.samples) - c.PTS
		held = true
		emit(c)
		at += f.Size
	}
	if at < old {
		s.restPos = restPos
	} else {
		s.restPos = pos
	}
	s.rest = append(s.rest[:0:0], buf[min(at, len(buf)):]...)
	if len(s.rest) > 1<<16 {
		s.rest = nil
	}
}
