// Package sysproxy picks the proxy for an HTTP request from the desktop's
// own proxy settings, for [net/http.Transport.Proxy]. The standard
// library reads only the HTTP_PROXY variables, which programs started
// from a desktop menu usually do not get, so their requests fail behind
// an office proxy that the browser goes through.
//
//	r := sysproxy.New(ctx, nil)
//	defer r.Close()
//	client := &http.Client{Transport: &http.Transport{Proxy: r.Proxy}}
//
// Where the settings come from:
//
//   - Linux and the BSDs: on a KDE Plasma session (XDG_CURRENT_DESKTOP
//     names KDE) a manual or environment-variable proxy from KDE's own
//     settings (kioslaverc). Otherwise the XDG desktop portal's
//     ProxyResolver (org.freedesktop.portal.ProxyResolver), which follows
//     GNOME's settings and evaluates PAC scripts where the desktop can.
//     On a GNOME-family session (GNOME, Unity, Cinnamon, Budgie,
//     Pantheon) without the portal, GNOME's own settings
//     (org.gnome.system.proxy), read from the dconf databases of the
//     user's dconf profile, system databases' locks included, and applied
//     as GNOME's own resolver applies them (ignore-hosts has no
//     wildcards, only domains and their subdomains, addresses and
//     networks). No program is run and no D-Bus call is made for them.
//   - Windows: the current user's settings (WinHTTP's view of the
//     Internet Options); a PAC script or WPAD is evaluated by Windows
//     itself (WinHttpGetProxyForUrl). Windows' bypass list is matched
//     as Windows does: "example.com" is that host only, not its
//     subdomains as with KDE and NO_PROXY.
//   - macOS: the current network's settings
//     (CFNetworkCopySystemProxySettings): the web, secure web and SOCKS
//     proxies, the bypass list (matched like Windows': "example.com" is
//     that host only) and "exclude simple hostnames". A PAC script or
//     WPAD is reported, not evaluated: CFNetwork evaluates it only
//     through a callback.
//
// When the desktop names no proxy for a request, it falls back to
// [net/http.ProxyFromEnvironment] (which reads the variables once per
// process). The portal's "direct://" counts as naming none, so a host
// in GNOME's ignore-hosts still gets HTTP_PROXY when that is set. Loopback hosts (localhost, 127.0.0.1, ::1) are never proxied.
//
// Settings are read again as they change: KDE's file and GNOME's dconf
// databases when their time stamp or size changes, Windows' and macOS'
// settings and the portal on every request. There is no change
// notification.
//
// The URL a PAC script sees (through the portal or WinHTTP) is cut down
// as browsers do since 2016 (CVE-2016-5134): for https and wss requests
// only "scheme://host[:port]/", so the path and query that TLS protects
// never reach a script fetched from the network; for other schemes the
// URL without user info and fragment, as PAC scripts expect. (GNOME's
// PAC runner answers direct for a script's "HTTPS host:port".)
//
// This package has no JavaScript engine. When the settings name a PAC
// script or WPAD that nothing here can evaluate (a KDE or GNOME session
// without the portal, or macOS), requests go out as if no proxy were set and
// [Resolver.Status] reports it, so the app can tell the user.
//
// # Status
//
// Experimental: the macOS reader (CFNetwork, compiled for darwin/amd64
// and arm64) is tested only as a parser, on made-up settings; it has run
// on a Mac with no proxy set, never with one. The Windows one (WinHTTP,
// compiled for windows/amd64, arm64 and 386) has run on a Windows 11 PC
// with automatic detection only; its manual proxies and PAC scripts are
// tested only as parsers. KDE's settings are read from files that
// kwriteconfig5 writes, but which hosts they send direct has not been
// compared with KDE's own code. The GNOME side was compared on a
// headless private bus with GLib 2.80's resolver: the portal path
// through xdg-desktop-portal 1.18, manual settings and PAC scripts, and
// the dconf reader's choice of proxy and ignore-hosts. Nothing has been
// tried on a real Linux desktop session.
package sysproxy

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"time"
)

// DefaultTimeout bounds one look-up of the desktop's answer for a
// request (a portal call or WinHTTP's PAC evaluation).
const DefaultTimeout = 2 * time.Second

// Options configure a Resolver. A nil *Options means all defaults.
type Options struct {
	// Timeout bounds one look-up of the desktop's answer for a request,
	// on top of the request's own context. Zero or negative means
	// DefaultTimeout.
	Timeout time.Duration
}

// Source names where proxy settings come from.
type Source string

