package httpcache

import (
	"net/http"
	"strconv"
	"strings"
	"time"
)

// directives is a parsed Cache-Control field (RFC 9111 5.2). Names are
// lower-cased; a directive without a value maps to "".
type directives map[string]string

func parseCacheControl(h http.Header) directives {
	d := directives{}
	for _, v := range h.Values("Cache-Control") {
		for len(v) > 0 {
			var part string
			// Split on commas outside quoted strings.
			inQ := false
			i := 0
			for ; i < len(v); i++ {
				c := v[i]
				if c == '"' {
					inQ = !inQ
				} else if c == '\\' && inQ {
					i++
				} else if c == ',' && !inQ {
					break
				}
			}
			if i > len(v) {
				i = len(v)
			}
			part, v = v[:i], v[min(i+1, len(v)):]
			name, val, _ := strings.Cut(strings.TrimSpace(part), "=")
			name = strings.ToLower(strings.TrimSpace(name))
			if name == "" {
				continue
			}
			val = strings.TrimSpace(val)
			if len(val) >= 2 && val[0] == '"' && val[len(val)-1] == '"' {
				val = val[1 : len(val)-1]
			}
			if _, dup := d[name]; dup {
				// RFC 9111 4.2.1: conflicting duplicates make the most
				// restrictive reading win; for durations that is the
				// smallest.
				if old, ok1 := parseSeconds(d[name]); ok1 {
					if nv, ok2 := parseSeconds(val); ok2 && nv < old {
						d[name] = val
					}
				}
				continue
			}
			d[name] = val
		}
	}
	return d
}

func (d directives) has(name string) bool {
	_, ok := d[name]
	return ok
}

// seconds returns a delta-seconds directive value. Invalid values report
// ok=false, so the directive is treated as absent... except that RFC 9111
// says an invalid max-age makes the response stale; callers handle that.
func (d directives) seconds(name string) (time.Duration, bool) {
	v, ok := d[name]
	if !ok {
		return 0, false
	}
	n, ok := parseSeconds(v)
	if !ok {
		return 0, false
	}
	return n, true
}

func parseSeconds(v string) (time.Duration, bool) {
	if v == "" {
		return 0, false
	}
	for i := 0; i < len(v); i++ {
		if v[i] < '0' || v[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n > 1<<31 {
		n = 1 << 31 // RFC 9111 1.2.2
	}
	return time.Duration(n) * time.Second, true
}

func parseHTTPDate(v string) (time.Time, bool) {
	if v == "" {
		return time.Time{}, false
	}
	t, err := http.ParseTime(v)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}
