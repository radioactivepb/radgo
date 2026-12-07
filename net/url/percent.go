package url

import "strings"

// EncodeSet is a percent-encode set from the URL Standard: the bytes it
// contains are percent-encoded. Bytes 0x80 and above are always encoded.
type EncodeSet struct{ bits [2]uint64 }

func (s *EncodeSet) has(b byte) bool {
	if b >= 0x80 {
		return true
	}
	return s.bits[b>>6]&(1<<(b&63)) != 0
}

func makeSet(base *EncodeSet, extra string) *EncodeSet {
	s := &EncodeSet{}
	if base != nil {
		*s = *base
	}
	for i := 0; i < len(extra); i++ {
		b := extra[i]
		s.bits[b>>6] |= 1 << (b & 63)
	}
	return s
}

// The percent-encode sets of the URL Standard.
var (
	C0ControlSet = func() *EncodeSet {
		s := &EncodeSet{}
		for b := 0; b < 0x20; b++ {
			s.bits[0] |= 1 << b
		}
		s.bits[1] |= 1 << (0x7F - 64)
		return s
	}()
	FragmentSet     = makeSet(C0ControlSet, " \"<>`")
	QuerySet        = makeSet(C0ControlSet, " \"#<>")
	SpecialQuerySet = makeSet(QuerySet, "'")
	PathSet         = makeSet(QuerySet, "?^`{}")
	UserinfoSet     = makeSet(PathSet, "/:;=@[\\]|")
	ComponentSet    = makeSet(UserinfoSet, "$%&+,")
	FormSet         = makeSet(ComponentSet, "!'()~")
)

const upperhex = "0123456789ABCDEF"

func appendEncoded(b []byte, s string, set *EncodeSet, spaceAsPlus bool) []byte {
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case spaceAsPlus && c == ' ':
			b = append(b, '+')
		case set.has(c):
			b = append(b, '%', upperhex[c>>4], upperhex[c&15])
		default:
			b = append(b, c)
		}
	}
	return b
}

// PercentEncode percent-encodes the UTF-8 bytes of s that are in set.
func PercentEncode(s string, set *EncodeSet) string {
	for i := 0; i < len(s); i++ {
		if set.has(s[i]) {
			return string(appendEncoded([]byte(s[:i]), s[i:], set, false))
		}
	}
	return s
}

func unhex(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	}
	return 0, false
}

// PercentDecode decodes %XX sequences in s. Malformed sequences are kept
// as they are, as the URL Standard requires.
func PercentDecode(s string) []byte {
	if strings.IndexByte(s, '%') < 0 {
		return []byte(s)
	}
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '%' && i+2 < len(s) {
			h, ok1 := unhex(s[i+1])
			l, ok2 := unhex(s[i+2])
			if ok1 && ok2 {
				out = append(out, h<<4|l)
				i += 2
				continue
			}
		}
		out = append(out, c)
	}
	return out
}
