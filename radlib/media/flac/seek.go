package flac

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"

	"git.radon.win/radon/radgo/radlib/internal/errs"
)

// maxSeekWork bounds one SeekFrame: bytes looked at plus samples decoded.
// A normal seek needs well under a million.
const maxSeekWork = 1 << 28

// seekWindow is how many bytes without a frame make a search look
// elsewhere.
const seekWindow = 1 << 20

// SeekFrame moves to a position in samples per channel, counted from 0.
// A position past the end is the end. It returns an error that matches
// audio.ErrNotSeekable, and changes nothing, when the input cannot seek.
// A stream whose frames are not numbered in a way it understands gives
// an error that matches ErrUnsupported, except for position 0. A negative
// position is an error and changes nothing.
//
// It searches the file for the frame, with the help of the SEEKTABLE
// when there is one and it is right.
func (d *Reader) SeekFrame(frame int64) error {
	if d.track == nil && d.rs == nil {
		return errNotSeekable
	}
	if frame < 0 {
		return errors.New("flac: negative frame")
	}
	frame = min(frame, math.MaxInt64-d.trim) + d.trim
	if d.track == nil && frame == 0 {
		return d.land(d.first, 0)
	}
	if err := d.learn(); err != nil {
		return err
	}
	if !d.begun { // there is no good frame at all
		d.moved(frame)
		d.err = io.EOF
		return nil
	}
	if d.track != nil {
		if ok, err := d.track.seek(d, frame); !ok {
			return errNotSeekable
		} else {
			d.moved(frame)
			d.err = err
		}
		if d.err == io.EOF {
			return nil
		}
		return d.err
	}
	off, err := d.search(frame)
	if err != nil {
		d.moved(frame)
		d.err = err
		return err
	}
	return d.land(off, frame)
}

// learn decodes up to the first good frame if nothing was read yet. That
// frame is the next to be read, so this changes nothing.
func (d *Reader) learn() error {
	for range 1000 {
		if d.begun {
			return nil
		}
		if err := d.next(); err != nil && !errors.Is(err, errDamaged) {
			if err == io.EOF {
				return nil
			}
			return err
		}
	}
	return fmt.Errorf("%w: too much damage", ErrFormat)
}

// moved sets the state for a new position pos inside the next frame.
func (d *Reader) moved(pos int64) {
	d.off, d.n, d.silence = 0, 0, 0
	if d.track != nil {
		d.track.gaps.Reset()
	}
	d.pos, d.base, d.sought, d.lost, d.err = pos, d.origin, true, false, nil
	if d.sum != nil {
		d.sum.Reset()
		d.whole = pos == 0
	}
}

// land makes the frame at offset off the next one, with position pos in
// it.
func (d *Reader) land(off, pos int64) error {
	d.moved(pos)
	if d.err = d.goTo(off); d.err != nil {
		return d.err
	}
	return nil
}

func (d *Reader) goTo(off int64) error {
	d.at = 0
	d.in.reset(off)
	if _, err := d.rs.Seek(off, io.SeekStart); err != nil {
		return fmt.Errorf("flac: %w", err)
	}
	return nil
}

// spot is where a good frame lies.
type spot struct {
	off, end int64 // offsets
	pos, n   int64 // position and samples per channel
	h        header
}

var errNoNumbers = errs.Kind("flac: the frames have no usable numbers to seek by", ErrUnsupported)

// search returns the offset of the frame with position pos. When that
// frame is missing it is the offset behind the last one before it.
func (d *Reader) search(pos int64) (int64, error) {
	work := int64(0)
	first, ok, err := d.probe(d.first, d.end, &work)
	if err != nil || !ok {
		return d.end, err
	}
	if !d.varied && d.fixed == 0 {
		s, ok, err := d.probe(first.end, d.end, &work)
		if err != nil {
			return 0, err
		}
		if ok && s.off == first.end {
			d.settle(d.number0, d.block, &s.h)
		}
		if !ok && d.end-first.end <= seekWindow {
			d.settleOne()
		}
		if d.fixed == 0 {
			return 0, errNoNumbers
		}
		first.pos = d.number(&first.h) - d.origin
	}
	if !d.checked {
		d.checked = true
		d.checkEnd(first)
	}
	s, err := d.find(pos, first, &work)
	if pos < s.pos+s.n {
		return s.off, err
	}
	return s.end, err
}

