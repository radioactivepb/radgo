package ics

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Frequency is the FREQ part of a recurrence rule.
type Frequency int

// The frequencies of RFC 5545 3.3.10. The zero Frequency is not valid.
const (
	Secondly Frequency = iota + 1
	Minutely
	Hourly
	Daily
	Weekly
	Monthly
	Yearly
)

var freqNames = [...]string{"", "SECONDLY", "MINUTELY", "HOURLY", "DAILY", "WEEKLY", "MONTHLY", "YEARLY"}

// String returns the FREQ value, such as "WEEKLY", or "" for an invalid
// Frequency.
func (f Frequency) String() string {
	if f < Secondly || f > Yearly {
		return ""
	}
	return freqNames[f]
}

var dayNames = [...]string{"SU", "MO", "TU", "WE", "TH", "FR", "SA"}

// WeekStart is the day a recurrence rule's weeks begin on (WKST). The
// zero value is Monday, RFC 5545's default; WeekStartOn makes the
// others.
type WeekStart uint8

// badWeekStart is what WeekStartOn returns for a day that is none.
const badWeekStart WeekStart = 7

// WeekStartOn returns the WeekStart for weeks that begin on d. For a d
// outside time.Sunday to time.Saturday it returns a value that
// Rule.Validate rejects.
func WeekStartOn(d time.Weekday) WeekStart {
	if d < time.Sunday || d > time.Saturday {
		return badWeekStart
	}
	return WeekStart((d + 6) % 7)
}

// Weekday returns the day the weeks begin on, or -1 for an invalid
// WeekStart.
func (w WeekStart) Weekday() time.Weekday {
	if w >= badWeekStart {
		return -1
	}
	return time.Weekday((w + 1) % 7)
}

// String returns the WKST value, such as "MO" or "SU", or "" for an
// invalid WeekStart.
func (w WeekStart) String() string {
	if w >= badWeekStart {
		return ""
	}
	return dayNames[w.Weekday()]
}

// WeekdayNum is one BYDAY entry: a weekday, with an optional ordinal
// such as the 2 of 2TU (second Tuesday) or the -1 of -1FR (last Friday).
type WeekdayNum struct {
	// N is the ordinal, 1 to 53 or -53 to -1, within the month (MONTHLY,
	// or YEARLY with BYMONTH) or the year (YEARLY). Zero means every such
	// weekday in the period.
	N   int
	Day time.Weekday
}

// String returns the BYDAY form, such as "TU", "2TU" or "-1FR".
func (w WeekdayNum) String() string {
	d := "??"
	if w.Day >= time.Sunday && w.Day <= time.Saturday {
		d = dayNames[w.Day]
	}
	if w.N == 0 {
		return d
	}
	return strconv.Itoa(w.N) + d
}

// Rule is a recurrence rule, the value of an RRULE property (RFC 5545
// 3.3.10), Gregorian calendar only. ParseRule reads one and String
// writes one. The rule alone has no start: Recurrence pairs it with a
// DTSTART.
//
// List parts are nil when absent. Negative values count from the end
// (BYMONTHDAY=-1 is the last day of the month).
type Rule struct {
	Freq Frequency
	// Interval is the number of Freq periods between repeats; 0 and 1
	// both mean every period.
	Interval int
	// Count is the number of instances the rule makes (COUNT); 0 means
	// no limit. Count and Until must not both be set.
	Count int
	// Until is the last time an instance may start (UNTIL, inclusive);
	// the zero Time means no end. It is a DATE when the recurrence starts
	// on a date, floating when the start is floating, and UTC otherwise.
	Until Time
	// WeekStart is the first day of the week (WKST), which matters for
	// WEEKLY rules with an Interval over 1 or a BySetPos, and for
	// BYWEEKNO. The zero value is Monday; String leaves WKST out then.
	WeekStart WeekStart

	BySecond   []int // 0 to 60
	ByMinute   []int // 0 to 59
	ByHour     []int // 0 to 23
	ByDay      []WeekdayNum
	ByMonthDay []int // 1 to 31 or -31 to -1
	ByYearDay  []int // 1 to 366 or -366 to -1
	ByWeekNo   []int // 1 to 53 or -53 to -1 (YEARLY only)
	ByMonth    []int // 1 to 12
	BySetPos   []int // 1 to 366 or -366 to -1
}

