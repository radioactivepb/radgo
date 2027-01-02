package dash

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/matroska"
)

// This file finds a representation's segments: by rule or by list, as the
// manifest says, or by the index inside a file.

// part is a file on the server, or some of its bytes.
type part struct {
	url         string
	off, length int64   // length -1: to the end
	also        *others // where else it is, or nil
}

// others is the same file on other servers: ref, from each place but the first.
type others struct {
	ref string
	at  *place
}

// file makes the part that is all of the file that ref names.
func (p *place) file(ref string) (part, error) {
	u, err := resolve(p.bases[0].url, ref)
	if err != nil {
		return part{}, err
	}
	f := part{url: u, length: -1}
	if len(p.bases) > 1 {
		f.also = &others{ref, p}
	}
	return f, nil
}

// servers returns the addresses of p, each with the name of its server.
func (p part) servers() []server {
	if p.also == nil {
		return []server{{url: p.url}}
	}
	all := []server{{p.url, p.also.at.bases[0].name}}
	for _, b := range p.also.at.bases[1:] {
		u, err := resolve(b.url, p.also.ref)
		if err != nil || slices.ContainsFunc(all, func(s server) bool { return s.url == u }) {
			continue
		}
		all = append(all, server{u, b.name})
	}
	return all
}

type server struct{ url, name string }

// bytes returns length bytes at off of the same file.
func (p part) bytes(off, length int64) *part {
	p.off, p.length = off, length
	return &p
}

// run is n segments of the same duration, one after the other. Times are in
// the timescale; the first segment is number first.
type run struct{ t, d, n, first int64 }

const endless = math.MaxInt64

// address says where the segments of a representation are.
type address struct {
	init  *part // what comes before the first segment, if it is apart
	scale int64
	zero  int64         // the time in the file that is the period's start
	early time.Duration // before its end that a segment can be had

	// By rule or list.
	runs   []run
	number int64 // of the first segment
	name   func(number, time int64) (part, error)
	list   []part

	// By the file's index, which has to be fetched: then there are no runs.
	file    *part // all of it
	index   *part // or nil if nobody says where it is
	already *table
}

// segment is a piece of a representation. Times count from the period's
// start.
type segment struct {
	part
	start, end time.Duration
}

// merge fills in what a level leaves out with that of the levels above.
func merge(levels []*xmlAddress) *xmlAddress {
	var out *xmlAddress
	for _, a := range levels {
		if a == nil {
			continue
		}
		if out == nil {
			c := *a
			out = &c
			continue
		}
		c := *a
		for _, f := range [][2]*string{
			{&c.Timescale, &out.Timescale}, {&c.Offset, &out.Offset}, {&c.Duration, &out.Duration}, {&c.Number, &out.Number},
			{&c.EndNumber, &out.EndNumber}, {&c.IndexRange, &out.IndexRange}, {&c.Early, &out.Early}, {&c.Complete, &out.Complete},
			{&c.Media, &out.Media}, {&c.InitName, &out.InitName},
		} {
			if *f[0] == "" {
				*f[0] = *f[1]
			}
		}
		if c.Init == nil {
			c.Init = out.Init
		}
		if c.Timeline == nil && a.Duration == "" {
			c.Timeline = out.Timeline
		}
		if c.URLs == nil {
			c.URLs = out.URLs
		}
		out = &c
	}
	return out
}

