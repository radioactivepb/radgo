package vt

import "testing"

// Hostile parameters must not take long or allocate without bound.
func TestHostileParameters(t *testing.T) {
	cases := []string{
		"\x1b[999999999b",   // REP
		"a\x1b[2147483647b", // REP, max int32
		"\x1b[999999999@", "\x1b[999999999P", "\x1b[999999999L", "\x1b[999999999M",
		"\x1b[999999999S", "\x1b[999999999T", "\x1b[999999999I", "\x1b[999999999Z",
		"\x1b[999999999X", "\x1b[999999999;999999999H", "\x1b[999999999E",
		"\x1b[1;999999999r\x1b[999999999S",
		"\x1b[" + string(make([]byte, 0)) + "1;1;1;1;1;1;1;1;1;1;1;1;1;1;1;1;1;1;1;1;1;1;1;1;1;1;1;1;1;1;1;1;1;1;1m",
		"\x1bP\"1;1;99999;99999q#0~\x1b\\",          // sixel raster attributes
		"\x1bPq#0!999999999~\x1b\\",                 // sixel repeat
		"\x1bPq" + repeat("-", 200000) + "~\x1b\\",  // sixel: many bands
		"\x1b_Ga=T,f=24,s=99999,v=99999;AAAA\x1b\\", // kitty: claims a huge image
		"\x1b_Ga=p,i=1,c=999999,r=999999\x1b\\",
		"\x1b[18t\x1b[14t\x1b[16t\x1b[c\x1b[>c\x1b[6n\x1b[5n",
	}
	for _, c := range cases {
		s := NewScreen(80, 24, &Options{OnReply: func([]byte) {}})
		s.SetScrollback(1000)
		// No wall-clock bound (#143): work that does not end shows as
		// the test binary's timeout, and the limits are checked by count
		// in limits_test.go.
		s.Write([]byte(c))
		s.Images(0)
		if s.HistoryLen() > 1000 {
			t.Errorf("%q: %d lines of history", c[:min(len(c), 40)], s.HistoryLen())
		}
	}
}

func repeat(s string, n int) string {
	b := make([]byte, 0, len(s)*n)
	for i := 0; i < n; i++ {
		b = append(b, s...)
	}
	return string(b)
}
