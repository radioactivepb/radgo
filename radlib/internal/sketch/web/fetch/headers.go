package fetch

import (
	"sort"
	"strconv"
	"strings"

	"git.radon.win/radon/radgo/radlib/net/mimesniff"
)

// Header rules of the Fetch Standard (2.2.2 "Headers" and 2.2.1
// "Methods"), over http.Header.

// maxListItems bounds the items accepted from one CORS list header
// (Access-Control-Allow-Methods, -Allow-Headers, -Expose-Headers), so a
// hostile response cannot make the preflight cache or the filtered view
// large. Chromium has no such cap; real responses name a handful.
const maxListItems = 1024

func isCORSSafelistedMethod(m string) bool { return m == "GET" || m == "HEAD" || m == "POST" }

func isForbiddenMethod(m string) bool {
	return strings.EqualFold(m, "CONNECT") || strings.EqualFold(m, "TRACE") || strings.EqualFold(m, "TRACK")
}

// isToken reports whether s is an RFC 9110 token (method, field-name).
func isToken(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !isTokenByte(s[i]) {
			return false
		}
	}
	return true
}

func isTokenByte(c byte) bool {
	if 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' {
		return true
	}
	return strings.IndexByte("!#$%&'*+-.^_`|~", c) >= 0
}

var forbiddenRequestHeaders = map[string]bool{
	"accept-charset": true, "accept-encoding": true, "access-control-request-headers": true,
	"access-control-request-method": true, "connection": true, "content-length": true,
	"cookie": true, "cookie2": true, "date": true, "dnt": true, "expect": true, "host": true,
	"keep-alive": true, "origin": true, "referer": true, "set-cookie": true, "te": true,
	"trailer": true, "transfer-encoding": true, "upgrade": true, "via": true,
}

// isForbiddenRequestHeader implements "forbidden request-header" for one
// (name, value) pair.
func isForbiddenRequestHeader(name, value string) bool {
	n := strings.ToLower(name)
	if forbiddenRequestHeaders[n] || strings.HasPrefix(n, "proxy-") || strings.HasPrefix(n, "sec-") {
		return true
	}
	if n == "x-http-method" || n == "x-http-method-override" || n == "x-method-override" {
		for _, m := range splitList(value) {
			if isForbiddenMethod(m) {
				return true
			}
		}
	}
	return false
}

// isForbiddenResponseHeaderName: Set-Cookie and Set-Cookie2.
func isForbiddenResponseHeaderName(name string) bool {
	return strings.EqualFold(name, "Set-Cookie") || strings.EqualFold(name, "Set-Cookie2")
}

var requestBodyHeaders = []string{"Content-Encoding", "Content-Language", "Content-Location", "Content-Type"}

func isCORSUnsafeRequestHeaderByte(c byte) bool {
	if c < 0x20 && c != 0x09 {
		return true
	}
	switch c {
	case '"', '(', ')', ':', '<', '>', '?', '@', '[', '\\', ']', '{', '}', 0x7F:
		return true
	}
	return false
}

func hasCORSUnsafeByte(v string) bool {
	for i := 0; i < len(v); i++ {
		if isCORSUnsafeRequestHeaderByte(v[i]) {
			return true
		}
	}
	return false
}

// isCORSSafelistedRequestHeader implements "CORS-safelisted request-header"
// for one header (name, value).
func isCORSSafelistedRequestHeader(name, value string) bool {
	if len(value) > 128 {
		return false
	}
	switch strings.ToLower(name) {
	case "accept":
		return !hasCORSUnsafeByte(value)
	case "accept-language", "content-language":
		for i := 0; i < len(value); i++ {
			c := value[i]
			if !('0' <= c && c <= '9' || 'A' <= c && c <= 'Z' || 'a' <= c && c <= 'z' ||
				strings.IndexByte(" *,-.;=", c) >= 0) {
				return false
			}
		}
		return true
	case "content-type":
		if hasCORSUnsafeByte(value) {
			return false
		}
		mt, ok := mimesniff.ParseMIMEType(isomorphicDecode(value))
		if !ok {
			return false
		}
		switch mt.Essence() {
		case "application/x-www-form-urlencoded", "multipart/form-data", "text/plain":
			return true
		}
		return false
	case "range":
		start, _, ok := parseSingleRange(value, false)
		return ok && start >= 0
	}
	return false
}

// isomorphicDecode maps each byte to the code point of the same value.
func isomorphicDecode(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			b := make([]rune, len(s))
			for j := 0; j < len(s); j++ {
				b[j] = rune(s[j])
			}
			return string(b)
		}
	}
	return s
}

// parseSingleRange implements "parse a single range header value". A
// missing start or end is -1. ok is false on failure.
func parseSingleRange(v string, allowWhitespace bool) (start, end int64, ok bool) {
	if !strings.HasPrefix(v, "bytes") {
		return 0, 0, false
	}
	p := v[5:]
	ws := func() {
		if allowWhitespace {
			p = strings.TrimLeft(p, " \t")
		}
	}
	digits := func() (int64, bool) {
		i := 0
		for i < len(p) && '0' <= p[i] && p[i] <= '9' {
			i++
		}
		if i == 0 {
			return -1, true
		}
		n, err := strconv.ParseInt(p[:i], 10, 64)
		p = p[i:]
		return n, err == nil
	}
	ws()
	if p == "" || p[0] != '=' {
		return 0, 0, false
	}
	p = p[1:]
	ws()
	start, ok1 := digits()
	ws()
	if !ok1 || p == "" || p[0] != '-' {
		return 0, 0, false
	}
	p = p[1:]
	ws()
	end, ok2 := digits()
	if !ok2 || p != "" || start < 0 && end < 0 || start >= 0 && end >= 0 && start > end {
		return 0, 0, false
	}
	return start, end, true
}

