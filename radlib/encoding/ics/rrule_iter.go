package ics

import (
	"errors"
	"fmt"
	"slices"
)

// The expansion engine works on "wall" seconds: a local date and time
// counted as seconds since 1970-01-01T00:00:00 as if it were UTC. Zones
// are applied afterwards (wallToInstant), so rules repeat in local time
// across daylight saving changes as RFC 5545 requires.

const (
	secsPerDay = 86400
	// minWall and maxWall are 0001-01-01 and 9999-12-31T23:59:59, the
	// range of an iCalendar DATE-TIME.
	minWall = -62135596800
	maxWall = 253402300799
)

// budget counts expansion work. Every period visited, day examined and
// candidate made costs one step.
type budget struct {
	left      int64
	unlimited bool
}

var errBudget = fmt.Errorf("%w: recurrence expansion went over MaxSteps", ErrTooLarge)

func (b *budget) charge(n int64) error {
	if b.unlimited {
		return nil
	}
	b.left -= n
	if b.left < 0 {
		return errBudget
	}
	return nil
}

func floorDiv(a, b int64) int64 {
	q := a / b
	if a%b != 0 && (a < 0) != (b < 0) {
		q--
	}
	return q
}

func ceilDiv(a, b int64) int64 { return -floorDiv(-a, b) }

// daysFromCivil and civilFromDays convert between proleptic Gregorian
// dates and days since 1970-01-01 (Howard Hinnant's algorithms).
func daysFromCivil(y, m, d int64) int64 {
	if m <= 2 {
		y--
	}
	era := floorDiv(y, 400)
	yoe := y - era*400
	mp := (m + 9) % 12
	doy := (153*mp+2)/5 + d - 1
	doe := yoe*365 + yoe/4 - yoe/100 + doy
	return era*146097 + doe - 719468
}

func civilFromDays(z int64) (y, m, d int64) {
	z += 719468
	era := floorDiv(z, 146097)
	doe := z - era*146097
	yoe := (doe - doe/1460 + doe/36524 - doe/146096) / 365
	y = yoe + era*400
	doy := doe - (365*yoe + yoe/4 - yoe/100)
	mp := (5*doy + 2) / 153
	d = doy - (153*mp+2)/5 + 1
	m = mp + 3
	if m > 12 {
		m -= 12
	}
	if m <= 2 {
		y++
	}
	return
}

func isLeap(y int64) bool { return y%4 == 0 && (y%100 != 0 || y%400 == 0) }

func daysInMonth(y, m int64) int64 {
	switch m {
	case 2:
		if isLeap(y) {
			return 29
		}
		return 28
	case 4, 6, 9, 11:
		return 30
	}
	return 31
}

// weekdayOf returns 0 for Sunday through 6 for Saturday.
func weekdayOf(day int64) int64 {
	r := (day + 4) % 7
	if r < 0 {
		r += 7
	}
	return r
}

// week1Start returns the first day of week 1 of year y for weeks that
// start on wkst: the week holding 4 January (RFC 5545 BYWEEKNO, ISO 8601
// when wkst is Monday).
func week1Start(y, wkst int64) int64 {
	jan4 := daysFromCivil(y, 1, 4)
	return jan4 - (weekdayOf(jan4)-wkst+7)%7
}

type bitset [6]uint64 // 384 bits

func (b *bitset) set(i int)      { b[i>>6] |= 1 << (i & 63) }
func (b *bitset) has(i int) bool { return i >= 0 && i < 384 && b[i>>6]&(1<<(i&63)) != 0 }

// ruleIter makes the wall times of one rule in ascending order.
type ruleIter struct {
	freq     Frequency
	interval int64
	count    int
	made     int
	start    int64 // DTSTART wall
	dateOnly bool
	wkst     int64

	months               uint16
	hours, minutes, secs uint64
	hasH, hasMin, hasS   bool
	mdayPos, mdayNeg     uint64
	ydayPos, ydayNeg     bitset
	hasYday              bool
	wnoPos, wnoNeg       uint64
	wdays                uint8 // plain BYDAY entries
	ords                 []WeekdayNum
	hasDay, ordsInYear   bool
	setpos               []int
	offsets              []int64 // seconds after a period's base, sorted
	unit                 int64   // seconds in a sub-daily period
	origin               int64   // first period: year, month index, week start day, day or wall second
	p                    int64   // next period
	end                  int64   // stop after this wall
	bases                []int64 // current period: candidate days (or the period start)
	pos                  []int   // current period: BYSETPOS indices, or nil
	i, n                 int
	done                 bool
	b                    *budget
	// exists reports whether a wall time exists in the rule's zone; nil
	// means every one does (floating and all-day rules).
	exists func(w int64) bool
	// startGap marks a start wall time in a daylight saving gap; the
	// set holds it moved forward by the gap, at startDup's instant.
	// startMade records that the rule made the start (and counted it).
	startGap, startMade bool
	startDup            int64
}

