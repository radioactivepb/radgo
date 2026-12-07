package locale

import (
	"strconv"
	"time"
)

// WeekInfo is a locale's calendar week convention (CLDR weekData), as
// returned by ECMA-402 Intl.Locale.prototype.getWeekInfo.
type WeekInfo struct {
	FirstDay    time.Weekday   // first day of the week
	Weekend     []time.Weekday // weekend days in week order from Monday, as in ECMA-402
	MinimalDays int            // days the first week of a year must have (1 to 7)
}

var weekdays = map[string]time.Weekday{
	"sun": time.Sunday, "mon": time.Monday, "tue": time.Tuesday, "wed": time.Wednesday,
	"thu": time.Thursday, "fri": time.Friday, "sat": time.Saturday,
}

// WeekInfo returns the week convention of t. The region comes from the
// "rg" keyword when it is valid, then the region subtag, then the likely
// region of the language (Maximize), and falls back to the world ("001")
// data, as ICU does. A valid "fw" keyword overrides the first day. Pass a
// canonical tag (Canonical) to match Intl, which canonicalizes first.
func (t Tag) WeekInfo() WeekInfo {
	load()
	region := t.weekRegion()
	get := func(field string) string {
		if v, ok := data.week[field][region]; ok {
			return v
		}
		return data.week[field]["001"]
	}
	w := WeekInfo{FirstDay: weekdays[get("firstDay")], MinimalDays: 1}
	if n, err := strconv.Atoi(get("minDays")); err == nil && n >= 1 && n <= 7 {
		w.MinimalDays = n
	}
	if fw, ok := t.Keyword("fw"); ok {
		if d, ok := weekdays[fw]; ok {
			w.FirstDay = d
		}
	}
	start, end := weekdays[get("weekendStart")], weekdays[get("weekendEnd")]
	in := func(d time.Weekday) bool {
		if start <= end {
			return d >= start && d <= end
		}
		return d >= start || d <= end
	}
	for i := 1; i <= 7; i++ { // Monday first, Sunday last
		if d := time.Weekday(i % 7); in(d) {
			w.Weekend = append(w.Weekend, d)
		}
	}
	return w
}

// weekRegion is the region used for supplemental data lookups, as ICU's
// ulocimp_getRegionForSupplementalData with inferRegion: a valid "rg"
// keyword, then the region subtag, then a valid "sd" keyword, then the
// likely region.
func (t Tag) weekRegion() string {
	if r := t.keyRegion("rg"); r != "" {
		return r
	}
	if t.Region != "" {
		return t.Region
	}
	if r := t.keyRegion("sd"); r != "" {
		return r
	}
	if m, err := t.Maximize(); err == nil && m.Region != "" {
		return m.Region
	}
	return "001"
}

// keyRegion reads a subdivision keyword ("uszzzz", "gbsct") as ICU does:
// 3 to 6 characters starting with a two-letter region ICU knows. ICU
// stores a keyword without a value as "yes", so a bare "-u-rg" means
// Yemen there; that is kept, to match Intl.
func (t Tag) keyRegion(key string) string {
	v, ok := t.Keyword(key)
	if !ok {
		return ""
	}
	if v == "" {
		v = "yes"
	}
	if len(v) < 3 || len(v) > 6 {
		return ""
	}
	a, b := v[0]|0x20, v[1]|0x20
	if a < 'a' || a > 'z' || b < 'a' || b > 'z' {
		return ""
	}
	i := int(a-'a')*26 + int(b-'a')
	if icuRegions[i/32]&(1<<(i%32)) == 0 {
		return ""
	}
	return string([]byte{a - 0x20, b - 0x20})
}

// icuRegions is ICU 78's RegionValidateMap (loclikely.cpp): bit
// (A-'A')*26+(B-'A') is set for each valid two-letter region AB.
var icuRegions = [22]uint32{
	0xeedf597c, 0xdeddbdef, 0x15943f3f, 0x0e00d580,
	0xb0095c00, 0x0015fb9f, 0x781c068d, 0x0340400f,
	0xf42b1d00, 0xfd4f8141, 0x25d7fffc, 0x0100084b,
	0x538f3c40, 0x40000001, 0xfdf15100, 0x9fbb7ae7,
	0x0410419a, 0x00408557, 0x00004002, 0x00100001,
	0x00400408, 0x00000001,
}
