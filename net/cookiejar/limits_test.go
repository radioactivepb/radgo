package cookiejar

import (
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestNegativeLimitsMeanNoLimit is issue #108 (DECISIONS.md, 2026-12-09):
// zero MaxCookies and MaxPerSite mean the defaults (3000 and 180), and a
// negative value means no limit.
func TestNegativeLimitsMeanNoLimit(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	count := func(j *Jar, host string) int {
		h := j.CookieHeader(mustURL("https://"+host+"/"), Context{})
		if h == "" {
			return 0
		}
		return strings.Count(h, ";") + 1
	}
	for _, tc := range []struct {
		per  int
		want int
	}{{0, 180}, {-1, 200}} {
		j := New(&Options{MaxPerSite: tc.per, Now: clock})
		u := mustURL("https://a.example.com/")
		for i := 0; i < 200; i++ {
			j.SetCookieHeaders(u, []string{"c" + strconv.Itoa(i) + "=1"}, Context{})
		}
		if got := count(j, "a.example.com"); got != tc.want {
			t.Errorf("MaxPerSite %d: %d cookies kept, want %d", tc.per, got, tc.want)
		}
	}
	for _, tc := range []struct {
		max  int
		want int
	}{{0, 3000 - 3000/16 + 1}, {-1, 3100}} {
		j := New(&Options{MaxCookies: tc.max, Now: clock})
		for i := 0; i < 3100; i++ {
			j.SetCookieHeaders(mustURL("https://s"+strconv.Itoa(i)+".test/"), []string{"c=1"}, Context{})
		}
		n := 0
		for i := 0; i < 3100; i++ {
			n += count(j, "s"+strconv.Itoa(i)+".test")
		}
		if tc.max < 0 && n != tc.want || tc.max == 0 && n > 3000 {
			t.Errorf("MaxCookies %d: %d cookies kept, want %d", tc.max, n, tc.want)
		}
	}
}
