package linkify

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"git.radon.win/radon/radlib-go/v2/net/psl"
)

// Kind says what a Link was found as.
type Kind uint8

const (
	// URL is a URL written with its scheme, such as "https://example.com".
	URL Kind = iota + 1
	// Domain is a domain name written without a scheme: "www.example.com"
	// or, with Options.BareDomains, "example.com". Link.URL adds the scheme.
	Domain
	// Email is an e-mail address, perhaps written after "mailto:" or
	// "xmpp:". Link.URL is a mailto: or xmpp: URI.
	Email
)

// String returns "url", "domain" or "email".
func (k Kind) String() string {
	switch k {
	case URL:
		return "url"
	case Domain:
		return "domain"
	case Email:
		return "email"
	}
	return "linkify.Kind(" + itoa(int(k)) + ")"
}

func itoa(n int) string {
	var b [20]byte
	i := len(b)
	for {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
		if n == 0 {
			return string(b[i:])
		}
	}
}

// Link is a link found in a text.
type Link struct {
	// Start and End are byte offsets: the link's text is text[Start:End].
	Start, End int
	Kind       Kind
	// URL is where the link goes: the text itself for a URL, the text
	// after "https://" (GFM mode: "http://") for a Domain, and the text
	// after "mailto:" for an Email written without a scheme.
	URL string
}

// Options says what to find. A nil *Options means the zero Options.
type Options struct {
	// GFM follows GitHub Flavored Markdown's extended autolink rules
	// exactly (see the package doc). It ignores Schemes and BareDomains.
	GFM bool

	// Schemes lists the URL schemes linked when written "scheme://",
	// compared without case. Empty means DefaultSchemes.
	Schemes []string

	// BareDomains also links domain names without "www." whose top-level
	// domain is in the Public Suffix List, such as "example.com".
	BareDomains bool
}

// DefaultSchemes are the schemes linked when Options.Schemes is empty.
var DefaultSchemes = []string{"http", "https", "ftp"}

// Find returns the links in s, in order and not overlapping. It runs in
// time linear in len(s).
func Find(s string, o *Options) []Link {
	var f finder
	if o != nil {
		f.Options = *o
	}
	if f.GFM {
		f.Schemes, f.BareDomains = DefaultSchemes, false
	} else if len(f.Schemes) == 0 {
		f.Schemes = DefaultSchemes
	}
	var links []Link
	floor := 0
	www := domainRun{start: -1, end: -1}
	for i := 0; i < len(s); i++ {
		l, ok := f.at(s, floor, i, &www)
		if !ok {
			continue
		}
		links = append(links, l)
		floor = l.End
		i = l.End - 1
	}
	return links
}

type finder struct {
	Options
}

func isAlnum(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

// boundary reports whether a domain or URL may start at s[i]: at the
// floor (the end of the last link, or the start of the text) or after a
// byte or rune that does not belong in a URL.
func (f *finder) boundary(s string, floor, i int) bool {
	if i <= floor {
		return true
	}
	if f.GFM {
		return strings.IndexByte(" \t\n*_~(", s[i-1]) >= 0
	}
	r, _ := utf8.DecodeLastRuneInString(s[floor:i])
	if r < utf8.RuneSelf {
		c := byte(r)
		return !isAlnum(c) && strings.IndexByte(".-_@/:+%&=#\\$", c) < 0
	}
	return !(unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r))
}

// at reports the link that starts with the candidate at s[i], if any.
// Nothing before floor is looked at. www caches the domain run of the
// last domain candidate.
func (f *finder) at(s string, floor, i int, www *domainRun) (Link, bool) {
	c := s[i]
	switch {
	case c == ':':
		return f.url(s, floor, i)
	case c == '@':
		return f.email(s, floor, i)
	case !isAlnum(c) && (f.GFM || c < utf8.RuneSelf):
		return Link{}, false
	}
	isWWW := (c == 'w' || c == 'W') && len(s)-i >= 4 && strings.EqualFold(s[i:i+4], "www.")
	if !isWWW && !f.BareDomains || !f.boundary(s, floor, i) {
		return Link{}, false
	}
	// EqualFold on four bytes: lowering the rest of s at every "w" made a
	// text of many "www." links quadratic (#416). Every start inside a
	// run ends where the run ends, so the run is scanned once.
	if i < www.start || i >= www.end {
		*www = scanDomain(s, i, !f.GFM)
	}
	if www.valid(i, true) == 0 {
		return Link{}, false
	}
	if !isWWW {
		if www.end < len(s) && s[www.end] == '@' || !publicDomain(s[i:www.end]) {
			return Link{}, false
		}
	}
	n := f.linkEnd(s[i:])
	if n <= 0 {
		return Link{}, false
	}
	scheme := "https://"
	if f.GFM {
		scheme = "http://"
	}
	return Link{Start: i, End: i + n, Kind: Domain, URL: scheme + s[i:i+n]}, true
}

