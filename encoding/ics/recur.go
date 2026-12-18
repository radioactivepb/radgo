package ics

import (
	"cmp"
	"container/heap"
	"errors"
	"fmt"
	"iter"
	"slices"
	"strings"
	"time"
)

const (
	// DefaultMaxOccurrences is the most occurrences one expansion yields.
	DefaultMaxOccurrences = 100000
	// DefaultMaxSteps bounds the work of one expansion: every rule
	// period visited, day examined and candidate time made is a step.
	// Ordinary calendars over a year use a few thousand.
	DefaultMaxSteps = 10000000
)

// ExpandOptions controls Recurrence.Between and Occurrences. A nil
// *ExpandOptions means the defaults.
type ExpandOptions struct {
	// Resolve maps a TZID to a location for Occurrences. Nil means a
	// resolver like ZoneResolver of the calendar (its VTIMEZONEs, then
	// time.LoadLocation), whose VTIMEZONE work counts against MaxSteps.
	// Recurrence.Between does not use it: its times carry their zones.
	Resolve func(tzid string) (*time.Location, error)
	// Floating is the zone in which floating times and all-day dates are
	// compared with the window. Nil means UTC; a calendar app showing the
	// user's day passes time.Local. Yielded times stay floating or dates.
	Floating *time.Location
	// MaxOccurrences is the most occurrences yielded; going over yields
	// an error wrapping ErrTooLarge. Zero means DefaultMaxOccurrences, a
	// negative value no limit.
	MaxOccurrences int
	// MaxSteps bounds the expansion work (see DefaultMaxSteps); going
	// over yields an error wrapping ErrTooLarge. Zero means
	// DefaultMaxSteps, a negative value no limit.
	MaxSteps int
}

func (o *ExpandOptions) get() (ExpandOptions, *budget) {
	var l ExpandOptions
	if o != nil {
		l = *o
	}
	if l.Floating == nil {
		l.Floating = time.UTC
	}
	if l.MaxOccurrences == 0 {
		l.MaxOccurrences = DefaultMaxOccurrences
	}
	b := &budget{left: int64(l.MaxSteps), unlimited: l.MaxSteps < 0}
	if l.MaxSteps == 0 {
		b.left = DefaultMaxSteps
	}
	return l, b
}

// Recurrence is a recurrence set (RFC 5545 3.8.5): the instances of a
// component that has a DTSTART and RRULE, RDATE or EXDATE properties.
// The set is Start, every instance of each Rule and every Dates entry,
// less the Exceptions, in time order without duplicates. Start is always
// in the set (unless excepted), even when the rules do not make it
// (RFC 5545 leaves that case undefined); COUNT counts only the instances
// the rule makes.
//
// Rules repeat in Start's local time: an event at 09:00 Europe/Berlin
// stays at 09:00 across daylight saving changes. A local time that falls
// in a daylight saving gap moves forward by the gap, and one that occurs
// twice means the first (RFC 5545 3.3.5).
type Recurrence struct {
	// Start is DTSTART: a date, a floating time or a time in a zone
	// (the zone of Start.Time).
	Start Time
	// Rules are the RRULE values, normally one.
	Rules []Rule
	// Dates are the RDATE values. They are read in Start's terms: a date
	// against a DATE-TIME start takes Start's time of day, a floating
	// time against a zoned start is read in Start's zone.
	Dates []Time
	// Exceptions are the EXDATE values, matched like Dates; a date
	// against a DATE-TIME start removes every instance on that day.
	Exceptions []Time
}

// Between returns the instances of the set that start in [from, to),
// in time order. It ends after the last one, or with an error: an
// invalid rule, or going over a limit (wrapping ErrTooLarge).
//
// Instances before from cost work only when a rule has a COUNT, which
// has to be counted from Start.
func (r *Recurrence) Between(from, to time.Time, opt *ExpandOptions) iter.Seq2[Time, error] {
	return func(yield func(Time, error) bool) {
		o, b := opt.get()
		s, err := newRecurSet(r.Start, r.Rules, r.Dates, r.Exceptions, o.Floating, b)
		if err != nil {
			yield(Time{}, err)
			return
		}
		if !from.IsZero() {
			s.seek(s.f.keyOfInstant(from) - 2*secsPerDay)
		}
		if !to.IsZero() {
			s.setEnd(s.f.keyOfInstant(to) + 2*secsPerDay)
		}
		n := 0
		for {
			k, ok, err := s.next()
			if err != nil {
				yield(Time{}, err)
				return
			}
			if !ok {
				return
			}
			inst := s.f.instant(k)
			if inst >= to.Unix() && !to.IsZero() {
				return
			}
			if inst < from.Unix() {
				continue
			}
			if n++; o.MaxOccurrences > 0 && n > o.MaxOccurrences {
				yield(Time{}, fmt.Errorf("%w: more than %d occurrences", ErrTooLarge, o.MaxOccurrences))
				return
			}
			if !yield(s.f.timeOf(k), nil) {
				return
			}
		}
	}
}