// maxRuleList bounds each BYxxx list read from text. The largest useful
// list (every BYYEARDAY value or every numbered weekday) is under it.
const maxRuleList = 1024

// ParseRule parses an RRULE value such as
// "FREQ=MONTHLY;BYDAY=2TU;COUNT=10". Part names are read in any case
// and in any order; an "RRULE:" prefix is skipped. The rule is checked
// with Validate. RFC 7529 parts (RSCALE, SKIP) and unknown parts are
// errors.
func ParseRule(s string) (Rule, error) {
	if len(s) > 6 && strings.EqualFold(s[:6], "RRULE:") {
		s = s[6:]
	}
	var r Rule
	bad := func(msg string) (Rule, error) {
		return Rule{}, errors.New("ics: bad RRULE " + quote(s) + ": " + msg)
	}
	seen := map[string]bool{}
	for _, part := range strings.Split(s, ";") {
		if strings.TrimSpace(part) == "" {
			continue // a ";" too many, as some programs write
		}
		name, val, ok := strings.Cut(part, "=")
		if !ok {
			return bad("part " + quote(part) + " has no =")
		}
		name = strings.ToUpper(strings.TrimSpace(name))
		val = strings.TrimSpace(val)
		if seen[name] {
			return bad(name + " given twice")
		}
		seen[name] = true
		var err error
		switch name {
		case "FREQ":
			r.Freq = 0
			for f := Secondly; f <= Yearly; f++ {
				if strings.EqualFold(val, freqNames[f]) {
					r.Freq = f
				}
			}
			if r.Freq == 0 {
				return bad("unknown FREQ " + quote(val))
			}
		case "INTERVAL":
			r.Interval, err = ruleInt(val, 1, maxInterval)
		case "COUNT":
			r.Count, err = ruleInt(val, 1, maxInterval)
		case "UNTIL":
			if len(val) == 8 {
				var t time.Time
				t, err = ParseDate(val)
				r.Until = Time{Time: t, Date: true}
			} else {
				var t time.Time
				t, err = ParseDateTime(strings.ToUpper(val), time.UTC)
				r.Until = Time{Time: t, Floating: !strings.HasSuffix(strings.ToUpper(val), "Z")}
			}
		case "WKST":
			d, ok := parseDayName(val)
			if !ok {
				return bad("unknown WKST " + quote(val))
			}
			r.WeekStart = WeekStartOn(d)
		case "BYSECOND":
			r.BySecond, err = ruleInts(val, 0, 60, false)
		case "BYMINUTE":
			r.ByMinute, err = ruleInts(val, 0, 59, false)
		case "BYHOUR":
			r.ByHour, err = ruleInts(val, 0, 23, false)
		case "BYMONTHDAY":
			r.ByMonthDay, err = ruleInts(val, 1, 31, true)
		case "BYYEARDAY":
			r.ByYearDay, err = ruleInts(val, 1, 366, true)
		case "BYWEEKNO":
			r.ByWeekNo, err = ruleInts(val, 1, 53, true)
		case "BYMONTH":
			r.ByMonth, err = ruleInts(val, 1, 12, false)
		case "BYSETPOS":
			r.BySetPos, err = ruleInts(val, 1, 366, true)
		case "BYDAY":
			f := strings.Split(val, ",")
			if len(f) > maxRuleList {
				return bad("BYDAY list too long")
			}
			for _, v := range f {
				w, ok := parseWeekdayNum(strings.TrimSpace(v))
				if !ok {
					return bad("bad BYDAY entry " + quote(v))
				}
				r.ByDay = append(r.ByDay, w)
			}
		default:
			return bad("unsupported part " + quote(name))
		}
		if err != nil {
			return bad(name + ": " + err.Error())
		}
	}
	if err := r.Validate(); err != nil {
		return Rule{}, err
	}
	return r, nil
}

