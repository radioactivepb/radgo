package feed

import (
	"strings"
	"time"
)

// zoneOffsets are the time zone names found in feed dates, in seconds
// east of UTC. RFC 822 defines UT, GMT, Z and the North American zones;
// the rest are common in the wild. Ambiguous names take their most
// common meaning in feeds (IST is India).
var zoneOffsets = map[string]int{
	"UT": 0, "UTC": 0, "GMT": 0, "Z": 0, "WET": 0,
	"EST": -5 * 3600, "EDT": -4 * 3600, "CST": -6 * 3600, "CDT": -5 * 3600,
	"MST": -7 * 3600, "MDT": -6 * 3600, "PST": -8 * 3600, "PDT": -7 * 3600,
	"AKST": -9 * 3600, "AKDT": -8 * 3600, "HST": -10 * 3600,
	"AST": -4 * 3600, "ADT": -3 * 3600, "NST": -3*3600 - 1800, "NDT": -2*3600 - 1800,
	"BST": 3600, "IST": 5*3600 + 1800, "CET": 3600, "CEST": 2 * 3600, "MET": 3600, "MEST": 2 * 3600,
	"WEST": 3600, "EET": 2 * 3600, "EEST": 3 * 3600, "MSK": 3 * 3600,
	"JST": 9 * 3600, "KST": 9 * 3600, "HKT": 8 * 3600, "SGT": 8 * 3600, "AWST": 8 * 3600,
	"ACST": 9*3600 + 1800, "ACDT": 10*3600 + 1800, "AEST": 10 * 3600, "AEDT": 11 * 3600,
	"NZST": 12 * 3600, "NZDT": 13 * 3600,
}

// isoLayouts are tried for dates that start with a four-digit year.
// time.Parse accepts a fraction of a second after the seconds even when
// the layout has none.
var isoLayouts = []string{
	"2006-01-02T15:04:05Z07:00",
	"2006-01-02T15:04:05Z0700",
	"2006-01-02T15:04:05Z07",
	"2006-01-02T15:04Z07:00",
	"2006-01-02T15:04:05",
	"2006-01-02T15:04",
	"2006-01-02 15:04:05Z07:00",
	"2006-01-02 15:04:05 Z07:00",
	"2006-01-02 15:04:05Z0700",
	"2006-01-02 15:04:05 -0700",
	"2006-01-02 15:04:05",
	"2006-01-02 15:04",
	"2006-01-02",
	"2006-01",
	"20060102T150405Z0700",
	"20060102",
	"2006/01/02 15:04:05",
	"2006/01/02",
}

// rfc822Layouts are tried after the weekday is removed and a zone name
// replaced by a numeric offset.
var rfc822Layouts = []string{
	"2 Jan 2006 15:04:05 -0700",
	"2 Jan 2006 15:04 -0700",
	"2 Jan 06 15:04:05 -0700",
	"2 Jan 06 15:04 -0700",
	"2 Jan 2006 15:04:05 -07:00",
	"2 Jan 2006 15:04:05",
	"2 Jan 2006 15:04",
	"2 Jan 2006",
	"2 January 2006 15:04:05 -0700",
	"2 January 2006 15:04 -0700",
	"2 January 2006 15:04:05",
	"2 January 2006",
	"Jan 2 2006 15:04:05 -0700",
	"Jan 2 2006 15:04:05",
	"Jan 2 15:04:05 2006 -0700",
	"Jan 2 15:04:05 2006",
	"Jan 2 2006",
	"January 2 2006 15:04:05 -0700",
	"January 2 2006 15:04:05",
	"January 2 2006",
	"2-Jan-2006 15:04:05 -0700",
	"02-Jan-2006 15:04:05 -0700",
	"2-Jan-06 15:04:05 -0700",
	"2 Jan 2006 03:04:05 PM -0700",
	"2 Jan 2006 03:04 PM -0700",
}

// maxDateLength bounds the work ParseDate does on hostile input; no
// date form it knows is this long.
const maxDateLength = 64

