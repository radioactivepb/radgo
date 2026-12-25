package ics

import (
	"strings"
	"testing"
	"time"
	_ "time/tzdata"
)

func rruleNY(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

// rruleExpand expands start (a NY wall time 20060102T150405) with
// RRULE rule and returns at most n instances as NY wall times.
func rruleExpand(t *testing.T, start, rule string, ex []string, n int) []string {
	t.Helper()
	ny := rruleNY(t)
	st, err := ParseDateTime(start, ny)
	if err != nil {
		t.Fatal(err)
	}
	r, err := ParseRule(rule)
	if err != nil {
		t.Fatalf("%s: %v", rule, err)
	}
	rec := Recurrence{Start: Time{Time: st}, Rules: []Rule{r}}
	for _, e := range ex {
		et, err := ParseDateTime(e, ny)
		if err != nil {
			t.Fatal(err)
		}
		rec.Exceptions = append(rec.Exceptions, Time{Time: et})
	}
	var out []string
	for tm, err := range rec.Between(time.Time{}, time.Time{}, nil) {
		if err != nil {
			t.Fatalf("%s: %v", rule, err)
		}
		if tm.Time.Location() != ny {
			t.Fatalf("%s: instance in %v", rule, tm.Time.Location())
		}
		out = append(out, tm.Time.Format("20060102T150405"))
		if len(out) == n {
			break
		}
	}
	return out
}

// rruleDays builds NY wall times at 09:00 from "1997 0902 0903 1998 0101".
func rruleDays(s string) []string {
	var out []string
	year := ""
	for _, f := range strings.Fields(s) {
		if len(f) == 4 && (f[:2] == "19" || f[:2] == "20") {
			year = f
			continue
		}
		tod := "090000"
		if d, tm, ok := strings.Cut(f, "T"); ok {
			f, tod = d, tm
		}
		out = append(out, year+f+"T"+tod)
	}
	return out
}

// The examples of RFC 5545 3.8.5.3, all with DTSTART in America/New_York.
var rruleRFCCases = []struct {
	name, start, rule string
	ex                []string
	n                 int // instances to take; 0 means all
	want              string
}{
	{"daily count", "19970902T090000", "FREQ=DAILY;COUNT=10", nil, 0, "1997 0902 0903 0904 0905 0906 0907 0908 0909 0910 0911"},
	{"every other day", "19970902T090000", "FREQ=DAILY;INTERVAL=2", nil, 18, "1997 0902 0904 0906 0908 0910 0912 0914 0916 0918 0920 0922 0924 0926 0928 0930 1002 1004 1006"},
	{"every 10 days", "19970902T090000", "FREQ=DAILY;INTERVAL=10;COUNT=5", nil, 0, "1997 0902 0912 0922 1002 1012"},
	{"weekly count", "19970902T090000", "FREQ=WEEKLY;COUNT=10", nil, 0, "1997 0902 0909 0916 0923 0930 1007 1014 1021 1028 1104"},
	{"every other week", "19970902T090000", "FREQ=WEEKLY;INTERVAL=2;WKST=SU", nil, 13, "1997 0902 0916 0930 1014 1028 1111 1125 1209 1223 1998 0106 0120 0203 0217"},
	{"tue thu until", "19970902T090000", "FREQ=WEEKLY;UNTIL=19971007T000000Z;WKST=SU;BYDAY=TU,TH", nil, 0, "1997 0902 0904 0909 0911 0916 0918 0923 0925 0930 1002"},
	{"tue thu count", "19970902T090000", "FREQ=WEEKLY;COUNT=10;WKST=SU;BYDAY=TU,TH", nil, 0, "1997 0902 0904 0909 0911 0916 0918 0923 0925 0930 1002"},
	{"mo we fr every other week", "19970901T090000", "FREQ=WEEKLY;INTERVAL=2;UNTIL=19971224T000000Z;WKST=SU;BYDAY=MO,WE,FR", nil, 0,
		"1997 0901 0903 0905 0915 0917 0919 0929 1001 1003 1013 1015 1017 1027 1029 1031 1110 1112 1114 1124 1126 1128 1208 1210 1212 1222"},
	{"tu th every other week", "19970902T090000", "FREQ=WEEKLY;INTERVAL=2;COUNT=8;WKST=SU;BYDAY=TU,TH", nil, 0, "1997 0902 0904 0916 0918 0930 1002 1014 1016"},
	{"first friday", "19970905T090000", "FREQ=MONTHLY;COUNT=10;BYDAY=1FR", nil, 0, "1997 0905 1003 1107 1205 1998 0102 0206 0306 0403 0501 0605"},
	{"first friday until", "19970905T090000", "FREQ=MONTHLY;UNTIL=19971224T000000Z;BYDAY=1FR", nil, 0, "1997 0905 1003 1107 1205"},
	{"first and last sunday", "19970907T090000", "FREQ=MONTHLY;INTERVAL=2;COUNT=10;BYDAY=1SU,-1SU", nil, 0, "1997 0907 0928 1102 1130 1998 0104 0125 0301 0329 0503 0531"},
	{"second to last monday", "19970922T090000", "FREQ=MONTHLY;COUNT=6;BYDAY=-2MO", nil, 0, "1997 0922 1020 1117 1222 1998 0119 0216"},
	{"third to last day", "19970928T090000", "FREQ=MONTHLY;BYMONTHDAY=-3", nil, 6, "1997 0928 1029 1128 1229 1998 0129 0226"},
	{"2nd and 15th", "19970902T090000", "FREQ=MONTHLY;COUNT=10;BYMONTHDAY=2,15", nil, 0, "1997 0902 0915 1002 1015 1102 1115 1202 1215 1998 0102 0115"},
	{"first and last day", "19970930T090000", "FREQ=MONTHLY;COUNT=10;BYMONTHDAY=1,-1", nil, 0, "1997 0930 1001 1031 1101 1130 1201 1231 1998 0101 0131 0201"},
	{"every 18 months", "19970910T090000", "FREQ=MONTHLY;INTERVAL=18;COUNT=10;BYMONTHDAY=10,11,12,13,14,15", nil, 0, "1997 0910 0911 0912 0913 0914 0915 1999 0310 0311 0312 0313"},
	{"tuesdays every other month", "19970902T090000", "FREQ=MONTHLY;INTERVAL=2;BYDAY=TU", nil, 18, "1997 0902 0909 0916 0923 0930 1104 1111 1118 1125 1998 0106 0113 0120 0127 0303 0310 0317 0324 0331"},
	{"june and july", "19970610T090000", "FREQ=YEARLY;COUNT=10;BYMONTH=6,7", nil, 0, "1997 0610 0710 1998 0610 0710 1999 0610 0710 2000 0610 0710 2001 0610 0710"},
	{"jan feb mar every other year", "19970310T090000", "FREQ=YEARLY;INTERVAL=2;COUNT=10;BYMONTH=1,2,3", nil, 0, "1997 0310 1999 0110 0210 0310 2001 0110 0210 0310 2003 0110 0210 0310"},
	{"year days every third year", "19970101T090000", "FREQ=YEARLY;INTERVAL=3;COUNT=10;BYYEARDAY=1,100,200", nil, 0, "1997 0101 0410 0719 2000 0101 0409 0718 2003 0101 0410 0719 2006 0101"},
	{"20th monday", "19970519T090000", "FREQ=YEARLY;BYDAY=20MO", nil, 3, "1997 0519 1998 0518 1999 0517"},
	{"monday of week 20", "19970512T090000", "FREQ=YEARLY;BYWEEKNO=20;BYDAY=MO", nil, 3, "1997 0512 1998 0511 1999 0517"},
	{"thursdays in march", "19970313T090000", "FREQ=YEARLY;BYMONTH=3;BYDAY=TH", nil, 11, "1997 0313 0320 0327 1998 0305 0312 0319 0326 1999 0304 0311 0318 0325"},
	{"thursdays in summer", "19970605T090000", "FREQ=YEARLY;BYDAY=TH;BYMONTH=6,7,8", nil, 39,
		"1997 0605 0612 0619 0626 0703 0710 0717 0724 0731 0807 0814 0821 0828 1998 0604 0611 0618 0625 0702 0709 0716 0723 0730 0806 0813 0820 0827 1999 0603 0610 0617 0624 0701 0708 0715 0722 0729 0805 0812 0819 0826"},
	{"friday 13th", "19970902T090000", "FREQ=MONTHLY;BYDAY=FR;BYMONTHDAY=13", []string{"19970902T090000"}, 5, "1998 0213 0313 1113 1999 0813 2000 1013"},
	{"saturday after first sunday", "19970913T090000", "FREQ=MONTHLY;BYDAY=SA;BYMONTHDAY=7,8,9,10,11,12,13", nil, 10, "1997 0913 1011 1108 1213 1998 0110 0207 0307 0411 0509 0613"},
	{"election day", "19961105T090000", "FREQ=YEARLY;INTERVAL=4;BYMONTH=11;BYDAY=TU;BYMONTHDAY=2,3,4,5,6,7,8", nil, 3, "1996 1105 2000 1107 2004 1102"},
	{"third tu we th", "19970904T090000", "FREQ=MONTHLY;COUNT=3;BYDAY=TU,WE,TH;BYSETPOS=3", nil, 0, "1997 0904 1007 1106"},
	{"second to last weekday", "19970929T090000", "FREQ=MONTHLY;BYDAY=MO,TU,WE,TH,FR;BYSETPOS=-2", nil, 7, "1997 0929 1030 1127 1230 1998 0129 0226 0330"},
	// The RFC lists 15:00 too, but 17:00Z is 13:00 EDT, so UNTIL ends
	// the rule at 12:00 (as libical and python-dateutil also give).
	{"every 3 hours", "19970902T090000", "FREQ=HOURLY;INTERVAL=3;UNTIL=19970902T170000Z", nil, 0, "1997 0902T090000 0902T120000"},
	{"every 3 hours to 17:00 local", "19970902T090000", "FREQ=HOURLY;INTERVAL=3;UNTIL=19970902T210000Z", nil, 0, "1997 0902T090000 0902T120000 0902T150000"},
	{"every 15 minutes", "19970902T090000", "FREQ=MINUTELY;INTERVAL=15;COUNT=6", nil, 0, "1997 0902T090000 0902T091500 0902T093000 0902T094500 0902T100000 0902T101500"},
	{"every 90 minutes", "19970902T090000", "FREQ=MINUTELY;INTERVAL=90;COUNT=4", nil, 0, "1997 0902T090000 0902T103000 0902T120000 0902T133000"},
	{"wkst mo", "19970805T090000", "FREQ=WEEKLY;INTERVAL=2;COUNT=4;BYDAY=TU,SU;WKST=MO", nil, 0, "1997 0805 0810 0819 0824"},
	{"wkst su", "19970805T090000", "FREQ=WEEKLY;INTERVAL=2;COUNT=4;BYDAY=TU,SU;WKST=SU", nil, 0, "1997 0805 0817 0819 0831"},
	{"invalid dates skipped", "20070115T090000", "FREQ=MONTHLY;BYMONTHDAY=15,30;COUNT=5", nil, 0, "2007 0115 0130 0215 0315 0330"},
}

func TestRuleRFC5545Examples(t *testing.T) {
	for _, c := range rruleRFCCases {
		t.Run(c.name, func(t *testing.T) {
			want := rruleDays(c.want)
			n := c.n
			if n == 0 {
				n = len(want) + 5 // make sure the rule ends
			}
			got := rruleExpand(t, c.start, c.rule, c.ex, n)
			if strings.Join(got, " ") != strings.Join(want, " ") {
				t.Errorf("%s\n got %v\nwant %v", c.rule, got, want)
			}
		})
	}
}

// RFC 5545 examples given as a count and the ends of the list.
func TestRuleRFC5545Long(t *testing.T) {
	for _, c := range []struct {
		start, rule  string
		n            int
		first, last  string
		eachWeekdays bool
	}{
		{"19970902T090000", "FREQ=DAILY;UNTIL=19971224T000000Z", 113, "19970902T090000", "19971223T090000", false},
		{"19980101T090000", "FREQ=YEARLY;UNTIL=20000131T140000Z;BYMONTH=1;BYDAY=SU,MO,TU,WE,TH,FR,SA", 93, "19980101T090000", "20000131T090000", false},
		{"19980101T090000", "FREQ=DAILY;UNTIL=20000131T140000Z;BYMONTH=1", 93, "19980101T090000", "20000131T090000", false},
		{"19970902T090000", "FREQ=WEEKLY;UNTIL=19971224T000000Z", 17, "19970902T090000", "19971223T090000", false},
		{"19970902T090000", "FREQ=DAILY;BYHOUR=9,10,11,12,13,14,15,16;BYMINUTE=0,20,40", 48, "19970902T090000", "19970903T164000", false},
		{"19970902T090000", "FREQ=MINUTELY;INTERVAL=20;BYHOUR=9,10,11,12,13,14,15,16", 48, "19970902T090000", "19970903T164000", false},
	} {
		got := rruleExpand(t, c.start, c.rule, nil, 200)
		if c.n == 48 {
			got = got[:min(len(got), 48)]
		}
		if len(got) != c.n || got[0] != c.first || got[len(got)-1] != c.last {
			t.Errorf("%s: got %d instances %s..%s, want %d %s..%s", c.rule, len(got), got[0], got[len(got)-1], c.n, c.first, c.last)
		}
	}
}
