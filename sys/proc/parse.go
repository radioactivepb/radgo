package proc

import (
	"bytes"
	"errors"
	"strconv"
	"unicode/utf8"
)

// The parsers in this file read data another process controls (its
// command line, its kernel short name), so they bound their output and
// never panic. They build on every system so they are tested and fuzzed
// everywhere.

// errBadStat reports a /proc/<pid>/stat line that does not parse.
var errBadStat = errors.New("proc: malformed stat line")

// statFields are the fields of /proc/<pid>/stat this package uses.
type statFields struct {
	comm      string
	state     byte
	ppid      int
	pgrp      int
	utime     uint64 // clock ticks
	stime     uint64 // clock ticks
	starttime uint64 // clock ticks after boot
	rss       int64  // pages
}

// parseStat parses a Linux /proc/<pid>/stat line. The command name sits
// in parentheses and may itself hold spaces and parentheses, so the
// fields are found after its last ')'.
func parseStat(b []byte) (statFields, error) {
	var s statFields
	open := bytes.IndexByte(b, '(')
	closeP := bytes.LastIndexByte(b, ')')
	if open < 0 || closeP < open {
		return s, errBadStat
	}
	s.comm = string(b[open+1 : closeP])
	// Fields after comm, numbered from 3 (state) as in proc(5).
	f := bytes.Fields(b[closeP+1:])
	if len(f) < 22 { // up to field 24 (rss)
		return s, errBadStat
	}
	if len(f[0]) != 1 {
		return s, errBadStat
	}
	s.state = f[0][0]
	var err error
	num := func(i int) int64 {
		v, e := strconv.ParseInt(string(f[i-3]), 10, 64)
		if e != nil && err == nil {
			err = errBadStat
		}
		return v
	}
	unum := func(i int) uint64 {
		v, e := strconv.ParseUint(string(f[i-3]), 10, 64)
		if e != nil && err == nil {
			err = errBadStat
		}
		return v
	}
	s.ppid = int(num(4))
	s.pgrp = int(num(5))
	s.utime = unum(14)
	s.stime = unum(15)
	s.starttime = unum(22)
	s.rss = num(24)
	if s.ppid < 0 || s.pgrp < 0 || s.rss < 0 {
		return s, errBadStat
	}
	return s, err
}

// splitNul splits NUL-terminated strings (a Linux cmdline, the argument
// area of KERN_PROCARGS2) into at most max bytes' worth of strings,
// counting a NUL after each. A final string without a NUL is kept. When
// the input is cut, the last whole string before the cut is the last
// one returned and truncated is true; a single string longer than max is
// cut to max bytes.
func splitNul(b []byte, max int) (out []string, truncated bool) {
	if len(b) > max {
		b = b[:max]
		truncated = true
		if i := bytes.LastIndexByte(b, 0); i >= 0 {
			b = b[:i+1]
		}
	}
	for len(b) > 0 {
		i := bytes.IndexByte(b, 0)
		if i < 0 {
			out = append(out, string(b))
			break
		}
		out = append(out, string(b[:i]))
		b = b[i+1:]
	}
	return out, truncated
}

// parseProcArgs parses the result of macOS sysctl KERN_PROCARGS2: a
// native-endian int32 argc, the executable path and NUL padding, then
// argc NUL-terminated arguments (then the environment, which is not
// returned). At most max bytes of arguments are kept.
func parseProcArgs(b []byte, max int, littleEndian bool) (exe string, args []string, truncated bool, ok bool) {
	if len(b) < 4 {
		return "", nil, false, false
	}
	var argc int
	if littleEndian {
		argc = int(int32(uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16 | uint32(b[3])<<24))
	} else {
		argc = int(int32(uint32(b[3]) | uint32(b[2])<<8 | uint32(b[1])<<16 | uint32(b[0])<<24))
	}
	b = b[4:]
	if argc < 0 {
		return "", nil, false, false
	}
	i := bytes.IndexByte(b, 0)
	if i < 0 {
		return "", nil, false, false
	}
	exe = string(b[:i])
	b = b[i:]
	for len(b) > 0 && b[0] == 0 {
		b = b[1:]
	}
	// Find the end of the argc arguments; the environment follows.
	end := 0
	for n := 0; n < argc && end < len(b); n++ {
		j := bytes.IndexByte(b[end:], 0)
		if j < 0 {
			end = len(b)
			break
		}
		end += j + 1
	}
	args, truncated = splitNul(b[:end], max)
	return exe, args, truncated, true
}

// splitCommandLine splits a Windows command line as the Microsoft C
// runtime (2008 and later) does for argv: the program name runs to the
// first space or tab, or to its closing quote, with no escapes; after
// it, 2n backslashes before a quote give n backslashes and the quote
// opens or closes a quoted part, 2n+1 give n backslashes and a literal
// quote, other backslashes are literal, and "" inside a quoted part
// gives a literal quote.
func splitCommandLine(s []rune) []string {
	var args []string
	// Program name.
	i := 0
	var name []rune
	if i < len(s) && s[i] == '"' {
		i++
		for i < len(s) && s[i] != '"' {
			name = append(name, s[i])
			i++
		}
		if i < len(s) {
			i++
		}
	} else {
		for i < len(s) && s[i] != ' ' && s[i] != '\t' {
			name = append(name, s[i])
			i++
		}
	}
	args = append(args, string(name))
	for {
		for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		if i >= len(s) {
			break
		}
		var arg []rune
		inQuote := false
		for i < len(s) {
			c := s[i]
			if !inQuote && (c == ' ' || c == '\t') {
				break
			}
			if c == '\\' {
				n := 0
				for i < len(s) && s[i] == '\\' {
					n++
					i++
				}
				if i < len(s) && s[i] == '"' {
					for k := 0; k < n/2; k++ {
						arg = append(arg, '\\')
					}
					if n%2 == 1 {
						arg = append(arg, '"')
						i++
					}
					continue
				}
				for k := 0; k < n; k++ {
					arg = append(arg, '\\')
				}
				continue
			}
			if c == '"' {
				if inQuote && i+1 < len(s) && s[i+1] == '"' {
					arg = append(arg, '"')
					i += 2
					continue
				}
				inQuote = !inQuote
				i++
				continue
			}
			arg = append(arg, c)
			i++
		}
		args = append(args, string(arg))
	}
	return args
}

// capArgs keeps at most max bytes of a split command line (Windows),
// counting a NUL after each argument as the other systems do. A first
// argument that does not fit is cut to max bytes, backed up to a rune
// boundary, as Linux cuts /proc/<pid>/cmdline; an argument of exactly
// max bytes is kept whole but reported truncated, since its NUL does not
// fit (Linux does the same).
func capArgs(args []string, max int) ([]string, bool) {
	n := 0
	for i, a := range args {
		n += len(a) + 1
		if n <= max {
			continue
		}
		if i > 0 {
			return args[:i], true
		}
		if len(a) <= max {
			return []string{a}, true
		}
		// a[max] exists here. Back up over at most UTFMax-1
		// continuation bytes so a valid string stays valid.
		cut := max
		for k := 0; k < utf8.UTFMax-1 && cut > 0 && !utf8.RuneStart(a[cut]); k++ {
			cut--
		}
		return []string{a[:cut]}, true
	}
	return args, false
}
