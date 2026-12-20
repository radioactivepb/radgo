package url

import (
	"errors"
	"strconv"
	"strings"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/net/idna"
)

// HostKind identifies the kind of a Host.
type HostKind uint8

// Host kinds.
const (
	HostDomain HostKind = iota // a domain, already in ASCII form
	HostIPv4
	HostIPv6
	HostOpaque // the host of a non-special URL
	HostEmpty  // the empty host, as in file:///
)

// Host is a parsed URL host.
type Host struct {
	Kind HostKind
	Name string    // HostDomain and HostOpaque
	IPv4 uint32    // HostIPv4
	IPv6 [8]uint16 // HostIPv6
}

var errHost = errors.New("url: invalid host")

// String returns the Host as readable text.
func (h *Host) String() string {
	switch h.Kind {
	case HostIPv4:
		var b []byte
		for i := 3; i >= 0; i-- {
			b = strconv.AppendUint(b, uint64(h.IPv4>>(8*i)&0xFF), 10)
			if i > 0 {
				b = append(b, '.')
			}
		}
		return string(b)
	case HostIPv6:
		return "[" + serializeIPv6(h.IPv6) + "]"
	case HostEmpty:
		return ""
	}
	return h.Name
}

func serializeIPv6(a [8]uint16) string {
	// Find the first longest run of two or more zero pieces.
	best, bestLen := -1, 1
	for i := 0; i < 8; {
		if a[i] != 0 {
			i++
			continue
		}
		j := i
		for j < 8 && a[j] == 0 {
			j++
		}
		if j-i > bestLen {
			best, bestLen = i, j-i
		}
		i = j
	}
	var b []byte
	for i := 0; i < 8; i++ {
		if i == best {
			if i == 0 {
				b = append(b, ':')
			}
			b = append(b, ':')
			i += bestLen - 1
			continue
		}
		b = strconv.AppendUint(b, uint64(a[i]), 16)
		if i < 7 {
			b = append(b, ':')
		}
	}
	return string(b)
}

func isForbiddenHost(c rune) bool {
	switch c {
	case 0, '\t', '\n', '\r', ' ', '#', '/', ':', '<', '>', '?', '@', '[', '\\', ']', '^', '|':
		return true
	}
	return false
}

func isForbiddenDomain(c rune) bool {
	return isForbiddenHost(c) || c <= 0x1F || c == '%' || c == 0x7F
}

// ParseHost runs the URL Standard host parser. opaque selects the opaque
// host parser used by non-special schemes.
func ParseHost(input string, opaque bool) (Host, error) {
	if strings.HasPrefix(input, "[") {
		if !strings.HasSuffix(input, "]") || len(input) < 2 {
			return Host{}, errHost
		}
		a, err := parseIPv6(input[1 : len(input)-1])
		if err != nil {
			return Host{}, err
		}
		return Host{Kind: HostIPv6, IPv6: a}, nil
	}
	if opaque {
		for _, c := range input {
			if isForbiddenHost(c) {
				return Host{}, errHost
			}
		}
		return Host{Kind: HostOpaque, Name: PercentEncode(input, C0ControlSet)}, nil
	}
	domain := decodeUTF8(PercentDecode(input))
	ascii, err := DomainToASCII(domain, false)
	if err != nil {
		return Host{}, err
	}
	if endsInNumber(ascii) {
		v, err := parseIPv4(ascii)
		if err != nil {
			return Host{}, err
		}
		return Host{Kind: HostIPv4, IPv4: v}, nil
	}
	return Host{Kind: HostDomain, Name: ascii}, nil
}

// decodeUTF8 is UTF-8 decode without BOM: invalid sequences become U+FFFD.
func decodeUTF8(b []byte) string {
	if utf8.Valid(b) {
		return string(b)
	}
	return strings.ToValidUTF8(string(b), "�")
}