func ruleInt(s string, lo, hi int) (int, error) {
	n, err := strconv.Atoi(strings.TrimPrefix(s, "+"))
	if err != nil || n < lo || n > hi || s == "" || s[0] == '-' && lo > 0 {
		return 0, errors.New(quote(s) + " out of range")
	}
	return n, nil
}

func ruleInts(s string, lo, hi int, signed bool) ([]int, error) {
	f := strings.Split(s, ",")
	if len(f) > maxRuleList {
		return nil, errors.New("list too long")
	}
	out := make([]int, 0, len(f))
	for _, v := range f {
		v = strings.TrimSpace(v)
		n, err := strconv.Atoi(v)
		if err != nil || !inRange(n, lo, hi, signed) || strings.HasPrefix(v, "-") && !signed {
			return nil, errors.New(quote(v) + " out of range")
		}
		out = append(out, n)
	}
	return out, nil
}

func inRange(n, lo, hi int, signed bool) bool {
	if n >= lo && n <= hi {
		return true
	}
	return signed && n <= -lo && n >= -hi
}

func parseDayName(s string) (time.Weekday, bool) {
	for i, n := range dayNames {
		if strings.EqualFold(s, n) {
			return time.Weekday(i), true
		}
	}
	return 0, false
}

func parseWeekdayNum(s string) (WeekdayNum, bool) {
	if len(s) < 2 || len(s) > 5 {
		return WeekdayNum{}, false
	}
	d, ok := parseDayName(s[len(s)-2:])
	if !ok {
		return WeekdayNum{}, false
	}
	w := WeekdayNum{Day: d}
	if num := s[:len(s)-2]; num != "" {
		n, err := strconv.Atoi(num)
		if err != nil || n == 0 || n > 53 || n < -53 {
			return WeekdayNum{}, false
		}
		w.N = n
	}
	return w, true
}

// maxInterval keeps period arithmetic inside an int64; ParseRule reads
// no larger INTERVAL.
const maxInterval = 1<<31 - 1

// Validate reports whether r is a rule RFC 5545 allows: a Freq, values
// in range, an Interval of at most 2147483647, not both Count and Until, ordinals in ByDay only with
// MONTHLY or YEARLY (and not with ByWeekNo), ByMonthDay not with WEEKLY,
// ByYearDay not with DAILY, WEEKLY or MONTHLY, and ByWeekNo only with
// YEARLY.
func (r Rule) Validate() error {
	bad := func(msg string) error { return errors.New("ics: invalid RRULE: " + msg) }
	if r.Freq < Secondly || r.Freq > Yearly {
		return bad("no FREQ")
	}
	if r.Interval < 0 || r.Count < 0 {
		return bad("negative INTERVAL or COUNT")
	}
	if int64(r.Interval) > maxInterval {
		return bad("INTERVAL too large")
	}
	if r.Count > 0 && !r.Until.IsZero() {
		return bad("both COUNT and UNTIL")
	}
	if r.WeekStart >= badWeekStart {
		return bad("bad WKST")
	}
	lists := []struct {
		name   string
		v      []int
		lo, hi int
		signed bool
	}{
		{"BYSECOND", r.BySecond, 0, 60, false},
		{"BYMINUTE", r.ByMinute, 0, 59, false},
		{"BYHOUR", r.ByHour, 0, 23, false},
		{"BYMONTHDAY", r.ByMonthDay, 1, 31, true},
		{"BYYEARDAY", r.ByYearDay, 1, 366, true},
		{"BYWEEKNO", r.ByWeekNo, 1, 53, true},
		{"BYMONTH", r.ByMonth, 1, 12, false},
		{"BYSETPOS", r.BySetPos, 1, 366, true},
	}
	for _, l := range lists {
		for _, n := range l.v {
			if !inRange(n, l.lo, l.hi, l.signed) {
				return bad(l.name + " value " + strconv.Itoa(n) + " out of range")
			}
		}
	}
	for _, w := range r.ByDay {
		if w.Day < time.Sunday || w.Day > time.Saturday || w.N > 53 || w.N < -53 {
			return bad("BYDAY value " + w.String() + " out of range")
		}
		if w.N != 0 && (r.Freq != Monthly && r.Freq != Yearly || len(r.ByWeekNo) > 0) {
			return bad("numbered BYDAY " + w.String() + " needs FREQ=MONTHLY or YEARLY without BYWEEKNO")
		}
	}
	switch {
	case len(r.ByMonthDay) > 0 && r.Freq == Weekly:
		return bad("BYMONTHDAY with FREQ=WEEKLY")
	case len(r.ByYearDay) > 0 && (r.Freq == Daily || r.Freq == Weekly || r.Freq == Monthly):
		return bad("BYYEARDAY with FREQ=" + r.Freq.String())
	case len(r.ByWeekNo) > 0 && r.Freq != Yearly:
		return bad("BYWEEKNO without FREQ=YEARLY")
	}
	return nil
}

