package matroska

import (
	"bytes"

	"git.radon.win/radon/radgo/radlib/media"
)

// AVI files, and Matroska files that were made of them (V_MS/VFW/FOURCC), give
// MPEG-4 Part 2 pictures the times at which they are decoded, and their readers
// pass those on. A B picture is shown before the I or P picture that comes
// before it in the file, and Matroska's V_MPEG4/ISO tracks want the times at
// which pictures are shown. So the Writer holds each I or P picture, and what
// follows it, until it has seen the B pictures behind it: each of those takes
// the time of the picture before it, which leaves the held one the last's.

// How a track's times are to be taken.
const (
	timesUnknown  = iota // no B picture has come yet
	timesDecoding        // those of decoding: put them right
	timesGiven           // those of showing, or a packed stream: leave them
)

// How much is held at most for a picture.
const (
	maxHeld      = 256
	maxHeldBytes = 32 << 20
)

// pictures returns how many MPEG-4 pictures a packet has and whether the
// first is a B picture.
func pictures(data []byte) (n int, b bool) {
	for n < 2 {
		at := bytes.Index(data, []byte{0, 0, 1, 0xb6})
		if at < 0 || at+4 >= len(data) {
			break
		}
		if n++; n == 1 {
			b = data[at+4]>>6 == 2
		}
		data = data[at+4:]
	}
	return n, b
}

// hold takes a packet of a file with an MPEG-4 track, sets the times that it
// tells, and writes what no longer has to wait.
func (w *Writer) hold(p media.Packet) error {
	p.Data, p.Additional = bytes.Clone(p.Data), bytes.Clone(p.Additional)
	w.held = append(w.held, p)
	w.heldBytes += len(p.Data) + len(p.Additional)
	w.retime()
	return w.release(false)
}

// retime looks at the packet that was held last.
func (w *Writer) retime() {
	at := len(w.held) - 1
	p := &w.held[at]
	wt := &w.tracks[p.Track-1]
	if wt.t.Codec != media.CodecMPEG4 || wt.times == timesGiven {
		return
	}
	switch n, b := pictures(p.Data); {
	case n > 1:
		// DivX's packed bitstream has its B pictures where they are shown.
		wt.times, wt.waits = timesGiven, 0
	case n == 0:
	case !b:
		wt.waits = w.first + at + 1
	case wt.waits > 0:
		ref := &w.held[wt.waits-1-w.first]
		if p.PTS > ref.PTS {
			p.PTS, ref.PTS = ref.PTS, p.PTS
			wt.times = timesDecoding
		} else if p.PTS < ref.PTS && wt.times == timesUnknown {
			wt.times, wt.waits = timesGiven, 0
		}
	}
}

// release writes the held packets up to the first picture that still waits
// for the ones behind it, or all of them.
func (w *Writer) release(all bool) error {
	for len(w.held) > 0 {
		p := w.held[0]
		wt := &w.tracks[p.Track-1]
		if wt.waits == w.first+1 {
			if !all && len(w.held) <= maxHeld && w.heldBytes <= maxHeldBytes {
				break
			}
			wt.waits = 0
		}
		w.held[0] = media.Packet{}
		w.held = w.held[1:]
		w.first++
		w.heldBytes -= len(p.Data) + len(p.Additional)
		if err := w.writePacket(p); err != nil {
			return err
		}
	}
	return nil
}