// address makes the address of r in the period p, from what the period, the
// set and the representation say.
func (b *builder) address(at *place, p *period, r *rep, levels ...xmlSegments) (address, error) {
	a := address{scale: 1, number: 1, early: at.bases[0].early}
	var base, list, template []*xmlAddress
	for _, l := range levels {
		// The innermost level that says anything decides which kind it is.
		if l.Template != nil {
			template, base, list = append(template, l.Template), nil, nil
		}
		if l.List != nil {
			list, base, template = append(list, l.List), nil, nil
		}
		if l.Base != nil {
			base, list, template = append(base, l.Base), nil, nil
		}
	}
	x := merge(slices.Concat(base, list, template))
	if x == nil {
		x = &xmlAddress{}
	}
	var end int64 = endless
	for _, f := range []struct {
		to       *int64
		s        string
		min, max int64
	}{{&a.scale, x.Timescale, 1, 1e9}, {&a.zero, x.Offset, 0, 1 << 62}, {&a.number, x.Number, 0, 1 << 60}, {&end, x.EndNumber, 0, 1 << 60}} {
		if f.s == "" {
			continue
		}
		n, err := strconv.ParseInt(f.s, 10, 64)
		if err != nil || n < f.min || n > f.max {
			return a, fmt.Errorf("%w: a number of the segments' description: %.40q", ErrFormat, f.s)
		}
		*f.to = n
	}
	if a.zero/a.scale > int64(maxTime/time.Second) {
		return a, fmt.Errorf("%w: presentationTimeOffset", ErrFormat)
	}
	a.early += early(x.Early, x.Complete)

	switch {
	case template != nil && x.Media != "":
		expand := func(s string, number, time int64) (part, error) {
			s, err := fill(s, r, number, time)
			if err != nil {
				return part{}, err
			}
			return at.file(s)
		}
		a.name = func(number, time int64) (part, error) { return expand(x.Media, number, time) }
		if _, err := a.name(a.number, a.zero); err != nil { // now, not while playing
			return a, err
		}
		if x.InitName != "" {
			u, err := expand(x.InitName, a.number, a.zero)
			if err != nil {
				return a, err
			}
			if err := b.keep(u.url); err != nil {
				return a, err
			}
			a.init = &u
		}
	case list != nil:
		for _, s := range x.URLs {
			u, err := b.partOf(at, s.URL, s.Range)
			if err != nil {
				return a, err
			}
			a.list = append(a.list, *u)
		}
		if len(a.list) == 0 {
			return a, fmt.Errorf("%w: an empty list of segments", ErrFormat)
		}
		if b.runs += len(a.list); b.runs > maxRuns {
			return a, fmt.Errorf("%w: segments", ErrTooLarge)
		}
	default:
		var err error
		if a.file, err = b.partOf(at, "", ""); err != nil {
			return a, err
		}
		if x.IndexRange != "" {
			if a.index, err = b.partOf(at, "", x.IndexRange); err != nil {
				return a, err
			}
			if a.index.off > 0 {
				a.init = a.file.bytes(0, a.index.off)
			}
		}
	}
	if x.Init != nil && a.init == nil || x.Init != nil && template == nil {
		var err error
		if a.init, err = b.partOf(at, x.Init.URL, x.Init.Range); err != nil {
			return a, err
		}
	}
	if a.file != nil {
		return a, nil
	}
	limit := int64(endless)
	if end != endless {
		limit = max(end-a.number+1, 0)
	}
	if a.list != nil {
		limit = int64(len(a.list))
	}
	if err := a.times(b, x, p, limit); err != nil {
		return a, err
	}
	return a, nil
}

// keep counts an address that is kept: one of a manifest's can be joined to
// each of a great many others.
func (b *builder) keep(u string) error {
	if len(u) > maxAddress {
		return fmt.Errorf("%w: an address", ErrTooLarge)
	}
	if b.bytes += len(u); b.bytes > maxAddresses {
		return fmt.Errorf("%w: addresses", ErrTooLarge)
	}
	return nil
}

// brief counts segments that are too short to be real, of which a stream would
// have endlessly many: each one is a request to a server. The last one of a
// track can be as short as it likes.
type brief int

func (b *brief) add(d time.Duration, n int64) error {
	if d >= minSegment {
		return nil
	}
	if *b += brief(min(n, maxBrief+1)); *b > maxBrief {
		return fmt.Errorf("%w: segments of %v", ErrFormat, d)
	}
	return nil
}

