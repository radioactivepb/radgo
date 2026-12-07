package altsvc

import (
	"reflect"
	"testing"
	"time"
)

func TestParse(t *testing.T) {
	d := DefaultMaxAge
	cases := []struct {
		in    string
		want  []Service
		clear bool
		err   bool
	}{
		// RFC 7838 examples.
		{in: `h2=":8000"`, want: []Service{{"h2", "", 8000, d, false}}},
		{in: `h2="new.example.org:80"`, want: []Service{{"h2", "new.example.org", 80, d, false}}},
		{in: `h2="new.example.org:80"; ma=600`, want: []Service{{"h2", "new.example.org", 80, 600 * time.Second, false}}},
		{in: `h2="alt.example.com:8000", h2=":443"`, want: []Service{{"h2", "alt.example.com", 8000, d, false}, {"h2", "", 443, d, false}}},
		{in: `h2=":443"; ma=2592000; persist=1`, want: []Service{{"h2", "", 443, 2592000 * time.Second, true}}},
		{in: `w%3D%3Dx=":443"`, want: []Service{{"w==x", "", 443, d, false}}},
		{in: `clear`, clear: true},
		{in: ` Clear `, clear: true},
		// What servers send today.
		{in: `h3=":443"; ma=86400, h3-29=":443"; ma=86400`, want: []Service{{"h3", "", 443, d, false}, {"h3-29", "", 443, d, false}}},
		{in: `h3="[2001:db8::1]:8443"`, want: []Service{{"h3", "[2001:db8::1]", 8443, d, false}}},
		// Bad alternatives are skipped.
		{in: `h3=":0", h3=":443"`, want: []Service{{"h3", "", 443, d, false}}},
		{in: `h3=443, h2=":443"; ma="60"`, want: []Service{{"h2", "", 443, time.Minute, false}}},
		{in: `h3=":443"; ma=x, h3="a:b:1", h2=":1"`, want: []Service{{"h2", "", 1, d, false}}},
		{in: `garbage`, err: true},
		{in: `h3=":443`, err: true},
		{in: `h3=":99999"`, err: true},
	}
	for _, c := range cases {
		got, clear, err := Parse(c.in)
		if (err != nil) != c.err || clear != c.clear || !reflect.DeepEqual(got, c.want) {
			t.Errorf("Parse(%q) = %v, %v, %v; want %v, %v, err=%v", c.in, got, clear, err, c.want, c.clear, c.err)
		}
	}
}

func TestFormatRoundTrip(t *testing.T) {
	in := []Service{{"h3", "", 443, time.Hour, true}, {"w==x", "alt", 1, DefaultMaxAge, false}}
	s := Format(in)
	got, _, err := Parse(s)
	if err != nil || !reflect.DeepEqual(got, in) {
		t.Fatalf("%q -> %v %v", s, got, err)
	}
}

func TestCache(t *testing.T) {
	var c Cache
	now := time.Unix(1e9, 0)
	o := "https://example.com:443"
	c.Store(o, `h3=":443"; ma=60, h2="alt.example.com:443"`, now)
	if es := c.Lookup(o, "h3", now); len(es) != 1 || es[0].Port != 443 {
		t.Fatalf("lookup: %v", es)
	}
	if es := c.Lookup(o, "", now); len(es) != 2 {
		t.Fatalf("lookup all: %v", es)
	}
	// Expiry.
	if es := c.Lookup(o, "h3", now.Add(61*time.Second)); len(es) != 0 {
		t.Fatalf("expired entry returned: %v", es)
	}
	c.Store(o, `h3=":443"`, now)
	svc := c.Lookup(o, "h3", now)[0].Service
	c.MarkBroken(o, svc, now)
	if es := c.Lookup(o, "h3", now.Add(time.Minute)); len(es) != 0 {
		t.Fatal("broken alternative returned")
	}
	if es := c.Lookup(o, "h3", now.Add(6*time.Minute)); len(es) != 1 {
		t.Fatal("broken alternative not retried after 5 minutes")
	}
	c.MarkBroken(o, svc, now)
	if es := c.Lookup(o, "h3", now.Add(6*time.Minute)); len(es) != 0 {
		t.Fatal("second failure should back off 10 minutes")
	}
	c.MarkWorking(o, svc)
	if es := c.Lookup(o, "h3", now); len(es) != 1 {
		t.Fatal("MarkWorking")
	}
	c.Store(o, "clear", now)
	if es := c.Lookup(o, "", now); len(es) != 0 {
		t.Fatal("clear")
	}
	c.MaxOrigins = 2
	for i, h := range []string{"a", "b", "c"} {
		c.Store("https://"+h, `h3=":443"; ma=`+string(rune('1'+i)), now)
	}
	if len(c.entries) != 2 || c.entries["https://a"] != nil {
		t.Fatalf("eviction kept %v", c.entries)
	}
}

func FuzzParse(f *testing.F) {
	f.Add(`h3=":443"; ma=86400, h3-29=":443"; persist=1`)
	f.Add(`w%3D%3Dx="a\"b:1"`)
	f.Fuzz(func(t *testing.T, s string) {
		svcs, _, err := Parse(s)
		if err != nil {
			return
		}
		again, _, err := Parse(Format(svcs))
		if len(svcs) > 0 && (err != nil || !reflect.DeepEqual(again, svcs)) {
			t.Fatalf("round trip %q: %v -> %q -> %v %v", s, svcs, Format(svcs), again, err)
		}
	})
}
