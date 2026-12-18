package sysproxy

import (
	"bufio"
	"bytes"
	"net/url"
	"strconv"
	"strings"
)

// KDE's ProxyType values (KProtocolManager::ProxyType).
const (
	kdeNone   = 0
	kdeManual = 1
	kdePAC    = 2
	kdeWPAD   = 3
	kdeEnv    = 4
)

// kdeSettings are the [Proxy Settings] of KDE's kioslaverc, with
// environment-variable settings already looked up.
type kdeSettings struct {
	typ                int
	http, https, socks string
	noProxy            bypass
	reversed           bool // only the hosts in noProxy use the proxy
	pac                string
}

// maxKDEFile bounds the kioslaverc read; the real file is a few hundred
// bytes.
const maxKDEFile = 1 << 20

// parseKDE reads the [Proxy Settings] group of a kioslaverc. Keys and
// the group header may carry KConfig flags or a locale ("httpProxy[$e]",
// "[Proxy Settings][$i]"); those are ignored.
// With ProxyType 4 the proxy keys hold names of environment variables
// (comma-separated), looked up with getenv.
func parseKDE(data []byte, getenv func(string) string) kdeSettings {
	var k kdeSettings
	vals := map[string]string{}
	in := false
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(nil, maxKDEFile)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || line[0] == '#' {
			continue
		}
		if line[0] == '[' && !strings.Contains(line, "=") {
			in = kdeGroup(line) == "[Proxy Settings]"
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !in || !ok {
			continue
		}
		key = strings.TrimSpace(key)
		if i := strings.IndexByte(key, '['); i >= 0 {
			key = strings.TrimSpace(key[:i])
		}
		vals[key] = strings.TrimSpace(val)
	}
	k.typ, _ = strconv.Atoi(vals["ProxyType"])
	get := func(key string) string { return vals[key] }
	if k.typ == kdeEnv {
		get = func(key string) string {
			for _, name := range strings.Split(vals[key], ",") {
				if name = strings.TrimSpace(name); name != "" {
					if v := getenv(name); v != "" {
						return v
					}
				}
			}
			return ""
		}
	}
	k.http, k.https, k.socks = get("httpProxy"), get("httpsProxy"), get("socksProxy")
	k.noProxy = parseBypass(get("NoProxyFor"))
	k.reversed = vals["ReversedException"] == "true"
	k.pac = vals["Proxy Config Script"]
	return k
}

// kdeGroup returns a group header line without its trailing KConfig
// flags: "[Proxy Settings][$i]" is "[Proxy Settings]". A subgroup
// ("[Proxy Settings][Sub]") is kept whole.
func kdeGroup(line string) string {
	for strings.HasSuffix(line, "]") {
		i := strings.LastIndex(line, "[$")
		if i <= 0 || strings.Contains(line[i:len(line)-1], "]") {
			break
		}
		line = line[:i]
	}
	return line
}

// manual reports settings that name proxies this package applies itself.
func (k *kdeSettings) manual() bool { return k.typ == kdeManual || k.typ == kdeEnv }

// auto reports settings that ask for a PAC script or WPAD.
func (k *kdeSettings) auto() bool { return k.typ == kdePAC || k.typ == kdeWPAD }

// proxy picks the proxy for u from manual settings: the one for the
// URL's scheme, else the SOCKS proxy, else direct.
func (k *kdeSettings) proxy(u *url.URL) *url.URL {
	if k.noProxy.match(u) != k.reversed {
		return nil
	}
	s := k.http
	if u.Scheme == "https" || u.Scheme == "wss" {
		s = k.https
	}
	if p := proxyURL(s, "http"); p != nil {
		return p
	}
	return proxyURL(k.socks, "socks5")
}
