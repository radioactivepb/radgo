package sysproxy

import (
	"net"
	"net/url"
	"strconv"
	"strings"
)

// macSettings are the proxy settings macOS reports for the current
// network (CFNetworkCopySystemProxySettings, keys as in
// SystemConfiguration's kSCPropNetProxies*).
type macSettings struct {
	httpOn, httpsOn, socksOn       bool
	httpHost, httpsHost, socksHost string
	httpPort, httpsPort, socksPort int
	exceptions                     bypass // ExceptionsList
	excludeSimple                  bool   // ExcludeSimpleHostnames
	pacOn                          bool   // ProxyAutoConfigEnable
	pacURL                         string // ProxyAutoConfigURLString
	wpad                           bool   // ProxyAutoDiscoveryEnable
}

// macMaxExceptions bounds the bypass list taken from the settings.
const macMaxExceptions = 4096

// macExceptions turns macOS's bypass list into a bypass, writing its
// short network form "169.254/16" as "169.254.0.0/16".
func macExceptions(list []string) bypass {
	var b bypass
	for _, e := range list {
		if len(b) == macMaxExceptions {
			break
		}
		e = strings.ToLower(strings.TrimSpace(e))
		if a, bits, ok := strings.Cut(e, "/"); ok && !strings.Contains(a, ":") {
			parts := strings.Split(a, ".")
			for len(parts) < 4 {
				parts = append(parts, "0")
			}
			e = strings.Join(parts, ".") + "/" + bits
		}
		if e != "" {
			b = append(b, e)
		}
	}
	return b
}

// auto reports settings that ask for a PAC script or WPAD, which macOS
// evaluates only through a callback this package cannot take.
func (m *macSettings) auto() bool { return m.pacOn && m.pacURL != "" || m.wpad }

func macProxy(on bool, host string, port int, scheme string) *url.URL {
	host = strings.Trim(strings.TrimSpace(host), "[]")
	if !on || host == "" {
		return nil
	}
	if port > 0 && port <= 65535 {
		host = net.JoinHostPort(host, strconv.Itoa(port))
	} else if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return proxyURL(host, scheme)
}

// proxy picks the proxy for u: the web proxy for http, the secure web
// proxy for https, and the SOCKS proxy for anything those leave out,
// other schemes included.
// With no manual proxy, or with a PAC script or WPAD on, the request is
// left undecided. The bypass list is matched as macOS shows it: a name
// is that host only ("*.example.com" for its subdomains).
func (m *macSettings) proxy(u *url.URL) (*url.URL, bool) {
	if m.auto() {
		return nil, false
	}
	hp := macProxy(m.httpOn, m.httpHost, m.httpPort, "http")
	hsp := macProxy(m.httpsOn, m.httpsHost, m.httpsPort, "http")
	sp := macProxy(m.socksOn, m.socksHost, m.socksPort, "socks5")
	if hp == nil && hsp == nil && sp == nil {
		return nil, false
	}
	host := u.Hostname()
	if m.exceptions.matchExact(u) || m.excludeSimple && !strings.Contains(host, ".") && !strings.Contains(host, ":") {
		return nil, true
	}
	var p *url.URL
	switch u.Scheme {
	case "http", "ws":
		p = hp
	case "https", "wss":
		p = hsp
	}
	if p == nil {
		p = sp
	}
	return p, true
}

func (m *macSettings) status() Status {
	switch {
	case m.auto():
		st := Status{Source: SourceMacOS, UnresolvedPAC: true}
		if m.pacOn {
			st.PACURL = m.pacURL
		}
		return st
	case m.httpOn && m.httpHost != "" || m.httpsOn && m.httpsHost != "" || m.socksOn && m.socksHost != "":
		return Status{Source: SourceMacOS}
	}
	return Status{}
}
