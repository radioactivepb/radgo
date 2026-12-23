package mp3

import (
	"bytes"
	"fmt"
	"io"
)

const (
	// firstRun is how many frames in a row make the start of a stream, and
	// longRun how many it takes behind other data. A frame header has only
	// about 17 bits that can tell it from noise.
	firstRun = 3
	longRun  = 6
	// resumeRun is how many frames in a row are needed to go on after
	// damage in a stream that is known.
	resumeRun = 3
	// maxPad is the most frames that hold nothing but padding at the end:
	// 12 bits of samples, less the delay, with the smallest frames.
	maxPad = (1<<12-decoderDelay)/granule + 2
	// maxGap is the most silence that stands for lost frames, in samples.
	maxGap = 1 << 20
	// maxLost is how many bytes without a frame end the stream.
	maxLost = 1 << 28
)

// place is a point between two frames with all that is needed to go on
// from there. What follows depends only on it and on the file.
type place struct {
	off  int64 // where the next frame should be
	unit int64 // frames so far, lost ones included
	pos  int64 // samples per channel given out so far

	skip int   // samples per channel to leave out from here on
	left int64 // frames up to the end of this file as its Info frame says, -1 if unknown
	pad  int   // samples to leave out at the end; less than 0 if as many are missing
	sure bool  // the frames do end there
	over bool  // the end that was known has been passed

	gap  int // lost frames still to come
	size int // length of the last frame in bytes, 0 at the start
}

// step is what walker.next found.
type step struct {
	h      header
	data   []byte // the frame, nil for a lost one
	lo, hi int    // which samples per channel to give out
	lost   bool   // something is missing before this
	flush  bool   // no frame, but the samples that are still in the decoder
	last   bool   // the end of the stream, not a frame
}

// walker goes from frame to frame. It looks at nothing but headers, so
// that it finds the same places whether the frames are decoded or not.
type walker struct {
	in   input
	rs   io.ReadSeeker // in.src if it can seek
	end  int64         // its size
	h    header        // of the first frame; all others match it
	free int           // the frame size of a free format stream, without padding
	info info          // from the last Info frame
	place
}

// next moves over one frame. Input errors other than io.EOF are returned.
// step.data is valid until the next call.
func (w *walker) next() (step, error) {
	if w.gap > 0 {
		w.gap--
		return w.emit(step{h: w.h}), nil
	}
	if w.left == 0 {
		w.left, w.over = -1, w.sure
		if w.sure && w.pad < 0 {
			// The end is still inside the decoder.
			s := step{h: w.h, hi: min(-w.pad, w.h.samples), flush: true}
			w.pos += int64(s.hi)
			w.unit++
			return s, nil
		}
	}
	lost := false
	for {
		w.off = w.in.offset()
		b := w.in.ahead(0, 32)
		if len(b) == 0 {
			if w.in.err != io.EOF {
				return step{}, w.in.err
			}
			return step{last: true, lost: lost}, nil
		}
		h, ok := parseHeader(b)
		if ok && h.matches(&w.h) && h.frameSize(w.free) > 0 {
			size := h.frameSize(w.free)
			data := w.in.ahead(0, size)
			if len(data) < size {
				if w.in.err != io.EOF {
					return step{}, w.in.err
				}
				return step{last: true, lost: true}, nil // cut off
			}
			if isInfoFrame(&h, data, w.size == 0) {
				w.in.at += size
				w.begin(&h, data)
				continue
			}
			if w.left > 0 && w.left <= maxPad && !w.sure {
				if w.sure = w.endsAfter(int(w.left)); !w.sure {
					w.left = -1 // the count is wrong, or the end is missing
				}
				data = w.in.ahead(0, size) // the buffer may have moved
			}
			w.in.at += size
			w.off += int64(size)
			w.size = size
			return w.emit(step{h: h, data: data, lost: lost}), nil
		}
		if w.skipTag(b) {
			continue
		}
		if ok && !h.matches(&w.h) && w.changes(&h) {
			return step{}, errChange
		}

		// Something else: look for the next frame.
		quiet := w.over || bytes.HasPrefix(b, []byte("LYRICSBEGIN"))
		found, zeros, err := w.search()
		if err != nil {
			return step{}, err
		}
		if !found {
			return step{last: true, lost: lost || !quiet && !zeros}, nil
		}
		if quiet {
			continue
		}
		lost = true
		// How much time has been lost can only be guessed from the bytes.
		if w.size > 0 {
			n := (w.in.offset() - w.off + int64(w.size/2)) / int64(w.size)
			if n > 0 && n <= int64(maxGap/w.h.samples) {
				w.off = w.in.offset()
				w.gap = int(n) - 1
				return w.emit(step{h: w.h, lost: true}), nil
			}
		}
	}
}

