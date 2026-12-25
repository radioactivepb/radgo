package ics

import (
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// Transitions of a VTIMEZONE are made from 1900 to tzHorizon. After
	// that the POSIX TZ rule Go keeps with the location (made when the
	// last rules are the usual "nth weekday of a month" kind) or else the
	// last offset applies. Rules that start before 1900, such as
	// Outlook's 1601, are read from 1900.
	tzFirstYear = 1900
	tzHorizon   = 2100
	// tzMaxTransitions bounds the transitions one VTIMEZONE may make.
	tzMaxTransitions = 10000
	// tzSteps is the expansion work one TimeZone call may do.
	tzSteps = 1000000
)

// TimeZone interprets a VTIMEZONE component: its STANDARD and DAYLIGHT
// observances with their DTSTART, TZOFFSETFROM, TZOFFSETTO, TZNAME,
// RRULE and RDATE. The location is named by the TZID and is exact from
// 1900 on: through 2100 from the transitions the rules make, and after
// that from the last rules when they are a yearly "nth weekday of a
// month" pair (as nearly all are), or else at the last offset. Times
// before the first transition use the first observance's TZOFFSETFROM.
func TimeZone(vtz *Component) (*time.Location, error) {
	return timeZone(vtz, &budget{left: tzSteps})
}

type observance struct {
	start     Time
	from, to  int64
	name      string
	dst       bool
	rules     []Rule
	dates     []Time
	tod       int64
	lastOnset int64
}

func timeZone(vtz *Component, b *budget) (*time.Location, error) {
	if vtz == nil || vtz.Name != "VTIMEZONE" {
		return nil, errors.New("ics: not a VTIMEZONE")
	}
	tzid := strings.TrimSpace(vtz.Get("TZID").Text())
	if tzid == "" {
		return nil, errors.New("ics: VTIMEZONE without a TZID")
	}
	bad := func(msg string) error { return errors.New("ics: VTIMEZONE " + quote(tzid) + ": " + msg) }
	var obs []*observance
	for _, c := range vtz.Components {
		if c == nil || c.Name != "STANDARD" && c.Name != "DAYLIGHT" {
			continue
		}
		o := &observance{dst: c.Name == "DAYLIGHT", name: c.Get("TZNAME").Text()}
		var err error
		if o.from, err = parseUTCOffset(c.Get("TZOFFSETFROM")); err != nil {
			return nil, bad(err.Error())
		}
		if o.to, err = parseUTCOffset(c.Get("TZOFFSETTO")); err != nil {
			return nil, bad(err.Error())
		}
		dp := c.Get("DTSTART")
		if dp == nil {
			return nil, bad(c.Name + " without DTSTART")
		}
		// DTSTART is local time in the TZOFFSETFROM offset, written
		// floating; read it as such whatever it carries.
		v := strings.TrimSuffix(strings.TrimSpace(dp.Value), "Z")
		st, err := ParseDateTime(v, time.UTC)
		if err != nil {
			return nil, bad(err.Error())
		}
		o.start = Time{Time: st, Floating: true}
		o.tod = wallOf(o.start) - floorDiv(wallOf(o.start), secsPerDay)*secsPerDay
		for _, p := range c.All("RRULE") {
			if strings.TrimSpace(p.Value) == "" {
				continue
			}
			r, err := p.Rule()
			if err != nil {
				return nil, bad(err.Error())
			}
			if !r.Until.IsZero() && !r.Until.Date && !r.Until.Floating {
				// UNTIL is UTC; the rule runs in local time.
				r.Until = Time{Time: r.Until.Time.Add(time.Duration(o.from) * time.Second), Floating: true}
			}
			o.rules = append(o.rules, r)
		}
		for _, p := range c.All("RDATE") {
			if strings.TrimSpace(p.Value) == "" {
				continue // written by some programs; names no time
			}
			for _, v := range strings.Split(p.Value, ",") {
				v = strings.TrimSpace(v)
				v, _, _ = strings.Cut(v, "/")
				t, err := ParseDateTime(strings.TrimSuffix(v, "Z"), time.UTC)
				if err != nil {
					return nil, bad(err.Error())
				}
				if strings.HasSuffix(v, "Z") {
					t = t.Add(time.Duration(o.from) * time.Second)
				}
				o.dates = append(o.dates, Time{Time: t, Floating: true})
			}
		}
		obs = append(obs, o)
	}
	if len(obs) == 0 {
		return nil, bad("no STANDARD or DAYLIGHT")
	}

	type transition struct {
		at int64
		o  *observance
	}
	var tx []transition
	lo := daysFromCivil(tzFirstYear, 1, 1) * secsPerDay
	hi := daysFromCivil(tzHorizon+1, 1, 1) * secsPerDay
	for _, o := range obs {
		s, err := newRecurSet(o.start, wallOf(o.start), o.rules, o.dates, nil, time.UTC, b)
		if err != nil {
			return nil, bad(err.Error())
		}
		s.seek(lo)
		s.setEnd(hi)
		o.lastOnset = minWall
		for {
			k, ok, err := s.next()
			if err != nil {
				return nil, bad(err.Error())
			}
			if !ok || k >= hi {
				break
			}
			o.lastOnset = max(o.lastOnset, k-o.from)
			if k < lo {
				continue
			}
			if len(tx) >= tzMaxTransitions {
				return nil, fmt.Errorf("%w: VTIMEZONE %s has more than %d transitions", ErrTooLarge, quote(tzid), tzMaxTransitions)
			}
			tx = append(tx, transition{k - o.from, o})
		}
	}
	slices.SortStableFunc(tx, func(a, b transition) int {
		switch {
		case a.at < b.at:
			return -1
		case a.at > b.at:
			return 1
		}
		return 0
	})

	// Local time types: 0 is the time before the first transition, so
	// that Go, which uses type 0 when no transition names it, uses it.
	first := obs[0]
	if len(tx) > 0 {
		first = tx[0].o
	} else {
		for _, o := range obs {
			if o.lastOnset > first.lastOnset {
				first = o
			}
		}
	}
	initName := ""
	for _, o := range obs {
		if o.to == first.from && o.name != "" {
			initName = o.name
		}
	}
	initial := zoneType{off: first.from, name: tzName(initName, first.from)}
	if len(tx) == 0 {
		// Only onsets before 1900: the latest observance holds.
		initial = zoneType{off: first.to, dst: first.dst, name: tzName(first.name, first.to)}
	}
	types := []zoneType{initial}
	idx := map[zoneType]int{}
	var times []int64
	var which []byte
	for _, t := range tx {
		zt := zoneType{off: t.o.to, dst: t.o.dst, name: tzName(t.o.name, t.o.to)}
		i, ok := idx[zt]
		if !ok {
			if len(types) == 255 {
				return nil, bad("too many local time types")
			}
			i = len(types)
			idx[zt] = i
			types = append(types, zt)
		}
		times = append(times, t.at)
		which = append(which, byte(i))
	}
	return time.LoadLocationFromTZData(tzid, tzif(times, which, types, posixFooter(obs)))
}

