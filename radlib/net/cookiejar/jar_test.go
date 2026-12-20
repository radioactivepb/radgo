package cookiejar

import (
	"bufio"
	"bytes"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// bisChanges lists http-state cases whose expected result changed with
// RFC 6265bis, with the result the current rules give.
//
// optional-domain0042 ("domain=foo.example.org; domain=" from
// home.example.org): RFC 6265 ignored the empty Domain, so the first one
// applied and did not match; under RFC 6265bis 5.6.3 and 5.7 step 7 the
// last Domain attribute wins even when empty, which makes the cookie
// host-only, as in Chromium.
//
// The rest are nameless cookies: RFC 6265 ignored a Set-Cookie without "=", while
// RFC 6265bis 5.6 step 3 (and current browsers) store it with an empty
// name, and an empty name serializes as the bare value. Nameless cookies
// share one key, so a later one replaces an earlier one but keeps its
// creation time (and so its place in the Cookie header).
var bisChanges = map[string]string{
	"0004":         "foo",
	"0021":         "a=b; x; c=d",
	"0023":         "foo",
	"0024":         "foo",
	"0025":         "foo",
	"0026":         "foo",
	"0027":         "bar",
	"0028":         "foo",
	"chromium0009": "BLAHHH",
	"chromium0010": `"BLA\"HHH"`,
	"chromium0012": "ABC",
	"mozilla0012":  `test="fubar! = foo; five`,
	"mozilla0014":  "six",
	"mozilla0015":  "seven",
	"mozilla0016":  "eight",
	"mozilla0017":  "eight; test=six",
	"name0017":     "a=bar",
	"name0023":     "foo",
	"name0025":     "==a=bar",
	"name0028":     "a",
	"name0031":     `"foo`,
	"name0032":     `"foo\"bar`,
	"name0033":     "aaa",

	"optional-domain0042": "foo=bar",
}

func readFields(t *testing.T, path string) (fields [][2]string) {
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		line := strings.TrimSuffix(sc.Text(), "\r")
		name, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		fields = append(fields, [2]string{name, strings.Trim(value, " \t")})
	}
	return fields
}

func TestHTTPState(t *testing.T) {
	files, _ := filepath.Glob("testdata/http-state/*-test")
	if len(files) < 200 {
		t.Fatalf("only %d test files", len(files))
	}
	fails := 0
	for _, f := range files {
		name := strings.TrimSuffix(filepath.Base(f), "-test")
		if strings.HasPrefix(name, "disabled-") {
			continue // disabled in the suite itself
		}
		// The suite dates from 2011; its "future" dates are past now.
		j := New(&Options{Now: func() time.Time { return time.Date(2011, 1, 1, 0, 0, 0, 0, time.UTC) }})
		req, _ := url.Parse("http://home.example.org:8888/cookie-parser?" + name)
		res, _ := url.Parse("http://home.example.org:8888/cookie-parser-result?" + name)
		var sets []string
		for _, fv := range readFields(t, f) {
			switch strings.ToLower(fv[0]) {
			case "set-cookie":
				sets = append(sets, fv[1])
			case "location":
				res, _ = req.Parse(fv[1])
			}
		}
		j.SetCookieHeaders(req, sets, Context{})
		got := j.CookieHeader(res, Context{})
		want := ""
		for _, fv := range readFields(t, strings.TrimSuffix(f, "-test")+"-expected") {
			if fv[0] == "Cookie" {
				want = fv[1]
			}
		}
		if w, ok := bisChanges[name]; ok {
			want = w
		}
		if got != want {
			fails++
			t.Errorf("%s: got %q want %q\n  set: %q", name, got, want, sets)
		}
	}
	t.Logf("%d http-state cases fail", fails)
}