// skipTag moves over the tag that b, the next 32 bytes, begin with, if
// there is one. A tag that is longer than the file is not one.
func (w *walker) skipTag(b []byte) bool {
	n := tagSize(b)
	if n == 0 || w.rs != nil && w.in.offset()+n > w.end {
		return false
	}
	w.in.skip(n, w.rs, w.end)
	return true
}

// search moves to the next frame of the stream. It reports whether there
// is one, and whether everything before it, or before the end, is zero.
func (w *walker) search() (found, zeros bool, err error) {
	zeros = true
	for start := w.in.offset(); w.in.offset()-start < maxLost; {
		rest := w.in.buf[w.in.at:]
		i := bytes.IndexByte(rest, 0xff)
		if i < 0 {
			i = len(rest)
		}
		zeros = zeros && len(bytes.TrimLeft(rest[:i], "\x00")) == 0
		w.in.at += i
		if i == len(rest) {
			if w.in.fill() {
				continue
			}
			if w.in.err != io.EOF {
				return false, false, w.in.err
			}
			return false, zeros, nil
		}
		if h, ok := parseHeader(w.in.ahead(0, headerSize)); ok {
			if !h.matches(&w.h) {
				if w.changes(&h) {
					return false, false, errChange
				}
			} else if n, end := w.run(0, w.free, resumeRun); n >= resumeRun || n > 0 && end {
				return true, zeros, nil
			}
		}
		zeros = false
		w.in.at++
	}
	return false, false, nil
}

// changes reports whether a stream of another format begins here, with a
// frame that has the header h. The free format is left out: to look for
// its frame size at every place would take too long.
func (w *walker) changes(h *header) bool {
	n, end := w.run(0, 0, longRun)
	return n >= longRun || n >= firstRun && end
}

// begin is called for an Info frame.
func (w *walker) begin(h *header, data []byte) {
	w.info, _ = parseInfo(h, data)
	i := &w.info
	w.skip, w.left, w.pad, w.sure, w.over = 0, -1, 0, false, false
	if i.gapless {
		w.skip = i.delay + decoderDelay
		if i.frames > 0 {
			w.left = i.frames
			w.pad = i.pad - decoderDelay
		}
	}
}

// emit counts a frame and says which part of it to give out.
func (w *walker) emit(s step) step {
	n := w.h.samples
	s.lo, s.hi = min(w.skip, n), n
	w.skip -= s.lo
	if w.left > 0 {
		if w.sure && w.pad > 0 {
			s.hi = int(min(max(w.left*int64(n)-int64(w.pad), int64(s.lo)), int64(n)))
		}
		w.left--
	}
	w.pos += int64(s.hi - s.lo)
	w.unit++
	return s
}

// endsAfter reports whether n frames follow and then no more, or the
// start of another file.
func (w *walker) endsAfter(n int) bool {
	rel := 0
	for ; ; n-- {
		h, ok := parseHeader(w.in.ahead(rel, headerSize))
		size := 0
		if ok && h.matches(&w.h) {
			size = h.frameSize(w.free)
		}
		if n == 0 && size == 0 {
			return true
		}
		b := w.in.ahead(rel, size)
		if n == 0 {
			return len(b) < size || isInfoFrame(&h, b, false)
		}
		if size == 0 || len(b) < size {
			return false
		}
		rel += size
	}
}

