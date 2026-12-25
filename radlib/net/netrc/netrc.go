// Package netrc finds login credentials in .netrc files, the format of
// ftp(1), curl, wget and Git's credential helpers.
//
// A .netrc file is a list of tokens separated by white space:
//
//	machine example.com login alice password s3cret
//	machine ftp.example.org login bob password "two words" account dept
//	default login anonymous password guest
//
// [Find] reads the file as curl 8.23 does. It returns the first entry
// that applies to the host and gives a login or a password: a "machine"
// entry whose name equals the host (ASCII letters in either case), or a
// "default" entry, which applies to every host. So "default" belongs
// after the machines: one before them hides them. [Lookup] does the same
// on a file, by default $NETRC or ~/.netrc (and ~/_netrc on Windows
// only).
//
//	e, ok, err := netrc.Lookup("example.com", nil)
//	if err != nil {
//		return err
//	}
//	if ok {
//		req.SetBasicAuth(e.Login, e.Password)
//	}
//
// Keywords are read in any case. A keyword or a value may be
// double-quoted: inside quotes white space is kept, and a backslash makes
// the next byte stand for itself (\n, \r and \t stand for newline,
// carriage return and tab). A quoted token is never a keyword, and one that
// does not end on its line makes the file broken, as for curl. A "#" that
// stands where a keyword may comments out the rest of its line; in a value
// on its keyword's line it is part of the value. (curl 8.23 reads a comment
// that follows other tokens on a line as tokens.) A value may be on a later
// line than its keyword, but a line that starts with an unquoted "machine",
// "default" or "macdef" never holds one, so a keyword without a value takes
// nothing from the next entry. A "macdef" token ends the entry and starts a
// macro definition, which runs to the next empty or blank line and is
// skipped. Unknown tokens are ignored.
//
// There is no way to ask for the entry of one login among several for a
// host, as curl does for a URL with a user name.
//
// # Security
//
// The file holds passwords in clear text. This package does not check the
// file's owner or permissions (curl does not either); callers that want
// ftp(1)'s rule should check that the file is not readable by others. A
// quoted value may hold line breaks: check before writing one into a
// line-based protocol. [Lookup] reads at most [DefaultMaxSize] bytes by
// default, and parsing is linear in the input. The functions are safe for
// concurrent use.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages").
package netrc

import (
	"bytes"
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

// Errors returned by [Lookup].
var (
	// ErrTooLarge is matched by the error for a file larger than the size
	// limit.
	ErrTooLarge = errors.New("netrc: file too large")
	// ErrSyntax is matched by the error for a quoted token that does not
	// end, when it comes before an entry for the host is complete. curl
	// refuses such a file too.
	ErrSyntax = errors.New("netrc: unterminated quoted token")
)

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
	//
	// Experimental: a file named here that does not exist may become an error;
	// now it reads as one without an entry.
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
	e, ok, err = find(data, host)
	if err != nil {
		return Entry{}, false, fmt.Errorf("%w in %s", err, path)
	}
	return e, ok, nil
}

// Find returns the entry for host in the contents of a .netrc file: the
// first "machine" entry whose name equals host, ASCII letters in either
// case, or "default" entry, that gives a login or a password. An empty
// host matches no machine entry. ok is false when no entry applies, and
// when a quoted token that does not end comes first ([Lookup] reports
// that as [ErrSyntax]). Text Find does not understand is skipped.
//
// Experimental: it may return an error, as a broken file now reads as one
// with no entry.
func Find(data []byte, host string) (e Entry, ok bool) {
	e, ok, _ = find(data, host)
	return e, ok
}