// Sources of settings.
const (
	SourceNone        Source = ""            // no proxy settings found
	SourcePortal      Source = "portal"      // the XDG desktop portal's ProxyResolver
	SourceKDE         Source = "kde"         // KDE Plasma's settings (kioslaverc)
	SourceGNOME       Source = "gnome"       // GNOME's settings read from dconf, without the portal
	SourceWindows     Source = "windows"     // the Windows user's proxy settings
	SourceMacOS       Source = "macos"       // the macOS network's proxy settings
	SourceEnvironment Source = "environment" // HTTP_PROXY, HTTPS_PROXY and NO_PROXY
)

// Status describes the settings a Resolver uses.
type Status struct {
	// Source is where the settings come from. SourcePortal means the
	// portal is asked; it may still answer "direct" for every request.
	Source Source
	// UnresolvedPAC reports that the settings name a PAC script or WPAD
	// that nothing here could evaluate: requests go out as if no proxy
	// were set (or by the environment), and the app may want to say so.
	UnresolvedPAC bool
	// PACURL is the script's URL when UnresolvedPAC is set, empty for
	// WPAD (automatic detection).
	PACURL string
}

// desktop is one platform's reader. proxy returns the proxy for a
// request and whether the desktop decided it; when it did not, the
// Resolver asks the environment.
type desktop interface {
	proxy(ctx context.Context, u *url.URL) (p *url.URL, decided bool)
	status() Status
	close()
}

// Resolver picks proxies from the desktop's settings. Use New. It is
// safe for concurrent use.
type Resolver struct {
	timeout time.Duration
	desk    desktop                               // nil: environment only
	env     func(*http.Request) (*url.URL, error) // http.ProxyFromEnvironment
	getenv  func(string) string                   // os.Getenv
}

// New returns a Resolver for the current user's desktop. ctx bounds only
// connecting to the desktop (the session bus on Linux); New does not fail:
// when the desktop cannot be reached it uses the environment.
func New(ctx context.Context, opt *Options) *Resolver {
	r := newResolver(opt, os.Getenv)
	r.desk = openDesktop(ctx, r.getenv, r.timeout)
	return r
}

func newResolver(opt *Options, getenv func(string) string) *Resolver {
	r := &Resolver{timeout: DefaultTimeout, env: http.ProxyFromEnvironment, getenv: getenv}
	if opt != nil && opt.Timeout > 0 {
		r.timeout = opt.Timeout
	}
	return r
}

// Proxy returns the proxy URL for req, or nil for a direct connection,
// with the signature of [net/http.Transport.Proxy]. It returns an error
// only from the environment fallback (a malformed HTTP_PROXY).
//
// The URL may carry a user name and password (GNOME's
// authentication-user and authentication-password, or credentials in a
// proxy variable): log it with [net/url.URL.Redacted], not String.
func (r *Resolver) Proxy(req *http.Request) (*url.URL, error) {
	if req.URL == nil || isLoopback(req.URL.Hostname()) {
		return nil, nil
	}
	if r.desk != nil {
		ctx, cancel := context.WithTimeout(req.Context(), r.timeout)
		p, ok := r.desk.proxy(ctx, req.URL)
		cancel()
		if ok {
			return p, nil
		}
	}
	return r.env(req)
}

// Status reports the settings in use now.
func (r *Resolver) Status() Status {
	var st Status
	if r.desk != nil {
		st = r.desk.status()
	}
	if st.Source == SourceNone {
		for _, k := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy"} {
			if r.getenv(k) != "" {
				st.Source = SourceEnvironment
				break
			}
		}
	}
	return st
}

// Close releases the desktop connection (the session bus on Linux, the
// WinHTTP session on Windows). Proxy keeps working afterwards without it.
// On Windows, Close waits for PAC look-ups in flight, which WinHTTP's
// own timeouts (set from Options.Timeout) bound.
func (r *Resolver) Close() error {
	if d := r.desk; d != nil {
		d.close()
	}
	return nil
}

// isLoopback reports a host that is never proxied.
func isLoopback(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	a, err := netip.ParseAddr(host)
	return err == nil && a.Unmap().IsLoopback()
}

