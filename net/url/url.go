// Package url implements the WHATWG URL Standard: the URL parser,
// serializer and setters that web browsers use, plus
// application/x-www-form-urlencoded parsing (see Params).
//
// It differs from net/url, which follows RFC 3986: inputs are parsed the
// way browsers parse them (backslashes, tabs and newlines, IPv4 shorthand,
// IDNA hosts and so on), and the result always reserializes to the same
// string.
//
// # Quick start
//
//	u, err := url.Parse("https://user@example.com:443/a/./b?q=1#top")
//	fmt.Println(u.Href())     // https://user@example.com/a/b?q=1#top
//	fmt.Println(u.Hostname()) // example.com
//	d, err := u.Resolve("../c")
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package url

import (
	"errors"
	"strconv"
	"strings"
)

// ErrInvalid is returned when input cannot be parsed as a URL.
var ErrInvalid = errors.New("url: invalid URL")

// URL is a parsed URL record.
type URL struct {
	Scheme   string
	Username string
	Password string
	Host     *Host // nil when the URL has no host
	Port     int   // -1 when null
	// Path holds the path segments, or a single opaque path when Opaque.
	Path     []string
	Opaque   bool
	Query    *string // nil when null
	Fragment *string // nil when null

	// QueryEncoder, if set, encodes the query (for documents whose
	// encoding is not UTF-8). It receives the query as UTF-8 and returns
	// the bytes to percent-encode.
	QueryEncoder func(string) []byte
}

var specialPorts = map[string]int{
	"ftp": 21, "file": -1, "http": 80, "https": 443, "ws": 80, "wss": 443,
}

// IsSpecialScheme reports whether scheme is one of the URL Standard's
// special schemes (ftp, file, http, https, ws, wss).
func IsSpecialScheme(scheme string) bool {
	_, ok := specialPorts[scheme]
	return ok
}

// DefaultPort returns the default port of a special scheme, or -1.
func DefaultPort(scheme string) int {
	if p, ok := specialPorts[scheme]; ok {
		return p
	}
	return -1
}

func (u *URL) special() bool { return IsSpecialScheme(u.Scheme) }

func (u *URL) includesCredentials() bool { return u.Username != "" || u.Password != "" }

func (u *URL) cannotHaveUserPassPort() bool {
	return u.Host == nil || u.Host.Kind == HostEmpty || u.Scheme == "file"
}

func strp(s string) *string { return &s }

// Parse parses input as an absolute URL.
func Parse(input string) (*URL, error) { return ParseRef(input, nil) }

// ParseRef parses input relative to base, which may be nil.
func ParseRef(input string, base *URL) (*URL, error) {
	u := &URL{Port: -1}
	if base != nil {
		u.QueryEncoder = base.QueryEncoder
	}
	input = strings.TrimFunc(input, func(r rune) bool { return r <= 0x20 })
	if !parse(input, base, u, stateNone) {
		return nil, ErrInvalid
	}
	return u, nil
}

// Resolve parses ref relative to u.
func (u *URL) Resolve(ref string) (*URL, error) { return ParseRef(ref, u) }

// Clone returns a deep copy of u.
func (u *URL) Clone() *URL {
	c := *u
	if u.Host != nil {
		h := *u.Host
		c.Host = &h
	}
	c.Path = append([]string(nil), u.Path...)
	if u.Query != nil {
		c.Query = strp(*u.Query)
	}
	if u.Fragment != nil {
		c.Fragment = strp(*u.Fragment)
	}
	return &c
}

type state int

const (
	stateNone state = iota
	stateSchemeStart
	stateScheme
	stateNoScheme
	stateSpecialRelativeOrAuthority
	statePathOrAuthority
	stateRelative
	stateRelativeSlash
	stateSpecialAuthoritySlashes
	stateSpecialAuthorityIgnoreSlashes
	stateAuthority
	stateHost
	stateHostname
	statePort
	stateFile
	stateFileSlash
	stateFileHost
	statePathStart
	statePath
	stateOpaquePath
	stateQuery
	stateFragment
)

func isAlpha(c rune) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }
func isDigit(c rune) bool { return c >= '0' && c <= '9' }
func lower(c rune) rune {
	if c >= 'A' && c <= 'Z' {
		return c + 32
	}
	return c
}

// isWindowsDriveLetter: two code points, ASCII alpha then ':' or '|'.
func isWindowsDriveLetter(s string, normalized bool) bool {
	if len(s) != 2 || !isAlpha(rune(s[0])) {
		return false
	}
	return s[1] == ':' || !normalized && s[1] == '|'
}

// startsWithWindowsDriveLetter checks the code points from p on.
func startsWithWindowsDriveLetter(in []rune, p int) bool {
	if len(in)-p < 2 || !isAlpha(in[p]) || (in[p+1] != ':' && in[p+1] != '|') {
		return false
	}
	if len(in)-p == 2 {
		return true
	}
	switch in[p+2] {
	case '/', '\\', '?', '#':
		return true
	}
	return false
}

