package sysproxy

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"testing"
)

func sysproxyURL(t *testing.T, s string) *url.URL {
	t.Helper()
	u, err := url.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func sysproxyStr(u *url.URL) string {
	if u == nil {
		return "direct"
	}
	return u.String()
}

func TestSysproxyProxyURL(t *testing.T) {
	for _, c := range []struct{ in, def, want string }{
		{"proxy:3128", "http", "http://proxy:3128"},
		{"proxy 3128", "http", "http://proxy:3128"},
		{"http://proxy:8080/", "http", "http://proxy:8080"},
		{"https://user:pw@proxy:443", "http", "https://user:pw@proxy:443"},
		{"socks://s:1080", "http", "socks5://s:1080"},
		{"s:1080", "socks5", "socks5://s:1080"},
		{"SOCKS5H://s", "http", "socks5h://s"},
		{"socks4://s:1080", "http", "direct"},
		{"ftp://p:21", "http", "direct"},
		{"", "http", "direct"},
		{"proxy:99999", "http", "direct"},
		{"[::1]:8080", "http", "http://[::1]:8080"},
	} {
		if got := sysproxyStr(proxyURL(c.in, c.def)); got != c.want {
			t.Errorf("proxyURL(%q) = %s, want %s", c.in, got, c.want)
		}
	}
}

// TestSysproxyRequestURL checks the URL handed to the portal and WinHTTP
// for PAC evaluation (#554): https and wss keep only scheme, host and
// port; other schemes keep path and query but never user info or
// fragment.
func TestSysproxyRequestURL(t *testing.T) {
	for in, want := range map[string]string{
		"https://api.example.com/v1/reset/SECRETPATH?access_token=SECRETTOKEN#frag": "https://api.example.com/",
		"https://u:p@api.example.com:8443/x?y":                                      "https://api.example.com:8443/",
		"HTTPS://h.example":                                                         "https://h.example/",
		"wss://[::1]:9000/socket?t=1":                                               "wss://[::1]:9000/",
		"http://user:pw@site.example/x?q#frag":                                      "http://site.example/x?q",
		"ws://site.example/s?q":                                                     "ws://site.example/s?q",
	} {
		if got := requestURL(sysproxyURL(t, in)); got != want {
			t.Errorf("requestURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSysproxyBypass(t *testing.T) {
	b := parseBypass("example.com, .sub.org;*.corp 10.0.0.0/8\t<local>;wild*.net;host.io:8443;http://scheme.dev;[fd00::1]")
	for _, c := range []struct {
		u    string
		want bool
	}{
		{"http://example.com/", true},
		{"http://a.example.com/", true},
		{"http://notexample.com/", false},
		{"http://sub.org/", false},
		{"http://x.sub.org/", true},
		{"http://a.b.corp/", true},
		{"http://10.1.2.3/", true},
		{"http://11.1.2.3/", false},
		{"http://intranet/", true},
		{"http://[fd00::1]/", true},
		{"http://[fd00::2]/", false},
		{"http://wildcard.net/", true},
		{"https://host.io:8443/", true},
		{"https://host.io/", false},
		{"http://scheme.dev/", true},
		{"http://EXAMPLE.COM./", true},
		{"http://other.com/", false},
	} {
		if got := b.match(sysproxyURL(t, c.u)); got != c.want {
			t.Errorf("match(%s) = %v, want %v", c.u, got, c.want)
		}
	}
	if !parseBypass("*").match(sysproxyURL(t, "http://any.where/")) {
		t.Error("* did not match")
	}
	if parseBypass("").match(sysproxyURL(t, "http://any.where/")) {
		t.Error("empty list matched")
	}
	if parseBypass(":443").match(sysproxyURL(t, "https://x.y/")) {
		t.Error(`":443" matched a host`)
	}
}

// Windows' bypass list: "example.com" is that host only; the other forms
// match as for KDE and NO_PROXY.
func TestSysproxyBypassExact(t *testing.T) {
	b := parseBypass("example.com;*.corp.example;.sub.org;<local>")
	for _, c := range []struct {
		u    string
		want bool
	}{
		{"http://example.com/", true},
		{"http://EXAMPLE.com./", true},
		{"http://a.example.com/", false},
		{"http://a.corp.example/", true},
		{"http://x.sub.org/", true},
		{"http://intranet/", true},
		{"http://other.com/", false},
	} {
		if got := b.matchExact(sysproxyURL(t, c.u)); got != c.want {
			t.Errorf("matchExact(%s) = %v, want %v", c.u, got, c.want)
		}
	}
}

// KConfig flags on the group header are ignored; a subgroup is not the
// group.
func TestSysproxyKDEGroupFlags(t *testing.T) {
	k := parseKDE([]byte("[Proxy Settings][$i]\nProxyType=1\nhttpProxy=p:1\n"), nil)
	if got := sysproxyStr(k.proxy(sysproxyURL(t, "http://a.b/"))); got != "http://p:1" {
		t.Errorf("[$i] group: %s", got)
	}
	k = parseKDE([]byte("[Proxy Settings]\nProxyType=1\nhttpProxy=p:1\n[Proxy Settings][Sub]\nhttpProxy=q:2\n"), nil)
	if got := sysproxyStr(k.proxy(sysproxyURL(t, "http://a.b/"))); got != "http://p:1" {
		t.Errorf("subgroup read: %s", got)
	}
	for in, want := range map[string]string{
		"[Proxy Settings]":          "[Proxy Settings]",
		"[Proxy Settings][$i]":      "[Proxy Settings]",
		"[Proxy Settings][$i][$e]":  "[Proxy Settings]",
		"[Proxy Settings][Sub]":     "[Proxy Settings][Sub]",
		"[Proxy Settings][Sub][$i]": "[Proxy Settings][Sub]",
		"[$i]":                      "[$i]",
	} {
		if got := kdeGroup(in); got != want {
			t.Errorf("kdeGroup(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSysproxyWildcard(t *testing.T) {
	for _, c := range []struct {
		p, s string
		want bool
	}{
		{"*.corp", "a.corp", true},
		{"*.corp", "corp", false},
		{"10.*", "10.1.1.1", true},
		{"a*b*c", "axxbyyc", true},
		{"a*b*c", "acb", false},
		{"*", "", true},
		{"a*a", "a", false},
	} {
		if got := wildcard(c.p, c.s); got != c.want {
			t.Errorf("wildcard(%q, %q) = %v", c.p, c.s, got)
		}
	}
}

func TestSysproxyKDEParse(t *testing.T) {
	file := `[General]
httpProxy=wrong:1

[Proxy Settings]
NoProxyFor=localdomain,.intra
Proxy Config Script=
ProxyType=1
ReversedException=false
httpProxy=http://proxy.example 3128
httpsProxy[$e]=http://secure.example:3129
socksProxy=socks://socks.example:1080
`
	k := parseKDE([]byte(file), func(string) string { return "" })
	if !k.manual() || k.auto() {
		t.Fatalf("type %d", k.typ)
	}
	for _, c := range []struct{ u, want string }{
		{"http://a.b/", "http://proxy.example:3128"},
		{"https://a.b/", "http://secure.example:3129"},
		{"wss://a.b/", "http://secure.example:3129"},
		{"http://x.intra/", "direct"},
		{"http://localdomain/", "direct"},
	} {
		if got := sysproxyStr(k.proxy(sysproxyURL(t, c.u))); got != c.want {
			t.Errorf("%s: %s, want %s", c.u, got, c.want)
		}
	}
	// Only SOCKS set: everything goes there. Reversed: only listed hosts.
	k = parseKDE([]byte("[Proxy Settings]\nProxyType=1\nsocksProxy=s 1080\nNoProxyFor=only.example\nReversedException=true\n"), nil)
	if got := sysproxyStr(k.proxy(sysproxyURL(t, "https://only.example/"))); got != "socks5://s:1080" {
		t.Errorf("reversed listed: %s", got)
	}
	if got := sysproxyStr(k.proxy(sysproxyURL(t, "https://else.example/"))); got != "direct" {
		t.Errorf("reversed unlisted: %s", got)
	}
}

func TestSysproxyKDEEnvAndPAC(t *testing.T) {
	env := map[string]string{"MY_PROXY": "envproxy:8080", "NO_PROXY": "skip.me"}
	getenv := func(k string) string { return env[k] }
	k := parseKDE([]byte("[Proxy Settings]\nProxyType=4\nhttpProxy=UNSET,MY_PROXY\nhttpsProxy=MY_PROXY\nNoProxyFor=NO_PROXY\n"), getenv)
	if got := sysproxyStr(k.proxy(sysproxyURL(t, "http://a.b/"))); got != "http://envproxy:8080" {
		t.Errorf("env type: %s", got)
	}
	if got := sysproxyStr(k.proxy(sysproxyURL(t, "http://skip.me/"))); got != "direct" {
		t.Errorf("env no proxy: %s", got)
	}
	k = parseKDE([]byte("[Proxy Settings]\nProxyType=2\nProxy Config Script=http://wpad/proxy.pac\n"), getenv)
	if k.manual() || !k.auto() || k.pac != "http://wpad/proxy.pac" {
		t.Errorf("pac: %+v", k)
	}
}

func TestSysproxyWinProxy(t *testing.T) {
	for _, c := range []struct{ list, u, want string }{
		{"proxy:8080", "https://a.b/", "http://proxy:8080"},
		{"http=h:1;https=s:2", "http://a.b/", "http://h:1"},
		{"http=h:1;https=s:2", "https://a.b/", "http://s:2"},
		{"http=h:1", "https://a.b/", "direct"},
		{"socks=s:1080", "http://a.b/", "direct"},
		{"first:1 second:2", "http://a.b/", "http://first:1"},
		{"HTTPS=s:2;all:3", "https://a.b/", "http://s:2"},
		{"https=s:2;all:3", "http://a.b/", "http://all:3"},
	} {
		if got := sysproxyStr(winProxy(c.list, sysproxyURL(t, c.u))); got != c.want {
			t.Errorf("winProxy(%q, %s) = %s, want %s", c.list, c.u, got, c.want)
		}
	}
}

// sysproxyDesk is a fake desktop.
type sysproxyDesk struct {
	p       *url.URL
	decided bool
	st      Status
	closed  bool
}

func (d *sysproxyDesk) proxy(context.Context, *url.URL) (*url.URL, bool) { return d.p, d.decided }
func (d *sysproxyDesk) status() Status                                   { return d.st }
func (d *sysproxyDesk) close()                                           { d.closed = true }

func TestSysproxyResolver(t *testing.T) {
	envProxy := &url.URL{Scheme: "http", Host: "env:1"}
	env := map[string]string{}
	r := newResolver(nil, func(k string) string { return env[k] })
	r.env = func(*http.Request) (*url.URL, error) { return envProxy, nil }
	desk := &sysproxyDesk{p: &url.URL{Scheme: "http", Host: "desk:1"}, decided: true, st: Status{Source: SourceKDE}}
	r.desk = desk
	get := func(u string) string {
		req, _ := http.NewRequest("GET", u, nil)
		p, err := r.Proxy(req)
		if err != nil {
			t.Fatal(err)
		}
		return sysproxyStr(p)
	}
	if got := get("http://a.b/"); got != "http://desk:1" {
		t.Errorf("desktop: %s", got)
	}
	for _, u := range []string{"http://localhost:8080/", "http://127.0.0.2/", "http://[::1]/", "http://app.localhost/"} {
		if got := get(u); got != "direct" {
			t.Errorf("%s: %s", u, got)
		}
	}
	desk.decided, desk.p = true, nil
	if got := get("http://a.b/"); got != "direct" {
		t.Errorf("decided direct: %s", got)
	}
	desk.decided = false
	if got := get("http://a.b/"); got != "http://env:1" {
		t.Errorf("fallback: %s", got)
	}
	if st := r.Status(); st.Source != SourceKDE {
		t.Errorf("status %+v", st)
	}
	desk.st = Status{}
	if st := r.Status(); st.Source != SourceNone {
		t.Errorf("status %+v", st)
	}
	env["https_proxy"] = "x:1"
	if st := r.Status(); st.Source != SourceEnvironment {
		t.Errorf("status %+v", st)
	}
	r.Close()
	if !desk.closed {
		t.Error("not closed")
	}
	if r.timeout != DefaultTimeout || newResolver(&Options{Timeout: 5}, nil).timeout != 5 {
		t.Error("timeout option")
	}
	r.env = func(*http.Request) (*url.URL, error) { return nil, errors.New("bad") }
	req, _ := http.NewRequest("GET", "http://a.b/", nil)
	if _, err := r.Proxy(req); err == nil {
		t.Error("env error lost")
	}
}

// An address in a bypass list matches the address, not one spelling of
// it, as in Go's NO_PROXY.
func TestSysproxyBypassAddressForms(t *testing.T) {
	b := parseBypass("2001:0db8:0:0:0:0:0:1; [2001:DB8::2]:8080; ::ffff:10.1.2.3")
	for u, want := range map[string]bool{
		"http://[2001:db8::1]/":      true,
		"http://[2001:DB8:0::1]/":    true,
		"http://[2001:db8::2]:8080/": true,
		"http://[2001:db8::2]/":      false,
		"http://[2001:db8::3]/":      false,
		"http://10.1.2.3/":           true,
		"http://x.10.1.2.3/":         false,
	} {
		for name, got := range map[string]bool{"match": b.match(sysproxyURL(t, u)), "matchExact": b.matchExact(sysproxyURL(t, u))} {
			if got != want {
				t.Errorf("%s(%s) = %v, want %v", name, u, got, want)
			}
		}
	}
}
