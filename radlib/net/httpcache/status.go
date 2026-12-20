package httpcache

import (
	"net/http"
	"strings"
)

// setStatus appends the cache's member, with parameters params (already a
// valid sf-parameters serialization without the leading ";"), to resp's
// Cache-Status field, as appendCacheStatus does.
func setStatus(resp *http.Response, params string) {
	appendCacheStatus(resp.Header, CacheStatusName+"; "+params)
}

// appendCacheStatus combines h's Cache-Status field lines into one list
// and appends member to it; see the package documentation for malformed
// values.
func appendCacheStatus(h http.Header, member string) {
	v := combinedCacheStatus(h)
	if _, closed := splitList(v); !closed {
		v = ""
	}
	if v != "" {
		v += ", "
	}
	h.Set("Cache-Status", v+member)
}

// combinedCacheStatus returns h's Cache-Status field lines combined as
// RFC 9110 5.3 does, joined with ", ", skipping lines that are empty or
// only whitespace, and trimmed of leading and trailing whitespace. Lines
// are not trimmed one by one, so a string that spans two lines keeps its
// spaces.
func combinedCacheStatus(h http.Header) string {
	var lines []string
	for _, v := range h.Values("Cache-Status") {
		if strings.Trim(v, " \t") != "" {
			lines = append(lines, v)
		}
	}
	return strings.Trim(strings.Join(lines, ", "), " \t")
}

// findCacheStatus returns h's combined Cache-Status field, its members and
// the index of the last member whose cache identifier is name, or -1.
func findCacheStatus(h http.Header, name string) (string, []span, int) {
	v := combinedCacheStatus(h)
	members, _ := splitList(v)
	for i := len(members) - 1; i >= 0; i-- {
		if id, ok := cacheID(v[members[i].start:members[i].end]); ok && id == name {
			return v, members, i
		}
	}
	return v, members, -1
}

// CacheStatusMember returns the last member of h's Cache-Status field
// (RFC 9211) whose cache identifier is name, as text trimmed of
// surrounding whitespace, and true. If there is none (including when h is
// nil or has no Cache-Status field), it returns "", false; there are no
// other errors, and a malformed field is searched as far as it can be
// split. On a response a Transport returned,
// CacheStatusMember(resp.Header, CacheStatusName) is the Transport's own
// member, such as "radlib; hit" or "radlib; fwd=stale; fwd-status=304";
// the parameters after the name follow RFC 9211 2 (hit, fwd, fwd-status,
// stored, detail and so on; ttl would be in seconds).
//
// The field lines (under the canonical key "Cache-Status", as net/http
// stores them) are combined into one list (RFC 9110 5.3). The cache
// identifier is the member's leading sf-token or sf-string (radlib or
// "radlib", compared with name exactly, case-sensitively, after
// unescaping), followed directly by the end of the member or by ";" and
// its parameters, as RFC 9651 requires (no whitespace before ";"). Commas
// inside sf-strings do not split members; an unterminated string runs to
// the end of the field.
//
// CacheStatusMember only reads h and keeps no reference to it; the result
// is a new string. Like any use of an http.Header, it must not run
// concurrently with a change to h.
func CacheStatusMember(h http.Header, name string) (string, bool) {
	v, members, i := findCacheStatus(h, name)
	if i < 0 {
		return "", false
	}
	return v[members[i].start:members[i].end], true
}

// CutCacheStatus removes from h's Cache-Status field the member that
// CacheStatusMember(h, name) returns, and returns it and true. Applied with
// CacheStatusName to a response a Transport returned, it takes out the
// Transport's own member, which is always last, and leaves any member the
// origin server or an upstream cache sent under the same name; a caller
// that shows responses to untrusted code, such as a browser's Fetch API
// handing a response to a script, can use it to hide the cache's internals.
//
// CutCacheStatus changes h in place: the field lines are replaced by one
// line holding the combined field without that member and the comma
// before it (after it, in the first list segment); the other members' text
// is kept byte for byte. The field is deleted when nothing but whitespace
// is left. If no member is named name (including when h is nil), h is
// unchanged and CutCacheStatus returns "", false; there are no other
// errors. It keeps no reference to h, and the returned member is a new
// string. h must not be used by other goroutines during the call.
func CutCacheStatus(h http.Header, name string) (member string, ok bool) {
	v, members, i := findCacheStatus(h, name)
	if i < 0 {
		return "", false
	}
	m := members[i]
	var rest string
	if m.sepBefore >= 0 {
		rest = v[:m.sepBefore] + v[m.segEnd:]
	} else if m.segEnd < len(v) {
		rest = v[m.segEnd+1:] // drop the comma after the first segment
	}
	if rest = strings.Trim(rest, " \t"); rest == "" {
		h.Del("Cache-Status")
	} else {
		h.Set("Cache-Status", rest)
	}
	return v[m.start:m.end], true
}

// span locates a list member in a field value: start and end bound its
// text without OWS; segEnd is the index of the comma that ends its segment
// (or len of the value), sepBefore the index of the comma before it, or
// -1 in the first segment.
type span struct{ sepBefore, start, end, segEnd int }

// splitList splits a structured-field List into its members, skipping
// empty ones. Commas inside sf-strings (with their backslash escapes) do
// not split. closed is false if s ends inside a string.
func splitList(s string) (members []span, closed bool) {
	segStart, sep, quoted := 0, -1, false
	add := func(segEnd int) {
		st, en := segStart, segEnd
		for st < en && (s[st] == ' ' || s[st] == '\t') {
			st++
		}
		for en > st && (s[en-1] == ' ' || s[en-1] == '\t') {
			en--
		}
		if st < en {
			members = append(members, span{sepBefore: sep, start: st, end: en, segEnd: segEnd})
		}
	}
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case quoted && c == '\\':
			i++
		case c == '"':
			quoted = !quoted
		case !quoted && c == ',':
			add(i)
			sep, segStart = i, i+1
		}
	}
	add(len(s))
	return members, !quoted
}

// cacheID returns a member's cache identifier: an sf-token or sf-string at
// its start, followed directly by the end or by ";" (RFC 9651 allows no
// whitespace between an item and its parameters).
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