func find(data []byte, host string) (Entry, bool, error) {
	s := scanner{src: data}
	var (
		e        Entry
		applies  bool // the current entry is for host
		complete bool // and it gives a login or a password
	)
	// Nothing after a broken token is read: it may belong to another entry.
	for !s.broken {
		tok, quoted, more := s.next(false)
		if !more {
			break
		}
		if quoted {
			continue // never a keyword
		}
		switch kw := lower(tok); kw {
		case "machine", "default", "macdef":
			// Each of these ends the entry before it.
			if complete {
				return e, true, nil
			}
			e, applies = Entry{}, false
			switch kw {
			case "machine":
				name, atEnd := s.value()
				applies = !atEnd && !s.broken && host != "" && lower(name) == lower(host)
			case "default":
				applies = true
			default:
				s.skipMacro()
			}
		case "login", "password", "account":
			v, atEnd := s.value()
			if atEnd || s.broken || !applies {
				continue
			}
			switch kw {
			case "login":
				e.Login, complete = v, true
			case "password":
				e.Password, complete = v, true
			default:
				e.Account = v
			}
		}
	}
	if s.broken {
		return Entry{}, false, ErrSyntax
	}
	if complete {
		return e, true, nil
	}
	return Entry{}, false, nil
}

// lower returns s with its ASCII letters in lower case. Host names are
// not compared by Unicode folding, which would take "ſ" for "s" and send
// one host's password to another.
func lower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

// scanner splits a .netrc file into tokens.
type scanner struct {
	src    []byte
	pos    int
	broken bool // a quoted token did not end
}

func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v'
}

// value returns the value of the keyword just read; atEnd says that the
// input ended instead. The value is "" before a line that starts an entry or
// a macro: nothing is taken from there. A "#" on the keyword's line is part
// of the value.
func (s *scanner) value() (v string, atEnd bool) {
	after := s.pos
	for s.pos < len(s.src) && isSpace(s.src[s.pos]) {
		if s.src[s.pos] == '\n' {
			// On a later line: a token like any other.
			tok, quoted, more := s.next(false)
			if kw := lower(tok); more && !quoted && (kw == "machine" || kw == "default" || kw == "macdef") {
				s.pos = after
				return "", false
			}
			return tok, !more
		}
		s.pos++
	}
	v, _, more := s.token()
	return v, !more
}

// next returns the next token; more is false at the end of the input, and
// after a quoted token that does not end. A quoted token may be empty.
func (s *scanner) next(value bool) (tok string, quoted, more bool) {
	for s.pos < len(s.src) {
		c := s.src[s.pos]
		if isSpace(c) {
			s.pos++
			if c == '\n' {
				// A comment line is one even where a value is expected.
				s.skipCommentLines()
			}
			continue
		}
		if c == '#' && !value {
			s.skipLine()
			continue
		}
		break
	}
	return s.token()
}

// token returns the token at pos; more is false at the end of the input.
func (s *scanner) token() (tok string, quoted, more bool) {
	if s.pos >= len(s.src) {
		return "", false, false
	}
	if s.src[s.pos] != '"' {
		start := s.pos
		for s.pos < len(s.src) && !isSpace(s.src[s.pos]) {
			s.pos++
		}
		return string(s.src[start:s.pos]), false, true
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
			return b.String(), true, true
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
	s.broken = true
	return "", true, false
}

func (s *scanner) skipLine() {
	for s.pos < len(s.src) && s.src[s.pos] != '\n' {
		s.pos++
	}
}

// skipCommentLines skips the lines at s.pos, the start of a line, whose
// first byte after blanks is "#".
func (s *scanner) skipCommentLines() {
	for {
		i := s.pos
		for i < len(s.src) && (s.src[i] == ' ' || s.src[i] == '\t') {
			i++
		}
		if i == len(s.src) || s.src[i] != '#' {
			return
		}
		s.pos = i
		s.skipLine()
		if s.pos == len(s.src) {
			return
		}
		s.pos++
	}
}

// skipMacro skips a macro body: the rest of the macdef line, then lines up
// to and including the first that is empty or holds only blanks.
func (s *scanner) skipMacro() {
	s.skipLine()
	for s.pos < len(s.src) {
		s.pos++ // the '\n'
		start := s.pos
		s.skipLine()
		if len(bytes.Trim(s.src[start:s.pos], " \t\r")) == 0 {
			return
		}
	}
}
