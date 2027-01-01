package mp3

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
)

const (
	// firstRun is how many frames in a row make the start of a stream, and
	// longRun how many it takes behind other data. A frame header has only
	// about 17 bits that can tell it from noise, and sound or pictures
	// without compression often repeat themselves.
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
	// maxLead is how much junk may be behind an ID3 tag at the start, and
	// how many zeros in front of the first frame do not count as junk.
	maxLead = 16 << 20
	// meanOver is how many frames the mean size is about.
	meanOver = 32
)

// place is a point between two frames with all that is needed to go on
// from there. What follows depends only on it and on the file.
type place struct {
	off  int64 // where the next frame should be
	unit int64 // frames so far, lost ones included
	pos  int64 // samples per channel given out so far

	skip int64 // samples per channel to leave out from here on
	left int64 // frames up to the end of this file as its Info frame says, -1 if unknown
	pad  int   // samples to leave out at the end; less than 0 if as many are missing
	sure bool  // the frames do end there
	over bool  // the end that was known has been passed

	gap  int // lost frames still to come
	mean int // the mean length of the last frames, in 1/256 byte
	seen int // how many frames that is, up to meanOver, and 0 at the start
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
	stop int64         // for a track, the pos where the sound ends
	cut  int           // for a track, samples to leave out at the end of the next frame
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
			if isInfoFrame(&h, data, w.seen == 0) {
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
			w.seen = min(w.seen+1, meanOver)
			w.mean += (size<<8 - w.mean) / w.seen
			return w.emit(step{h: h, data: data, lost: lost}), nil
		}
		if w.skipTag(b) {
			continue
		}
		if ok && !h.matches(&w.h) && w.behind(&h) {
			return step{}, errChange
		}

		// Something else: look for the next frame.
		quiet := w.over || bytes.HasPrefix(b, []byte("LYRICSBEGIN"))
		found, zeros, err := w.search()
		if err != nil {
			return step{}, err
		}
		if found == nothing {
			return step{last: true, lost: lost || !quiet && !zeros}, nil
		}
		if quiet || found == aTag {
			continue
		}
		lost = true
		// How much time has been lost can only be guessed from the bytes.
		if w.seen > 0 {
			n := ((w.in.offset()-w.off)<<8 + int64(w.mean/2)) / int64(w.mean)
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

// What walker.search finds.
const (
	nothing = iota
	aFrame
	aTag // and it is skipped
)

// search moves to the next frame of the stream, or behind the end of a tag
// that began here. It also reports whether everything before that, or
// before the end, is zero.
func (w *walker) search() (found int, zeros bool, err error) {
	start := w.in.offset()
	loud := int64(-1) // the first place that is not zero
	// There is no 0xff before sync, and no A before ape.
	sync, ape := start-1, start-1
	for {
		at := w.in.offset()
		if at-start >= maxLost {
			return nothing, false, nil
		}
		rest := w.in.buf[w.in.at:]
		if sync < at {
			sync = at + int64(indexOf(rest, 0xff))
		}
		if ape < at {
			ape = at + int64(indexOf(rest, 'A'))
		}
		i := int(min(sync, ape) - at)
		if loud < 0 {
			if n := len(bytes.TrimLeft(rest[:i], "\x00")); n > 0 {
				loud = at + int64(i-n)
			}
		}
		if i > 0 {
			w.in.at += i
			continue
		}
		if len(rest) == 0 {
			if w.in.fill() {
				continue
			}
			if w.in.err != io.EOF {
				return nothing, false, w.in.err
			}
			return nothing, loud < 0, nil
		}
		c := rest[0] // the buffer may move
		if h, ok := parseHeader(w.in.ahead(0, headerSize)); ok {
			if !h.matches(&w.h) {
				if w.behind(&h) {
					return nothing, false, errChange
				}
			} else if n, end := w.run(0, w.free, resumeRun); n >= resumeRun || n > 1 && end == padded || n > 0 && end == ends {
				return aFrame, loud < 0, nil
			}
		}
		if c == 'A' {
			// Many APE tags have no header, and only the footer tells how
			// long they are.
			if n := apeFooter(w.in.ahead(0, 32)); n > 0 {
				if from := at + 32 - n; from >= start && (loud < 0 || from <= loud) {
					w.in.at += 32
					return aTag, false, nil
				}
			}
		}
		if loud < 0 && c != 0 {
			loud = at
		}
		w.in.at++
	}
}

// indexOf is bytes.IndexByte, but returns len(b) if there is no c.
func indexOf(b []byte, c byte) int {
	if i := bytes.IndexByte(b, c); i >= 0 {
		return i
	}
	return len(b)
}

// behind reports whether a stream begins here, behind other data, with a
// frame that has the header h. The free format is left out: other data
// often looks like it, and to look for the frame size at every place would
// take too long. So is Layer I: nobody uses it, but programs and tables of
// numbers are full of what looks like its short frames.
func (w *walker) behind(h *header) bool {
	if h.layer == 1 {
		return false
	}
	n, end := w.run(0, 0, longRun)
	return n >= longRun || n >= firstRun && end == ends
}

// begin is called for an Info frame.
func (w *walker) begin(h *header, data []byte) {
	w.info, _ = parseInfo(h, data)
	i := &w.info
	w.skip, w.left, w.pad, w.sure, w.over = 0, -1, 0, false, false
	if i.gapless {
		w.skip = int64(i.delay + decoderDelay)
		if i.frames > 0 {
			w.left = i.frames
			w.pad = i.pad - decoderDelay
		}
	}
}

// emit counts a frame and says which part of it to give out.
func (w *walker) emit(s step) step {
	n := w.h.samples
	s.lo, s.hi = int(min(w.skip, int64(n))), n
	w.skip -= int64(s.lo)
	if w.left > 0 {
		if w.sure && w.pad > 0 {
			s.hi = int(min(max(w.left*int64(n)-int64(w.pad), int64(s.lo)), int64(n)))
		}
		w.left--
	}
	if w.stop > 0 {
		s.hi = max(int(min(w.stop-w.pos, int64(s.hi-w.cut-s.lo))), 0) + s.lo
		w.cut = 0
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

// What comes behind the frames that walker.run counts.
const (
	goesOn = iota // more frames, or something else
	padded        // four zeros, which are common in other data as well
	ends          // the end of the input, a tag, or a frame that is cut off
)

// run counts the frames of one stream that follow each other from rel
// bytes ahead on, up to want, and tells what comes behind them. With
// longRun the side information has to make sense too, or in Layers I and
// II the bit allocation.
func (w *walker) run(rel, free, want int) (n, end int) {
	var first header
	for ; n < want; n++ {
		b := w.in.ahead(rel, 32)
		h, ok := parseHeader(b)
		if !ok || n > 0 && !h.matches(&first) {
			switch {
			case len(b) < headerSize || tagSize(b) > 0 && apeFooter(b) == 0:
				return n, ends
			case string(b[:headerSize]) == "\x00\x00\x00\x00":
				return n, padded
			}
			return n, goesOn
		}
		if n == 0 {
			first = h
		}
		size := h.frameSize(free)
		if size == 0 {
			return n, goesOn
		}
		if b = w.in.ahead(rel, size); len(b) < size {
			return n, ends
		}
		if h.free || want == longRun {
			// Other data can repeat itself as well, and in the free format
			// nothing but the distance vouches for the frames.
			if h.layer == 3 {
				var side [2][2]channelInfo
				if _, ok := sideInfo(&h, b, &side); !ok {
					return n, goesOn
				}
			} else if !fits(&h, b) {
				return n, goesOn
			}
		}
		rel += size
	}
	return n, goesOn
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
		if n, end := w.run(rel, size, firstRun); n >= firstRun || n > 1 && end != goesOn {
			return size
		}
		b = w.in.ahead(rel, maxFree+headerSize)
	}
	return 0
}

// foreign are the first bytes of files that can have frames of MP3 in
// them but are something else.
var foreign = []string{"\x1aE\xdf\xa3", "OggS", "fLaC", "PK\x03\x04", "Rar!", "7z\xbc\xaf", "FLV\x01"}

// isForeign reports whether b, the first 32 bytes, are those of a file of
// another kind.
func isForeign(b []byte) bool {
	for _, s := range foreign {
		if bytes.HasPrefix(b, []byte(s)) {
			return true
		}
	}
	if len(b) < 12 {
		return false
	}
	if string(b[4:8]) == "ftyp" {
		return true
	}
	if string(b[:4]) != "RIFF" {
		return false
	}
	if string(b[8:12]) != "WAVE" {
		return true
	}
	if len(b) >= 22 && string(b[12:16]) == "fmt " && binary.LittleEndian.Uint32(b[16:]) < 1<<16 {
		// WAVE files can hold MPEG audio, and then say so.
		format := binary.LittleEndian.Uint16(b[20:])
		return format != 0x50 && format != 0x55
	}
	return false
}

// start finds the first frame and sets h and free from it. Nothing has
// been read yet. maxJunk is Options.MaxJunk.
//
// At the very start, or behind a tag or zeros, little is needed to believe
// that the input is MP3. Behind other bytes it takes more, since those can be
// anything. Recordings and bitmaps have repeating bytes in them that look
// like frames of the free format, so that does not count there, and programs
// and tables are full of what looks like frames of Layer I, so that is only
// found at the start.
func (w *walker) start(maxJunk int) error {
	b := w.in.ahead(0, 32)
	if maxJunk <= 0 {
		maxJunk = DefaultMaxJunk
		if bytes.HasPrefix(b, []byte("ID3")) {
			maxJunk = maxLead
		}
	}
	for w.skipTag(b) {
		b = w.in.ahead(0, 32)
	}
	if isForeign(b) {
		return ErrFormat
	}
	other := false // Layer I or II of MPEG-2.5 has been seen
	zeros := maxLead
	for first := true; ; {
		h, ok := parseHeader(w.in.ahead(0, headerSize))
		switch {
		case !ok || h.free && !first:
		case h.layer != 3 && h.version == 3:
			// The unofficial MPEG-2.5 has Layer III only.
			if first {
				n, end := w.run(0, 0, longRun)
				if n >= longRun {
					return errLayer25
				}
				other = n >= firstRun || n > 1 && end == ends
			} else {
				other = other || w.behind(&h)
			}
		default:
			free := w.freeSize(0, &h)
			switch {
			case first && h.layer == 3:
				n, end := w.run(0, free, firstRun)
				ok = n >= firstRun || n > 1 && end == padded || n > 0 && end == ends
			case first:
				// There is less in these frames that could show that they
				// are none, so a few are only enough at the end.
				n, end := w.run(0, free, longRun)
				ok = n >= longRun || n >= firstRun && end != goesOn || n > 1 && end == ends
			default:
				ok = w.behind(&h)
			}
			if ok {
				w.h, w.free = h, free
				w.place = place{off: w.in.offset(), left: -1}
				return nil
			}
		}
		before := maxJunk
		if !w.toSync(&maxJunk, &zeros) {
			break
		}
		first = first && maxJunk == before
	}
	if w.in.err != nil && w.in.err != io.EOF {
		return w.in.err
	}
	if other {
		return errLayer25
	}
	return ErrFormat
}

// toSync moves over at least one byte, up to the next 0xff. It takes the
// bytes from junk, but as many zeros as zeros says from that. It returns
// false at the end of the input and when junk is used up.
func (w *walker) toSync(junk, zeros *int) bool {
	n := 1
	for {
		rest := w.in.buf[w.in.at:]
		n = min(n, len(rest))
		z := min(bytes.Count(rest[:n], []byte{0}), *zeros)
		*zeros -= z
		*junk -= n - z
		w.in.at += n
		if *junk < 0 {
			return false
		}
		if n == len(rest) {
			if !w.in.fill() {
				return false
			}
			n = 0
			continue
		}
		if n = indexOf(rest[n:], 0xff); n == 0 {
			return true
		}
	}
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
