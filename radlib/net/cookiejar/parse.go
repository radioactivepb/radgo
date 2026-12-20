package cookiejar

import (
	"strconv"
	"strings"
	"time"
)

// SameSite is a cookie's same-site enforcement mode.
type SameSite uint8

const (
	// SameSiteDefault is used when the attribute is absent or unknown.
	// Retrieval treats it as Lax.
	SameSiteDefault SameSite = iota
	// SameSiteNone, SameSiteLax and SameSiteStrict are the attribute's
	// values.
	SameSiteNone
	SameSiteLax
	SameSiteStrict
)

// String returns the SameSite as readable text.
func (s SameSite) String() string {
	switch s {
	case SameSiteNone:
		return "None"
	case SameSiteLax:
		return "Lax"
	case SameSiteStrict:
		return "Strict"
	}
	return "Default"
}

// SetCookie is a parsed Set-Cookie field value (RFC 6265bis 5.6). Each
// attribute keeps its last occurrence, as the storage model wants.
type SetCookie struct {
	Name, Value string

	HasExpires  bool
	Expires     time.Time
	HasMaxAge   bool
	MaxAge      int64 // seconds; <= 0 means expire now
	HasDomain   bool
	Domain      string // leading dot removed, lower-cased; "" means host-only
	HasPath     bool
	Path        string // only set when it starts with "/"
	Secure      bool
	HTTPOnly    bool
	SameSite    SameSite
	HasSameSite bool
	Partitioned bool
}

func isCTL(c byte) bool { return c <= 0x08 || c >= 0x0a && c <= 0x1f || c == 0x7f }

func hasCTL(s string) bool {
	for i := 0; i < len(s); i++ {
		if isCTL(s[i]) {
			return true
		}
	}
	return false
}

func trimWSP(s string) string { return strings.Trim(s, " \t") }

// ParseSetCookie parses a Set-Cookie value. ok is false when the cookie
// must be ignored.
func ParseSetCookie(v string) (sc SetCookie, ok bool) {
	if hasCTL(v) {
		return sc, false
	}
	nvp, attrs, _ := strings.Cut(v, ";")
	if name, value, found := strings.Cut(nvp, "="); found {
		sc.Name, sc.Value = trimWSP(name), trimWSP(value)
	} else {
		sc.Value = trimWSP(nvp)
	}
	if len(sc.Name)+len(sc.Value) > 4096 {
		return sc, false
	}
	for attrs != "" {
		var av string
		av, attrs, _ = strings.Cut(attrs, ";")
		name, value, _ := strings.Cut(av, "=")
		name, value = trimWSP(name), trimWSP(value)
		if len(value) > 1024 {
			continue
		}
		switch strings.ToLower(name) {
		case "expires":
			if t, ok := ParseCookieDate(value); ok {
				sc.HasExpires, sc.Expires = true, t
			}
		case "max-age":
			if n, ok := parseMaxAge(value); ok {
				sc.HasMaxAge, sc.MaxAge = true, n
			}
		case "domain":
			// An empty value is kept, as RFC 6265bis 5.6.3 and Chromium do:
			// the last Domain attribute wins, and an empty one makes the
			// cookie host-only. RFC 6265 ignored it instead.
			value = strings.TrimPrefix(value, ".")
			sc.HasDomain, sc.Domain = true, strings.ToLower(value)
		case "path":
			if value == "" || value[0] != '/' {
				sc.HasPath, sc.Path = true, ""
			} else {
				sc.HasPath, sc.Path = true, value
			}
		case "secure":
			sc.Secure = true
		case "httponly":
			sc.HTTPOnly = true
		case "samesite":
			sc.HasSameSite = true
			switch strings.ToLower(value) {
			case "none":
				sc.SameSite = SameSiteNone
			case "strict":
				sc.SameSite = SameSiteStrict
			case "lax":
				sc.SameSite = SameSiteLax
			default:
				sc.SameSite = SameSiteDefault
			}
		case "partitioned":
			sc.Partitioned = true
		}
	}
	return sc, true
}

func parseMaxAge(v string) (int64, bool) {
	if v == "" || v == "-" || !(v[0] == '-' || '0' <= v[0] && v[0] <= '9') {
		return 0, false
	}
	for i := 1; i < len(v); i++ {
		if v[i] < '0' || v[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		// Overflow: a very large positive or negative number.
		if v[0] == '-' {
			return -1, true
		}
		return 1 << 40, true
	}
	return n, true
}

func isDelimiter(c byte) bool {
	return c == 0x09 || c >= 0x20 && c <= 0x2f || c >= 0x3b && c <= 0x40 || c >= 0x5b && c <= 0x60 || c >= 0x7b && c <= 0x7e
}

var months = [...]string{"jan", "feb", "mar", "apr", "may", "jun", "jul", "aug", "sep", "oct", "nov", "dec"}

// digits parses min..max leading digits of s and requires the rest, if
// any, to start with a non-digit. It returns the value and the remainder.
func digits(s string, min, max int) (int, string, bool) {
	n := 0
	for n < len(s) && s[n] >= '0' && s[n] <= '9' {
		n++
	}
	if n < min || n > max {
		return 0, "", false
	}
	v, _ := strconv.Atoi(s[:n])
	return v, s[n:], true
}

// ParseCookieDate implements the cookie date algorithm (RFC 6265bis
// 5.1.1).
func ParseCookieDate(s string) (time.Time, bool) {
	var (
		foundTime, foundDay, foundMonth, foundYear bool
		hour, minute, second, day, month, year     int
	)
	for i := 0; i < len(s); {
		for i < len(s) && isDelimiter(s[i]) {
			i++
		}
		start := i
		for i < len(s) && !isDelimiter(s[i]) {
			i++
		}
		tok := s[start:i]
		if tok == "" {
			continue
		}
		if !foundTime {
			if h, rest, ok := digits(tok, 1, 2); ok && strings.HasPrefix(rest, ":") {
				if m, rest, ok := digits(rest[1:], 1, 2); ok && strings.HasPrefix(rest, ":") {
					if sec, _, ok := digits(rest[1:], 1, 2); ok {
						foundTime, hour, minute, second = true, h, m, sec
						continue
					}
				}
			}
		}
		if !foundDay {
			if d, _, ok := digits(tok, 1, 2); ok {
				foundDay, day = true, d
				continue
			}
		}
		if !foundMonth && len(tok) >= 3 {
			p := strings.ToLower(tok[:3])
			for mi, m := range months {
				if p == m {
					foundMonth, month = true, mi+1
					break
				}
			}
			if foundMonth {
				continue
			}
		}
		if !foundYear {
			if y, _, ok := digits(tok, 2, 4); ok {
				foundYear, year = true, y
				continue
			}
		}
	}
	if year >= 70 && year <= 99 {
		year += 1900
	} else if year >= 0 && year <= 69 && foundYear {
		year += 2000
	}
	if !foundTime || !foundDay || !foundMonth || !foundYear {
		return time.Time{}, false
	}
	if day < 1 || day > 31 || year < 1601 || hour > 23 || minute > 59 || second > 59 {
		return time.Time{}, false
	}
	t := time.Date(year, time.Month(month), day, hour, minute, second, 0, time.UTC)
	if t.Day() != day {
		return time.Time{}, false // e.g. February 30
	}
	return t, true
}