// publicDomain reports whether host ends in a top-level domain of the
// ICANN section of the Public Suffix List and is more than a public
// suffix.
func publicDomain(host string) bool {
	tld := host[strings.LastIndexByte(host, '.')+1:]
	if _, icann, err := psl.PublicSuffix("x." + tld); err != nil || !icann {
		return false
	}
	reg, err := psl.RegistrableDomain(host)
	return err == nil && reg != ""
}

// url reports the "scheme://" URL whose ':' is s[i].
func (f *finder) url(s string, floor, i int) (Link, bool) {
	if !strings.HasPrefix(s[i:], "://") {
		return Link{}, false
	}
	// Walk back over the scheme. Scheme bytes are never ':', so the walks
	// of all candidates cover each byte at most once.
	j := i
	for j > floor && (isAlnum(s[j-1]) || !f.GFM && strings.IndexByte("+-.", s[j-1]) >= 0) {
		j--
	}
	if j == i || !f.hasScheme(s[j:i]) {
		return Link{}, false
	}
	if f.GFM {
		if j > floor && isAlnum(s[j-1]) {
			return Link{}, false
		}
	} else if !isAlnum(s[j]) || !f.boundary(s, floor, j) {
		return Link{}, false
	}
	host := s[i+3:]
	if r := scanDomain(host, 0, !f.GFM); r.valid(0, false) == 0 && (f.GFM || !strings.HasPrefix(host, "[")) {
		return Link{}, false
	}
	n := f.linkEnd(s[j:])
	if n <= i+3-j {
		return Link{}, false
	}
	return Link{Start: j, End: j + n, Kind: URL, URL: s[j : j+n]}, true
}

func (f *finder) hasScheme(scheme string) bool {
	for _, x := range f.Schemes {
		if strings.EqualFold(x, scheme) {
			return true
		}
	}
	return false
}

// email reports the e-mail address whose '@' is s[i].
func (f *finder) email(s string, floor, i int) (Link, bool) {
	// Local-part bytes are never '@', so the walks of all candidates
	// cover each byte at most once.
	j := i
	for j > floor && (isAlnum(s[j-1]) || strings.IndexByte(".-_+", s[j-1]) >= 0) {
		j--
	}
	if j == i {
		return Link{}, false
	}
	prefix := ""
	if j-7 >= floor && strings.EqualFold(s[j-7:j], "mailto:") && (j-7 == floor || !isAlnum(s[j-8])) {
		prefix, j = "mailto:", j-7
	} else if j-5 >= floor && strings.EqualFold(s[j-5:j], "xmpp:") && (j-5 == floor || !isAlnum(s[j-6])) {
		prefix, j = "xmpp:", j-5
	}
	d := validEmailDomain(s[i+1:])
	if d == 0 {
		return Link{}, false
	}
	end := i + 1 + d
	if prefix == "xmpp:" && end < len(s) && s[end] == '/' {
		k := end + 1
		for k < len(s) && (isAlnum(s[k]) || s[k] == '@' || s[k] == '.') {
			k++
		}
		for k > end+1 && s[k-1] == '.' {
			k--
		}
		end = k
	}
	url := s[j:end]
	if prefix == "" {
		url = "mailto:" + url
	}
	return Link{Start: j, End: end, Kind: Email, URL: url}, true
}

// validEmailDomain returns the length of the e-mail domain at the start
// of s, or 0: alphanumerics, '-' and '_' with at least one period, not
// ending in '-' or '_'.
func validEmailDomain(s string) int {
	i := 0
	periods := 0
	for i < len(s) {
		c := s[i]
		if c == '.' {
			if i+1 >= len(s) || !isAlnum(s[i+1]) {
				break
			}
			periods++
		} else if !(isAlnum(c) || c == '-' || c == '_') {
			break
		}
		i++
	}
	if periods == 0 || i == 0 {
		return 0
	}
	last := s[i-1]
	if last == '-' || last == '_' {
		return 0
	}
	return i
}