type zoneType struct {
	off  int64
	dst  bool
	name string
}

// tzName returns a time zone abbreviation that a POSIX TZ string and
// the TZif format can hold: name with characters other than ASCII
// letters, digits, + and - removed, or the offset (+0530).
func tzName(name string, off int64) string {
	var b strings.Builder
	for i := 0; i < len(name) && b.Len() < 16; i++ {
		c := name[i]
		if c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '+' || c == '-' {
			b.WriteByte(c)
		}
	}
	if b.Len() >= 3 {
		return b.String()
	}
	sign := byte('+')
	if off < 0 {
		sign, off = '-', -off
	}
	s := string(sign) + fmt.Sprintf("%02d%02d", off/3600, off/60%60)
	if off%60 != 0 {
		s += fmt.Sprintf("%02d", off%60)
	}
	return s
}

// parseUTCOffset reads a UTC-OFFSET value: +HHMM or +HHMMSS.
func parseUTCOffset(p *Property) (int64, error) {
	if p == nil {
		return 0, errors.New("missing TZOFFSETFROM or TZOFFSETTO")
	}
	v := strings.TrimSpace(p.Value)
	if (len(v) != 5 && len(v) != 7) || (v[0] != '+' && v[0] != '-') || !digits(v[1:]) {
		return 0, errors.New("bad UTC offset " + quote(v))
	}
	h, _ := strconv.Atoi(v[1:3])
	m, _ := strconv.Atoi(v[3:5])
	s := 0
	if len(v) == 7 {
		s, _ = strconv.Atoi(v[5:7])
	}
	if h > 23 || m > 59 || s > 59 {
		return 0, errors.New("bad UTC offset " + quote(v))
	}
	off := int64(h*3600 + m*60 + s)
	if v[0] == '-' {
		off = -off
	}
	return off, nil
}

// posixFooter returns a POSIX TZ string for the time after the last
// transition, when the observances that never end are one STANDARD and
// one DAYLIGHT with yearly "nth weekday of a month" rules, or "".
func posixFooter(obs []*observance) string {
	var std, dst *observance
	var stdRule, dstRule string
	for _, o := range obs {
		if len(o.rules) != 1 || o.rules[0].Count != 0 || !o.rules[0].Until.IsZero() {
			continue
		}
		r, ok := posixRule(o.rules[0], o.tod)
		if !ok {
			return ""
		}
		if o.dst {
			if dst != nil {
				return ""
			}
			dst, dstRule = o, r
		} else {
			if std != nil {
				return ""
			}
			std, stdRule = o, r
		}
	}
	if std == nil || dst == nil || dst.from != std.to || std.from != dst.to {
		return ""
	}
	return "<" + tzName(std.name, std.to) + ">" + posixOffset(-std.to) +
		"<" + tzName(dst.name, dst.to) + ">" + posixOffset(-dst.to) +
		"," + dstRule + "," + stdRule
}