func newRuleIter(r Rule, start int64, dateOnly bool, b *budget) (*ruleIter, error) {
	if err := r.Validate(); err != nil {
		return nil, err
	}
	if dateOnly && r.Freq < Daily {
		return nil, errors.New("ics: invalid RRULE: FREQ=" + r.Freq.String() + " with an all-day DTSTART")
	}
	it := &ruleIter{freq: r.Freq, interval: int64(max(r.Interval, 1)), count: r.Count, start: start,
		dateOnly: dateOnly, wkst: int64(r.WeekStart.Weekday()), end: maxWall, b: b}
	startDay := floorDiv(start, secsPerDay)
	tod := start - startDay*secsPerDay
	sy, sm, sd := civilFromDays(startDay)
	sh, smin, ss := tod/3600, tod/60%60, tod%60

	for _, m := range r.ByMonth {
		it.months |= 1 << m
	}
	for _, h := range r.ByHour {
		it.hours |= 1 << h
	}
	for _, m := range r.ByMinute {
		it.minutes |= 1 << m
	}
	for _, s := range r.BySecond {
		it.secs |= 1 << s
	}
	it.hasH, it.hasMin, it.hasS = len(r.ByHour) > 0, len(r.ByMinute) > 0, len(r.BySecond) > 0
	for _, d := range r.ByMonthDay {
		if d > 0 {
			it.mdayPos |= 1 << d
		} else {
			it.mdayNeg |= 1 << -d
		}
	}
	for _, d := range r.ByYearDay {
		if d > 0 {
			it.ydayPos.set(d)
		} else {
			it.ydayNeg.set(-d)
		}
	}
	it.hasYday = len(r.ByYearDay) > 0
	for _, w := range r.ByWeekNo {
		if w > 0 {
			it.wnoPos |= 1 << w
		} else {
			it.wnoNeg |= 1 << -w
		}
	}
	for _, w := range r.ByDay {
		if w.N == 0 {
			it.wdays |= 1 << w.Day
		} else if !slices.Contains(it.ords, w) {
			it.ords = append(it.ords, w)
		}
	}
	it.hasDay = len(r.ByDay) > 0
	it.ordsInYear = r.Freq == Yearly && len(r.ByMonth) == 0

	// RFC 5545: parts not given that are needed come from DTSTART.
	if len(r.ByWeekNo) == 0 && len(r.ByYearDay) == 0 && len(r.ByMonthDay) == 0 && len(r.ByDay) == 0 {
		switch r.Freq {
		case Yearly:
			if len(r.ByMonth) == 0 {
				it.months = 1 << sm
			}
			it.mdayPos = 1 << sd
		case Monthly:
			it.mdayPos = 1 << sd
		case Weekly:
			it.wdays = 1 << weekdayOf(startDay)
			it.hasDay = true
		}
	}
	setOf := func(mask uint64, has bool, lim, def int64) []int64 {
		if !has {
			return []int64{def}
		}
		var v []int64
		for i := int64(0); i <= lim; i++ {
			if mask&(1<<i) != 0 {
				v = append(v, i)
			}
		}
		return v
	}
	hs := setOf(it.hours, it.hasH, 23, sh)
	ms := setOf(it.minutes, it.hasMin, 59, smin)
	ss2 := setOf(it.secs, it.hasS, 60, ss)
	switch {
	case dateOnly:
		it.offsets = []int64{0}
	case r.Freq >= Daily:
		for _, h := range hs {
			for _, m := range ms {
				for _, s := range ss2 {
					it.offsets = append(it.offsets, h*3600+m*60+s)
				}
			}
		}
	case r.Freq == Hourly:
		for _, m := range ms {
			for _, s := range ss2 {
				it.offsets = append(it.offsets, m*60+s)
			}
		}
	case r.Freq == Minutely:
		it.offsets = ss2
	default:
		it.offsets = []int64{0}
	}
	if err := b.charge(int64(len(it.offsets))); err != nil {
		return nil, err
	}
	for _, sp := range sortedUnique(r.BySetPos) {
		it.setpos = append(it.setpos, sp)
	}

	switch r.Freq {
	case Yearly:
		it.origin = sy
	case Monthly:
		it.origin = sy*12 + sm - 1
	case Weekly:
		it.origin = startDay - (weekdayOf(startDay)-it.wkst+7)%7
	case Daily:
		it.origin = startDay
	case Hourly:
		it.unit = 3600
	case Minutely:
		it.unit = 60
	case Secondly:
		it.unit = 1
	}
	if it.unit != 0 {
		it.origin = floorDiv(start, it.unit) * it.unit
	}
	return it, nil
}

