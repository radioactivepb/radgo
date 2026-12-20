package url

import (
	"encoding/json"
	"os"
	"testing"
)

func loadJSON(t *testing.T, name string, v any) {
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatal(err)
	}
}

type urlCase struct {
	Input    string  `json:"input"`
	Base     *string `json:"base"`
	Failure  bool    `json:"failure"`
	Href     string  `json:"href"`
	Origin   *string `json:"origin"`
	Protocol string  `json:"protocol"`
	Username string  `json:"username"`
	Password string  `json:"password"`
	Host     string  `json:"host"`
	Hostname string  `json:"hostname"`
	Port     string  `json:"port"`
	Pathname string  `json:"pathname"`
	Search   string  `json:"search"`
	Hash     string  `json:"hash"`
}

func TestURLTestData(t *testing.T) {
	var raw []json.RawMessage
	loadJSON(t, "urltestdata.json", &raw)
	n, fails := 0, 0
	fail := func(format string, args ...any) {
		fails++
		if fails <= 40 {
			t.Errorf(format, args...)
		}
	}
	for _, r := range raw {
		var c urlCase
		if json.Unmarshal(r, &c) != nil || c.Input == "" && c.Href == "" && !c.Failure && c.Base == nil {
			continue // comment
		}
		n++
		var base *URL
		if c.Base != nil {
			b, err := Parse(*c.Base)
			if err != nil {
				fail("base %q failed to parse", *c.Base)
				continue
			}
			base = b
		}
		u, err := ParseRef(c.Input, base)
		if c.Failure {
			if err == nil {
				fail("%+q (base %v): parsed as %q, want failure", c.Input, deref(c.Base), u.String())
			}
			continue
		}
		if err != nil {
			fail("%+q (base %v): failed, want %q", c.Input, deref(c.Base), c.Href)
			continue
		}
		got := []string{u.Href(), u.Protocol(), u.Username, u.Password, u.HostPort(), u.Hostname(), u.PortString(), u.Pathname(), u.Search(), u.Hash()}
		want := []string{c.Href, c.Protocol, c.Username, c.Password, c.Host, c.Hostname, c.Port, c.Pathname, c.Search, c.Hash}
		names := []string{"href", "protocol", "username", "password", "host", "hostname", "port", "pathname", "search", "hash"}
		for i := range got {
			if got[i] != want[i] {
				fail("%+q (base %v): %s = %+q, want %+q", c.Input, deref(c.Base), names[i], got[i], want[i])
				break
			}
		}
		if c.Origin != nil && u.Origin() != *c.Origin {
			fail("%+q: origin = %q, want %q", c.Input, u.Origin(), *c.Origin)
		}
		// Reparsing the href must give the same href.
		if u2, err := Parse(u.Href()); err != nil || u2.Href() != u.Href() {
			fail("%+q: href %q does not round trip", c.Input, u.Href())
		}
	}
	t.Logf("%d cases, %d failures", n, fails)
}

func deref(s *string) string {
	if s == nil {
		return "<nil>"
	}
	return *s
}

func TestSetters(t *testing.T) {
	var all map[string]json.RawMessage
	loadJSON(t, "setters_tests.json", &all)
	n, fails := 0, 0
	for setter, raw := range all {
		if setter == "comment" {
			continue
		}
		var cases []struct {
			Href     string            `json:"href"`
			NewValue string            `json:"new_value"`
			Expected map[string]string `json:"expected"`
		}
		if err := json.Unmarshal(raw, &cases); err != nil {
			t.Fatal(err)
		}
		for _, c := range cases {
			n++
			u, err := Parse(c.Href)
			if err != nil {
				t.Errorf("%s: base %q failed to parse", setter, c.Href)
				continue
			}
			switch setter {
			case "protocol":
				u.SetProtocol(c.NewValue)
			case "username":
				u.SetUsername(c.NewValue)
			case "password":
				u.SetPassword(c.NewValue)
			case "host":
				u.SetHostPort(c.NewValue)
			case "hostname":
				u.SetHostname(c.NewValue)
			case "port":
				u.SetPort(c.NewValue)
			case "pathname":
				u.SetPathname(c.NewValue)
			case "search":
				u.SetSearch(c.NewValue)
			case "hash":
				u.SetHash(c.NewValue)
			case "href":
				u.SetHref(c.NewValue)
			}
			get := map[string]func() string{
				"href": u.Href, "protocol": u.Protocol, "username": func() string { return u.Username },
				"password": func() string { return u.Password }, "host": u.HostPort, "hostname": u.Hostname,
				"port": u.PortString, "pathname": u.Pathname, "search": u.Search, "hash": u.Hash,
			}
			for k, want := range c.Expected {
				if got := get[k](); got != want {
					fails++
					if fails <= 30 {
						t.Errorf("%s(%q, %+q): %s = %+q, want %+q", setter, c.Href, c.NewValue, k, got, want)
					}
				}
			}
		}
	}
	t.Logf("%d cases, %d failures", n, fails)
}

func TestToASCII(t *testing.T) {
	var raw []json.RawMessage
	loadJSON(t, "toascii.json", &raw)
	for _, r := range raw {
		var c struct {
			Input  string  `json:"input"`
			Output *string `json:"output"`
		}
		if json.Unmarshal(r, &c) != nil {
			continue
		}
		u, err := Parse("https://" + c.Input + "/x")
		if c.Output == nil {
			if err == nil {
				t.Errorf("%+q: host %q, want failure", c.Input, u.Hostname())
			}
			continue
		}
		if err != nil {
			t.Errorf("%+q: failed, want %q", c.Input, *c.Output)
			continue
		}
		if u.Hostname() != *c.Output {
			t.Errorf("%+q: host %q, want %q", c.Input, u.Hostname(), *c.Output)
		}
	}
}

func TestParams(t *testing.T) {
	ps := ParseQuery("a=1&b=%20x+y&a=2&&c&%zz=%F0")
	if v, _ := ps.Get("b"); v != " x y" {
		t.Errorf("b = %q", v)
	}
	if got := ps.GetAll("a"); len(got) != 2 {
		t.Errorf("a = %q", got)
	}
	if v, ok := ps.Get("%zz"); !ok || v != "�" {
		t.Errorf("%%zz = %q, %v", v, ok)
	}
	ps.Set("a", "3")
	ps.Delete("c")
	ps.Append("é", "~ !")
	ps.Sort()
	if s := ps.String(); s != "%25zz=%EF%BF%BD&a=3&b=+x+y&%C3%A9=%7E+%21" {
		t.Errorf("String = %q", s)
	}
	u, _ := Parse("https://example.com/?q=1")
	p := u.SearchParams()
	p.Set("q", "a b")
	u.SetSearchParams(p)
	if u.Href() != "https://example.com/?q=a+b" {
		t.Errorf("href = %q", u.Href())
	}
}

func FuzzParse(f *testing.F) {
	f.Add("http://user:pass@[::1]:8080/a/../b?q=1#f", "https://example.com/x/y")
	f.Add("file:///C|/x", "")
	f.Fuzz(func(t *testing.T, in, base string) {
		var b *URL
		if base != "" {
			b, _ = Parse(base)
		}
		u, err := ParseRef(in, b)
		if err != nil {
			return
		}
		h := u.Href()
		u2, err := Parse(h)
		if err != nil {
			t.Fatalf("href %q of %q does not reparse", h, in)
		}
		if u2.Href() != h {
			t.Fatalf("href %q of %q reparses as %q", h, in, u2.Href())
		}
	})
}