// DomainToASCII implements the URL Standard's "domain to ASCII".
func DomainToASCII(domain string, beStrict bool) (string, error) {
	var res string
	// The URL Standard returns an ASCII domain lowercased when not strict,
	// "regardless of Unicode ToASCII's outcome, due to web compatibility",
	// so ASCII labels such as "xn--a" are kept as they are (WPT agrees;
	// browsers and Node reject them, see #369).
	if !beStrict && isASCII(domain) {
		res = strings.ToLower(domain)
	} else {
		p := *idna.WHATWG
		if beStrict {
			p.CheckHyphens, p.UseSTD3ASCIIRules, p.VerifyDNSLength = true, true, true
		}
		var err error
		res, err = p.ToASCII(domain)
		if err != nil {
			return "", err
		}
	}
	if res == "" {
		return "", errHost
	}
	for _, c := range res {
		if isForbiddenDomain(c) {
			return "", errHost
		}
	}
	return res, nil
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

// DomainToUnicode implements the URL Standard's "domain to Unicode".
func DomainToUnicode(domain string) string {
	s, _ := idna.WHATWG.ToUnicode(domain)
	return s
}

func endsInNumber(s string) bool {
	parts := strings.Split(s, ".")
	if parts[len(parts)-1] == "" {
		if len(parts) == 1 {
			return false
		}
		parts = parts[:len(parts)-1]
	}
	last := parts[len(parts)-1]
	if last != "" && strings.Trim(last, "0123456789") == "" {
		return true
	}
	_, ok := parseIPv4Number(last)
	return ok
}

func parseIPv4Number(s string) (uint64, bool) {
	if s == "" {
		return 0, false
	}
	radix := uint64(10)
	if len(s) >= 2 && (s[:2] == "0x" || s[:2] == "0X") {
		s, radix = s[2:], 16
	} else if len(s) >= 2 && s[0] == '0' {
		s, radix = s[1:], 8
	}
	if s == "" {
		return 0, true
	}
	var v uint64
	for i := 0; i < len(s); i++ {
		d, ok := unhex(s[i])
		if !ok || uint64(d) >= radix {
			return 0, false
		}
		if v < 1<<40 {
			v = v*radix + uint64(d)
		}
	}
	return v, true
}

func parseIPv4(s string) (uint32, error) {
	parts := strings.Split(s, ".")
	if parts[len(parts)-1] == "" && len(parts) > 1 {
		parts = parts[:len(parts)-1]
	}
	if len(parts) > 4 {
		return 0, errHost
	}
	nums := make([]uint64, len(parts))
	for i, p := range parts {
		v, ok := parseIPv4Number(p)
		if !ok {
			return 0, errHost
		}
		nums[i] = v
	}
	for _, v := range nums[:len(nums)-1] {
		if v > 255 {
			return 0, errHost
		}
	}
	last := nums[len(nums)-1]
	if last >= 1<<(8*(5-len(nums))) {
		return 0, errHost
	}
	ip := last
	for i, v := range nums[:len(nums)-1] {
		ip += v << (8 * (3 - i))
	}
	return uint32(ip), nil
}

func parseIPv6(s string) ([8]uint16, error) {
	var a [8]uint16
	in := []byte(s)
	pieceIndex, compress := 0, -1
	p := 0
	c := func() int {
		if p < len(in) {
			return int(in[p])
		}
		return -1
	}
	isHex := func(x int) bool { _, ok := unhex(byte(x)); return x >= 0 && ok }
	if c() == ':' {
		if p+1 >= len(in) || in[p+1] != ':' {
			return a, errHost
		}
		p += 2
		pieceIndex++
		compress = pieceIndex
	}
	for c() != -1 {
		if pieceIndex == 8 {
			return a, errHost
		}
		if c() == ':' {
			if compress != -1 {
				return a, errHost
			}
			p++
			pieceIndex++
			compress = pieceIndex
			continue
		}
		value, length := 0, 0
		for length < 4 && isHex(c()) {
			d, _ := unhex(byte(c()))
			value = value*16 + int(d)
			p++
			length++
		}
		if c() == '.' {
			if length == 0 {
				return a, errHost
			}
			p -= length
			if pieceIndex > 6 {
				return a, errHost
			}
			seen := 0
			for c() != -1 {
				v4 := -1
				if seen > 0 {
					if c() == '.' && seen < 4 {
						p++
					} else {
						return a, errHost
					}
				}
				if c() < '0' || c() > '9' {
					return a, errHost
				}
				for c() >= '0' && c() <= '9' {
					n := c() - '0'
					if v4 == -1 {
						v4 = n
					} else if v4 == 0 {
						return a, errHost
					} else {
						v4 = v4*10 + n
					}
					if v4 > 255 {
						return a, errHost
					}
					p++
				}
				a[pieceIndex] = a[pieceIndex]*0x100 + uint16(v4)
				seen++
				if seen == 2 || seen == 4 {
					pieceIndex++
				}
			}
			if seen != 4 {
				return a, errHost
			}
			break
		} else if c() == ':' {
			p++
			if c() == -1 {
				return a, errHost
			}
		} else if c() != -1 {
			return a, errHost
		}
		a[pieceIndex] = uint16(value)
		pieceIndex++
	}
	if compress != -1 {
		swaps := pieceIndex - compress
		pieceIndex = 7
		for pieceIndex != 0 && swaps > 0 {
			a[pieceIndex], a[compress+swaps-1] = a[compress+swaps-1], a[pieceIndex]
			pieceIndex--
			swaps--
		}
	} else if pieceIndex != 8 {
		return a, errHost
	}
	return a, nil
}