func TestCookieDate(t *testing.T) {
	good := map[string]string{
		"Sun, 06 Nov 1994 08:49:37 GMT":  "1994-11-06T08:49:37Z",
		"Sunday, 06-Nov-94 08:49:37 GMT": "1994-11-06T08:49:37Z",
		"Sun Nov  6 08:49:37 1994":       "1994-11-06T08:49:37Z",
		"Thu, 01 Jan 70 00:00:00 GMT":    "1970-01-01T00:00:00Z",
		"1 jan 2069 1:2:3":               "2069-01-01T01:02:03Z",
		"Wed, 09 Jun 2021 10:18:14 GMT":  "2021-06-09T10:18:14Z",
		"09-Jun-21 10:18:14xyz":          "2021-06-09T10:18:14Z",
	}
	for in, want := range good {
		got, ok := ParseCookieDate(in)
		if !ok || got.Format(time.RFC3339) != want {
			t.Errorf("%q: got %v %v want %s", in, got, ok, want)
		}
	}
	for _, bad := range []string{"", "Sun, 06 Nov 1994", "30 Feb 2000 00:00:00", "06 Nov 1600 00:00:00", "06 Nov 1994 24:00:00", "32 Nov 1994 00:00:00", "06 Xyz 1994 00:00:00"} {
		if got, ok := ParseCookieDate(bad); ok {
			t.Errorf("%q: accepted as %v", bad, got)
		}
	}
}

func mustURL(s string) *url.URL {
	u, err := url.Parse(s)
	if err != nil {
		panic(err)
	}
	return u
}

func TestBisRules(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	j := New(&Options{Now: func() time.Time { return now }})
	https := mustURL("https://www.example.com/a/b")
	http_ := mustURL("http://www.example.com/a/b")
	j.SetCookieHeaders(https, []string{
		"__Secure-a=1; Secure",
		"__Secure-b=1",                                   // no Secure: rejected
		"__Host-c=1; Secure; Path=/",                     // ok
		"__Host-d=1; Secure; Path=/; Domain=example.com", // Domain: rejected
		"__Host-e=1; Secure",                             // path /a: rejected
		"__HOST-f=1; Secure; Path=/",                     // prefixes are case-insensitive
		"=__Host-g",                                      // nameless lookalike: rejected
		"none1=1; SameSite=None",                         // None without Secure: rejected
		"none2=1; SameSite=None; Secure",
		"strict=1; SameSite=Strict; Path=/",
		"lax=1; SameSite=Lax; Path=/",
		"def=1; Path=/",
		"long=1; Max-Age=999999999; Path=/",
		"tld=1; Domain=com", // public suffix: rejected
	}, Context{})
	names := func(cs []Cookie) string {
		var n []string
		for _, c := range cs {
			n = append(n, c.Name)
		}
		return strings.Join(n, ",")
	}
	all := names(j.All())
	if all != "__HOST-f,__Host-c,def,lax,long,strict,__Secure-a,none2" {
		t.Fatalf("stored: %s", all)
	}
	for _, c := range j.All() {
		if c.Name == "long" && !c.Expires.Equal(now.Add(400*24*time.Hour)) {
			t.Errorf("Max-Age not capped at 400 days: %v", c.Expires)
		}
	}
	// Secure cookies are not sent over http, and http can't shadow them.
	j.SetCookieHeaders(http_, []string{"__Secure-a=evil; Path=/a"}, Context{})
	if got := j.CookieHeader(mustURL("http://www.example.com/a/x"), Context{}); strings.Contains(got, "Secure") || strings.Contains(got, "none2") {
		t.Errorf("secure cookie leaked over http: %q", got)
	}
	if got := names(j.Lookup(https, Context{})); strings.Contains(got, "evil") {
		t.Errorf("http overwrote a secure cookie: %s", got)
	}
	// SameSite on retrieval.
	cross := names(j.Lookup(https, Context{CrossSite: true}))
	if cross != "none2" {
		t.Errorf("cross-site subresource got %s", cross)
	}
	nav := names(j.Lookup(https, Context{CrossSite: true, TopLevelNav: true}))
	if strings.Contains(nav, "strict") || !strings.Contains(nav, "lax") || !strings.Contains(nav, "def") {
		t.Errorf("cross-site navigation got %s", nav)
	}
	post := names(j.Lookup(https, Context{CrossSite: true, TopLevelNav: true, UnsafeMethod: true}))
	if post != "none2" {
		t.Errorf("cross-site POST navigation got %s", post)
	}
	// Cross-site responses can't set SameSite cookies.
	j.SetCookieHeaders(https, []string{"x=1; SameSite=Lax", "y=1; SameSite=None; Secure"}, Context{CrossSite: true})
	if got := "," + names(j.Lookup(https, Context{})) + ","; strings.Contains(got, ",x,") || !strings.Contains(got, ",y,") {
		t.Errorf("cross-site set: %s", got)
	}
	// HttpOnly vs the API.
	j.SetCookieHeaders(https, []string{"h=1; HttpOnly; Path=/"}, Context{})
	j.SetCookieString(https, "h=2; Path=/", Context{})
	if got := j.CookieHeader(https, Context{API: true}); strings.Contains(got, "h=") {
		t.Errorf("API saw HttpOnly: %q", got)
	}
	if got := j.CookieHeader(https, Context{}); !strings.Contains(got, "h=1") {
		t.Errorf("API overwrote HttpOnly: %q", got)
	}
	// Max-Age=0 deletes.
	j.SetCookieHeaders(https, []string{"def=; Max-Age=0; Path=/"}, Context{})
	if got := names(j.Lookup(https, Context{})); strings.Contains(got, "def") {
		t.Errorf("Max-Age=0 did not delete: %s", got)
	}
	// Localhost over http is potentially trustworthy.
	j.SetCookieHeaders(mustURL("http://localhost:8080/"), []string{"s=1; Secure"}, Context{})
	if got := j.CookieHeader(mustURL("http://localhost:8080/"), Context{}); got != "s=1" {
		t.Errorf("localhost secure cookie: %q", got)
	}
}

