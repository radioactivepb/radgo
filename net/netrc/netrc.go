// Package netrc reads credentials from .netrc files, contributed from
// gurl (radon/gurl netrc.go).
//
//	e, ok, err := netrc.Lookup("", "example.com") // ~/.netrc, then ~/_netrc
//	if ok {
//		req.SetBasicAuth(e.Login, e.Password)
//	}
//
// The first "machine" entry whose name matches the host (case-insensitive)
// wins, as in curl; otherwise the "default" entry is used. Tokens may be
// double-quoted, with backslash escapes inside quotes, and "#" starts a
// comment at the beginning of a token.
//
// # Status
//
// Experimental: handed over from gurl as-is (radon/radlib-go#52). The API
// will be reworked to API.md before 2.0. Known gap: a "macdef" skips only
// the macro name, not the macro body up to the blank line.
package netrc

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// DefaultMaxSize is the largest .netrc file Lookup reads, in bytes.
const DefaultMaxSize = 1 << 20

// ErrTooLarge is returned when a file is larger than DefaultMaxSize.
var ErrTooLarge = errors.New("netrc: file too large")

// Entry is a login and password from a .netrc file.
type Entry struct {
	Login    string
	Password string
}

// Lookup reads the .netrc file at path and finds the entry for host.
// An empty path means ~/.netrc, or ~/_netrc when that does not exist. A
// leading "~/" in path is the home directory. ok is false when no entry
// applies; a file that does not exist is not an error.
func Lookup(path, host string) (e Entry, ok bool, err error) {
	if path == "" {
		h, err := os.UserHomeDir()
		if err != nil {
			return Entry{}, false, nil
		}
		path = filepath.Join(h, ".netrc")
		if _, err := os.Stat(path); err != nil {
			path = filepath.Join(h, "_netrc")
		}
	}
	f, err := os.Open(expandHome(path))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Entry{}, false, nil
		}
		return Entry{}, false, fmt.Errorf("netrc: %w", err)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, DefaultMaxSize+1))
	if err != nil {
		return Entry{}, false, fmt.Errorf("netrc: %w", err)
	}
	if len(data) > DefaultMaxSize {
		return Entry{}, false, ErrTooLarge
	}
	e, ok = Find(data, host)
	return e, ok, nil
}

// Find looks up host in the contents of a .netrc file.
func Find(data []byte, host string) (Entry, bool) {
	toks := tokens(string(data))
	var cur, def, found *Entry
	for i := 0; i < len(toks); i++ {
		switch toks[i] {
		case "machine":
			if i+1 < len(toks) {
				i++
				cur = &Entry{}
				if found == nil && strings.EqualFold(toks[i], host) {
					found = cur
				}
			}
		case "default":
			def = &Entry{}
			cur = def
		case "login", "password", "account":
			if i+1 < len(toks) && cur != nil {
				i++
				if toks[i-1] == "login" {
					cur.Login = toks[i]
				} else if toks[i-1] == "password" {
					cur.Password = toks[i]
				}
			}
		case "macdef":
			// skip macro definition until blank line (approximation: skip name)
			i++
		}
	}
	if found != nil {
		return *found, true
	}
	if def != nil {
		return *def, true
	}
	return Entry{}, false
}

func tokens(s string) []string {
	var toks []string
	var cur strings.Builder
	inQuote := false
	quoted := false // the token had quotes: "" is a token too (an empty password)
	flush := func() {
		if cur.Len() > 0 || quoted {
			toks = append(toks, cur.String())
			cur.Reset()
		}
		quoted = false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case inQuote && c == '\\' && i+1 < len(s):
			i++
			cur.WriteByte(s[i])
		case c == '"':
			inQuote = !inQuote
			quoted = true
		case !inQuote && c == '#' && cur.Len() == 0 && !quoted:
			for i < len(s) && s[i] != '\n' {
				i++
			}
		case !inQuote && (c == ' ' || c == '\t' || c == '\n' || c == '\r'):
			flush()
		default:
			cur.WriteByte(c)
		}
	}
	flush()
	return toks
}

func expandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if h, err := os.UserHomeDir(); err == nil {
			return h + p[1:]
		}
	}
	return p
}
