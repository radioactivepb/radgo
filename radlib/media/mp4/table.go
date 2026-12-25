package mp4

import (
	"math"
	"sort"
)

// run is a row of samples of a track of which each one follows the one before
// it, in the file and in time, and which have the same size, duration and
// composition offset. A table can claim a sample for each byte of the file, as
// PCM audio with a sample for each frame does, so the samples are not held one
// by one.
type run struct {
	off, dts  int64  // of the first one
	first, n  uint32 // its index in the track, and how many there are
	size, dur uint32
	cts       int32
}

// at returns sample k of the run, without its key, see trackState.isKey.
func (r *run) at(k uint32) sample {
	return sample{
		off:  r.off + int64(k)*int64(r.size),
		dts:  r.dts + int64(k)*int64(r.dur),
		size: r.size,
		dur:  r.dur,
		cts:  r.cts,
	}
}

// before returns how many samples of the run come before one at off. tie says
// that one at the same offset does.
func (r *run) before(off int64, tie bool) uint32 {
	switch {
	case r.off > off || r.off == off && !tie:
		return 0
	case r.size == 0:
		if r.off < off || tie {
			return r.n
		}
		return 0
	}
	d := off - r.off
	n := d / int64(r.size)
	if d%int64(r.size) != 0 || tie {
		n++
	}
	return uint32(min(n, int64(r.n)))
}

// isKey reports whether sample i of the track is a sync sample.
func (ts *trackState) isKey(i int) bool {
	return i/64 >= len(ts.other) || ts.other[i/64]&(1<<(i%64)) == 0
}

// setKey says whether sample i is a sync sample.
func (ts *trackState) setKey(i int, key bool) {
	for !key && i/64 >= len(ts.other) {
		ts.other = append(ts.other, 0)
	}
	switch {
	case !key:
		ts.other[i/64] |= 1 << (i % 64)
	case i/64 < len(ts.other):
		ts.other[i/64] &^= 1 << (i % 64)
	}
}

// add appends a sample to the track. With join it can become a part of the
// last run. It reports whether it began a new one.
func (ts *trackState) add(s sample, join bool) bool {
	ts.setKey(ts.count, s.key)
	ts.count++
	if join && len(ts.runs) > 0 {
		r := &ts.runs[len(ts.runs)-1]
		if r.n < math.MaxUint32 && s.size == r.size && s.dur == r.dur && s.cts == r.cts &&
			s.off == r.off+int64(r.n)*int64(r.size) && s.dts == r.dts+int64(r.n)*int64(r.dur) {
			r.n++
			return false
		}
	}
	ts.runs = append(ts.runs, run{off: s.off, dts: s.dts, first: uint32(ts.count - 1), n: 1, size: s.size, dur: s.dur, cts: s.cts})
	return true
}

// runRef names a run of a track.
type runRef struct {
	t      *trackState
	i, seq int32 // the run, and what orders samples at the same offset
}

func (ref runRef) run() *run { return &ref.t.runs[ref.i] }

// cursor is the next sample of a run that has begun.
type cursor struct {
	off int64
	ref runRef
	k   uint32
}

func (c cursor) less(d cursor) bool {
	return c.off < d.off || c.off == d.off && c.ref.seq < d.ref.seq
}

// queue gives the samples of runs in the order of their offsets in the file,
// those at the same offset in the order of the runs, as a stable sort of all
// of them would.
type queue struct {
	refs  []runRef // by the offset of their first sample
	begun int      // refs[:begun] are in open, or done
	open  []cursor // a heap, with the sample that comes first at the top
}

func newQueue(refs []runRef) queue {
	for i := range refs {
		refs[i].seq = int32(i)
	}
	sort.SliceStable(refs, func(i, j int) bool { return refs[i].run().off < refs[j].run().off })
	return queue{refs: refs}
}

// peek returns the next sample and its track, without taking it.
func (q *queue) peek() (*trackState, sample, bool) {
	for q.begun < len(q.refs) {
		ref := q.refs[q.begun]
		c := cursor{off: ref.run().off, ref: ref}
		if len(q.open) > 0 && !c.less(q.open[0]) {
			break
		}
		q.push(c)
		q.begun++
	}
	if len(q.open) == 0 {
		return nil, sample{}, false
	}
	c := q.open[0]
	r := c.ref.run()
	s := r.at(c.k)
	s.key = c.ref.t.isKey(int(r.first) + int(c.k))
	return c.ref.t, s, true
}

// drop takes the sample that peek returned.
func (q *queue) drop() {
	c := &q.open[0]
	r := c.ref.run()
	if c.k++; c.k < r.n {
		c.off += int64(r.size)
	} else {
		last := len(q.open) - 1
		q.open[0] = q.open[last]
		q.open = q.open[:last]
	}
	// Sift the top down.
	for i := 0; ; {
		j := 2*i + 1
		if j >= len(q.open) {
			return
		}
		if j+1 < len(q.open) && q.open[j+1].less(q.open[j]) {
			j++
		}
		if !q.open[j].less(q.open[i]) {
			return
		}
		q.open[i], q.open[j] = q.open[j], q.open[i]
		i = j
	}
}

func (q *queue) push(c cursor) {
	q.open = append(q.open, c)
	for i := len(q.open) - 1; i > 0; {
		p := (i - 1) / 2
		if !q.open[i].less(q.open[p]) {
			return
		}
		q.open[i], q.open[p] = q.open[p], q.open[i]
		i = p
	}
}

// end takes all samples.
func (q *queue) end() {
	q.begun = len(q.refs)
	q.open = q.open[:0]
}

// seek makes sample k of run i of ts the next one: all that come before it in
// the order are taken, and all others are not.
func (q *queue) seek(ts *trackState, i int, k uint32) {
	at := 0
	for q.refs[at].t != ts || int(q.refs[at].i) != i {
		at++
	}
	best := cursor{ref: q.refs[at], k: k}
	best.off = best.ref.run().at(k).off
	// The runs that begin after it have all their samples after it.
	q.begun = max(at+1, sort.Search(len(q.refs), func(j int) bool {
		ref := q.refs[j]
		return !(cursor{off: ref.run().off, ref: ref}).less(best)
	}))
	q.open = q.open[:0]
	for j, ref := range q.refs[:q.begun] {
		if j == at {
			q.push(best)
			continue
		}
		r := ref.run()
		if n := r.before(best.off, ref.seq < best.ref.seq); n < r.n {
			q.push(cursor{off: r.at(n).off, ref: ref, k: n})
		}
	}
}
