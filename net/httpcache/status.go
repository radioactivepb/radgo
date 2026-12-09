package httpcache

import (
	"net/http"
	"strings"
)

// Cache-Status (RFC 9211) is a structured-field List (RFC 9651) with one
// member per cache that handled the response, the cache closest to the
// user last. The Transport appends its own member, named CacheStatusName,
// to whatever the origin server and upstream caches sent. It does not
// re-serialize or validate their members: a malformed upstream value is
// kept byte for byte (whitespace-only field lines are dropped), and the
// cache's member is still appended, so a strict structured-field parser
// rejects the combined field just as it would have rejected the upstream
// one. The exception is an upstream value with an unterminated sf-string,
// which would swallow the cache's member into the string for any list
// parser (including CutCacheStatus): that value is dropped and the cache's
// member is the whole field. Stored responses keep the upstream field as received; the cache's
// own member is added only to each response it returns, never stored, so
// every returned response has exactly one member from this cache, at the
// end.

// setStatus appends the cache's member, with parameters params (already a
// valid sf-parameters serialization without the leading ";"), to resp's
// Cache-Status field. All existing field lines are combined into one.
func setStatus(resp *http.Response, params string) {
	appendCacheStatus(resp.Header, CacheStatusName+"; "+params)
}

func appendCacheStatus(h http.Header, member string) {
	var parts []string
	for _, v := range h.Values("Cache-Status") {
		if v = strings.Trim(v, " \t"); v != "" {
			parts = append(parts, v)
		}
	}
	if _, closed := splitList(strings.Join(parts, ",")); !closed {
		parts = nil
	}
	h.Set("Cache-Status", strings.Join(append(parts, member), ", "))
}

// CutCacheStatus removes from h's Cache-Status field (RFC 9211) the last
// list member whose cache identifier is name, and returns that member's
// text, trimmed, and true. A Transport's own member is the last one named
// CacheStatusName, so CutCacheStatus(h, CacheStatusName) takes it out of a
// response the Transport returned and leaves any member the origin server
// or an upstream cache sent under the same name. The identifier may be a
// token or a string (radlib or "radlib"). The other members are kept as
// they were, combined into one field line; the field is deleted when none
// is left. If no member is named name, h is unchanged and CutCacheStatus
// returns "", false. Commas inside quoted strings do not split members; an
// unterminated string runs to the end of the field.
func CutCacheStatus(h http.Header, name string) (member string, ok bool) {
	vs := h.Values("Cache-Status")
	if len(vs) == 0 {
		return "", false
	}
	members, _ := splitList(strings.Join(vs, ","))
	for i := len(members) - 1; i >= 0; i-- {
		if id, ok := cacheID(members[i]); ok && id == name {
			member = members[i]
			rest := append(members[:i:i], members[i+1:]...)
			if len(rest) == 0 {
				h.Del("Cache-Status")
			} else {
				h.Set("Cache-Status", strings.Join(rest, ", "))
			}
			return member, true
		}
	}
	return "", false
}

// splitList splits a structured-field List into its members' text, trimmed
// of OWS, skipping empty members. Commas inside sf-strings (with their
// backslash escapes) do not split. closed is false if s ends inside a
// string.
func splitList(s string) (members []string, closed bool) {
	start, quoted := 0, false
	add := func(m string) {
		if m = strings.Trim(m, " \t"); m != "" {
			members = append(members, m)
		}
	}
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case quoted && c == '\\':
			i++
		case c == '"':
			quoted = !quoted
		case !quoted && c == ',':
			add(s[start:i])
			start = i + 1
		}
	}
	add(s[start:])
	return members, !quoted
}

// cacheID returns a member's cache identifier: an sf-token or sf-string at
// its start, followed by the end, parameters or OWS.
func cacheID(m string) (string, bool) {
	if m == "" {
		return "", false
	}
	var id string
	var rest string
	if m[0] == '"' {
		var b strings.Builder
		i := 1
		for ; i < len(m); i++ {
			c := m[i]
			if c == '\\' {
				if i+1 >= len(m) || (m[i+1] != '"' && m[i+1] != '\\') {
					return "", false
				}
				i++
				b.WriteByte(m[i])
				continue
			}
			if c == '"' {
				break
			}
			if c < 0x20 || c > 0x7e {
				return "", false
			}
			b.WriteByte(c)
		}
		if i >= len(m) {
			return "", false
		}
		id, rest = b.String(), m[i+1:]
	} else {
		c := m[0]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '*') {
			return "", false
		}
		i := 1
		for i < len(m) && (isTchar(m[i]) || m[i] == ':' || m[i] == '/') {
			i++
		}
		id, rest = m[:i], m[i:]
	}
	rest = strings.TrimLeft(rest, " \t")
	if rest != "" && rest[0] != ';' {
		return "", false
	}
	return id, true
}

func isTchar(c byte) bool {
	switch {
	case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		return true
	}
	return strings.IndexByte("!#$%&'*+-.^_`|~", c) >= 0
}