// frame is the kind of time a recurrence set is in. Keys are instants
// (Unix seconds) for a zoned set and wall seconds for a floating or
// all-day one.
type frame struct {
	date, floating bool
	loc            *time.Location // zoned sets
	float          *time.Location // where floating keys meet the window
	tod            int64          // Start's time of day, for DATE values in a DATE-TIME set
}

func newFrame(start Time, float *time.Location) frame {
	f := frame{date: start.Date, floating: start.Floating && !start.Date, float: float}
	if !f.date && !f.floating {
		f.loc = start.Location()
	}
	w := wallOf(start)
	f.tod = w - floorDiv(w, secsPerDay)*secsPerDay
	return f
}

// wallOf returns t's own wall clock in wall seconds.
func wallOf(t Time) int64 {
	if t.Date || t.Floating {
		return t.Time.Unix() - zoneOffset(t.Time)
	}
	return t.Time.Unix() + zoneOffset(t.Time)
}

func zoneOffset(t time.Time) int64 {
	_, off := t.Zone()
	return int64(off)
}

func wallIn(sec int64, loc *time.Location) int64 {
	return sec + zoneOffset(time.Unix(sec, 0).In(loc))
}

// wallToInstant reads wall seconds w in loc: a time in a gap uses the
// offset before the gap, and a time that occurs twice is the first.
func wallToInstant(w int64, loc *time.Location) int64 {
	if loc == time.UTC {
		return w
	}
	offB := zoneOffset(time.Unix(w-secsPerDay, 0).In(loc))
	offA := zoneOffset(time.Unix(w+secsPerDay, 0).In(loc))
	best, found := int64(0), false
	for _, off := range [2]int64{offB, offA} {
		i := w - off
		if zoneOffset(time.Unix(i, 0).In(loc)) == off && (!found || i < best) {
			best, found = i, true
		}
	}
	if found {
		return best
	}
	return w - offB
}

// keyOf converts t to a key of the frame (see Recurrence.Dates).
func (f frame) keyOf(t Time) int64 {
	w := wallOf(t)
	switch {
	case f.date:
		return floorDiv(w, secsPerDay) * secsPerDay
	case t.Date:
		w = floorDiv(w, secsPerDay)*secsPerDay + f.tod
	case f.floating:
		return w
	case !t.Floating:
		return t.Time.Unix()
	}
	if f.floating {
		return w
	}
	return wallToInstant(w, f.loc)
}

// fromWall converts a wall time of a rule to a key.
func (f frame) fromWall(w int64) int64 {
	if f.loc != nil {
		return wallToInstant(w, f.loc)
	}
	return w
}

// wall returns key k as wall seconds.
func (f frame) wall(k int64) int64 {
	if f.loc != nil {
		return wallIn(k, f.loc)
	}
	return k
}

// instant returns key k as Unix seconds.
func (f frame) instant(k int64) int64 {
	if f.loc != nil {
		return k
	}
	return wallToInstant(k, f.float)
}

func (f frame) keyOfInstant(t time.Time) int64 {
	if f.loc != nil {
		return t.Unix()
	}
	return wallIn(t.Unix(), f.float)
}

func (f frame) timeOf(k int64) Time {
	switch {
	case f.loc != nil:
		return Time{Time: time.Unix(k, 0).In(f.loc)}
	case f.date:
		return Time{Time: time.Unix(k, 0).UTC(), Date: true}
	}
	return Time{Time: time.Unix(k, 0).UTC(), Floating: true}
}

// matcher holds EXDATE or RECURRENCE-ID values converted to a frame.
type matcher struct {
	keys map[int64]bool
	days map[int64]bool // DATE values against a DATE-TIME set
}

