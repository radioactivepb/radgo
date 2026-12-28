package mp3

import (
	"errors"
	"fmt"
	"io"
)

const (
	// maxIndex is the most places that an index holds.
	maxIndex = 1 << 14
	// maxBack is how many frames before another one can hold main data for
	// it: each has at least one byte, and MPEG-2 has at most 255. MPEG-1
	// has up to 511, but at least 58 bytes in a frame, or 2 in the free
	// format.
	maxBack = 256
	// usualBack is enough for all but the lowest bit rates.
	usualBack = 16
	// farOff is how many bytes make a new place in the index, however few
	// frames are in them: what a long search has found is not lost.
	farOff = 1 << 20
	// preroll is how many frames are decoded before the one with the
	// position. The state of the decoder depends on two granules.
	preroll = 3
)

// index holds places in the stream, the first and then one about every
// so many frames. When it is full, every second one is dropped.
type index struct {
	places []place
	every  int64
}

// add notes p if it is far enough behind the last place, in frames or in
// bytes.
func (x *index) add(p place) {
	if x.every == 0 {
		x.every = 32
	}
	if n := len(x.places); n > 0 && p.unit < x.places[n-1].unit+x.every && p.off < x.places[n-1].off+farOff {
		return
	}
	if len(x.places) == maxIndex {
		n := 0
		for i := 0; i < maxIndex; i += 2 {
			x.places[n] = x.places[i]
			n++
		}
		x.places = x.places[:n]
		x.every *= 2
	}
	x.places = append(x.places, p)
}

// last returns the last place with f(place) <= v, or the first of all. f
// must not fall.
func (x *index) last(f func(*place) int64, v int64) *place {
	lo, hi := 0, len(x.places)
	for hi-lo > 1 {
		if mid := (lo + hi) / 2; f(&x.places[mid]) <= v {
			lo = mid
		} else {
			hi = mid
		}
	}
	return &x.places[lo]
}

func unitOf(p *place) int64 { return p.unit }
func posOf(p *place) int64  { return p.pos }

// count goes through the rest of the file and returns its length in
// samples per channel, or -1 if it cannot be read. The Reader stays where
// it is.
func (d *Reader) count() int64 {
	if d.ended {
		return d.end
	}
	w := d.w // the same input, with a buffer of its own
	w.in = input{src: d.w.in.src}
	length := int64(-1)
	if w.moveTo(d.index.places[len(d.index.places)-1]) == nil {
		for {
			d.index.add(w.place)
			s, err := w.next()
			if s.last || err == errChange {
				length = w.pos
			}
			if s.last {
				d.end, d.ended = w.pos, true
			}
			if s.last || err != nil {
				break
			}
		}
	}
	back := d.w.in.base + int64(len(d.w.in.buf))
	if _, err := d.w.rs.Seek(back, io.SeekStart); err != nil && d.w.in.err == nil {
		d.w.in.err = fmt.Errorf("mp3: %w", err)
	}
	return length
}

// SeekFrame moves to a position in samples per channel, counted from 0. A
// position past the end is the end. It returns an error that matches
// audio.ErrNotSeekable, and changes nothing, when the input cannot seek. A
// negative position is an error and changes nothing either.
//
// The next samples are bit for bit those that reading up to there would
// give. MP3 has no table that is exact enough for that, so the headers of
// all frames up to the position are read once; it takes about as long as
// reading that part of the file. Later calls use an index. In a track of a
// container the times of its packets tell the position.
func (d *Reader) SeekFrame(frame int64) error {
	if d.track == nil && d.w.rs == nil {
		return errNotSeekable
	}
	if frame < 0 {
		return errors.New("mp3: negative frame")
	}
	var err error
	if d.track != nil {
		if err = d.seekTrack(frame); err == errNotSeekable {
			return err
		}
	} else {
		err = d.seek(frame)
	}
	if err != nil {
		d.reset()
		d.err = err
	}
	if err == io.EOF {
		return nil
	}
	return err
}

// reset drops the current frame.
func (d *Reader) reset() {
	d.held, d.off, d.n, d.lost, d.pending, d.err = false, 0, 0, false, nil, nil
}

// seek is SeekFrame for a file. It returns io.EOF for a position past the
// end.
func (d *Reader) seek(frame int64) error {
	if d.ended && frame >= d.end {
		return io.EOF
	}
	// Find the frame, or as much before it as is known.
	near := *d.index.last(posOf, frame)
	if err := d.w.moveTo(near); err != nil {
		return err
	}
	for {
		near = d.w.place
		d.index.add(near)
		s, err := d.w.next()
		if err != nil {
			return err
		}
		if s.last {
			d.end, d.ended = d.w.pos, true
			return io.EOF
		}
		if d.w.pos > frame {
			break
		}
	}
	for _, back := range [2]int64{usualBack, maxBack} {
		from := *d.index.last(unitOf, near.unit-preroll-back)
		if err := d.w.moveTo(from); err != nil {
			return err
		}
		if ok, err := d.approach(frame, from.unit == 0, back == maxBack); ok || err != nil {
			return err
		}
	}
	return nil
}

// approach reads up to the frame that holds a position and makes that
// sample the next. The frames that the sound there depends on are decoded
// too, and the main data of all frames is kept. approach returns false,
// and has to begin earlier, if frames before its start might have more of
// it; not if start says that the stream begins there, or final that it is
// far enough back.
func (d *Reader) approach(frame int64, start, final bool) (bool, error) {
	d.reset()
	d.dec.restart(start)
	// Layers I and II have no main data in earlier frames.
	layer3 := d.w.h.layer == 3
	known := start || final || !layer3
	for began := false; ; {
		pos := d.w.pos
		s, err := d.step()
		if err != nil {
			return false, err
		}
		if s.last {
			return false, io.EOF
		}
		known = known || s.lost
		if !began && pos+(preroll+1)*int64(s.h.samples) <= frame {
			if s.lost {
				d.dec.tear()
			}
			if s.data != nil && layer3 {
				d.dec.push(s.data[s.h.mainOffset:])
			}
			continue
		}
		if !began && !known && d.dec.have < maxReservoir {
			return false, nil
		}
		began = true
		if d.w.pos <= frame {
			d.lost = !d.decode(&s)
			continue
		}
		if pos > frame {
			return false, errors.New("mp3: the file has changed")
		}
		d.pending = d.take(s)
		d.off += int(frame - pos)
		return true, nil
	}
}
