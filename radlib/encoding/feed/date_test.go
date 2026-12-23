package feed

import (
	"testing"
	"time"
)

func TestFeedParseDate(t *testing.T) {
	for in, want := range map[string]string{
		"Fri, 18 Dec 2026 09:30:00 GMT":         "2026-12-18T09:30:00Z",
		"Fri, 18 Dec 2026 09:30:00 +0100":       "2026-12-18T08:30:00Z",
		"Fri, 18 Dec 2026 09:30:00 +01:00":      "2026-12-18T08:30:00Z",
		"18 Dec 2026 09:30 EST":                 "2026-12-18T14:30:00Z",
		"Fri, 18 Dec 26 09:30:00 PDT":           "2026-12-18T16:30:00Z",
		"Friday, 18 December 2026 09:30:00 Z":   "2026-12-18T09:30:00Z",
		"Fri, 18 Dec 2026 09:30:00 CEST":        "2026-12-18T07:30:00Z",
		"Fri, 18 Dec 2026 09:30:00 XYZ":         "2026-12-18T09:30:00Z",
		"Fri, 18 Dec 2026 09:30:00 A":           "2026-12-18T09:30:00Z",
		"Fri, 18 Dec 2026 09:30:00 GMT+2":       "2026-12-18T07:30:00Z",
		"Fri, 18 Dec 2026 09:30:00 -0500 (EST)": "2026-12-18T14:30:00Z",
		"Thu, 3 Sept. 2026 1:02:03 +0000":       "2026-09-03T01:02:03Z",
		"Mon, 6 jun 2026 12:00:00 gmt":          "2026-06-06T12:00:00Z",
		"18 Dec 2026":                           "2026-12-18T00:00:00Z",
		"December 18, 2026":                     "2026-12-18T00:00:00Z",
		"Dec 18 2026 09:30:00":                  "2026-12-18T09:30:00Z",
		"2026-12-18T09:30:00Z":                  "2026-12-18T09:30:00Z",
		"2026-12-18t09:30:00z":                  "2026-12-18T09:30:00Z",
		"2026-12-18T09:30:00.123456+02:00":      "2026-12-18T07:30:00.123456Z",
		"2026-12-18T09:30:00+0200":              "2026-12-18T07:30:00Z",
		"2026-12-18T09:30+02:00":                "2026-12-18T07:30:00Z",
		"2026-12-18T09:30:00":                   "2026-12-18T09:30:00Z",
		"2026-12-18 09:30:00":                   "2026-12-18T09:30:00Z",
		"2026-12-18 09:30:00 -0700":             "2026-12-18T16:30:00Z",
		"2026-12-18":                            "2026-12-18T00:00:00Z",
		"  2026-12-18  ":                        "2026-12-18T00:00:00Z",
		"20261218":                              "2026-12-18T00:00:00Z",
		"Wednesday, 02-Dec-26 10:00:00 GMT":     "2026-12-02T10:00:00Z",
	} {
		got, ok := ParseDate(in)
		w, _ := time.Parse(time.RFC3339Nano, want)
		if !ok || !got.Equal(w) {
			t.Errorf("ParseDate(%q) = %v, %v; want %v", in, got, ok, w)
		}
	}
	// A few zone names, pinned to their offsets.
	for zone, want := range map[string]string{
		"UT":   "2026-12-18T09:30:00Z",
		"EDT":  "2026-12-18T13:30:00Z",
		"AKST": "2026-12-18T18:30:00Z",
		"NST":  "2026-12-18T13:00:00Z",
		"BST":  "2026-12-18T08:30:00Z",
		"IST":  "2026-12-18T04:00:00Z",
		"MSK":  "2026-12-18T06:30:00Z",
		"JST":  "2026-12-18T00:30:00Z",
		"ACDT": "2026-12-17T23:00:00Z",
		"NZDT": "2026-12-17T20:30:00Z",
		"QQQ":  "2026-12-18T09:30:00Z", // unknown: UTC
	} {
		in := "Fri, 18 Dec 2026 09:30:00 " + zone
		got, ok := ParseDate(in)
		w, _ := time.Parse(time.RFC3339, want)
		if !ok || !got.Equal(w) {
			t.Errorf("ParseDate(%q) = %v, %v; want %v", in, got, ok, w)
		}
	}
	for _, in := range []string{"", "yesterday", "Fri, 32 Dec 2026", "2026-13-01", "12/18/2026",
		"Fri, 18 Dec 2026 09:30:00 Pacific", "Fri,", ".", "2026-12-18T09:30:00Z" + string(make([]byte, 64))} {
		if got, ok := ParseDate(in); ok {
			t.Errorf("ParseDate(%q) = %v, want failure", in, got)
		}
	}
}