// posixRule returns "Mm.w.d/time" for a yearly rule on the nth (or
// last) weekday of one month.
func posixRule(r Rule, tod int64) (string, bool) {
	if r.Freq != Yearly || r.Interval > 1 || len(r.ByMonth) != 1 || len(r.ByDay) != 1 ||
		len(r.BySecond)+len(r.ByMinute)+len(r.ByHour)+len(r.ByYearDay)+len(r.ByWeekNo)+len(r.BySetPos) != 0 {
		return "", false
	}
	d := r.ByDay[0]
	w := d.N
	switch md := sortedUnique(r.ByMonthDay); {
	case len(md) == 0 && w >= 1 && w <= 4:
	case len(md) == 0 && w == -1:
		w = 5
	case w == 0 && len(md) == 7 && md[6]-md[0] == 6 && (md[0]-1)%7 == 0 && md[0] >= 1 && md[0] <= 22:
		w = (md[0]-1)/7 + 1
	case w == 0 && len(md) == 7 && md[0] == -7 && md[6] == -1:
		w = 5
	case w == 0 && len(md) == 7 && r.ByMonth[0] != 2 && md[0] == int(daysInMonth(2001, int64(r.ByMonth[0])))-6 && md[6]-md[0] == 6:
		w = 5 // the last seven days of a month that is never 29 days
	default:
		return "", false
	}
	return fmt.Sprintf("M%d.%d.%d/%d:%02d:%02d", r.ByMonth[0], w, int(d.Day), tod/3600, tod/60%60, tod%60), true
}

func posixOffset(off int64) string {
	s := ""
	if off < 0 {
		s, off = "-", -off
	}
	s += strconv.FormatInt(off/3600, 10)
	if off%3600 != 0 {
		s += fmt.Sprintf(":%02d", off/60%60)
		if off%60 != 0 {
			s += fmt.Sprintf(":%02d", off%60)
		}
	}
	return s
}

// tzif encodes a version 2 TZif file (RFC 8536) with an empty version 1
// part.
func tzif(times []int64, which []byte, types []zoneType, footer string) []byte {
	var names []byte
	nameAt := map[string]int{}
	for _, t := range types {
		if _, ok := nameAt[t.name]; !ok {
			nameAt[t.name] = len(names)
			names = append(names, t.name...)
			names = append(names, 0)
		}
	}
	header := func(b []byte, timecnt, typecnt, charcnt int) []byte {
		b = append(b, "TZif2"...)
		b = append(b, make([]byte, 15)...)
		for _, n := range []int{0, 0, 0, timecnt, typecnt, charcnt} {
			b = binary.BigEndian.AppendUint32(b, uint32(n))
		}
		return b
	}
	b := header(nil, 0, 0, 0)
	b = header(b, len(times), len(types), len(names))
	for _, t := range times {
		b = binary.BigEndian.AppendUint64(b, uint64(t))
	}
	b = append(b, which...)
	for _, t := range types {
		b = binary.BigEndian.AppendUint32(b, uint32(int32(t.off)))
		dst := byte(0)
		if t.dst {
			dst = 1
		}
		b = append(b, dst, byte(nameAt[t.name]))
	}
	b = append(b, names...)
	return append(b, "\n"+footer+"\n"...)
}

// ZoneResolver returns a TZID resolver for Property.Time and
// ExpandOptions.Resolve that reads the VTIMEZONE components of cal
// (with TimeZone) and falls back to time.LoadLocation for a TZID that
// has none, or whose VTIMEZONE cannot be read. The VTIMEZONEs are those
// cal holds at the first call. Results are cached; the resolver is safe
// for concurrent use.
func ZoneResolver(cal *Component) func(tzid string) (*time.Location, error) {
	return newZoneResolver(cal, nil)
}

func newZoneResolver(cal *Component, b *budget) func(string) (*time.Location, error) {
	type result struct {
		loc *time.Location
		err error
	}
	var mu sync.Mutex
	cache := map[string]result{}
	var zones map[string]*Component // the first VTIMEZONE of each TZID
	return func(tzid string) (*time.Location, error) {
		mu.Lock()
		defer mu.Unlock()
		if r, ok := cache[tzid]; ok {
			return r.loc, r.err
		}
		if zones == nil {
			// Once: a scan for every TZID takes minutes on a calendar
			// made with many of both.
			zones = map[string]*Component{}
			if cal != nil {
				for _, c := range cal.Components {
					if c != nil && c.Name == "VTIMEZONE" {
						if id := c.Get("TZID").Text(); zones[id] == nil {
							zones[id] = c
						}
					}
				}
			}
		}
		vtz := zones[tzid]
		var r result
		if vtz != nil {
			bb := b
			if bb == nil {
				bb = &budget{left: tzSteps}
			}
			r.loc, r.err = timeZone(vtz, bb)
		}
		if vtz == nil || r.err != nil && !errors.Is(r.err, ErrTooLarge) {
			if loc, err := time.LoadLocation(strings.TrimPrefix(tzid, "/")); err == nil {
				r = result{loc: loc}
			} else if r.err == nil {
				r.err = err
			}
		}
		cache[tzid] = r
		return r.loc, r.err
	}
}