// proxyURL turns a proxy setting ("host:port", "host port",
// "http://host:port/", "socks5://host") into a URL Transport accepts:
// scheme http, https, socks5 or socks5h. A value without a scheme gets
// def. It returns nil for anything else, port 0 included.
func proxyURL(s, def string) *url.URL {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	// Older KDE files write "host port" or "http://host port".
	if h, p, ok := strings.Cut(s, " "); ok {
		s = h + ":" + strings.TrimSpace(p)
	}
	if !strings.Contains(s, "://") {
		s = def + "://" + s
	}
	u, err := url.Parse(s)
	// A host ending in ":" is a scheme written twice, as GNOME's answer
	// is when the host setting holds a URL: "http://http://proxy:3128".
	if err != nil || u.Host == "" || u.Hostname() == "" || strings.HasSuffix(u.Host, ":") {
		return nil
	}
	switch u.Scheme = strings.ToLower(u.Scheme); u.Scheme {
	case "http", "https", "socks5", "socks5h":
	case "socks":
		u.Scheme = "socks5"
	default:
		return nil
	}
	if p := u.Port(); p != "" {
		if a, err := netip.ParseAddrPort("0.0.0.0:" + p); err != nil || a.Port() == 0 {
			return nil
		}
	}
	u.Path, u.RawPath, u.RawQuery, u.Fragment = "", "", "", ""
	return u
}

// bypass is a list of hosts that go direct, in the forms KDE's
// NoProxyFor, Windows' bypass list and NO_PROXY use: "*" (everything),
// "<local>" (names without a dot), "example.com" (it and its
// subdomains; that host only for Windows, see matchExact),
// ".example.com" (subdomains only), "*.example.com" and "10.*"
// (wildcards), "10.0.0.0/8" (CIDR), any of them with ":port", and an
// optional "scheme://" prefix, which is ignored.
type bypass []string

// match reports whether u goes direct, with "example.com" also matching
// its subdomains, as KDE and NO_PROXY mean it.
func (b bypass) match(u *url.URL) bool { return b.matchHost(u, false) }

// matchExact is match with "example.com" matching that host only, as
// Windows' bypass list means it (a subdomain needs "*.example.com").
func (b bypass) matchExact(u *url.URL) bool { return b.matchHost(u, true) }

// parseBypass splits a list on commas, semicolons and white space.
func parseBypass(s string) bypass {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return r == ',' || r == ';' || r == ' ' || r == '\t' || r == '\n' || r == '\r'
	})
}

func (b bypass) matchHost(u *url.URL, exact bool) bool {
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	port := u.Port()
	if port == "" {
		switch u.Scheme {
		case "https", "wss":
			port = "443"
		default:
			port = "80"
		}
	}
	addr, addrErr := netip.ParseAddr(host)
	for _, e := range b {
		if _, rest, ok := strings.Cut(e, "://"); ok {
			e = rest
		}
		if e == "*" {
			return true
		}
		if e == "<local>" {
			if addrErr != nil && !strings.Contains(host, ".") {
				return true
			}
			continue
		}
		if pr, err := netip.ParsePrefix(e); err == nil {
			if addrErr == nil && pr.Contains(addr.Unmap()) {
				return true
			}
			continue
		}
		if h, p, err := net.SplitHostPort(e); err == nil {
			if p != port {
				continue
			}
			e = h
		}
		e = strings.TrimSuffix(strings.Trim(e, "[]"), ".")
		// An address matches however it is written, as in Go's NO_PROXY.
		if a, err := netip.ParseAddr(e); err == nil {
			if addrErr == nil && a.Unmap() == addr.Unmap() {
				return true
			}
			continue
		}
		switch {
		case e == "":
		case strings.Contains(e, "*"):
			if wildcard(e, host) {
				return true
			}
		case strings.HasPrefix(e, "."):
			if strings.HasSuffix(host, e) {
				return true
			}
		case host == e || !exact && strings.HasSuffix(host, "."+e):
			return true
		}
	}
	return false
}

// wildcard matches s against pattern, where '*' matches any run of
// characters, dots included.
func wildcard(pattern, s string) bool {
	parts := strings.Split(pattern, "*")
	if !strings.HasPrefix(s, parts[0]) {
		return false
	}
	s = s[len(parts[0]):]
	last := parts[len(parts)-1]
	for _, p := range parts[1 : len(parts)-1] {
		i := strings.Index(s, p)
		if i < 0 {
			return false
		}
		s = s[i+len(p):]
	}
	return len(parts) == 1 && s == "" || len(parts) > 1 && strings.HasSuffix(s, last)
}

// requestURL is the URL handed to a desktop look-up (and so to a PAC
// script's FindProxyForURL): never user info or fragment, and for https
// and wss only "scheme://host[:port]/", as Chrome and Firefox do, since
// the path and query are secret to TLS and a PAC script can leak them
// (#554).
func requestURL(u *url.URL) string {
	switch strings.ToLower(u.Scheme) {
	case "https", "wss":
		c := url.URL{Scheme: u.Scheme, Host: u.Host, Path: "/"}
		return c.String()
	}
	c := *u
	c.User = nil
	c.Fragment, c.RawFragment = "", ""
	return c.String()
}
