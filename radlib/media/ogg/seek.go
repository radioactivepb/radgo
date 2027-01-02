package ogg

import (
	"errors"
	"io"
	"math"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/internal/seekat"
)

// findDurations reads the last pages of the file to find each track's
// final granule position.
func (rd *Reader) findDurations() {
	cur, err := rd.rs.Seek(0, io.SeekCurrent)
	if err != nil {
		return
	}
	defer rd.rs.Seek(cur, io.SeekStart)
	want := map[uint32]*stream{}
	for _, s := range rd.order {
		if s.id != 0 {
			want[s.serial] = s
		}
	}
	// The last pages are those before a later group that uses the serial
	// numbers again, if there is one.
	end, last := rd.size, -1
	for _, s := range want {
		last = max(last, s.group)
	}
	if last >= 0 {
		if pos, ok := rd.nextGroup(last); ok {
			end = rd.base + pos
		}
	}
	found := map[uint32]int64{}
	for chunk := int64(64 << 10); chunk <= 4<<20 && len(found) < len(want); chunk *= 4 {
		start := end - chunk
		if start < rd.base {
			start = rd.base
		}
		pr := NewPageReader(io.NewSectionReader(readerAt{rd.rs}, start, end-start))
		for {
			pg, err := pr.ReadPage()
			if err != nil {
				break
			}
			if _, ok := want[pg.Serial]; ok && pg.Granule != -1 {
				found[pg.Serial] = pg.Granule
			}
		}
		if start == rd.base {
			break
		}
	}
	for serial, g := range found {
		s := want[serial]
		t := rd.track(s)
		switch s.codec {
		case media.CodecTheora:
			t.Duration = s.frames(g) * s.flacBlock
		case media.CodecOpus:
			t.Duration = g - s.preSkip
		default:
			t.Duration = g
		}
		if t.Duration < 0 {
			t.Duration = 0
		}
	}
}

// Seek positions the reader so that the next packet of the given track
// (0 means the first audio or video track) is the first one that ends
// after t minus the track's seek pre-roll. Times are presentation times:
// for Opus, pre-skip is added. For Theora it is the last key frame at or
// before t, or one a page further back. A t less than 0 reaches packets from before
// the start, which a cut file can have. Other tracks resume at their next
// page.
//
// In a chained file whose groups use the same serial number, Seek and the
// durations stay in the track's group. A group that was not read yet is
// looked for with a few short reads, which can miss it when its page sizes
// differ much from those before it.
func (rd *Reader) Seek(track int, t time.Duration) error {
	if rd.rs == nil {
		return errors.New("ogg: Seek needs an io.ReadSeeker")
	}
	var s *stream
	for _, x := range rd.order {
		if x.id != 0 && (track == 0 || x.id == track) {
			s = x
			break
		}
	}
	if s == nil {
		return errors.New("ogg: no such track")
	}
	tr := rd.track(s)
	t = seekat.Before(t, tr.SeekPreroll)
	target := media.FromDuration(t, tr.Timescale)
	if s.codec == media.CodecOpus {
		target += s.preSkip
	}
	target -= s.speexAhead
	if s.codec == media.CodecTheora && s.flacBlock > 0 {
		if target < 0 {
			target -= s.flacBlock - 1 // to round down
		}
		target /= s.flacBlock
	}
	// Bisect for a region, then scan it for the last page at or before target.
	// Both end where the next group of a chained file uses the serial number
	// again.
	lo, end := rd.base+s.hdrEnd, rd.size
	for _, x := range rd.order {
		if x.group > s.group && x.serial == s.serial {
			end = min(end, rd.base+x.bosPos)
		}
	}
	if pos, ok := rd.nextGroup(s.group); ok {
		end = min(end, rd.base+pos)
	}
	skipTo := int64(noGran)
	best, granule := rd.lastPage(s, lo, end, target)
	if s.codec == media.CodecTheora && best >= 0 {
		// Decoding has to begin with the key frame that granule names, or with
		// a later one on the same page as the frame asked for, which nothing
		// tells. The page of the key frame can begin with other frames.
		best, _ = rd.lastPage(s, lo, end, granule>>s.theora-1)
		skipTo = target
	}
	if best < 0 {
		// Target is before the end of the first data page: start from the
		// headers of the stream's group.
		return rd.restart(s.group)
	}
	if _, err := rd.rs.Seek(best, io.SeekStart); err != nil {
		return err
	}
	rd.pr.Reset(rd.rs, best-rd.base)
	rd.queue = rd.queue[:0]
	rd.eof = false
	rd.failed = nil
	// A stream is dropped from rd.st at its EOS page (so a chained file
	// may reuse the serial): put back the sought stream's group, or the
	// pages after best would be read as stray pages (#400).
	clear(rd.st)
	rd.enterGroup(s.group)
	rd.cur = rd.cur[:0]
	rd.sawData = false
	for _, x := range rd.order {
		if x.group == s.group {
			rd.cur = append(rd.cur, x)
			rd.st[x.serial] = x
			x.ended = false
			x.replay = 0
		}
	}
	rd.st[s.serial] = s
	for _, x := range rd.order {
		x.dropPending()
		x.pending = nil
		x.partial = nil
		rd.setPast(x, x.group != s.group) // the next page checks the limit
		x.skipCont = true
		if x.vorbis != nil {
			x.vorbis.Reset()
		}
		x.gran = noGran
		x.lost, x.seq = false, -1
		x.begin = false
		x.resume = x == s
		x.skipTo = noGran
	}
	s.skipTo = skipTo
	return nil
}