func (m *matcher) add(f frame, t Time) {
	if t.Date && !f.date {
		if m.days == nil {
			m.days = map[int64]bool{}
		}
		m.days[floorDiv(wallOf(t), secsPerDay)] = true
		return
	}
	if m.keys == nil {
		m.keys = map[int64]bool{}
	}
	m.keys[f.keyOf(t)] = true
}

func (m *matcher) has(f frame, k int64) bool {
	return m.keys[k] || m.days != nil && m.days[floorDiv(f.wall(k), secsPerDay)]
}

type ruleStream struct {
	it    *ruleIter
	until int64
	head  int64
	ok    bool
	want  bool // head must be refilled
}

// recurSet merges DTSTART, rules and RDATEs into ascending keys.
type recurSet struct {
	f            frame
	start        int64
	startPending bool
	rules        []*ruleStream
	dates        []int64
	di           int
	ex           matcher
	last         int64
	started      bool
}

func newRecurSet(start Time, rules []Rule, dates, ex []Time, float *time.Location, b *budget) (*recurSet, error) {
	if start.IsZero() {
		return nil, errors.New("ics: recurrence without a start")
	}
	if float == nil {
		float = time.UTC
	}
	f := newFrame(start, float)
	sw := wallOf(start)
	if f.date {
		sw = floorDiv(sw, secsPerDay) * secsPerDay
	}
	// The start goes through the same gap and overlap rules as the
	// instances the rules make, so it is not made twice.
	s := &recurSet{f: f, start: f.fromWall(sw), startPending: true}
	if sw < minWall || sw > maxWall {
		return nil, errors.New("ics: recurrence start out of range")
	}
	if err := b.charge(int64(len(rules) + len(dates) + len(ex))); err != nil {
		return nil, err
	}
	for _, r := range rules {
		it, err := newRuleIter(r, sw, f.date, b)
		if err != nil {
			return nil, err
		}
		rs := &ruleStream{it: it, until: maxWall, want: true}
		if r.Count == 0 && !r.Until.IsZero() {
			rs.until = f.untilKey(r.Until)
			it.end = min(it.end, f.wall(rs.until)+2*secsPerDay)
		}
		s.rules = append(s.rules, rs)
	}
	for _, d := range dates {
		s.dates = append(s.dates, f.keyOf(d))
	}
	slices.Sort(s.dates)
	s.dates = slices.Compact(s.dates)
	for _, e := range ex {
		s.ex.add(f, e)
	}
	return s, nil
}

// untilKey converts a rule's UNTIL to the last key it allows.
func (f frame) untilKey(u Time) int64 {
	if u.Date && !f.date {
		w := floorDiv(wallOf(u), secsPerDay)*secsPerDay + secsPerDay - 1
		return f.fromWall(w)
	}
	if !f.date && !f.floating && u.Floating {
		return wallToInstant(wallOf(u), f.loc)
	}
	return f.keyOf(u)
}

func (s *recurSet) seek(k int64) {
	w := s.f.wall(k)
	for _, r := range s.rules {
		r.it.seek(w)
	}
	s.di, _ = slices.BinarySearch(s.dates, k)
}

func (s *recurSet) setEnd(k int64) {
	if k >= maxWall {
		return
	}
	w := s.f.wall(k)
	for _, r := range s.rules {
		r.it.end = min(r.it.end, w)
	}
}

// next returns the next key of the set.
func (s *recurSet) next() (int64, bool, error) {
	for {
		var k int64
		have := false
		if s.startPending {
			k, have = s.start, true
		}
		for _, r := range s.rules {
			if r.want {
				r.want = false
				w, ok, err := r.it.next()
				if err != nil {
					return 0, false, err
				}
				r.ok = ok
				if ok {
					r.head = s.f.fromWall(w)
					if r.head > r.until {
						r.ok = false
						r.it.done = true
					}
				}
			}
			if r.ok && (!have || r.head < k) {
				k, have = r.head, true
			}
		}
		if s.di < len(s.dates) && (!have || s.dates[s.di] < k) {
			k, have = s.dates[s.di], true
		}
		if !have {
			return 0, false, nil
		}
		if s.startPending && s.start == k {
			s.startPending = false
		}
		for _, r := range s.rules {
			if r.ok && r.head == k {
				r.want = true
			}
		}
		for s.di < len(s.dates) && s.dates[s.di] == k {
			s.di++
		}
		if s.started && k <= s.last {
			continue
		}
		s.started, s.last = true, k
		if s.ex.has(s.f, k) {
			continue
		}
		return k, true, nil
	}
}