// seek skips the periods that end before wall w. Only for rules without
// COUNT, whose instances do not depend on the ones before.
func (it *ruleIter) seek(w int64) {
	if it.count > 0 || w <= it.start {
		return
	}
	var p int64
	switch it.freq {
	case Yearly:
		y, _, _ := civilFromDays(floorDiv(w, secsPerDay))
		p = floorDiv(y-it.origin, it.interval)
	case Monthly:
		y, m, _ := civilFromDays(floorDiv(w, secsPerDay))
		p = floorDiv(y*12+m-1-it.origin, it.interval)
	case Weekly:
		p = floorDiv(floorDiv(w, secsPerDay)-it.origin, 7*it.interval)
	case Daily:
		p = floorDiv(floorDiv(w, secsPerDay)-it.origin, it.interval)
	default:
		p = floorDiv(w-it.origin, it.unit*it.interval)
	}
	if p > it.p {
		it.p = p
		it.i, it.n = 0, 0
	}
}

// next returns the next wall time, or ok false when the rule is done.
func (it *ruleIter) next() (w int64, ok bool, err error) {
	for {
		for it.i < it.n {
			k := it.i
			it.i++
			if it.pos != nil {
				k = it.pos[k]
			}
			if err := it.b.charge(1); err != nil {
				it.done = true
				return 0, false, err
			}
			no := len(it.offsets)
			w := it.bases[k/no] + it.offsets[k%no]
			if w < it.start {
				continue
			}
			if w > it.end {
				it.done = true
				return 0, false, nil
			}
			if it.startMade && w == it.startDup {
				// The same instant as the moved start, which the rule
				// made and counted: one instance, counted once (#542).
				continue
			}
			if it.startGap && w == it.start {
				// DTSTART in a gap moves forward (RFC 5545 3.3.5) and
				// always counts as the first instance (3.3.10). The
				// set adds it as the start; not yielding it here keeps
				// this stream in time order, since rule times between
				// the written and the moved start come before it.
				it.startMade = true
				if it.countUp() {
					return 0, false, nil
				}
				continue
			}
			if it.exists != nil && !it.exists(w) {
				// RFC 5545 3.3.10: a local time that does not exist (a
				// daylight saving gap) is ignored and not counted.
				continue
			}
			it.countUp()
			return w, true, nil
		}
		if it.done {
			return 0, false, nil
		}
		if err := it.fill(); err != nil {
			it.done = true
			return 0, false, err
		}
	}
}

// countUp counts an instance toward COUNT and reports whether that was
// the last one.
func (it *ruleIter) countUp() bool {
	it.made++
	if it.count > 0 && it.made >= it.count {
		it.done = true
		it.n = 0
		return true
	}
	return false
}