// times sets the runs, of at most limit segments together.
func (a *address) times(b *builder, x *xmlAddress, p *period, limit int64) error {
	stop := int64(endless) // the period's end, in the timescale
	if p.dur >= 0 {
		stop = a.zero + media.FromDuration(p.dur, a.scale)
	}
	const far = int64(maxTime / time.Second)
	var short brief
	var bad error
	add := func(t, d, n int64) {
		var first int64
		if k := len(a.runs); k > 0 {
			first = a.runs[k-1].first + a.runs[k-1].n
		}
		if n = min(n, limit-first); n > 0 {
			if err := short.add(media.ToDuration(d, a.scale), n); bad == nil {
				bad = err
			}
			a.runs = append(a.runs, run{t, d, n, first})
		}
	}
	if x.Timeline == nil {
		if x.Duration == "" {
			if len(a.list) == 1 {
				// One segment for all of the period.
				d := stop - a.zero
				if stop == endless || d <= 0 {
					d = far * a.scale
				}
				add(a.zero, d, 1)
				return nil
			}
			return fmt.Errorf("%w: segments without a duration", ErrFormat)
		}
		f, err := strconv.ParseFloat(x.Duration, 64)
		d := int64(f)
		if err != nil || !(f >= 1) || d/a.scale > far || d < 1 {
			return fmt.Errorf("%w: segment duration %.40q", ErrFormat, x.Duration)
		}
		n := int64(endless)
		if stop != endless {
			n = (stop - a.zero + d - 1) / d
		}
		add(a.zero, d, n)
		return bad
	}
	s := x.Timeline.S
	if b.runs += len(s); b.runs > maxRuns {
		return fmt.Errorf("%w: a timeline", ErrTooLarge)
	}
	t := int64(0)
	for i, e := range s {
		if e.T != nil {
			if *e.T < t && i > 0 || *e.T < 0 {
				return fmt.Errorf("%w: a timeline that goes back", ErrFormat)
			}
			t = *e.T
		}
		if e.D <= 0 || e.D/a.scale > far || t/a.scale > far {
			return fmt.Errorf("%w: a timeline's numbers", ErrFormat)
		}
		n := int64(endless)
		if e.R >= 0 {
			n = min(e.R, endless-1) + 1
		} else if next := stop; true {
			if i+1 < len(s) && s[i+1].T != nil {
				next = *s[i+1].T
			}
			if next != endless {
				n = max((next-t+e.D-1)/e.D, 0)
			}
		}
		if last := i+1 == len(s); n > far*a.scale/e.D+1 && !(last && n == endless) {
			return fmt.Errorf("%w: a timeline without end", ErrFormat)
		}
		add(t, e.D, n)
		if n == endless {
			break
		}
		t += n * e.D
	}
	if len(a.runs) > 0 && a.runs[len(a.runs)-1].n == endless && a.list != nil {
		return fmt.Errorf("%w: a timeline longer than its list", ErrFormat)
	}
	return bad
}

// partOf resolves a file and a range of its bytes, "first-last".
func (b *builder) partOf(at *place, ref, span string) (*part, error) {
	f, err := at.file(ref)
	if err != nil {
		return nil, err
	}
	if err := b.keep(f.url); err != nil {
		return nil, err
	}
	p := &f
	if span == "" {
		return p, nil
	}
	from, to, ok := strings.Cut(strings.TrimSpace(span), "-")
	first, err1 := strconv.ParseInt(from, 10, 64)
	last, err2 := first, error(nil)
	if to != "" {
		last, err2 = strconv.ParseInt(to, 10, 64)
	}
	if !ok || err1 != nil || err2 != nil || first < 0 || last < first || last > 1<<50 {
		return nil, fmt.Errorf("%w: byte range %.40q", ErrFormat, span)
	}
	if p.off = first; to != "" {
		p.length = last - first + 1
	}
	return p, nil
}

