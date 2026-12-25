package ics

import (
	"cmp"
	"container/heap"
	"errors"
	"fmt"
	"iter"
	"math"
	"slices"
	"strconv"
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
// stays at 09:00 across daylight saving changes. A local time a rule
// makes that does not exist (it falls in a daylight saving gap) is left
// out and not counted toward COUNT (RFC 5545 3.3.10), so FREQ=HOURLY
// from midnight on the day clocks go forward from 02:00 to 03:00 gives
// 00:00, 01:00, 03:00. A local time that occurs twice means the first.
// Start, Dates and Exceptions in a gap move forward by the gap
// (RFC 5545 3.3.5). A start in a gap that a rule makes (by its written
// local time) still counts as the rule's first instance toward COUNT
// (3.3.10: DTSTART always counts as the first); a time the rule makes at
// the same instant as the moved start is that instance, not another
// one; and times the rule makes between the written and the moved start
// come first, in time order. So FREQ=HOURLY;COUNT=5 from 02:30 on that
// day gives 03:30, 04:30, 05:30, 06:30, 07:30, and FREQ=MINUTELY;
// INTERVAL=30;COUNT=6 gives 03:00, 03:30, 04:00, 04:30, 05:00, 05:30.
// (Only Occurrences can start a set at a gap time; see Start.)
type Recurrence struct {
	// Start is DTSTART: a date, a floating time or a time in a zone
	// (the zone of Start.Time). A time.Time cannot hold a local time
	// in a gap, so a series that starts at 02:30 on the day clocks go
	// from 02:00 to 03:00 cannot be given here: Start 03:30 repeats at
	// 03:30. Occurrences reads DTSTART's text and keeps 02:30 for the
	// following days.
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
		s, err := newRecurSet(r.Start, wallOf(r.Start), r.Rules, r.Dates, r.Exceptions, o.Floating, b)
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

// newFrame makes the frame of a set that starts at start, whose wall
// clock is w (wallOf(start) unless DTSTART's text named a gap time).
func newFrame(start Time, w int64, float *time.Location) frame {
	f := frame{date: start.Date, floating: start.Floating && !start.Date, float: float}
	if !f.date && !f.floating {
		f.loc = start.Time.Location()
	}
	f.tod = w - floorDiv(w, secsPerDay)*secsPerDay
	return f
}

// wallOf returns t's own wall clock in wall seconds: the reading t.Time
// shows in its own zone, which for a date or a floating time built by a
// caller need not be UTC.
func wallOf(t Time) int64 { return t.Time.Unix() + zoneOffset(t.Time) }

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

// exists reports whether wall time w exists in the frame's zone.
func (f frame) exists(w int64) bool {
	return wallIn(wallToInstant(w, f.loc), f.loc) == w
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

// newRecurSet makes the set; sw is the start's wall clock, which the
// rules repeat (see newFrame).
func newRecurSet(start Time, sw int64, rules []Rule, dates, ex []Time, float *time.Location, b *budget) (*recurSet, error) {
	if start.IsZero() {
		return nil, errors.New("ics: recurrence without a start")
	}
	if float == nil {
		float = time.UTC
	}
	f := newFrame(start, sw, float)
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
		if f.loc != nil && f.loc != time.UTC {
			it.exists = f.exists
			if !f.exists(sw) {
				it.startGap, it.startDup = true, f.wall(s.start)
			}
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
// the same UID and a RECURRENCE-ID replace the instance they name. When
// several name the same instance, the one with the highest SEQUENCE
// wins (the later one on a tie). Components with one UID and no
// RECURRENCE-ID, which RFC 5545 doesn't allow, are all expanded. An
// RDATE period gives its instance its own end. An override is listed
// even when an EXDATE names its instance, as some programs write both
// for a moved one. A zero to means no end.
//
// A component without a DTSTART is skipped, except a to-do with a DUE:
// it is at its DUE, taking no time, and its rules repeat from there.
//
// An override whose RECURRENCE-ID has RANGE=THISANDFUTURE also stands
// for every later instance, up to the next such override (RFC 5545
// 3.8.4.4): each moves by the difference between the override's DTSTART
// and RECURRENCE-ID, takes the override's length, and has the override
// as its Component, while RecurrenceID stays the instance's original
// start. The move is measured on the wall clock of the series' zone, so
// that a meeting moved from 09:00 to 11:00 stays at 11:00 across
// daylight saving changes; an override that turns dates into times, or
// floating times into zoned ones, gives the later instances its own
// kind and zone. An override of one instance still replaces that one.
// RANGE=THISANDFUTURE without a DTSTART, or on an override whose master
// is missing, applies to its own instance only; RANGE=THISANDPRIOR,
// which RFC 5545 withdrew, is not read.
//
// DTSTART, RDATE, EXDATE and RECURRENCE-ID are read as written: a
// series whose DTSTART is in a daylight saving gap starts at the time
// moved forward by the gap and repeats the written time on later days
// (see Recurrence).
//
// A component that cannot be expanded (a bad RRULE, an unknown TZID)
// yields its error with Occurrence.Component set, and iteration goes on
// with the others. An override that cannot be read yields its error the
// same way, and the master's other instances are kept (the instance it
// names is left out when its RECURRENCE-ID can be read). Going over a limit yields an error wrapping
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
				for _, e := range src.errs {
					if !yield(Occurrence{Component: e.c}, e.err) {
						return
					}
				}
				h.add(src)
				for _, m := range src.more {
					h.add(m)
				}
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
// overrides) that overlap the window, in order of start. A component
// with RANGE=THISANDFUTURE overrides has one source for each stretch of
// its recurrence set: its own up to the first override, then one from
// each override to the next.
type compSource struct {
	comp     *Component // the master, or the range override
	f        frame      // the recurrence set's
	set      *recurSet  // nil for a single instance, or when exhausted
	lo, hi   int64      // the stretch: keys k with lo <= k < hi
	out      frame      // the instances' frame: f unless a range override moved them
	shift    int64      // wall seconds a range override moved them by
	moved    bool       // out or shift differ from the set's own
	len      length
	periods  map[int64]length // lengths that RDATE periods give, by key of the set
	overKeys *matcher
	overs    []overOcc // overrides in the window, by start
	oi       int
	w        window
	head     Occurrence
	headInst int64
	ok       bool
	held     []heldKey // instances not yet merged, by start
	lastInst int64     // start of the last one taken from the set
	single   *Occurrence
	seq      int
	errs     []compErr     // overrides that could not be read
	more     []*compSource // the stretches after this one
}

// heldKey is an instance of a stretch: its key in the set's frame, its
// key in the output frame and its start.
type heldKey struct{ k, out, inst int64 }

type compErr struct {
	c   *Component
	err error
}

// sequenceOf returns a component's SEQUENCE, 0 when absent or bad.
func sequenceOf(c *Component) int {
	if p := c.Get("SEQUENCE"); p != nil {
		if n, err := strconv.Atoi(strings.TrimSpace(p.Value)); err == nil {
			return n
		}
	}
	return 0
}

func newCompSource(c *Component, overrides []*Component, o ExpandOptions, b *budget, w window) (*compSource, error) {
	dp := startProp(c)
	if dp == nil {
		return nil, nil
	}
	start, sw, err := propTime(dp, o.Resolve)
	if err != nil {
		return nil, err
	}
	src := &compSource{comp: c, f: newFrame(start, sw, o.Floating), overKeys: &matcher{}, w: w}
	src.out = src.f
	if src.len, err = componentLength(c, start, src.f, o.Resolve); err != nil {
		return nil, err
	}
	var rules []Rule
	for _, p := range c.All("RRULE") {
		if strings.TrimSpace(p.Value) == "" {
			continue // written by some programs; repeats nothing
		}
		r, err := p.Rule()
		if err != nil {
			return nil, err
		}
		rules = append(rules, r)
	}
	var dates, ex []Time
	for _, p := range c.All("RDATE") {
		ts, lens, err := rdateTimes(p, o.Resolve)
		if err != nil {
			return nil, err
		}
		dates = append(dates, ts...)
		for i, l := range lens {
			// A period is a stretch of time: one written with dates,
			// which isn't allowed, or on an all-day series has no end.
			if src.f.date || ts[i].Date || l.end != nil && l.end.Date {
				continue
			}
			if src.periods == nil {
				src.periods = map[int64]length{}
			}
			k := src.f.keyOf(ts[i])
			if l.end != nil {
				l.length = length{secs: max(src.f.keyOf(*l.end)-k, 0)}
			}
			src.periods[k] = l.length
		}
	}
	for _, p := range c.All("EXDATE") {
		ts, err := propTimes(p, o.Resolve)
		if err != nil {
			return nil, err
		}
		ex = append(ex, ts...)
	}
	if err := b.charge(int64(len(overrides))); err != nil {
		return nil, err
	}
	// Of the overrides that name one instance, the highest SEQUENCE
	// wins (the later on a tie). A bad override yields its error but
	// leaves the master's other instances.
	type ridKey struct {
		day bool
		k   int64
	}
	type pick struct {
		c    *Component
		rid  Time
		wall int64 // the written wall clock of rid
		seq  int
	}
	var picks, ranges []pick
	idx, rangeIdx := map[ridKey]int{}, map[ridKey]int{}
	keep := func(list *[]pick, idx map[ridKey]int, k ridKey, p pick) {
		if i, ok := idx[k]; !ok {
			idx[k] = len(*list)
			*list = append(*list, p)
		} else if p.seq >= (*list)[i].seq {
			(*list)[i] = p
		}
	}
	for _, ov := range overrides {
		ridProp := ov.Get("RECURRENCE-ID")
		rid, ridWall, err := propTime(ridProp, o.Resolve)
		if err != nil {
			src.errs = append(src.errs, compErr{ov, err})
			continue
		}
		k := ridKey{k: src.f.keyOf(rid)}
		if rid.Date && !src.f.date {
			k = ridKey{day: true, k: floorDiv(wallOf(rid), secsPerDay)}
		}
		p := pick{ov, rid, ridWall, sequenceOf(ov)}
		keep(&picks, idx, k, p)
		if strings.EqualFold(ridProp.Params.Get("RANGE"), "THISANDFUTURE") {
			keep(&ranges, rangeIdx, k, p)
		}
	}
	for _, p := range picks {
		src.overKeys.add(src.f, p.rid)
		one, err := newCompSource(p.c, nil, o, b, w)
		if errors.Is(err, ErrTooLarge) {
			return nil, err
		}
		if err != nil {
			src.errs = append(src.errs, compErr{p.c, err})
			continue
		}
		if one != nil && one.ok {
			one.head.RecurrenceID = p.rid
			src.overs = append(src.overs, overOcc{one.head, one.headInst})
		}
	}
	slices.SortStableFunc(src.overs, func(a, b overOcc) int { return cmp.Compare(a.inst, b.inst) })
	if len(rules) == 0 && len(dates) == 0 {
		k := src.f.keyOf(start)
		oc := Occurrence{Start: src.f.timeOf(k), End: src.f.timeOf(src.endKey(k, src.len)), Component: c}
		oc.RecurrenceID = oc.Start
		if rid := c.Get("RECURRENCE-ID"); rid != nil {
			if t, _, err := propTime(rid, o.Resolve); err == nil {
				oc.RecurrenceID = t
			}
		}
		if src.inWindow(k, src.len) {
			src.single = &oc
		}
		return src, src.advance()
	}

	// The stretches of the set: the component's own, then one for each
	// RANGE=THISANDFUTURE override, in order of the instance it names.
	src.lo, src.hi = math.MinInt64, math.MaxInt64
	stretches := []*compSource{src}
	from := func(p pick) int64 {
		if p.rid.Date && !src.f.date {
			return src.f.fromWall(floorDiv(wallOf(p.rid), secsPerDay) * secsPerDay)
		}
		return src.f.keyOf(p.rid)
	}
	slices.SortStableFunc(ranges, func(a, b pick) int { return cmp.Compare(from(a), from(b)) })
	for _, p := range ranges {
		dp := startProp(p.c)
		if dp == nil {
			continue
		}
		ovStart, ovWall, err := propTime(dp, o.Resolve)
		if err != nil {
			continue // reported when the override itself was read
		}
		s := &compSource{comp: p.c, f: src.f, hi: math.MaxInt64, w: w, overKeys: src.overKeys, periods: src.periods}
		s.lo = from(p)
		s.out, s.shift = rangeShift(src.f, s.lo, p.rid, p.wall, ovStart, ovWall, o.Floating)
		s.moved = s.shift != 0 || s.out != s.f
		if s.len, err = componentLength(p.c, ovStart, newFrame(ovStart, ovWall, o.Floating), o.Resolve); err != nil {
			continue
		}
		stretches[len(stretches)-1].hi = s.lo
		stretches = append(stretches, s)
	}
	var longest int64 // of the RDATE periods
	for _, l := range src.periods {
		longest = max(longest, l.maxSecs())
	}
	for _, s := range stretches {
		s.set, err = newRecurSet(start, sw, rules, dates, ex, o.Floating, b)
		if err != nil {
			return nil, err
		}
		// The window and the stretch, as keys of the set. Two days cover
		// the difference between any two zones.
		lo := s.lo
		if w.from > minWall {
			lo = max(lo, s.f.keyOfInstant(time.Unix(w.from, 0))-max(s.len.maxSecs(), longest)-s.shift)
		}
		if lo > minWall {
			s.set.seek(lo - 2*secsPerDay)
		}
		end := s.hi
		if !w.noEnd {
			end = min(end, s.f.keyOfInstant(time.Unix(w.to, 0))-s.shift)
		}
		if end < maxWall {
			s.set.setEnd(end + 2*secsPerDay)
		}
		if err := s.advance(); err != nil {
			return nil, err
		}
	}
	src.more = stretches[1:]
	return src, nil
}

// rangeShift says how a RANGE=THISANDFUTURE override moves the instances
// from key ridKey on: the frame they are in and the wall seconds added
// to each one's own. RFC 5545 3.8.4.4 moves them by the difference the
// override makes to its own instance, taken here on the wall clock, so
// that a meeting moved from 09:00 to 11:00 stays at 11:00 across
// daylight saving changes. A DTSTART of the same kind as the series'
// is read in the series' zone; one of another kind (a date that became
// a time) gives the instances its own.
func rangeShift(f frame, ridKey int64, rid Time, ridWall int64, start Time, startWall int64, float *time.Location) (frame, int64) {
	if !rid.Date && !f.date && !f.floating && !rid.Floating && rid.Time.Location().String() != f.loc.String() {
		ridWall = f.wall(ridKey) // written in another zone, such as UTC
	}
	of := newFrame(start, startWall, float)
	if of.date != f.date || of.floating != f.floating {
		return of, startWall - ridWall
	}
	if !f.date && !f.floating && start.Time.Location().String() != f.loc.String() {
		startWall = f.wall(start.Time.Unix())
	}
	return f, startWall - ridWall
}

// maxSecs is the most seconds l can last, whatever the clocks do.
func (l length) maxSecs() int64 { return l.days*(secsPerDay+3600) + l.secs }

// lengthOf returns how long the set's instance k lasts.
func (s *compSource) lengthOf(k int64) length {
	if l, ok := s.periods[k]; ok {
		return l
	}
	return s.len
}

// outKey returns the key in the output frame of the set's instance k.
func (s *compSource) outKey(k int64) int64 {
	if !s.moved {
		return k
	}
	w := s.f.wall(k) + s.shift
	if s.out.date {
		return floorDiv(w, secsPerDay) * secsPerDay
	}
	return s.out.fromWall(w)
}

type overOcc struct {
	oc   Occurrence
	inst int64
}

// endKey returns the key of the end of an instance of length l at key k
// of the output frame.
func (s *compSource) endKey(k int64, l length) int64 {
	if l.days != 0 {
		k = s.out.fromWall(s.out.wall(k) + l.days*secsPerDay)
	}
	return k + l.secs
}

// inWindow takes a key of the output frame.
func (s *compSource) inWindow(k int64, l length) bool {
	si, ei := s.out.instant(k), s.out.instant(s.endKey(k, l))
	if !s.w.noEnd && si >= s.w.to {
		return false
	}
	return ei > s.w.from || si >= s.w.from
}

// fill takes instances from the set until the first of those held is
// surely the next one. Keys ascend, and so do the starts, except that
// moving instances on the wall clock can put one into a daylight saving
// gap and so after its successor; holding a day's worth sorts that out.
func (s *compSource) fill() error {
	slack := int64(0)
	if s.moved {
		slack = secsPerDay
	}
	for s.set != nil && (len(s.held) == 0 || s.lastInst < s.held[0].inst+slack) {
		k, ok, err := s.set.next()
		if err != nil {
			return err
		}
		if !ok || k >= s.hi {
			s.set = nil
			break
		}
		if k < s.lo || s.overKeys.has(s.f, k) {
			continue
		}
		h := heldKey{k: k, out: s.outKey(k)}
		h.inst = s.out.instant(h.out)
		if !s.w.noEnd && h.inst >= s.w.to+slack {
			s.set = nil
			break
		}
		s.lastInst = h.inst
		if !s.inWindow(h.out, s.lengthOf(k)) || !s.w.noEnd && h.inst >= s.w.to {
			continue
		}
		i := len(s.held)
		for i > 0 && s.held[i-1].inst > h.inst {
			i--
		}
		s.held = slices.Insert(s.held, i, h)
	}
	return nil
}

// advance moves head to the next occurrence, merging the set's instances
// with the overrides.
func (s *compSource) advance() error {
	if err := s.fill(); err != nil {
		return err
	}
	pend := s.single != nil || len(s.held) > 0
	var pendInst int64
	switch {
	case s.single != nil:
		pendInst = s.f.instant(s.f.keyOf(s.single.Start))
	case pend:
		pendInst = s.held[0].inst
	}
	switch {
	case s.oi < len(s.overs) && (!pend || s.overs[s.oi].inst < pendInst):
		s.head, s.headInst = s.overs[s.oi].oc, s.overs[s.oi].inst
		s.oi++
	case s.single != nil:
		s.head, s.headInst, s.single = *s.single, pendInst, nil
	case pend:
		h := s.held[0]
		s.held = s.held[1:]
		s.head = Occurrence{Start: s.out.timeOf(h.out), End: s.out.timeOf(s.endKey(h.out, s.lengthOf(h.k))),
			RecurrenceID: s.f.timeOf(h.k), Component: s.comp}
		s.headInst = h.inst
	default:
		s.ok = false
		return nil
	}
	s.ok = true
	return nil
}

// componentLength reads DTEND, DUE or DURATION.
func componentLength(c *Component, start Time, f frame, resolve func(string) (*time.Location, error)) (length, error) {
	endP := c.Get("DTEND")
	if c.Name == "VTODO" {
		endP = c.Get("DUE")
	}
	if endP != nil {
		end, _, err := propTime(endP, resolve)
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
		return durationLength(dp.Value, d), nil
	}
	if f.date && c.Name == "VEVENT" {
		return length{days: 1}, nil
	}
	return length{}, nil
}

// durationLength splits a DURATION value, which parses to d, as RFC 5545
// 3.3.6 says: its days are calendar days, its time exact. A negative one
// is no length.
func durationLength(value string, d time.Duration) length {
	if d <= 0 {
		return length{}
	}
	var days time.Duration
	if date, _, _ := strings.Cut(strings.TrimSpace(value), "T"); strings.HasSuffix(date, "D") || strings.HasSuffix(date, "W") {
		days, _ = ParseDuration(date) // d parsed, so this does
	}
	return length{days: int64(days / (24 * time.Hour)), secs: int64((d - days) / time.Second)}
}

// startProp returns the property that says when c is: DTSTART, or the DUE
// of a to-do that has none. Nil means c has no time.
func startProp(c *Component) *Property {
	if p := c.Get("DTSTART"); p != nil || c.Name != "VTODO" {
		return p
	}
	return c.Get("DUE")
}

// propTime is Property.Time that keeps the wall clock written: it also
// returns the value's wall seconds, which for a zoned time in a daylight
// saving gap are not those of the time (moved forward by the gap).
func propTime(p *Property, resolve func(string) (*time.Location, error)) (Time, int64, error) {
	t, err := p.Time(resolve)
	if err != nil {
		return t, 0, err
	}
	t, w := keepWall(t, p.Value)
	return t, w, nil
}

// propTimes is Property.Times for a recurrence: an empty value, which
// some programs write, names no time.
func propTimes(p *Property, resolve func(string) (*time.Location, error)) ([]Time, error) {
	if strings.TrimSpace(p.Value) == "" {
		return nil, nil
	}
	return p.Times(resolve)
}

func keepWall(t Time, text string) (Time, int64) {
	text = strings.ToUpper(strings.TrimSpace(text))
	if t.Date || t.Floating || strings.HasSuffix(text, "Z") {
		return t, wallOf(t)
	}
	u, err := ParseDateTime(text, time.UTC)
	if err != nil {
		return t, wallOf(t)
	}
	return t, u.Unix()
}

// periodEnd is how long an RDATE period lasts: until end, or else the
// length its duration gives.
type periodEnd struct {
	end    *Time
	length length
}

// rdateTimes reads an RDATE. For VALUE=PERIOD it returns each period's
// start and, at the same index, how long it lasts.
func rdateTimes(p *Property, resolve func(string) (*time.Location, error)) ([]Time, []periodEnd, error) {
	if !strings.EqualFold(p.Params.Get("VALUE"), "PERIOD") || strings.TrimSpace(p.Value) == "" {
		ts, err := propTimes(p, resolve)
		return ts, nil, err
	}
	var out []Time
	var ends []periodEnd
	for _, v := range strings.Split(p.Value, ",") {
		startS, endS, ok := strings.Cut(strings.TrimSpace(v), "/")
		if !ok {
			return nil, nil, errors.New("ics: bad PERIOD " + quote(v))
		}
		q := &Property{Name: p.Name, Params: Params{"TZID": p.Params["TZID"]}, Value: startS}
		t, _, err := propTime(q, resolve)
		if err != nil {
			return nil, nil, err
		}
		var e periodEnd
		if d, err := ParseDuration(endS); err == nil {
			e.length = durationLength(endS, d)
		} else {
			q.Value = endS
			end, _, err := propTime(q, resolve)
			if err != nil {
				return nil, nil, err
			}
			e.end = &end
		}
		out, ends = append(out, t), append(ends, e)
	}
	return out, ends, nil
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