// Occurrence is one instance of an event, to-do or journal entry.
type Occurrence struct {
	// Start and End are when this instance starts and ends: End is Start
	// plus the component's DTEND, DUE or DURATION length (a day for an
	// all-day event with neither, otherwise Start).
	Start, End Time
	// RecurrenceID is the instance's start as the recurrence made it,
	// the value a RECURRENCE-ID for it holds. It differs from Start when
	// an override moved the instance.
	RecurrenceID Time
	// Component is the VEVENT, VTODO or VJOURNAL the instance comes from:
	// the master, or the override (the component with this instance's
	// RECURRENCE-ID) that replaces it.
	Component *Component
}

var expandable = []string{"VEVENT", "VTODO", "VJOURNAL"}

// Occurrences returns the occurrences of the events, to-dos and journal
// entries of cal (a VCALENDAR, or one such component) that overlap
// [from, to): those that start before to and end after from (or, when
// they take no time, start at or after from), in order of start.
//
// Recurring components are expanded with Recurrence; components with
// the same UID and a RECURRENCE-ID replace the instance they name. A
// RANGE=THISANDFUTURE parameter is not applied: such an override
// replaces only its own instance. Components without a DTSTART are
// skipped. A zero to means no end.
//
// A component that cannot be expanded (a bad RRULE, an unknown TZID)
// yields its error with Occurrence.Component set, and iteration goes on
// with the others. Going over a limit yields an error wrapping
// ErrTooLarge and ends the iteration.
func Occurrences(cal *Component, from, to time.Time, opt *ExpandOptions) iter.Seq2[Occurrence, error] {
	return func(yield func(Occurrence, error) bool) {
		o, b := opt.get()
		if o.Resolve == nil {
			o.Resolve = newZoneResolver(cal, b)
		}
		var comps []*Component
		if cal != nil && slices.Contains(expandable, cal.Name) {
			comps = []*Component{cal}
		} else if cal != nil {
			for _, c := range cal.Components {
				if c != nil && slices.Contains(expandable, c.Name) {
					comps = append(comps, c)
				}
			}
		}
		if err := b.charge(int64(len(comps))); err != nil {
			yield(Occurrence{}, err)
			return
		}
		type uidKey struct{ name, uid string }
		overrides := map[uidKey][]*Component{}
		for _, c := range comps {
			if c.Get("RECURRENCE-ID") != nil && c.Get("UID") != nil {
				k := uidKey{c.Name, c.Get("UID").Value}
				overrides[k] = append(overrides[k], c)
			}
		}
		w := window{from: from.Unix(), to: to.Unix(), noEnd: to.IsZero()}
		h := &occHeap{}
		for _, c := range comps {
			if c.Get("RECURRENCE-ID") != nil && c.Get("UID") != nil {
				continue
			}
			var ov []*Component
			if u := c.Get("UID"); u != nil {
				k := uidKey{c.Name, u.Value}
				if len(overrides[k]) > 0 {
					ov = overrides[k]
					delete(overrides, k)
				}
			}
			src, err := newCompSource(c, ov, o, b, w)
			if errors.Is(err, ErrTooLarge) {
				yield(Occurrence{Component: c}, err)
				return
			}
			if err != nil {
				if !yield(Occurrence{Component: c}, err) {
					return
				}
				continue
			}
			if src != nil {
				h.add(src)
			}
		}
		// Overrides whose master is missing stand alone.
		for _, c := range comps {
			if c.Get("RECURRENCE-ID") == nil || c.Get("UID") == nil {
				continue
			}
			if _, orphan := overrides[uidKey{c.Name, c.Get("UID").Value}]; !orphan {
				continue
			}
			src, err := newCompSource(c, nil, o, b, w)
			if errors.Is(err, ErrTooLarge) {
				yield(Occurrence{Component: c}, err)
				return
			}
			if err != nil {
				if !yield(Occurrence{Component: c}, err) {
					return
				}
				continue
			}
			if src != nil {
				h.add(src)
			}
		}
		n := 0
		for h.Len() > 0 {
			src := h.s[0]
			oc := src.head
			if err := src.advance(); err != nil {
				yield(Occurrence{Component: src.comp}, err)
				return
			}
			if src.ok {
				heap.Fix(h, 0)
			} else {
				heap.Pop(h)
			}
			if n++; o.MaxOccurrences > 0 && n > o.MaxOccurrences {
				yield(Occurrence{}, fmt.Errorf("%w: more than %d occurrences", ErrTooLarge, o.MaxOccurrences))
				return
			}
			if !yield(oc, nil) {
				return
			}
		}
	}
}