// fill puts the values in the place of a template's names, such as
// $Number%05d$ (section 5.3.9.4.4).
func fill(s string, r *rep, number, time int64) (string, error) {
	var b strings.Builder
	for {
		before, rest, ok := strings.Cut(s, "$")
		b.WriteString(before)
		if b.Len() > maxAddress {
			return "", fmt.Errorf("%w: an address", ErrTooLarge)
		}
		if !ok {
			return b.String(), nil
		}
		name, after, ok := strings.Cut(rest, "$")
		if !ok {
			return "", fmt.Errorf("%w: template %.80q", ErrFormat, s)
		}
		s = after
		name, format, _ := strings.Cut(name, "%")
		width := 1
		if format != "" {
			w, ok := strings.CutSuffix(format, "d")
			n, err := strconv.Atoi(strings.TrimPrefix(w, "0"))
			if w == "" || w == "0" {
				n, err = 1, nil
			}
			if !ok || err != nil || n < 0 || n > 64 {
				return "", fmt.Errorf("%w: template format %.40q", ErrFormat, format)
			}
			width = n
		}
		switch name {
		case "":
			b.WriteByte('$')
		case "RepresentationID":
			b.WriteString(r.ID)
		case "Number":
			fmt.Fprintf(&b, "%0*d", width, number)
		case "Time":
			fmt.Fprintf(&b, "%0*d", width, time)
		case "Bandwidth":
			fmt.Fprintf(&b, "%0*d", width, r.Bandwidth)
		default:
			return "", fmt.Errorf("%w: $%.40s$ in a template", ErrUnsupported, name)
		}
	}
}

// when returns a time of the file as one from the period's start.
func (a *address) when(t int64) time.Duration {
	if t/a.scale > 2*int64(maxTime/time.Second) {
		return 2 * maxTime
	}
	return media.ToDuration(t, a.scale) - media.ToDuration(a.zero, a.scale)
}

// slack is how much of a segment's end may be left out, as the durations in
// manifests are rounded.
func slack(d time.Duration) time.Duration { return min(d/4, 100*time.Millisecond) }

// find returns the segment that is under way at t, or else the first one
// after it. What goes on from another segment passes exact as false: then one
// that is about to end at t is over.
func (a *address) find(t time.Duration, exact bool) (segment, bool, error) {
	if a.already != nil {
		return a.already.find(t, exact)
	}
	over := func(start, end time.Duration) bool {
		if exact {
			return end <= t
		}
		return end-slack(end-start) <= t
	}
	i := sort.Search(len(a.runs), func(i int) bool {
		r := a.runs[i]
		if r.n == endless {
			return true
		}
		end := r.t + r.n*r.d
		return !over(a.when(end-r.d), a.when(end))
	})
	if i == len(a.runs) {
		return segment{}, false, nil
	}
	r := a.runs[i]
	// About there; what was rounded can make it one less or more.
	ticks := media.FromDuration(max(t, 0), a.scale) + a.zero - r.t
	k := min(max(ticks/r.d-1, 0), r.n-1)
	for n := 0; n < 4 && k < r.n-1 && over(a.when(r.t+k*r.d), a.when(r.t+(k+1)*r.d)); n++ {
		k++
	}
	s := segment{start: a.when(r.t + k*r.d), end: a.when(r.t + (k+1)*r.d)}
	if a.list != nil {
		s.part = a.list[r.first+k]
		return s, true, nil
	}
	var err error
	s.part, err = a.name(a.number+r.first+k, r.t+k*r.d)
	return s, err == nil, err
}

// known returns where the listed segments end, from the period's start, and
// whether they do.
func (a *address) known() (time.Duration, bool) {
	if a.already != nil {
		n := len(a.already.segs)
		return a.already.segs[n-1].end, true
	}
	if len(a.runs) == 0 {
		return 0, a.file == nil
	}
	r := a.runs[len(a.runs)-1]
	if r.n == endless {
		return 0, false
	}
	return a.when(r.t + r.n*r.d), true
}

// begins returns where the first listed segment begins, from the period's start.
func (a *address) begins() (time.Duration, bool) {
	if len(a.runs) == 0 {
		return 0, false
	}
	return a.when(a.runs[0].t), true
}