// run counts the frames of one stream that follow each other from rel
// bytes ahead on, up to want. end tells that the last of them is followed
// by the end of the input, a tag, zeros, or a frame that is cut off.
func (w *walker) run(rel, free, want int) (n int, end bool) {
	var first header
	for ; n < want; n++ {
		b := w.in.ahead(rel, 32)
		h, ok := parseHeader(b)
		if !ok || n > 0 && !h.matches(&first) {
			return n, len(b) < headerSize || tagSize(b) > 0 || string(b[:headerSize]) == "\x00\x00\x00\x00"
		}
		if n == 0 {
			first = h
		}
		size := h.frameSize(free)
		if size == 0 {
			return n, false
		}
		if b = w.in.ahead(rel, size); len(b) < size {
			return n, true
		}
		if h.free {
			// Nothing but the distance vouches for these, and other data
			// can repeat itself as well.
			var side [2][2]channelInfo
			if _, ok := sideInfo(&h, b, &side); !ok {
				return n, false
			}
		}
		rel += size
	}
	return n, false
}

// freeSize finds how long the frames of a free format stream are, without
// padding: from the frame rel bytes ahead, which has the header h, to the
// next. It returns 0 for other streams, and when there is no next frame.
func (w *walker) freeSize(rel int, h *header) int {
	if !h.free {
		return 0
	}
	b := w.in.ahead(rel, maxFree+headerSize)
	tries := 32 // chance is a match in about every 2 MB
	for i := h.mainOffset + 8; i+headerSize <= len(b) && tries > 0; i++ {
		if b[i] != 0xff {
			continue
		}
		next, ok := parseHeader(b[i:])
		if !ok || !next.matches(h) {
			continue
		}
		tries--
		size := i - h.size // h.size is the padding
		if n, end := w.run(rel, size, firstRun); n >= firstRun || n > 1 && end {
			return size
		}
		b = w.in.ahead(rel, maxFree+headerSize)
	}
	return 0
}

// foreign are the first bytes of files that can have frames of MP3 in
// them but are something else.
var foreign = []string{"\x1aE\xdf\xa3", "OggS", "fLaC", "PK\x03\x04", "Rar!", "7z\xbc\xaf", "FLV\x01"}

// start finds the first frame and sets h and free from it. Nothing has
// been read yet.
func (w *walker) start(maxJunk int) error {
	var b []byte
	for {
		b = w.in.ahead(0, 32)
		if !w.skipTag(b) {
			break
		}
	}
	for _, s := range foreign {
		if bytes.HasPrefix(b, []byte(s)) {
			return ErrFormat
		}
	}
	if len(b) >= 12 && (string(b[4:8]) == "ftyp" || string(b[:4]) == "RIFF" && string(b[8:12]) != "WAVE") {
		return ErrFormat
	}
	for i := 0; ; i++ {
		if h, ok := parseHeader(w.in.ahead(0, headerSize)); ok {
			free := w.freeSize(0, &h)
			want, least := longRun, 2
			if i == 0 {
				want, least = firstRun, 1
			}
			if n, end := w.run(0, free, want); n >= want || end && n >= least {
				if h.layer != 3 {
					return errLayer
				}
				w.h, w.free = h, free
				w.place = place{off: w.in.offset(), left: -1}
				return nil
			}
		}
		if w.in.at++; w.in.at > len(w.in.buf) || i >= maxJunk {
			break
		}
	}
	if w.in.err != nil && w.in.err != io.EOF {
		return w.in.err
	}
	return ErrFormat
}

// moveTo goes to a place found before.
func (w *walker) moveTo(p place) error {
	if _, err := w.rs.Seek(p.off, io.SeekStart); err != nil {
		return fmt.Errorf("mp3: %w", err)
	}
	w.in.reset(p.off)
	w.place = p
	return nil
}
