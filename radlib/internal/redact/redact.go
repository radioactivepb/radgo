// Package redact keeps the password of a URL out of error messages and
// logs. Errors of an http.Client already leave it out; those of url.Parse
// and http.NewRequest, and messages a package builds itself, do not.
package redact

import (
	"errors"
	"net/url"
	"strings"
)

// URL returns s, a URL as the caller of a package gave it, for a message:
// a password in it is replaced by "xxxxx", as url.URL.Redacted does, also
// when s is not a well-formed URL.
func URL(s string) string {
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return text(s)
	}
	if i := strings.IndexAny(s, "?#"); i >= 0 && u.Path == "" && strings.Contains(s[i:], "@") {
		// "https://me:123#x@host/" is more likely a password than a port
		// and a fragment.
		if r := text(s); r != s {
			return r
		}
		return s[:i+1] + "xxxxx" + s[strings.LastIndexByte(s, '@'):]
	}
	if _, ok := u.User.Password(); ok {
		return u.Redacted()
	}
	return s
}

// Parse is url.Parse with an error that does not show a password in s.
func Parse(s string) (*url.URL, error) {
	u, err := url.Parse(s)
	if err != nil {
		if r := text(s); r != s {
			// The reason may quote a part of the password too, such as
			// an "invalid port" when it holds a "/".
			err = &url.Error{Op: "parse", URL: r, Err: errors.New("malformed URL")}
		}
		return nil, err
	}
	return u, nil
}

// text replaces what may be a password in a URL that net/url cannot
// split: everything from the first ":" after the scheme to the last "@".
func text(s string) string {
	from := 0
	if i := strings.Index(s, "://"); i >= 0 && !strings.ContainsAny(s[:i], ":@") {
		from = i + 3
	}
	i, at := strings.IndexByte(s[from:], ':'), strings.LastIndexByte(s, '@')
	if i < 0 || at < from+i {
		return s
	}
	return s[:from+i+1] + "xxxxx" + s[at:]
}