// domainRun is a domain-like run of s scanned once: from start up to end,
// with the last two periods that separate segments and the last '_' in
// each of the last two segments (-1 for none). Every start within the run
// ends at the same place, so the run answers valid for each of them
// without scanning again: "www._" repeated made that quadratic (#416).
type domainRun struct {
	start, end       int
	lastDot, prevDot int
	lastU, prevU     int // last '_' after lastDot, and between prevDot and lastDot
}

// scanDomain scans the domain-like run of s that starts at i: segments of
// alphanumerics, '-', '_' and non-ASCII bytes separated by periods. With
// unicodeOnly, a non-ASCII rune must be a letter, digit or mark, so
// "example.com。" stops before the "。".
func scanDomain(s string, i int, unicodeOnly bool) domainRun {
	r := domainRun{start: i, lastDot: -1, prevDot: -1, lastU: -1, prevU: -1}
	for i < len(s) {
		c := s[i]
		size := 1
		switch {
		case c == '.':
			if i+1 >= len(s) || !(isAlnum(s[i+1]) || s[i+1] == '-' || s[i+1] == '_' || s[i+1] >= utf8.RuneSelf) {
				r.end = i
				return r
			}
			r.prevDot, r.lastDot = r.lastDot, i
			r.prevU, r.lastU = r.lastU, -1
		case c == '_':
			r.lastU = i
		case c >= utf8.RuneSelf:
			if unicodeOnly {
				var ru rune
				ru, size = utf8.DecodeRuneInString(s[i:])
				if !(unicode.IsLetter(ru) || unicode.IsDigit(ru) || unicode.IsMark(ru)) {
					r.end = i
					return r
				}
			}
		case !(isAlnum(c) || c == '-'):
			r.end = i
			return r
		}
		i += size
	}
	r.end = i
	return r
}

// valid returns the length of the domain at s[i:] for r.start <= i <=
// r.end, where i is not a period of the run, or 0: no '_' in the last two
// segments, and at least one period when needPeriod.
func (r *domainRun) valid(i int, needPeriod bool) int {
	if i >= r.end {
		return 0
	}
	// The segments from i: the one holding i (perhaps cut short), then
	// whole segments up to r.end.
	var periods int
	var uLast, uPrev bool
	switch {
	case i > r.lastDot:
		periods, uLast = 0, r.lastU >= i
	case i > r.prevDot:
		periods, uLast, uPrev = 1, r.lastU >= 0, r.prevU >= i
	default:
		periods, uLast, uPrev = 2, r.lastU >= 0, r.prevU >= 0
	}
	if needPeriod && periods == 0 || uLast || uPrev {
		return 0
	}
	return r.end - i
}

// linkEnd returns the length of the link at the start of s: up to white
// space or '<' (and '>' outside GFM mode), less trailing punctuation.
func (f *finder) linkEnd(s string) int {
	end := 0
	if f.GFM {
		for end < len(s) && s[end] != '<' && strings.IndexByte(" \t\n\v\f\r", s[end]) < 0 {
			end++
		}
	} else {
		for end < len(s) {
			r, size := utf8.DecodeRuneInString(s[end:])
			if r == '<' || r == '>' || unicode.IsSpace(r) || unicode.IsControl(r) {
				break
			}
			end += size
		}
	}
	// Brackets in s[:end], counted once per kind: counting again for
	// every trailing ')' made a run of them quadratic.
	var opens, closes [3]int
	counted := [3]bool{}
	for end > 0 {
		r, size := utf8.DecodeLastRuneInString(s[:end])
		switch r {
		case '?', '!', '.', ',', ':', '*', '_', '~', '\'', '"':
			end -= size
			continue
		case ')', ']', '}':
			k := strings.IndexRune(")]}", r)
			if f.GFM && k > 0 {
				break
			}
			if !counted[k] {
				counted[k] = true
				opens[k] = strings.Count(s[:end], "([{"[k:k+1])
				closes[k] = strings.Count(s[:end], ")]}"[k:k+1])
			}
			if closes[k] > opens[k] {
				end -= size
				closes[k]--
				continue
			}
		case ';':
			if !f.GFM {
				end -= size
				continue
			}
			// Strip an entity-like suffix "&abc;".
			j := end - 2
			for j >= 0 && isAlnum(s[j]) {
				j--
			}
			if j >= 0 && s[j] == '&' && j < end-2 {
				end = j
				continue
			}
		default:
			if !f.GFM && r >= utf8.RuneSelf && unicode.IsPunct(r) {
				end -= size
				continue
			}
		}
		break
	}
	return end
}