func TestPartitioned(t *testing.T) {
	j := New(nil)
	embed := mustURL("https://widget.example/")
	j.SetCookieHeaders(embed, []string{"p=a; Secure; Partitioned; SameSite=None", "u=1; Secure; SameSite=None"}, Context{Partition: "https://site-a.test"})
	j.SetCookieHeaders(embed, []string{"p=b; Secure; Partitioned; SameSite=None"}, Context{Partition: "https://site-b.test"})
	if got := j.CookieHeader(embed, Context{Partition: "https://site-a.test", BlockUnpartitioned: true}); got != "p=a" {
		t.Errorf("site A: %q", got)
	}
	if got := j.CookieHeader(embed, Context{Partition: "https://site-b.test"}); got != "u=1; p=b" && got != "p=b; u=1" {
		t.Errorf("site B: %q", got)
	}
	if got := j.CookieHeader(embed, Context{}); got != "u=1" {
		t.Errorf("unpartitioned context: %q", got)
	}
	if n := j.DeleteSite("site-a.test"); n != 1 {
		t.Errorf("DeleteSite removed %d", n)
	}
}

func TestEvictionAndPersistence(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	j := New(&Options{MaxPerSite: 3, MaxCookies: 5, Now: func() time.Time { return now }})
	u := mustURL("https://a.example.com/")
	for i := 0; i < 5; i++ {
		now = now.Add(time.Second)
		j.SetCookieHeaders(u, []string{string(rune('a'+i)) + "=1; Max-Age=3600"}, Context{})
	}
	if got := j.CookieHeader(u, Context{}); got != "c=1; d=1; e=1" {
		t.Fatalf("per-site eviction kept %q", got)
	}
	var buf bytes.Buffer
	j.SetCookieHeaders(mustURL("https://other.test/"), []string{"session=1"}, Context{})
	if err := j.Save(&buf); err != nil {
		t.Fatal(err)
	}
	j2 := New(&Options{Now: func() time.Time { return now }})
	if err := j2.Load(&buf); err != nil {
		t.Fatal(err)
	}
	if got := j2.CookieHeader(u, Context{}); got != "c=1; d=1; e=1" {
		t.Fatalf("after load: %q", got)
	}
	now = now.Add(2 * time.Hour)
	if got := j2.CookieHeader(u, Context{}); got != "" {
		t.Fatalf("expired cookies returned: %q", got)
	}
}

func TestHTTPClient(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/set" {
			w.Header().Add("Set-Cookie", "a=1; Path=/")
			w.Header().Add("Set-Cookie", "b=2; Path=/; SameSite=Lax")
			w.Header().Add("Set-Cookie", "__Host-c=3; Path=/") // not Secure: rejected
			http.Redirect(w, r, "/get", http.StatusFound)
			return
		}
		w.Write([]byte(r.Header.Get("Cookie")))
	}))
	defer srv.Close()
	c := &http.Client{Jar: New(nil)}
	resp, err := c.Get(srv.URL + "/set")
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	b.ReadFrom(resp.Body)
	resp.Body.Close()
	if b.String() != "a=1; b=2" {
		t.Fatalf("server saw %q", b.String())
	}
}

