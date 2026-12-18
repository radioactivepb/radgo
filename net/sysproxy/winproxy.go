package sysproxy

import (
	"net/url"
	"strings"
)

// winProxy picks the proxy for u from a Windows proxy list, as the
// Internet Options and WinHTTP write it: "host:port" for every scheme,
// or "http=host:port;https=host:port", entries separated by semicolons
// or white space. A scheme's own entry wins over a plain one. "socks="
// entries are skipped: Windows means SOCKS4 by them, which
// net/http.Transport does not speak.
func winProxy(list string, u *url.URL) *url.URL {
	want := "http"
	if u.Scheme == "https" || u.Scheme == "wss" {
		want = "https"
	}
	var plain *url.URL
	for _, e := range strings.FieldsFunc(list, func(r rune) bool {
		return r == ';' || r == ' ' || r == '\t' || r == '\r' || r == '\n'
	}) {
		key, val, ok := strings.Cut(e, "=")
		if !ok {
			if plain == nil {
				plain = proxyURL(e, "http")
			}
			continue
		}
		if strings.EqualFold(key, want) {
			if p := proxyURL(val, "http"); p != nil {
				return p
			}
		}
	}
	return plain
}