type window struct {
	from, to int64
	noEnd    bool
}

// length is a component's duration: calendar days then exact seconds.
type length struct {
	days int64
	secs int64
}

// compSource yields the occurrences of one component (with its
// overrides) that overlap the window, in order of start.
type compSource struct {
	comp     *Component
	f        frame
	set      *recurSet // nil for a single instance
	single   bool
	len      length
	overKeys matcher
	overs    []overOcc // overrides in the window, by start
	oi       int
	w        window
	head     Occurrence
	headInst int64
	ok       bool
	pending  *Occurrence
	pendInst int64
	pendOK   bool
	seq      int
}

func newCompSource(c *Component, overrides []*Component, o ExpandOptions, b *budget, w window) (*compSource, error) {
	dp := c.Get("DTSTART")
	if dp == nil {
		return nil, nil
	}
	start, err := dp.Time(o.Resolve)
	if err != nil {
		return nil, err
	}
	src := &compSource{comp: c, f: newFrame(start, o.Floating), w: w}
	if src.len, err = componentLength(c, start, src.f, o.Resolve); err != nil {
		return nil, err
	}
	var rules []Rule
	for _, p := range c.All("RRULE") {
		r, err := p.Rule()
		if err != nil {
			return nil, err
		}
		rules = append(rules, r)
	}
	var dates, ex []Time
	for _, p := range c.All("RDATE") {
		ts, err := rdateTimes(p, o.Resolve)
		if err != nil {
			return nil, err
		}
		dates = append(dates, ts...)
	}
	for _, p := range c.All("EXDATE") {
		ts, err := p.Times(o.Resolve)
		if err != nil {
			return nil, err
		}
		ex = append(ex, ts...)
	}
	if err := b.charge(int64(len(overrides))); err != nil {
		return nil, err
	}
	for _, ov := range overrides {
		rid, err := ov.Get("RECURRENCE-ID").Time(o.Resolve)
		if err != nil {
			return nil, err
		}
		src.overKeys.add(src.f, rid)
		one, err := newCompSource(ov, nil, o, b, w)
		if err != nil {
			return nil, err
		}
		if one != nil && one.ok {
			one.head.RecurrenceID = rid
			src.overs = append(src.overs, overOcc{one.head, one.headInst})
		}
	}
	slices.SortStableFunc(src.overs, func(a, b overOcc) int { return cmp.Compare(a.inst, b.inst) })
	if len(rules) == 0 && len(dates) == 0 {
		src.single = true
		k := src.f.keyOf(start)
		oc := Occurrence{Start: src.f.timeOf(k), End: src.f.timeOf(src.endKey(k)), Component: c}
		oc.RecurrenceID = oc.Start
		if rid := c.Get("RECURRENCE-ID"); rid != nil {
			if t, err := rid.Time(o.Resolve); err == nil {
				oc.RecurrenceID = t
			}
		}
		if src.inWindow(k) {
			src.pending, src.pendInst, src.pendOK = &oc, src.f.instant(k), true
		}
	} else {
		src.set, err = newRecurSet(start, rules, dates, ex, o.Floating, b)
		if err != nil {
			return nil, err
		}
		if w.from > minWall {
			src.set.seek(src.f.keyOfInstant(time.Unix(w.from, 0)) - src.maxLenSecs() - 2*secsPerDay)
		}
		if !w.noEnd {
			src.set.setEnd(src.f.keyOfInstant(time.Unix(w.to, 0)) + 2*secsPerDay)
		}
	}
	if err := src.advance(); err != nil {
		return nil, err
	}
	return src, nil
}

func (s *compSource) maxLenSecs() int64 { return s.len.days*(secsPerDay+3600) + s.len.secs }

type overOcc struct {
	oc   Occurrence
	inst int64
}

func (s *compSource) endKey(k int64) int64 {
	if s.len.days != 0 {
		k = s.f.fromWall(s.f.wall(k) + s.len.days*secsPerDay)
	}
	return k + s.len.secs
}