func FuzzParseSetCookie(f *testing.F) {
	f.Add("a=b; Expires=Wed, 09 Jun 2021 10:18:14 GMT; Path=/; Domain=.x.com; Secure; SameSite=Lax")
	f.Fuzz(func(t *testing.T, s string) {
		j := New(nil)
		j.SetCookieHeaders(mustURL("https://www.example.com/"), []string{s}, Context{})
		j.CookieHeader(mustURL("https://www.example.com/x"), Context{})
	})
}

func TestReviewEdgeCases(t *testing.T) {
	// "Max-Age=-" is not a number: the attribute is ignored rather than
	// read as "expire now".
	if sc, ok := ParseSetCookie("a=b; Max-Age=-"); !ok || sc.HasMaxAge {
		t.Errorf("Max-Age=-: %+v %v", sc, ok)
	}
	// "Domain=." is an empty domain: a host-only cookie, not a rejection.
	j := New(nil)
	u, _ := url.Parse("https://www.example.com/")
	j.SetCookieHeaders(u, []string{"a=b; Domain=."}, Context{})
	if cs := j.All(); len(cs) != 1 || !cs[0].HostOnly || cs[0].Domain != "www.example.com" {
		t.Errorf("Domain=.: %+v", cs)
	}
	// IPv6 hosts compare case-insensitively.
	j = New(nil)
	u1, _ := url.Parse("http://[2001:DB8::1]:8080/")
	u2, _ := url.Parse("http://[2001:db8::1]/")
	j.SetCookieHeaders(u1, []string{"a=b"}, Context{})
	if got := j.CookieHeader(u2, Context{}); got != "a=b" {
		t.Errorf("IPv6 host case: got %q", got)
	}
}

// RFC 6265bis 5.6.3 and 5.7: the last Domain attribute wins, and an empty
// one makes the cookie host-only (RFC 6265 ignored it).
func TestEmptyDomain(t *testing.T) {
	for _, c := range []struct {
		set      string
		hostOnly bool
		stored   bool
	}{
		{"a=b; Domain=", true, true},
		{"a=b; Domain=example.com; Domain=", true, true},
		{"a=b; Domain=; Domain=example.com", false, true},
		{"a=b; Domain=other.com; Domain=", true, true},
		{"a=b; Domain=; Domain=other.com", false, false},
		// A Domain longer than 1024 octets is skipped, so the one before it stays.
		{"a=b; Domain=example.com; Domain=" + strings.Repeat("x", 1025), false, true},
	} {
		j := New(nil)
		j.SetCookieHeaders(mustURL("https://www.example.com/"), []string{c.set}, Context{})
		cs := j.All()
		if len(cs) == 1 != c.stored {
			t.Errorf("%.60s: stored %d", c.set, len(cs))
			continue
		}
		if c.stored && cs[0].HostOnly != c.hostOnly {
			t.Errorf("%.60s: host-only %v", c.set, cs[0].HostOnly)
		}
		// Host-only cookies are not sent to subdomains.
		got := j.CookieHeader(mustURL("https://sub.www.example.com/"), Context{})
		if want := c.stored && !c.hostOnly; (got != "") != want {
			t.Errorf("%.60s: subdomain got %q", c.set, got)
		}
	}
}

// RFC 6265bis 5.7 step 21: a __Host- cookie must be Secure and host-only
// and carry Path=/ explicitly.
func TestHostPrefix(t *testing.T) {
	for set, ok := range map[string]bool{
		"__Host-a=1; Secure; Path=/":                         true,
		"__Host-a=1; Secure; Path=/; Domain=":                true, // host-only
		"__Host-a=1; Secure; Path=/; Domain=www.example.com": false,
		"__Host-a=1; Secure; Path=/; Domain=example.com":     false,
		"__Host-a=1; Secure":                                 false, // no Path attribute, though the default is /
		"__Host-a=1; Path=/":                                 false,
		"__Host-a=1; Secure; Path=/x":                        false,
	} {
		j := New(nil)
		j.SetCookieHeaders(mustURL("https://www.example.com/"), []string{set}, Context{})
		if got := len(j.All()) == 1; got != ok {
			t.Errorf("%s: stored %v, want %v", set, got, ok)
		}
	}
}