// fill moves to the next period that has candidates and sets bases,
// pos, i and n; it sets done when there are no more periods.
func (it *ruleIter) fill() error {
	for {
		if err := it.b.charge(1); err != nil {
			return err
		}
		it.bases = it.bases[:0]
		it.pos = nil
		it.i, it.n = 0, 0
		var first, last int64 // the period's first and last day
		switch it.freq {
		case Yearly:
			if it.p > (9999-it.origin)/it.interval {
				it.done = true
				return nil
			}
			y := it.origin + it.p*it.interval
			first, last = daysFromCivil(y, 1, 1), daysFromCivil(y, 12, 31)
		case Monthly:
			if it.p > (9999*12-it.origin)/it.interval {
				it.done = true
				return nil
			}
			mi := it.origin + it.p*it.interval
			y, m := floorDiv(mi, 12), mi-floorDiv(mi, 12)*12+1
			first = daysFromCivil(y, m, 1)
			last = first + daysInMonth(y, m) - 1
		case Weekly, Daily:
			step := it.interval
			if it.freq == Weekly {
				step *= 7
			}
			if it.p > (maxWall/secsPerDay-it.origin)/step {
				it.done = true
				return nil
			}
			first = it.origin + it.p*step
			last = first
			if it.freq == Weekly {
				last = first + 6
			}
		default:
			if it.p > (maxWall-it.origin)/(it.unit*it.interval) {
				it.done = true
				return nil
			}
			ps := it.origin + it.p*it.unit*it.interval
			if ps > it.end {
				it.done = true
				return nil
			}
			day := floorDiv(ps, secsPerDay)
			tod := ps - day*secsPerDay
			// Skip to the next day, hour or minute boundary when this
			// one cannot match, instead of visiting every period in it.
			skip := int64(0)
			switch {
			case !it.dayOK(day):
				skip = (day + 1) * secsPerDay
			case it.hasH && it.hours&(1<<(tod/3600)) == 0:
				skip = ps - tod%3600 + 3600
			case it.freq <= Minutely && it.hasMin && it.minutes&(1<<(tod/60%60)) == 0:
				skip = ps - tod%60 + 60
			case it.freq == Secondly && it.hasS && it.secs&(1<<(tod%60)) == 0:
				skip = ps + 1
			}
			if skip != 0 {
				it.p = max(it.p+1, ceilDiv(skip-it.origin, it.unit*it.interval))
				continue
			}
			it.p++
			it.bases = append(it.bases, ps)
			return it.setCandidates()
		}
		it.p++
		if first*secsPerDay > it.end {
			it.done = true
			return nil
		}
		ranges := [][2]int64{{first, last}}
		if it.freq == Yearly && it.months != 0 {
			// Visit only the months BYMONTH allows.
			y, _, _ := civilFromDays(first)
			ranges = ranges[:0]
			for m := int64(1); m <= 12; m++ {
				if it.months&(1<<m) != 0 {
					f := daysFromCivil(y, m, 1)
					ranges = append(ranges, [2]int64{f, f + daysInMonth(y, m) - 1})
				}
			}
		}
		for _, rg := range ranges {
			if err := it.b.charge(rg[1] - rg[0] + 1); err != nil {
				return err
			}
			for d := rg[0]; d <= rg[1]; d++ {
				if len(it.setpos) == 0 && d*secsPerDay+secsPerDay <= it.start {
					continue // BYSETPOS counts days before DTSTART too
				}
				if it.dayOK(d) {
					it.bases = append(it.bases, d*secsPerDay)
				}
			}
		}
		if len(it.bases) > 0 {
			return it.setCandidates()
		}
	}
}

func (it *ruleIter) setCandidates() error {
	total := len(it.bases) * len(it.offsets)
	if len(it.setpos) == 0 {
		it.n = total
		return nil
	}
	// BYSETPOS counts in the whole period, including candidates before
	// DTSTART, which next skips.
	it.pos = it.pos[:0:0]
	for _, sp := range it.setpos {
		k := sp - 1
		if sp < 0 {
			k = total + sp
		}
		if k >= 0 && k < total {
			it.pos = append(it.pos, k)
		}
	}
	slices.Sort(it.pos)
	it.pos = slices.Compact(it.pos)
	it.n = len(it.pos)
	return nil
}

// dayOK reports whether day passes the rule's day filters.
func (it *ruleIter) dayOK(day int64) bool {
	y, m, md := civilFromDays(day)
	if it.months != 0 && it.months&(1<<m) == 0 {
		return false
	}
	var ylen, yd int64
	if it.hasYday || it.ordsInYear && len(it.ords) > 0 {
		jan1 := daysFromCivil(y, 1, 1)
		yd = day - jan1 + 1
		ylen = 365
		if isLeap(y) {
			ylen = 366
		}
	}
	if it.mdayPos|it.mdayNeg != 0 {
		ml := daysInMonth(y, m)
		if it.mdayPos&(1<<md) == 0 && it.mdayNeg&(1<<(ml-md+1)) == 0 {
			return false
		}
	}
	if it.hasYday && !it.ydayPos.has(int(yd)) && !it.ydayNeg.has(int(ylen-yd+1)) {
		return false
	}
	if it.wnoPos|it.wnoNeg != 0 && !it.weekNoOK(day, y) {
		return false
	}
	if it.hasDay {
		wd := weekdayOf(day)
		if it.wdays&(1<<wd) == 0 {
			idx, n := md-1, daysInMonth(y, m)
			if it.ordsInYear {
				idx, n = yd-1, ylen
			}
			fwd, back := idx/7+1, -((n-1-idx)/7 + 1)
			found := false
			for _, o := range it.ords {
				if int64(o.Day) == wd && (int64(o.N) == fwd || int64(o.N) == back) {
					found = true
					break
				}
			}
			if !found {
				return false
			}
		}
	}
	return true
}

func (it *ruleIter) weekNoOK(day, y int64) bool {
	wy := y
	if day >= week1Start(y+1, it.wkst) {
		wy = y + 1
	} else if day < week1Start(y, it.wkst) {
		wy = y - 1
	}
	w1 := week1Start(wy, it.wkst)
	no := (day-w1)/7 + 1
	weeks := (week1Start(wy+1, it.wkst) - w1) / 7
	return it.wnoPos&(1<<no) != 0 || it.wnoNeg&(1<<(weeks-no+1)) != 0
}