func isSingleDot(s string) bool {
	return s == "." || strings.EqualFold(s, "%2e")
}

func isDoubleDot(s string) bool {
	switch strings.ToLower(s) {
	case "..", ".%2e", "%2e.", "%2e%2e":
		return true
	}
	return false
}

func (u *URL) shortenPath() {
	if u.Scheme == "file" && len(u.Path) == 1 && isWindowsDriveLetter(u.Path[0], true) {
		return
	}
	if len(u.Path) > 0 {
		u.Path = u.Path[:len(u.Path)-1]
	}
}

func appendRune(b []byte, c rune, set *EncodeSet) []byte {
	if c < 0x80 {
		if set.has(byte(c)) {
			return append(b, '%', upperhex[c>>4], upperhex[c&15])
		}
		return append(b, byte(c))
	}
	return appendEncoded(b, string(c), set, false)
}

// parse is the basic URL parser. With a state override it modifies u in
// place and returns false on failure; u may then be partially modified
// only where the standard allows it.
func parse(input string, base, u *URL, override state) bool {
	// Remove ASCII tab and newline.
	if strings.ContainsAny(input, "\t\n\r") {
		input = strings.Map(func(r rune) rune {
			if r == '\t' || r == '\n' || r == '\r' {
				return -1
			}
			return r
		}, input)
	}
	in := []rune(input)
	st := override
	if st == stateNone {
		st = stateSchemeStart
	}
	var buf []byte
	var bufRunes []rune    // used where the standard counts code points of buffer
	var userinfo [2][]byte // username and password seen so far in the authority
	atSignSeen, insideBrackets, passwordTokenSeen := false, false, false
	const eof = -1
	for p := 0; p <= len(in); p++ {
		c := rune(eof)
		if p < len(in) {
			c = in[p]
		}
		remaining := func(i int) rune {
			if p+i < len(in) {
				return in[p+i]
			}
			return eof
		}
		switch st {
		case stateSchemeStart:
			if isAlpha(c) {
				buf = append(buf, byte(lower(c)))
				st = stateScheme
			} else if override == stateNone {
				st = stateNoScheme
				p--
			} else {
				return false
			}

		case stateScheme:
			if isAlpha(c) || isDigit(c) || c == '+' || c == '-' || c == '.' {
				buf = append(buf, byte(lower(c)))
			} else if c == ':' {
				scheme := string(buf)
				if override != stateNone {
					if u.special() != IsSpecialScheme(scheme) {
						return true
					}
					if (u.includesCredentials() || u.Port != -1) && scheme == "file" {
						return true
					}
					if u.Scheme == "file" && u.Host != nil && u.Host.Kind == HostEmpty {
						return true
					}
				}
				u.Scheme = scheme
				if override != stateNone {
					if u.Port == DefaultPort(u.Scheme) {
						u.Port = -1
					}
					return true
				}
				buf = buf[:0]
				switch {
				case u.Scheme == "file":
					st = stateFile
				case u.special() && base != nil && base.Scheme == u.Scheme:
					st = stateSpecialRelativeOrAuthority
				case u.special():
					st = stateSpecialAuthoritySlashes
				case remaining(1) == '/':
					st = statePathOrAuthority
					p++
				default:
					u.Opaque = true
					u.Path = []string{""}
					st = stateOpaquePath
				}
			} else if override == stateNone {
				buf = buf[:0]
				st = stateNoScheme
				p = -1
			} else {
				return false
			}

		case stateNoScheme:
			if base == nil || (base.Opaque && c != '#') {
				return false
			}
			if base.Opaque && c == '#' {
				u.Scheme = base.Scheme
				u.Path = append([]string(nil), base.Path...)
				u.Opaque = true
				if base.Query != nil {
					u.Query = strp(*base.Query)
				}
				u.Fragment = strp("")
				st = stateFragment
			} else if base.Scheme != "file" {
				st = stateRelative
				p--
			} else {
				st = stateFile
				p--
			}

		case stateSpecialRelativeOrAuthority:
			if c == '/' && remaining(1) == '/' {
				st = stateSpecialAuthorityIgnoreSlashes
				p++
			} else {
				st = stateRelative
				p--
			}

		case statePathOrAuthority:
			if c == '/' {
				st = stateAuthority
			} else {
				st = statePath
				p--
			}

		case stateRelative:
			u.Scheme = base.Scheme
			if c == '/' || u.special() && c == '\\' {
				st = stateRelativeSlash
			} else {
				u.Username, u.Password, u.Host, u.Port = base.Username, base.Password, base.Host, base.Port
				u.Path = append([]string(nil), base.Path...)
				u.Query = base.Query
				switch {
				case c == '?':
					u.Query = strp("")
					st = stateQuery
				case c == '#':
					u.Fragment = strp("")
					st = stateFragment
				case c != eof:
					u.Query = nil
					u.shortenPath()
					st = statePath
					p--
				}
			}

		case stateRelativeSlash:
			if u.special() && (c == '/' || c == '\\') {
				st = stateSpecialAuthorityIgnoreSlashes
			} else if c == '/' {
				st = stateAuthority
			} else {
				u.Username, u.Password, u.Host, u.Port = base.Username, base.Password, base.Host, base.Port
				st = statePath
				p--
			}

		case stateSpecialAuthoritySlashes:
			st = stateSpecialAuthorityIgnoreSlashes
			if c == '/' && remaining(1) == '/' {
				p++
			} else {
				p--
			}

		case stateSpecialAuthorityIgnoreSlashes:
			if c != '/' && c != '\\' {
				st = stateAuthority
				p--
			}

		case stateAuthority:
			if c == '@' {
				if atSignSeen {
					bufRunes = append([]rune("%40"), bufRunes...)
				}
				atSignSeen = true
				var user, pass []byte
				for _, cp := range bufRunes {
					if cp == ':' && !passwordTokenSeen {
						passwordTokenSeen = true
						continue
					}
					if passwordTokenSeen {
						pass = appendRune(pass, cp, UserinfoSet)
					} else {
						user = appendRune(user, cp, UserinfoSet)
					}
				}
				// Collected here and stored once the authority ends: adding
				// to the URL's strings at every @ is quadratic in their count.
				userinfo[0] = append(userinfo[0], user...)
				userinfo[1] = append(userinfo[1], pass...)
				bufRunes = bufRunes[:0]
			} else if c == eof || c == '/' || c == '?' || c == '#' || u.special() && c == '\\' {
				if atSignSeen && len(bufRunes) == 0 {
					return false
				}
				if atSignSeen {
					u.Username += string(userinfo[0])
					u.Password += string(userinfo[1])
				}
				p -= len(bufRunes) + 1
				bufRunes = bufRunes[:0]
				st = stateHost
			} else {
				bufRunes = append(bufRunes, c)
			}

		case stateHost, stateHostname:
			if override != stateNone && u.Scheme == "file" {
				p--
				st = stateFileHost
			} else if c == ':' && !insideBrackets {
				if len(bufRunes) == 0 {
					return false
				}
				if override == stateHostname {
					return false
				}
				h, err := ParseHost(string(bufRunes), !u.special())
				if err != nil {
					return false
				}
				u.Host = &h
				bufRunes = bufRunes[:0]
				st = statePort
			} else if c == eof || c == '/' || c == '?' || c == '#' || u.special() && c == '\\' {
				p--
				if u.special() && len(bufRunes) == 0 {
					return false
				} else if override != stateNone && len(bufRunes) == 0 && (u.includesCredentials() || u.Port != -1) {
					return false
				}
				h, err := ParseHost(string(bufRunes), !u.special())
				if err != nil {
					return false
				}
				if len(bufRunes) == 0 {
					h = Host{Kind: HostEmpty}
				}
				u.Host = &h
				bufRunes = bufRunes[:0]
				st = statePathStart
				if override != stateNone {
					return true
				}
			} else {
				if c == '[' {
					insideBrackets = true
				} else if c == ']' {
					insideBrackets = false
				}
				bufRunes = append(bufRunes, c)
			}

		case statePort:
			if isDigit(c) {
				buf = append(buf, byte(c))
			} else if c == eof || c == '/' || c == '?' || c == '#' || u.special() && c == '\\' || override != stateNone {
				if len(buf) > 0 {
					s := strings.TrimLeft(string(buf), "0")
					if len(s) > 5 {
						return false
					}
					port := 0
					if s != "" {
						port, _ = strconv.Atoi(s)
					}
					if port > 65535 {
						return false
					}
					if port == DefaultPort(u.Scheme) {
						u.Port = -1
					} else {
						u.Port = port
					}
					buf = buf[:0]
					if override != stateNone {
						return true
					}
				}
				if override != stateNone {
					return false
				}
				st = statePathStart
				p--
			} else {
				return false
			}

		case stateFile:
			u.Scheme = "file"
			u.Host = &Host{Kind: HostEmpty}
			if c == '/' || c == '\\' {
				st = stateFileSlash
			} else if base != nil && base.Scheme == "file" {
				u.Host = base.Host
				u.Path = append([]string(nil), base.Path...)
				u.Query = base.Query
				switch {
				case c == '?':
					u.Query = strp("")
					st = stateQuery
				case c == '#':
					u.Fragment = strp("")
					st = stateFragment
				case c != eof:
					u.Query = nil
					if !startsWithWindowsDriveLetter(in, p) {
						u.shortenPath()
					} else {
						u.Path = nil
					}
					st = statePath
					p--
				}
			} else {
				st = statePath
				p--
			}

		case stateFileSlash:
			if c == '/' || c == '\\' {
				st = stateFileHost
			} else {
				if base != nil && base.Scheme == "file" {
					u.Host = base.Host
					if !startsWithWindowsDriveLetter(in, p) && len(base.Path) > 0 && isWindowsDriveLetter(base.Path[0], true) {
						u.Path = append(u.Path, base.Path[0])
					}
				}
				st = statePath
				p--
			}

		case stateFileHost:
			if c == eof || c == '/' || c == '\\' || c == '?' || c == '#' {
				p--
				if override == stateNone && isWindowsDriveLetter(string(bufRunes), false) {
					st = statePath
					buf = append(buf[:0], string(bufRunes)...)
					bufRunes = bufRunes[:0]
				} else if len(bufRunes) == 0 {
					u.Host = &Host{Kind: HostEmpty}
					if override != stateNone {
						return true
					}
					st = statePathStart
				} else {
					h, err := ParseHost(string(bufRunes), !u.special())
					if err != nil {
						return false
					}
					if h.Kind == HostDomain && h.Name == "localhost" {
						h = Host{Kind: HostEmpty}
					}
					u.Host = &h
					if override != stateNone {
						return true
					}
					bufRunes = bufRunes[:0]
					st = statePathStart
				}
			} else {
				bufRunes = append(bufRunes, c)
			}

		case statePathStart:
			if u.special() {
				st = statePath
				if c != '/' && c != '\\' {
					p--
				}
			} else if override == stateNone && c == '?' {
				u.Query = strp("")
				st = stateQuery
			} else if override == stateNone && c == '#' {
				u.Fragment = strp("")
				st = stateFragment
			} else if c != eof {
				st = statePath
				if c != '/' {
					p--
				}
			} else if override != stateNone && u.Host == nil {
				u.Path = append(u.Path, "")
			}

		case statePath:
			slash := c == '/' || u.special() && c == '\\'
			if c == eof || slash || override == stateNone && (c == '?' || c == '#') {
				seg := string(buf)
				switch {
				case isDoubleDot(seg):
					u.shortenPath()
					if !slash {
						u.Path = append(u.Path, "")
					}
				case isSingleDot(seg) && !slash:
					u.Path = append(u.Path, "")
				case !isSingleDot(seg):
					if u.Scheme == "file" && len(u.Path) == 0 && isWindowsDriveLetter(seg, false) {
						seg = seg[:1] + ":"
					}
					u.Path = append(u.Path, seg)
				}
				buf = buf[:0]
				if c == '?' {
					u.Query = strp("")
					st = stateQuery
				}
				if c == '#' {
					u.Fragment = strp("")
					st = stateFragment
				}
			} else {
				buf = appendRune(buf, c, PathSet)
			}

		case stateOpaquePath:
			switch {
			case c == '?':
				u.Query = strp("")
				st = stateQuery
			case c == '#':
				u.Fragment = strp("")
				st = stateFragment
			case c != eof:
				// Take the whole run up to the query or fragment at once;
				// growing the path a character at a time is quadratic, and
				// data: URLs are routinely megabytes long.
				b := []byte(u.Path[0])
				for ; p < len(in) && in[p] != '?' && in[p] != '#'; p++ {
					switch {
					case in[p] != ' ':
						b = appendRune(b, in[p], C0ControlSet)
					case p+1 < len(in) && (in[p+1] == '?' || in[p+1] == '#'):
						b = append(b, "%20"...)
					default:
						b = append(b, ' ')
					}
				}
				u.Path[0] = string(b)
				p-- // the loop's p++ lands on the ?, # or end of input
			}

		case stateQuery:
			if override == stateNone && c == '#' || c == eof {
				set := QuerySet
				if u.special() {
					set = SpecialQuerySet
				}
				q := string(bufRunes)
				var bytes []byte
				if u.QueryEncoder != nil && u.special() && u.Scheme != "ws" && u.Scheme != "wss" {
					bytes = u.QueryEncoder(q)
				} else {
					bytes = []byte(q)
				}
				*u.Query += string(appendEncoded(nil, string(bytes), set, false))
				bufRunes = bufRunes[:0]
				if c == '#' {
					u.Fragment = strp("")
					st = stateFragment
				}
			} else if c != eof {
				bufRunes = append(bufRunes, c)
			}

		case stateFragment:
			if c != eof {
				// Nothing ends the fragment state, so take the rest at once.
				b := []byte(*u.Fragment)
				for ; p < len(in); p++ {
					b = appendRune(b, in[p], FragmentSet)
				}
				*u.Fragment = string(b)
			}
		}
	}
	return true
}
