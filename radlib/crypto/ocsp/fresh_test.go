package ocsp

import (
	"errors"
	"math"
	"os"
	"strings"
	"testing"
	"time"
)

func TestCheckFresh(t *testing.T) {
	now := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	at := func(d time.Duration) time.Time { return now.Add(d) }
	const minute, day = time.Minute, 24 * time.Hour
	for _, c := range []struct {
		name       string
		this, next time.Time
		skew       time.Duration
		stale      string // part of the error, "" for fresh
	}{
		{"current", at(-day), at(day), 0, ""},
		{"no next update", at(-365 * day), time.Time{}, 0, ""},
		{"this update now", now, at(day), 0, ""},
		{"next update now", at(-day), now, 0, ""},
		{"expired", at(-2 * day), at(-time.Second), 0, "was due"},
		{"expired within skew", at(-2 * day), at(-4 * minute), 5 * minute, ""},
		{"expired at skew", at(-2 * day), at(-5 * minute), 5 * minute, ""},
		{"expired past skew", at(-2 * day), at(-5*minute - time.Second), 5 * minute, "was due"},
		{"future", at(time.Second), at(day), 0, "still to come"},
		{"future within skew", at(4 * minute), at(day), 5 * minute, ""},
		{"future past skew", at(5*minute + time.Second), at(day), 5 * minute, "still to come"},
		{"future, no next update", at(time.Hour), time.Time{}, 0, "still to come"},
		{"negative skew is none", at(-day), at(-time.Second), -time.Hour, "was due"},
		{"negative skew, current", at(-day), at(time.Second), -time.Hour, ""},
		{"next before this", at(-day), at(-2 * day), 3 * day, "before this one"},
		{"no this update", time.Time{}, at(day), 0, "no time"},
		{"largest skew", at(-day), at(-day), math.MaxInt64, ""},
		{"other zones", at(-time.Hour).In(time.FixedZone("", 5*3600)), at(time.Hour).In(time.FixedZone("", -8*3600)), 0, ""},
	} {
		err := (&Response{ThisUpdate: c.this, NextUpdate: c.next}).CheckFresh(now, c.skew)
		switch {
		case c.stale == "" && err != nil:
			t.Errorf("%s: %v", c.name, err)
		case c.stale != "" && !errors.Is(err, ErrStale):
			t.Errorf("%s: got %v, want ErrStale", c.name, err)
		case c.stale != "" && !strings.Contains(err.Error(), c.stale):
			t.Errorf("%s: %q does not say %q", c.name, err, c.stale)
		}
	}
	if err := (*Response)(nil).CheckFresh(now, 0); !errors.Is(err, ErrStale) {
		t.Errorf("nil Response: %v", err)
	}
	// The error names the time in UTC.
	r := &Response{ThisUpdate: at(-2 * day), NextUpdate: at(-day).In(time.FixedZone("", 3600))}
	if err := r.CheckFresh(now, 0); err == nil || !strings.Contains(err.Error(), "2026-02-28T12:00:00Z") {
		t.Errorf("error without the time: %v", err)
	}
}

// A parsed response is current at its own time and stale before and after.
func TestCheckFreshParsed(t *testing.T) {
	issuer, leaf := load(t, "ca.pem"), load(t, "revoked.pem")
	der, err := os.ReadFile("testdata/revoked.ocsp")
	if err != nil {
		t.Fatal(err)
	}
	r, err := ParseResponseForCert(der, leaf, issuer)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.CheckFresh(r.ThisUpdate, 0); err != nil {
		t.Errorf("at its own time: %v", err)
	}
	if err := r.CheckFresh(r.ThisUpdate.Add(-time.Hour), time.Minute); !errors.Is(err, ErrStale) {
		t.Errorf("an hour before it was made: %v", err)
	}
	if r.NextUpdate.IsZero() {
		t.Fatal("the test data has no next update")
	}
	if err := r.CheckFresh(r.NextUpdate.Add(time.Hour), time.Minute); !errors.Is(err, ErrStale) {
		t.Errorf("an hour after the next update: %v", err)
	}
}