func (s *compSource) inWindow(k int64) bool {
	si, ei := s.f.instant(k), s.f.instant(s.endKey(k))
	if !s.w.noEnd && si >= s.w.to {
		return false
	}
	return ei > s.w.from || si >= s.w.from
}

// advance moves head to the next occurrence, merging the master's
// instances with the overrides.
func (s *compSource) advance() error {
	if !s.pendOK && s.set != nil {
		for {
			k, ok, err := s.set.next()
			if err != nil {
				return err
			}
			if !ok {
				s.set = nil
				break
			}
			if !s.w.noEnd && s.f.instant(k) >= s.w.to {
				s.set = nil
				break
			}
			if s.overKeys.has(s.f, k) || !s.inWindow(k) {
				continue
			}
			t := s.f.timeOf(k)
			s.pending = &Occurrence{Start: t, End: s.f.timeOf(s.endKey(k)), RecurrenceID: t, Component: s.comp}
			s.pendInst, s.pendOK = s.f.instant(k), true
			break
		}
	}
	useOver := s.oi < len(s.overs) && (!s.pendOK || s.overs[s.oi].inst < s.pendInst)
	switch {
	case useOver:
		s.head, s.headInst = s.overs[s.oi].oc, s.overs[s.oi].inst
		s.oi++
		s.ok = true
	case s.pendOK:
		s.head, s.headInst, s.ok = *s.pending, s.pendInst, true
		s.pendOK = false
	default:
		s.ok = false
	}
	return nil
}

// componentLength reads DTEND, DUE or DURATION.
func componentLength(c *Component, start Time, f frame, resolve func(string) (*time.Location, error)) (length, error) {
	endP := c.Get("DTEND")
	if c.Name == "VTODO" {
		endP = c.Get("DUE")
	}
	if endP != nil {
		end, err := endP.Time(resolve)
		if err != nil {
			return length{}, err
		}
		if f.date {
			d := (f.keyOf(end) - f.keyOf(start)) / secsPerDay
			return length{days: max(d, 0)}, nil
		}
		return length{secs: max(f.keyOf(end)-f.keyOf(start), 0)}, nil
	}
	if dp := c.Get("DURATION"); dp != nil {
		d, err := dp.Duration()
		if err != nil {
			return length{}, err
		}
		if d < 0 {
			d = 0
		}
		if !strings.Contains(strings.ToUpper(dp.Value), "T") && d%(24*time.Hour) == 0 {
			return length{days: int64(d / (24 * time.Hour))}, nil
		}
		return length{secs: int64(d / time.Second)}, nil
	}
	if f.date && c.Name == "VEVENT" {
		return length{days: 1}, nil
	}
	return length{}, nil
}

// rdateTimes reads an RDATE, taking the start of each PERIOD value.
func rdateTimes(p *Property, resolve func(string) (*time.Location, error)) ([]Time, error) {
	if !strings.EqualFold(p.Params.Get("VALUE"), "PERIOD") {
		return p.Times(resolve)
	}
	var out []Time
	for _, v := range strings.Split(p.Value, ",") {
		startS, _, _ := strings.Cut(strings.TrimSpace(v), "/")
		q := &Property{Name: p.Name, Params: Params{"TZID": p.Params["TZID"]}, Value: startS}
		t, err := q.Time(resolve)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, nil
}

// occHeap orders component sources by their head's start, then by
// component order.
type occHeap struct {
	s []*compSource
	n int
}

func (h *occHeap) Len() int { return len(h.s) }
func (h *occHeap) Less(i, j int) bool {
	if h.s[i].headInst != h.s[j].headInst {
		return h.s[i].headInst < h.s[j].headInst
	}
	return h.s[i].seq < h.s[j].seq
}
func (h *occHeap) Swap(i, j int) { h.s[i], h.s[j] = h.s[j], h.s[i] }
func (h *occHeap) Push(x any)    { h.s = append(h.s, x.(*compSource)) }
func (h *occHeap) Pop() any {
	x := h.s[len(h.s)-1]
	h.s = h.s[:len(h.s)-1]
	return x
}

func (h *occHeap) add(s *compSource) {
	if !s.ok {
		return
	}
	s.seq = h.n
	h.n++
	heap.Push(h, s)
}
