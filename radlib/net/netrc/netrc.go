// Package netrc finds login credentials in .netrc files, the format of
// ftp(1), curl, wget and Git's credential helpers.
//
// A .netrc file is a list of tokens separated by white space:
//
//	machine example.com login alice password s3cret
//	machine ftp.example.org login bob password "two words" account dept
//	default login anonymous password guest
//
// [Find] returns the first "machine" entry whose name equals the host
// (ASCII case-insensitively), or else the "default" entry, as curl does.
// [Lookup] does the same on a file, by default $NETRC or
// ~/.netrc (and ~/_netrc on Windows only).
//
//	e, ok, err := netrc.Lookup("example.com", nil)
//	if err != nil {
//		return err
//	}
//	if ok {
//		req.SetBasicAuth(e.Login, e.Password)
//	}
//
// Tokens may be double-quoted, as curl 7.84 and later read them: inside
// quotes white space is kept, and a backslash escapes the next byte
// (\n, \r and \t stand for newline, carriage return and tab). A quoted token
// ends with its line at the latest. A "#" at the start of an unquoted token
// comments out the rest of the line, except in a value (the token after
// "login", say) on its keyword's line: there it is part of the value. A value
// may be on a later line than its keyword, but a line that starts with an
// unquoted "machine", "default" or "macdef" never holds one, so a keyword
// without a value takes nothing from the next entry. A
// "macdef name" token starts a macro definition, which runs to the next
// blank line and is skipped. Unknown tokens are ignored.
//
// # Security
//
// The file holds passwords in clear text. This package does not check the
// file's owner or permissions (curl does not either); callers that want
// ftp(1)'s rule should check that the file is not readable by others.
// [Lookup] reads at most [DefaultMaxSize] bytes by default, and parsing is
// linear in the input.
//
// # Status
//
// Experimental: contributed from gurl (radon/radlib-go PR #216); checked
// against curl's documented rules, not yet against curl's netrc test cases.
package netrc

import (
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// DefaultMaxSize is the largest file [Lookup] reads by default, in bytes
// (1 MiB).
const DefaultMaxSize = 1 << 20

// ErrTooLarge is returned by [Lookup] for a file larger than the size
// limit.
var ErrTooLarge = errors.New("netrc: file too large")

// Entry is the credentials of one "machine" or "default" entry. Empty
// fields were not given in the file.
type Entry struct {
	Login    string
	Password string
	// Account is the "account" token, an extra password some FTP servers
	// ask for with ACCT.
	Account string
}

// Options are the optional settings of [Lookup]. Nil or the zero value
// means all defaults.
type Options struct {
	// Path is the file to read. Empty means the file named by the NETRC
	// environment variable when it is set, otherwise .netrc in the user's
	// home directory; on Windows only, _netrc there when .netrc does not
	// exist.
	Path string
	// MaxSize is the largest file read, in bytes. Zero means
	// DefaultMaxSize; negative means no limit.
	MaxSize int64
}

// Lookup reads a .netrc file (see [Options.Path]) and returns the entry
// for host, as [Find] does. ok is false when no entry applies. A file
// that does not exist, or a missing home directory, is not an error; any
// other read failure is. A file over the size limit returns an error
// matching [ErrTooLarge].
func Lookup(host string, opt *Options) (e Entry, ok bool, err error) {
	var o Options
	if opt != nil {
		o = *opt
	}
	path := o.Path
	if path == "" {
		path = os.Getenv("NETRC")
	}
	if path == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return Entry{}, false, nil
		}
		path = filepath.Join(home, ".netrc")
		// _netrc is a Windows name only, as in cmd/go and curl
		if _, err := os.Stat(path); runtime.GOOS == "windows" && errors.Is(err, os.ErrNotExist) {
			path = filepath.Join(home, "_netrc")
		}
	}
	max := o.MaxSize
	if max == 0 {
		max = DefaultMaxSize
	}
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Entry{}, false, nil
		}
		return Entry{}, false, fmt.Errorf("netrc: %w", err)
	}
	defer f.Close()
	var r io.Reader = f
	if max > 0 {
		r = io.LimitReader(f, min(max, math.MaxInt64-1)+1)
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return Entry{}, false, fmt.Errorf("netrc: %w", err)
	}
	if max > 0 && int64(len(data)) > max {
		return Entry{}, false, fmt.Errorf("%w: %s is over %d bytes", ErrTooLarge, path, max)
	}
	e, ok = Find(data, host)
	return e, ok, nil
}

