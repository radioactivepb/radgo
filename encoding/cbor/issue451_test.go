package cbor

import (
	"testing"
	"time"
)

// TestIssue451TimeRoundTrip checks what the documentation promises for
// time.Time: the default tag 1 float keeps the time to within a
// microsecond, TimeRFC3339 keeps every digit, and a zone offset with
// seconds is written in UTC so the instant is kept.
func TestIssue451TimeRoundTrip(t *testing.T) {
	in := time.Date(2026, 12, 17, 10, 0, 0, 123456789, time.UTC)
	b, err := Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var out time.Time
	if err := Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	if d := out.Sub(in); d < -time.Microsecond || d > time.Microsecond {
		t.Errorf("tag 1: %v -> %v", in, out)
	}
	lmt := time.Date(1900, 1, 1, 0, 0, 0, 5, time.FixedZone("LMT", 561))
	for _, tc := range []struct {
		in   time.Time
		want string
	}{
		{in, "2026-12-17T10:00:00.123456789Z"},
		{lmt, "1899-12-31T23:50:39.000000005Z"},
		{time.Date(2026, 1, 1, 0, 0, 0, 0, time.FixedZone("", 5*3600+45*60)), "2026-01-01T00:00:00+05:45"},
	} {
		b, err := EncOptions{TimeRFC3339: true, TimeUntagged: true}.Marshal(tc.in)
		if err != nil {
			t.Fatal(err)
		}
		var s string
		if err := Unmarshal(b, &s); err != nil || s != tc.want {
			t.Errorf("%v: wrote %q, want %q (%v)", tc.in, s, tc.want, err)
		}
		if err := Unmarshal(b, &out); err != nil || !out.Equal(tc.in) {
			t.Errorf("%v -> %v, %v", tc.in, out, err)
		}
	}
}