// length returns how long the segments are, about.
func (a *address) length() time.Duration {
	if len(a.runs) > 0 {
		return media.ToDuration(a.runs[len(a.runs)-1].d, a.scale)
	}
	return 0
}

// table is the segments of a file, from its index.
type table struct{ segs []segment }

func (x *table) find(t time.Duration, exact bool) (segment, bool, error) {
	i := sort.Search(len(x.segs), func(i int) bool {
		s := x.segs[i]
		if exact {
			return s.end > t
		}
		return s.end-slack(s.end-s.start) > t
	})
	if i == len(x.segs) {
		return segment{}, false, nil
	}
	return x.segs[i], true, nil
}

const (
	maxSegments = 1 << 20 // of one file
	minSegment  = 10 * time.Millisecond
	maxBrief    = 1000 // segments shorter than that
	maxIndexes  = 1000 // sidx boxes of one file
)

// sidx reads the segment index box at the start of data (ISO/IEC 14496-12,
// section 8.16.3), which is at off in the file. Entries that are indexes
// themselves are returned apart.
func (a *address) sidx(data []byte, off int64) (segs []segment, more []part, err error) {
	bad := fmt.Errorf("%w: a segment index", ErrFormat)
	// Other boxes may come before it.
	for {
		if len(data) < 12 {
			return nil, nil, bad
		}
		size := int64(binary.BigEndian.Uint32(data))
		if size < 12 || size > int64(len(data)) {
			return nil, nil, bad
		}
		box := data[:size]
		data, off = data[size:], off+size
		if string(box[4:8]) == "sidx" {
			data = box[8:]
			break
		}
	}
	version := data[0]
	need := 24
	if version > 0 {
		need = 32
	}
	if len(data) < need {
		return nil, nil, bad
	}
	scale := int64(binary.BigEndian.Uint32(data[8:]))
	var t, skip uint64
	if version == 0 {
		t, skip = uint64(binary.BigEndian.Uint32(data[12:])), uint64(binary.BigEndian.Uint32(data[16:]))
		data = data[20:]
	} else {
		t, skip = binary.BigEndian.Uint64(data[12:]), binary.BigEndian.Uint64(data[20:])
		data = data[28:]
	}
	count := int(binary.BigEndian.Uint16(data[2:]))
	data = data[4:]
	if scale == 0 || t > 1<<62 || skip > 1<<50 || len(data) < 12*count {
		return nil, nil, bad
	}
	off += int64(skip)
	zero := media.ToDuration(a.zero, a.scale)
	when := func(t uint64) time.Duration { return media.ToDuration(int64(t), scale) - zero }
	for range count {
		size := int64(binary.BigEndian.Uint32(data))
		next := t + uint64(binary.BigEndian.Uint32(data[4:]))
		if next/uint64(scale) > uint64(2*maxTime/time.Second) {
			return nil, nil, bad
		}
		p := *a.file.bytes(off, size&(1<<31-1))
		if size>>31 != 0 {
			more = append(more, p)
		} else if start, end := when(t), when(next); p.length > 0 && end > start {
			// A scale above a billion can put both at the same nanosecond.
			segs = append(segs, segment{p, start, end})
		}
		t, off, data = next, off+p.length, data[12:]
	}
	return segs, more, nil
}

const (
	idSegment   = 0x18538067
	idInfo      = 0x1549A966
	idScale     = 0x2AD7B1
	idDuration  = 0x4489
	idCues      = 0x1C53BB6B
	idCuePoint  = 0xBB
	idCueTime   = 0xB3
	idPositions = 0xB7
	idPosition  = 0xF1
)