// ParseDate reads a date as feeds write it: RFC 822 and RFC 1123
// (two- or four-digit years, with or without the weekday or seconds,
// numeric offsets or zone names such as GMT, EST or CEST), RFC 3339 and
// ISO 8601 forms (with "T" or a space, with or without seconds, fraction
// or offset), and a few other common forms ("January 2, 2006"). A date
// without a zone, or with a zone name it does not know, is taken as
// UTC. ok is false when s matches none of
// them.
func ParseDate(s string) (t time.Time, ok bool) {
	s = strings.TrimSpace(s)
	if s == "" || len(s) > maxDateLength {
		return time.Time{}, false
	}
	if len(s) >= 8 && isDigits(s[:4]) {
		iso := s
		if strings.HasSuffix(iso, "z") {
			iso = iso[:len(iso)-1] + "Z"
		}
		if len(iso) > 10 && iso[10] == 't' {
			iso = iso[:10] + "T" + iso[11:]
		}
		for _, l := range isoLayouts {
			if t, err := time.Parse(l, iso); err == nil {
				return t, true
			}
		}
	}
	var f []string
	for _, w := range strings.Fields(strings.ReplaceAll(s, ",", " ")) {
		if w = strings.TrimSuffix(w, "."); w != "" { // "Sept." and "Jan."
			f = append(f, w)
		}
	}
	// Drop a leading weekday ("Mon", "Monday", "Tues").
	if len(f) > 0 && len(f[0]) >= 3 && isLetters(f[0]) && monthNumber(f[0]) == 0 {
		f = f[1:]
	}
	if len(f) == 0 {
		return time.Time{}, false
	}
	for i, w := range f {
		// "Sept" and "June" style month names.
		if m := monthNumber(w); m != 0 {
			f[i] = time.Month(m).String()[:3]
		}
	}
	// A zone name becomes an offset; a trailing "(EST)" comment goes.
	if last := f[len(f)-1]; strings.HasPrefix(last, "(") && strings.HasSuffix(last, ")") && len(f) > 1 {
		f = f[:len(f)-1]
	}
	if last := strings.ToUpper(f[len(f)-1]); isLetters(last) && monthNumber(last) == 0 && last != "AM" && last != "PM" {
		off, known := zoneOffsets[last]
		if !known && len(last) > 4 {
			return time.Time{}, false
		}
		// Unknown names and military letters count as UTC (RFC 1123
		// says to treat the letters as -0000).
		f[len(f)-1] = formatOffset(off)
	} else if strings.HasPrefix(last, "GMT") || strings.HasPrefix(last, "UTC") {
		// "GMT+2", "UTC-05:00"
		f[len(f)-1] = "+0000"
		if len(last) > 3 {
			off, ok := parseOffset(last[3:])
			if !ok {
				return time.Time{}, false
			}
			f[len(f)-1] = formatOffset(off)
		}
	}
	norm := strings.Join(f, " ")
	for _, l := range rfc822Layouts {
		if t, err := time.Parse(l, norm); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// parseOffset reads "+2", "+02", "-0530" or "+05:30" as seconds.
func parseOffset(s string) (int, bool) {
	if len(s) < 2 || (s[0] != '+' && s[0] != '-') {
		return 0, false
	}
	d := strings.Replace(s[1:], ":", "", 1)
	if !isDigits(d) || len(d) > 4 {
		return 0, false
	}
	h, m := 0, 0
	switch len(d) {
	case 1, 2:
		h = atoi(d)
	case 3:
		h, m = atoi(d[:1]), atoi(d[1:])
	case 4:
		h, m = atoi(d[:2]), atoi(d[2:])
	}
	if h > 14 || m > 59 {
		return 0, false
	}
	off := h*3600 + m*60
	if s[0] == '-' {
		off = -off
	}
	return off, true
}

func formatOffset(sec int) string {
	sign := byte('+')
	if sec < 0 {
		sign, sec = '-', -sec
	}
	h, m := sec/3600, sec%3600/60
	return string([]byte{sign, byte('0' + h/10), byte('0' + h%10), byte('0' + m/10), byte('0' + m%10)})
}

// monthNumber returns 1-12 for an English month name or abbreviation
// (at least three letters), else 0.
func monthNumber(w string) int {
	if len(w) < 3 {
		return 0
	}
	lw := strings.ToLower(w)
	for m := time.January; m <= time.December; m++ {
		name := strings.ToLower(m.String())
		if strings.HasPrefix(name, lw) || (len(lw) == 4 && lw == "sept" && m == time.September) {
			return int(m)
		}
	}
	return 0
}

func isDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return s != ""
}

func isLetters(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i] | 0x20
		if c < 'a' || c > 'z' {
			return false
		}
	}
	return s != ""
}