// String formats r as an RRULE value (without the "RRULE:" name), with
// the parts in a fixed order: FREQ, UNTIL or COUNT, INTERVAL (when over
// 1), the BYxxx parts and WKST (when not Monday). It does not validate r.
func (r Rule) String() string {
	var b strings.Builder
	b.WriteString("FREQ=" + r.Freq.String())
	if !r.Until.IsZero() {
		b.WriteString(";UNTIL=")
		switch {
		case r.Until.Date:
			b.WriteString(FormatDate(r.Until.Time))
		case r.Until.Floating:
			b.WriteString(r.Until.Time.Format("20060102T150405"))
		default:
			b.WriteString(FormatDateTime(r.Until.Time))
		}
	}
	if r.Count > 0 {
		b.WriteString(";COUNT=" + strconv.Itoa(r.Count))
	}
	if r.Interval > 1 {
		b.WriteString(";INTERVAL=" + strconv.Itoa(r.Interval))
	}
	list := func(name string, v []int) {
		if len(v) == 0 {
			return
		}
		b.WriteString(";" + name + "=")
		for i, n := range v {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString(strconv.Itoa(n))
		}
	}
	list("BYSECOND", r.BySecond)
	list("BYMINUTE", r.ByMinute)
	list("BYHOUR", r.ByHour)
	if len(r.ByDay) > 0 {
		b.WriteString(";BYDAY=")
		for i, w := range r.ByDay {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString(w.String())
		}
	}
	list("BYMONTHDAY", r.ByMonthDay)
	list("BYYEARDAY", r.ByYearDay)
	list("BYWEEKNO", r.ByWeekNo)
	list("BYMONTH", r.ByMonth)
	list("BYSETPOS", r.BySetPos)
	if r.WeekStart != 0 && r.WeekStart < badWeekStart {
		b.WriteString(";WKST=" + r.WeekStart.String())
	}
	return b.String()
}

// Rule reads the property (RRULE) as a recurrence rule.
func (p *Property) Rule() (Rule, error) {
	if p == nil {
		return Rule{}, ErrNoProperty
	}
	return ParseRule(strings.TrimSpace(p.Value))
}

// RuleProperty returns a property called name (normally RRULE) holding
// r as String writes it.
func RuleProperty(name string, r Rule) *Property {
	return &Property{Name: strings.ToUpper(name), Value: r.String()}
}

// sortedUnique returns the distinct values of v in ascending order.
func sortedUnique(v []int) []int {
	out := slices.Clone(v)
	slices.Sort(out)
	return slices.Compact(out)
}