// cues reads the index of a WebM file: head is the file's start, which says
// where its clusters are counted from, and data the Cues, which are at off.
// dur is how long the period is, or never.
func (a *address) cues(head, data []byte, off int64, dur time.Duration) ([]segment, error) {
	bad := fmt.Errorf("%w: a WebM file's index", ErrFormat)
	base, scale, end := int64(-1), uint64(1000000), int64(-1)
	var length float64
	r := matroska.NewElementReader(bytes.NewReader(head))
	for {
		e, err := r.Next()
		if err != nil {
			break // the start has been cut off behind what is needed
		}
		switch {
		case e.ID == idSegment:
			if base, end = e.Data, e.End(); e.Size < 0 {
				end = -1
			}
			continue // into it
		case e.ID == idInfo && e.Size >= 0 && e.Size < 1<<20:
			b, err := r.Payload(e, 1<<20)
			if err != nil {
				return nil, bad
			}
			_ = elements(b, func(id uint32, b []byte) error {
				switch id {
				case idScale:
					scale = number(b)
				case idDuration:
					length = float(b)
				}
				return nil
			})
			continue
		}
		if e.Size < 0 || r.Skip(e.Size) != nil {
			break
		}
	}
	if base < 0 || scale == 0 || scale > 1e12 {
		return nil, bad
	}
	type cue struct {
		t   time.Duration
		pos int64
	}
	var cues []cue
	err := elements(data, func(id uint32, b []byte) error {
		if id != idCues {
			return nil
		}
		return elements(b, func(id uint32, b []byte) error {
			if id != idCuePoint {
				return nil
			}
			c := cue{pos: -1}
			err := elements(b, func(id uint32, b []byte) error {
				switch id {
				case idCueTime:
					n := number(b)
					if n > uint64(2*maxTime)/scale {
						return bad
					}
					c.t = time.Duration(n * scale)
				case idPositions:
					return elements(b, func(id uint32, b []byte) error {
						if id == idPosition && c.pos < 0 {
							c.pos = int64(min(number(b), 1<<50))
						}
						return nil
					})
				}
				return nil
			})
			if c.pos >= 0 {
				cues = append(cues, c)
			}
			if len(cues) > maxSegments {
				return fmt.Errorf("%w: cues", ErrTooLarge)
			}
			return err
		})
	})
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(cues, func(a, b cue) int { return cmp.Compare(a.pos, b.pos) })
	cues = slices.CompactFunc(cues, func(a, b cue) bool { return a.pos == b.pos })
	zero := media.ToDuration(a.zero, a.scale)
	var segs []segment
	for i, c := range cues {
		s := segment{*a.file.bytes(base+c.pos, -1), c.t - zero, 0}
		switch {
		case i+1 < len(cues):
			s.length, s.end = cues[i+1].pos-c.pos, cues[i+1].t-zero
		default:
			if off > s.off { // the index comes after the clusters
				s.length = off - s.off
			} else if end > s.off {
				s.length = end - s.off
			}
			s.end = s.start + 10*time.Second // nobody knows
			if l := length * float64(scale); l > float64(c.t) && l < float64(2*maxTime) {
				s.end = time.Duration(l) - zero
			} else if dur > s.start {
				s.end = dur
			}
		}
		if s.end <= s.start {
			return nil, bad
		}
		segs = append(segs, s)
	}
	return segs, nil
}

// elements calls fn for each EBML element in b.
func elements(b []byte, fn func(id uint32, b []byte) error) error {
	r := matroska.NewElementReader(bytes.NewReader(b))
	for {
		e, err := r.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil || e.Size < 0 || e.Size > int64(len(b))-e.Data {
			return fmt.Errorf("%w: a WebM file's index", ErrFormat)
		}
		if err := fn(e.ID, b[e.Data:e.Data+e.Size]); err != nil {
			return err
		}
		if err := r.Skip(e.Size); err != nil {
			return fmt.Errorf("%w: a WebM file's index", ErrFormat)
		}
	}
}

func number(b []byte) (n uint64) {
	for _, c := range b[:min(len(b), 8)] {
		n = n<<8 | uint64(c)
	}
	return n
}

func float(b []byte) float64 {
	switch len(b) {
	case 4:
		return float64(math.Float32frombits(binary.BigEndian.Uint32(b)))
	case 8:
		return math.Float64frombits(binary.BigEndian.Uint64(b))
	}
	return 0
}
