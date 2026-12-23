package ogg

import (
	"io"
	"math"
	"slices"
)

// A file joined from others can use a serial number again in a later group
// (#156). Without this, the pages of that group count as the earlier
// track's until it is read. nextGroup looks for it with a bounded number of
// short reads instead of reading the whole file: page sequence and granule
// numbers only grow within a logical stream, so a page where one of them
// is back at or under an earlier value is past the end of the group.

const (
	// chainScan is how much is read page by page after the headers and at
	// the end of the file, and the most between the two points where the
	// bisection stops.
	chainScan  = 64 << 10
	chainProbe = 3 * MaxPageSize // the most one sample reads
)

// chainMark is the last page of a serial number known to be in the group.
type chainMark struct {
	seen bool
	seq  uint32
	gran int64 // noGran if none yet
}

type chainSearch struct {
	rd    *Reader
	group int
	mark  map[uint32]*chainMark // the serial numbers of the group
	pr    *PageReader
	last  int64 // the offset of the last page scan took into mark
}

// past says whether pg, of a serial number of the group, is from a later
// group.
func (m *chainMark) past(pg *Page) bool {
	return m.seen && (pg.Sequence <= m.seq || pg.Granule != -1 && m.gran != noGran && pg.Granule < m.gran)
}

func (m *chainMark) take(pg *Page) {
	m.seen, m.seq = true, pg.Sequence
	if pg.Granule != -1 {
		m.gran = pg.Granule
	}
}

// open makes the search read from offset at of the source, up to end.
func (c *chainSearch) open(at, end int64) {
	r := io.NewSectionReader(readerAt{c.rd.rs}, at, end-at)
	if c.pr == nil {
		c.pr = NewPageReader(r)
	}
	c.pr.Reset(r, at)
}

// scan reads the pages from at, up to end, and returns the offset of the
// first BOS page of a later group that uses a serial number of the group.
func (c *chainSearch) scan(at, end int64) (int64, bool) {
	c.open(at, end)
	for {
		pg, err := c.pr.ReadPage()
		if err != nil {
			return 0, false
		}
		m := c.mark[pg.Serial]
		if m == nil {
			continue
		}
		if pg.Flags&FlagBOS != 0 {
			if x := c.rd.bos[bosKey{pg.Serial, pg.Pos - c.rd.base}]; x == nil || x.group != c.group {
				return pg.Pos, true
			}
			continue
		}
		m.take(pg)
		c.last = pg.Pos
	}
}

// sample reads the first page at or after at, before end, of each serial
// number of the group, as far as chainProbe reaches. A page of another
// serial number means that the group is over, or has not begun. past says
// that a page is from a later group. If none is, the pages are taken into
// mark and last is the offset of the last of them, or -1 if there is none.
func (c *chainSearch) sample(at, end int64) (last int64, past bool) {
	c.open(at, min(end, at+chainProbe))
	last = -1
	seen := map[uint32]bool{}
	for len(seen) < len(c.mark) {
		pg, err := c.pr.ReadPage()
		if err != nil {
			break
		}
		m := c.mark[pg.Serial]
		if m == nil {
			break
		}
		if seen[pg.Serial] {
			continue
		}
		if m.past(pg) {
			return last, true
		}
		seen[pg.Serial] = true
		m.take(pg)
		last = pg.Pos
	}
	return last, false
}

// estimate returns the offset where the last group of the file began, if
// its pages before the last ones are the size of those, or -1. This finds
// a group of much smaller pages than the earlier ones, whose numbers are
// past theirs soon after it begins.
func (c *chainSearch) estimate(from, end int64) int64 {
	type page struct {
		pos int64
		seq uint32
	}
	var first, last [2]page // of the first two serial numbers found
	var serial [2]uint32
	n := 0
	c.open(max(from, end-chainScan), end)
	for {
		pg, err := c.pr.ReadPage()
		if err != nil {
			break
		}
		if c.mark[pg.Serial] == nil {
			continue
		}
		i := 0
		for i < n && serial[i] != pg.Serial {
			i++
		}
		if i == len(serial) {
			continue
		}
		p := page{pg.Pos, pg.Sequence}
		if i == n {
			serial[i], first[i] = pg.Serial, p
			n++
		} else if p.seq <= last[i].seq {
			first[i] = p
		}
		last[i] = p
	}
	est := int64(-1)
	for i := 0; i < n; i++ {
		if last[i].seq > first[i].seq {
			size := (last[i].pos - first[i].pos) / int64(last[i].seq-first[i].seq)
			// Divided first, so that a huge number cannot overflow.
			if size > 0 && int64(last[i].seq) <= last[i].pos/size {
				est = max(est, last[i].pos-int64(last[i].seq)*size)
			}
		}
	}
	return est
}

// find returns the offset in the source of the BOS page where a later group
// uses a serial number of the group again, searching the offsets from from
// to end.
func (c *chainSearch) find(from, end int64) (int64, bool) {
	c.last = from
	scanned := min(end, from+chainScan)
	if pos, ok := c.scan(from, scanned); ok || scanned == end {
		return pos, ok
	}
	// Sample at doubling distances: a stream of even page sizes longer
	// than chainScan then has a sample where the next group is still
	// behind it. And sample around where the last group seems to begin.
	var at []int64
	for off := int64(chainScan); off < end-from; off *= 2 {
		at = append(at, from+off)
	}
	if e := c.estimate(from, end); e > from+2*chainScan {
		at = append(at, e-chainScan, e+chainScan/4, e+2*chainScan)
		slices.Sort(at)
	}
	lo, hi := c.last, int64(-1)
	for _, p := range at {
		if p <= lo || p >= end {
			continue
		}
		if last, past := c.sample(p, end); past {
			hi = p
			break
		} else if last >= 0 {
			lo = last
		}
	}
	if hi < 0 {
		// The last pages, for a short later group.
		c.open(max(from, end-chainScan), end)
		for {
			pg, err := c.pr.ReadPage()
			if err != nil {
				return 0, false
			}
			if m := c.mark[pg.Serial]; m != nil && pg.Pos > lo && m.past(pg) {
				hi = pg.Pos
				break
			}
		}
	}
	for hi-lo > chainScan {
		mid := lo + (hi-lo)/2
		if last, past := c.sample(mid, end); past {
			hi = mid
		} else {
			// With no page, this is between groups that do not use
			// the serial numbers.
			lo = max(mid, last)
		}
	}
	return c.scan(lo, min(end, hi+chainProbe))
}

// nextGroup returns the position, counted from rd.base, of the BOS page
// where a group after group uses one of its serial numbers again, if the
// search finds it. It can miss one whose page sizes differ much from those
// before it.
func (rd *Reader) nextGroup(group int) (int64, bool) {
	if pos, ok := rd.chained[group]; ok {
		return pos, pos >= 0
	}
	c := &chainSearch{rd: rd, group: group, mark: map[uint32]*chainMark{}}
	from := int64(math.MaxInt64)
	for _, s := range rd.order {
		if s.group != group {
			continue
		}
		c.mark[s.serial] = &chainMark{gran: noGran}
		if s.ready && s.id != 0 {
			from = min(from, rd.base+s.hdrEnd)
		}
	}
	if from == math.MaxInt64 {
		return 0, false // no stream of the group has its headers
	}
	res := int64(-1)
	if from < rd.size {
		if pos, ok := c.find(from, rd.size); ok {
			res = pos - rd.base
		}
	}
	if rd.chained == nil {
		rd.chained = map[int]int64{}
	}
	rd.chained[group] = res
	return res, res >= 0
}