// Find returns the entry for host in the contents of a .netrc file: the
// first "machine" entry whose name equals host, ASCII case-insensitively,
// or else the "default" entry. An empty host matches no machine entry. ok is false when neither exists. Find never
// fails; text it does not understand is skipped.
func Find(data []byte, host string) (e Entry, ok bool) {
	s := scanner{src: data}
	var cur *Entry
	var def Entry
	var found, hasDef bool
	for {
		tok, more := s.next()
		if !more {
			break
		}
		switch tok {
		case "machine":
			name := s.value()
			if found {
				return e, true // the match is complete
			}
			cur = nil
			if host != "" && strings.EqualFold(name, host) {
				found = true
				cur = &e
			} else {
				cur = new(Entry) // fill and forget
			}
		case "default":
			if found {
				return e, true
			}
			hasDef = true
			cur = &def
		case "login", "password", "account":
			v := s.value()
			if cur == nil {
				continue
			}
			switch tok {
			case "login":
				cur.Login = v
			case "password":
				cur.Password = v
			default:
				cur.Account = v
			}
		case "macdef":
			s.value() // the macro's name
			s.skipMacro()
		}
	}
	if found {
		return e, true
	}
	if hasDef {
		return def, true
	}
	return Entry{}, false
}

// scanner splits a .netrc file into tokens.
type scanner struct {
	src []byte
	pos int
}

func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v'
}

// value returns the value of the keyword just read, or "" if it has none:
// at the end of the input, or before a line that starts an entry or macro. A
// "#" starts a comment only at the start of a line.
func (s *scanner) value() string {
	after := s.pos
	for s.pos < len(s.src) && isSpace(s.src[s.pos]) {
		if s.src[s.pos] == '\n' {
			// On a later line: a token like any other.
			quoted := s.skip() && s.src[s.pos] == '"'
			tok, _ := s.next()
			if !quoted && (tok == "machine" || tok == "default" || tok == "macdef") {
				s.pos = after
				return ""
			}
			return tok
		}
		s.pos++
	}
	return s.token()
}

// next returns the next token; more is false at the end of the input. A
// quoted token may be empty.
func (s *scanner) next() (tok string, more bool) {
	if !s.skip() {
		return "", false
	}
	return s.token(), true
}

// skip skips white space and comments; it is false at the end of the input.
func (s *scanner) skip() bool {
	for s.pos < len(s.src) {
		c := s.src[s.pos]
		if isSpace(c) {
			s.pos++
			continue
		}
		if c == '#' {
			for s.pos < len(s.src) && s.src[s.pos] != '\n' {
				s.pos++
			}
			continue
		}
		break
	}
	return s.pos < len(s.src)
}

// token returns the token at pos, "" at the end of the input.
func (s *scanner) token() string {
	if s.pos >= len(s.src) {
		return ""
	}
	if s.src[s.pos] != '"' {
		start := s.pos
		for s.pos < len(s.src) && !isSpace(s.src[s.pos]) {
			s.pos++
		}
		return string(s.src[start:s.pos])
	}
	s.pos++ // opening quote
	var b strings.Builder
	for s.pos < len(s.src) {
		c := s.src[s.pos]
		if c == '\n' {
			break // unterminated: the rest of the line
		}
		s.pos++
		switch {
		case c == '"':
			return b.String()
		case c == '\\' && s.pos < len(s.src) && s.src[s.pos] != '\n':
			c = s.src[s.pos]
			s.pos++
			switch c {
			case 'n':
				c = '\n'
			case 'r':
				c = '\r'
			case 't':
				c = '\t'
			}
		}
		b.WriteByte(c)
	}
	return strings.TrimSuffix(b.String(), "\r")
}

// skipMacro skips a macro body: the rest of the macdef line, then lines up
// to and including the first empty one.
func (s *scanner) skipMacro() {
	for s.pos < len(s.src) && s.src[s.pos] != '\n' {
		s.pos++
	}
	for s.pos < len(s.src) {
		s.pos++ // the '\n'
		end := s.pos
		for end < len(s.src) && s.src[end] != '\n' {
			end++
		}
		line := strings.TrimSuffix(string(s.src[s.pos:end]), "\r")
		s.pos = end
		if line == "" {
			return
		}
	}
}