// find returns the frame with position pos, or the last one before it.
// first is the first frame of the stream.
func (d *Reader) find(pos int64, first spot, work *int64) (spot, error) {
	lo, hi := first, d.end
	below, above := int64(-1), int64(-1)
	for _, p := range d.table {
		if p.offset >= d.end-d.first {
			continue
		}
		if p.sample <= pos {
			below = max(below, p.offset)
		} else if above < 0 || p.offset < above {
			above = p.offset
		}
	}
	if below > 0 {
		s, ok, err := d.probe(d.first+below, d.first+below+1, work)
		if ok && err == nil && s.pos <= pos {
			lo = s
		}
	}
	hint := above >= 0 && d.first+above > lo.end
	if hint {
		hi = d.first + above // not checked yet
	}
	var failed error
	for {
		for pos >= lo.pos+lo.n && lo.end < hi {
			// Halve what is left, or go frame by frame near the end.
			mid := lo.end
			if hi-mid > 2*(lo.end-lo.off) {
				mid += (hi - mid) / 2
			}
			s, ok, err := d.probeFar(mid, hi, work)
			switch {
			case err != nil:
				failed, hi = err, mid // the frame may still be before mid
			case ok && s.pos <= pos:
				lo = s
			case ok && s.off > mid+seekWindow:
				hi = s.off // not all before it was looked at
			default:
				hi = mid
			}
		}
		if pos < lo.pos+lo.n {
			return lo, nil
		}
		if !hint {
			return lo, failed
		}
		// The table may have been wrong: once more without it.
		hint, lo, hi = false, first, d.end
	}
}

// probeFar is probe for a search. When there is no frame in the seekWindow
// after from, it looks at places further on, since good frames can
// follow a damaged part of any size.
func (d *Reader) probeFar(from, to int64, work *int64) (s spot, ok bool, err error) {
	for step := int64(seekWindow); ; step *= 4 {
		s, ok, err = d.probe(from, to, work)
		if ok || err != nil || from+seekWindow >= to {
			return s, ok, err
		}
		from = min(from+step, to-seekWindow)
	}
}

// checkEnd finds out whether another FLAC file was put behind this one,
// and moves d.end there. The numbers in its frames begin again, so a
// search would take them for frames of the first file. It looks at about
// 40 frames, close to each other at both ends of the file: where a later
// one has a lower number than the one before, a file may begin in
// between. A second file is missed when it is compressed much better than
// the first. When the input cannot be read somewhere it finds out less;
// the search itself reports that if it gets there.
func (d *Reader) checkEnd(first spot) {
	work := int64(0)
	lo := first
	size := d.end - first.end
	step := first.end - first.off
	for x := step; x < size; {
		hi, ok, err := d.probe(first.end+x, d.end, &work)
		if ok && err == nil {
			if hi.pos < lo.pos {
				if end := d.boundary(lo, hi, &work); d.fileAt(end) {
					d.end, d.stop = end, end
				}
				return
			}
			lo = hi
		}
		if x < size/2 {
			x = min(x+x/2+1, size/2)
		} else {
			x += max((size-x)/2, step/4, 1)
		}
	}
}

// fileAt reports whether a FLAC file begins at off or, with a tag in
// between, soon after.
func (d *Reader) fileAt(off int64) bool {
	if d.goTo(off) != nil {
		return false
	}
	for len(d.in.buf) < 1<<20 && d.in.fill() {
	}
	return bytes.Contains(d.in.buf, []byte("fLaC\x00\x00\x00\x22"))
}

// boundary returns where the file that lo is in ends. hi is a frame of
// the next one with a lower number.
func (d *Reader) boundary(lo, hi spot, work *int64) int64 {
	for to := hi.off; lo.end < to; {
		mid := lo.end
		if to-mid > 2*(lo.end-lo.off) {
			mid += (to - mid) / 2
		}
		s, ok, err := d.probeFar(mid, to, work)
		if err != nil {
			return lo.end
		}
		if ok && s.pos >= lo.pos {
			lo = s
		} else if ok && s.off > mid && s.off < to {
			to = s.off
		} else {
			to = mid
		}
	}
	return lo.end
}

// probe finds the first good frame that begins at from or later but
// before to. It does not look further than seekWindow, except for the
// first frame of the stream.
func (d *Reader) probe(from, to int64, work *int64) (s spot, ok bool, err error) {
	left := maxSeekWork - *work
	if from != d.first {
		to = min(to, from+seekWindow)
	}
	if err := d.goTo(from); err != nil {
		return s, false, err
	}
	d.lost = true // the search may begin inside a frame
	for {
		skipped := false
		h, ok := d.sync(&skipped, min(to, from+left))
		off := d.in.base + int64(d.at)
		left -= off - from
		*work = maxSeekWork - left
		switch {
		case !ok && d.in.err != nil && d.in.err != io.EOF:
			return s, false, d.in.err
		case left <= 0:
			return s, false, fmt.Errorf("%w: too much damage to find a position", ErrFormat)
		case !ok:
			return s, false, nil
		}
		end, same := d.decode(&h)
		left -= int64(end-d.at) + int64(h.block*h.channels)
		*work = maxSeekWork - left
		if d.in.bad == nil && same {
			return spot{off, d.in.base + int64(end), d.number(&h) - d.origin, int64(h.block), h}, true, nil
		}
		if d.in.err != nil && d.in.err != io.EOF {
			return s, false, d.in.err
		}
		from = off
		d.at++
	}
}