// corsUnsafeRequestHeaderNames implements "CORS-unsafe request-header
// names": sorted, lowercase, unique.
func corsUnsafeRequestHeaderNames(h Header) []string {
	var unsafe, potentially []string
	size := 0
	for name, values := range h {
		for _, v := range values {
			if !isCORSSafelistedRequestHeader(name, v) {
				unsafe = append(unsafe, name)
			} else {
				potentially = append(potentially, name)
				size += len(v)
			}
		}
	}
	if size > 1024 {
		unsafe = append(unsafe, potentially...)
	}
	return sortedLowercaseSet(unsafe)
}

func sortedLowercaseSet(names []string) []string {
	if len(names) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(names))
	var out []string
	for _, n := range names {
		l := strings.ToLower(n)
		if !seen[l] {
			seen[l] = true
			out = append(out, l)
		}
	}
	sort.Strings(out)
	return out
}

// headerGet implements the Fetch "get": every value of name joined with
// ", ", and false when the header is absent.
func headerGet(h Header, name string) (string, bool) {
	vs := h.Values(name)
	if len(vs) == 0 {
		return "", false
	}
	return strings.Join(vs, ", "), true
}

// splitList implements "get, decode, and split" on one value: split on
// commas outside quoted strings, trim HTTP tab and space. Quoted strings
// keep their contents without the quotes (backslash escapes resolved).
func splitList(v string) []string {
	var out []string
	var b strings.Builder
	for i := 0; i < len(v); {
		c := v[i]
		switch {
		case c == '"':
			i++
			for i < len(v) && v[i] != '"' {
				if v[i] == '\\' && i+1 < len(v) {
					i++
				}
				b.WriteByte(v[i])
				i++
			}
			i++ // closing quote, or past the end
		case c == ',':
			out = append(out, strings.Trim(b.String(), " \t"))
			b.Reset()
			i++
		default:
			b.WriteByte(c)
			i++
		}
	}
	return append(out, strings.Trim(b.String(), " \t"))
}

// ParseAllowList extracts the values of a CORS list header for the
// preflight and the filtered view: Access-Control-Allow-Methods
// (#method), Access-Control-Allow-Headers and
// Access-Control-Expose-Headers (#field-name). It implements the Fetch
// Standard's "extracting header list values": every field line is split on
// commas, empty elements are skipped as RFC 9110 lists allow, and each
// element must be a token, or the result is failure (ok false). A header
// that is absent gives nil, true. More than 1024 elements is failure.
// The values keep their case; methods compare case-sensitively and header
// names case-insensitively. Safe for concurrent use; it does not keep
// values.
func ParseAllowList(values []string) (items []string, ok bool) {
	for _, v := range values {
		for _, p := range strings.Split(v, ",") {
			p = strings.Trim(p, " \t")
			if p == "" {
				continue
			}
			if !isToken(p) || len(items) == maxListItems {
				return nil, false
			}
			items = append(items, p)
		}
	}
	return items, true
}

// ParseMaxAge parses Access-Control-Max-Age (delta-seconds, one field
// line). ok is false when the header is absent, repeated or not a
// non-negative decimal number; the caller then uses the default of 5
// seconds. Values beyond 2^31-1 seconds are clamped to that. Safe for
// concurrent use.
func ParseMaxAge(values []string) (seconds int64, ok bool) {
	if len(values) != 1 {
		return 0, false
	}
	v := strings.Trim(values[0], " \t")
	if v == "" {
		return 0, false
	}
	for i := 0; i < len(v); i++ {
		if v[i] < '0' || v[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n > 1<<31-1 {
		n = 1<<31 - 1
	}
	return n, true
}

func containsFold(list []string, s string) bool {
	for _, x := range list {
		if strings.EqualFold(x, s) {
			return true
		}
	}
	return false
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// badPorts is the Fetch Standard's "bad port" table (fetch.bs, Port
// blocking).
var badPorts = map[int]bool{
	0: true, 1: true, 7: true, 9: true, 11: true, 13: true, 15: true, 17: true, 19: true, 20: true,
	21: true, 22: true, 23: true, 25: true, 37: true, 42: true, 43: true, 53: true, 69: true,
	77: true, 79: true, 87: true, 95: true, 101: true, 102: true, 103: true, 104: true, 109: true,
	110: true, 111: true, 113: true, 115: true, 117: true, 119: true, 123: true, 135: true,
	137: true, 139: true, 143: true, 161: true, 179: true, 389: true, 427: true, 465: true,
	512: true, 513: true, 514: true, 515: true, 526: true, 530: true, 531: true, 532: true,
	540: true, 548: true, 554: true, 556: true, 563: true, 587: true, 601: true, 636: true,
	989: true, 990: true, 993: true, 995: true, 1719: true, 1720: true, 1723: true, 2049: true,
	3659: true, 4045: true, 4190: true, 5060: true, 5061: true, 6000: true, 6566: true,
	6665: true, 6666: true, 6667: true, 6668: true, 6669: true, 6679: true, 6697: true,
	10080: true,
}

// IsBadPort reports whether port is on the Fetch Standard's bad port list
// (port 0, SMTP, SSH, IRC and so on), which the loader will refuse for http
// and https URLs with ReasonPort.
func IsBadPort(port int) bool { return badPorts[port] }