// lastPage returns the position of the last page of s between lo and end with a
// granule position of target at most, and that granule position; -1 if there is
// none.
func (rd *Reader) lastPage(s *stream, lo, end, target int64) (best, granule int64) {
	hi := end
	for hi-lo > 256<<10 {
		mid := lo + (hi-lo)/2
		pr := NewPageReader(io.NewSectionReader(readerAt{rd.rs}, mid, end-mid))
		g, found := int64(0), false
		var h headWatch
		for pr.Pos() < 1<<20 {
			pg, err := pr.ReadPage()
			if err != nil || rd.otherGroup(s, pg, mid+pg.Pos) {
				break
			}
			if pg.Serial == s.serial && h.page(pg) && pg.Granule != -1 {
				g, found = s.frames(pg.Granule), true
				break
			}
		}
		if found && g <= target {
			lo = mid
		} else {
			hi = mid
		}
	}
	best = -1
	var h headWatch
	pr := NewPageReader(io.NewSectionReader(readerAt{rd.rs}, lo, end-lo))
	for {
		pg, err := pr.ReadPage()
		if err != nil {
			break
		}
		if rd.otherGroup(s, pg, lo+pg.Pos) {
			break
		}
		if pg.Serial != s.serial || lo+pg.Pos-rd.base <= s.hdrEnd {
			continue
		}
		known := h.page(pg)
		if pg.Granule != -1 {
			if s.frames(pg.Granule) > target {
				break
			}
			if known {
				best, granule, s.lead = lo+pg.Pos, pg.Granule, h.ended
			}
		}
		if pg.Flags&FlagEOS != 0 {
			break
		}
	}
	return best, granule
}

// headWatch follows the pages of one stream, from any one on, for the first
// byte of the packet that ends last on a page. A Vorbis packet has its block
// size there, and it can be many pages before.
type headWatch struct {
	open  []byte // of the packet that goes on, nil if not known
	ended []byte
	seq   uint32 // the next page's number
}

// page takes the next page of the stream. It reports whether ended is that of
// a packet that ends on this page.
func (h *headWatch) page(pg *Page) bool {
	if pg.Sequence != h.seq {
		h.open = nil // a page is missing
	}
	h.seq = pg.Sequence + 1
	h.ended = nil
	parts, whole := pg.Packets()
	for i, p := range parts {
		if i > 0 || pg.Flags&FlagContinued == 0 {
			h.open = append([]byte{}, p[:min(len(p), 1)]...)
		}
		if i < len(parts)-1 || whole {
			h.ended, h.open = h.open, nil
		}
	}
	return h.ended != nil
}

// otherGroup says whether pg, at offset off of the source, begins another
// stream with the serial number of s, in a group that may not have been read
// yet.
func (rd *Reader) otherGroup(s *stream, pg *Page, off int64) bool {
	if pg.Flags&FlagBOS == 0 || pg.Serial != s.serial {
		return false
	}
	x := rd.bos[bosKey{pg.Serial, off - rd.base}]
	return x == nil || x.group != s.group
}

// restart goes back to where a group of streams begins. The BOS pages read
// again find their streams (see seen), which drop the header packets they
// have, so the tracks, MaxPacket and the rest of the Reader stay as they are.
func (rd *Reader) restart(group int) error {
	pos := int64(math.MaxInt64)
	for _, x := range rd.order {
		if x.group == group {
			pos = min(pos, x.bosPos)
		}
	}
	if _, err := rd.rs.Seek(rd.base+pos, io.SeekStart); err != nil {
		return err
	}
	rd.pr.Reset(rd.rs, pos)
	rd.queue = rd.queue[:0]
	rd.eof = false
	rd.failed = nil
	clear(rd.st)
	rd.enterGroup(-1) // the next BOS page says which
	rd.sawData = false
	for _, x := range rd.order {
		x.dropPending()
		x.pending = nil
		x.partial = nil
		x.skipTo = noGran
		rd.account(x)
	}
	return nil
}

// readerAt adapts an io.ReadSeeker for io.NewSectionReader. Callers
// restore the seek position afterwards.
type readerAt struct{ rs io.ReadSeeker }

func (r readerAt) ReadAt(p []byte, off int64) (int, error) {
	if _, err := r.rs.Seek(off, io.SeekStart); err != nil {
		return 0, err
	}
	n, err := io.ReadFull(r.rs, p)
	if err == io.ErrUnexpectedEOF {
		err = io.EOF
	}
	return n, err
}
