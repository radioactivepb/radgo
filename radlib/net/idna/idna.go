// Package idna implements Unicode IDNA Compatibility Processing (UTS #46):
// conversion of internationalized domain names to and from their ASCII
// (Punycode) form.
//
// A Profile selects the UTS #46 options. Lookup suits general use and
// WHATWG matches the URL Standard's "domain to ASCII" and "domain to
// Unicode" operations.
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package idna

import (
	"strings"

	"git.radon.win/radon/radlib-go/v2/net/punycode"
	"git.radon.win/radon/radlib-go/v2/unicode/bidi"
	"git.radon.win/radon/radlib-go/v2/unicode/norm"
)

const (
	stValid      = 0
	stMapped     = 1
	stDisallowed = 2
	stIgnored    = 3
)

// Profile holds the UTS #46 processing options.
type Profile struct {
	Transitional      bool // map deviation characters (ß, ς, ZWJ, ZWNJ)
	CheckHyphens      bool // reject "--" in positions 3-4 and leading or trailing '-'
	CheckBidi         bool // apply the RFC 5893 bidi rules
	CheckJoiners      bool // apply the RFC 5892 ContextJ rules
	UseSTD3ASCIIRules bool // allow only a-z, 0-9 and '-' among ASCII characters
	VerifyDNSLength   bool // ToASCII: enforce label and name lengths
	// IgnoreInvalidPunycode keeps "xn--" labels that fail to decode
	// instead of reporting an error.
	IgnoreInvalidPunycode bool
}

// Lookup is a strict profile for looking up names (IDNA2008-compatible
// nontransitional processing with every check enabled).
var Lookup = &Profile{
	CheckHyphens: true, CheckBidi: true, CheckJoiners: true,
	UseSTD3ASCIIRules: true, VerifyDNSLength: true,
}

// WHATWG is the profile the URL Standard uses for hosts (beStrict false).
var WHATWG = &Profile{CheckBidi: true, CheckJoiners: true}

// Error reports what was wrong with a domain name. The result returned
// with it is still the best-effort conversion.
type Error struct {
	Codes []string // UTS #46 status codes, such as "V6" or "B1"
}

// Error returns the error message.
func (e *Error) Error() string { return "idna: invalid domain name: " + strings.Join(e.Codes, ", ") }

type errs struct{ codes []string }

func (e *errs) add(code string) {
	for _, c := range e.codes {
		if c == code {
			return
		}
	}
	e.codes = append(e.codes, code)
}

func (e *errs) err() error {
	if len(e.codes) == 0 {
		return nil
	}
	return &Error{Codes: e.codes}
}

func mapping(i uint16) string {
	o := int(i) * 3
	a := int(mapOffsets[o])<<16 | int(mapOffsets[o+1])<<8 | int(mapOffsets[o+2])
	b := int(mapOffsets[o+3])<<16 | int(mapOffsets[o+4])<<8 | int(mapOffsets[o+5])
	return mapData[a:b]
}

func isDeviation(r rune) bool { return r == 0xDF || r == 0x3C2 || r == 0x200C || r == 0x200D }

// mapRunes implements step 1 of UTS #46 processing.
func (p *Profile) mapRunes(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if p.Transitional && isDeviation(r) {
			switch r {
			case 0xDF:
				b.WriteString("ss")
			case 0x3C2:
				b.WriteRune(0x3C3)
			}
			continue
		}
		v := mapTable.Lookup(r)
		switch v >> 14 {
		case stMapped:
			m := mapping(v & 0x3FFF)
			if p.Transitional {
				m = strings.NewReplacer("\u00df", "ss", "\u03c2", "\u03c3", "\u200c", "", "\u200d", "").Replace(m)
			}
			b.WriteString(m)
		case stIgnored:
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// process implements UTS #46 section 4 and returns the labels.
func (p *Profile) process(s string, e *errs) []string {
	s = norm.NFC.String(p.mapRunes(s))
	labels := strings.Split(s, ".")
	for i, l := range labels {
		if strings.HasPrefix(l, "xn--") {
			if !isASCII(l) {
				e.add("P4")
				continue
			}
			dec, err := punycode.Decode(l[4:])
			if err != nil {
				if !p.IgnoreInvalidPunycode {
					e.add("P4")
				}
				continue
			}
			if dec == "" || isASCII(dec) {
				e.add("P4")
				continue
			}
			labels[i] = dec
			q := *p
			q.Transitional = false
			q.validate(dec, e, true)
			continue
		}
		p.validate(l, e, false)
	}
	if p.CheckBidi && isBidiDomain(labels) {
		for _, l := range labels {
			if l != "" {
				checkBidi(l, e)
			}
		}
	}
	return labels
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

// validate implements the validity criteria of UTS #46 section 4.1.
func (p *Profile) validate(l string, e *errs, decoded bool) {
	if l == "" {
		return
	}
	if decoded && !norm.NFC.IsNormalString(l) {
		e.add("V1")
	}
	if p.CheckHyphens {
		if len(l) >= 4 && l[2] == '-' && l[3] == '-' {
			e.add("V2")
		}
		if l[0] == '-' || l[len(l)-1] == '-' {
			e.add("V3")
		}
	} else if strings.HasPrefix(l, "xn--") {
		e.add("V4")
	}
	rs := []rune(l)
	if propTable.Lookup(rs[0])&1 != 0 {
		e.add("V6")
	}
	for i, r := range rs {
		if r == '.' {
			e.add("V5")
		}
		v := mapTable.Lookup(r) >> 14
		if p.Transitional && isDeviation(r) || !isDeviation(r) && v != stValid {
			e.add("V7")
		}
		if p.UseSTD3ASCIIRules && r < 0x80 && !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
			e.add("U1")
		}
		if p.CheckJoiners && (r == 0x200C || r == 0x200D) && !contextJ(rs, i) {
			if r == 0x200C {
				e.add("C1")
			} else {
				e.add("C2")
			}
		}
	}
}

const virama = 9

func joiningType(r rune) uint8 { return propTable.Lookup(r) >> 1 & 7 }

const (
	jtD = 1
	jtL = 2
	jtR = 3
	jtT = 4
)

// contextJ implements RFC 5892 Appendix A.1 and A.2.
func contextJ(rs []rune, i int) bool {
	if i > 0 && norm.CombiningClass(rs[i-1]) == virama {
		return true
	}
	if rs[i] == 0x200D {
		return false
	}
	// (Joining_Type:{L,D})(Joining_Type:T)* ZWNJ (Joining_Type:T)*(Joining_Type:{R,D})
	ok := false
	for j := i - 1; j >= 0; j-- {
		t := joiningType(rs[j])
		if t == jtT {
			continue
		}
		ok = t == jtL || t == jtD
		break
	}
	if !ok {
		return false
	}
	for j := i + 1; j < len(rs); j++ {
		t := joiningType(rs[j])
		if t == jtT {
			continue
		}
		return t == jtR || t == jtD
	}
	return false
}

func isBidiDomain(labels []string) bool {
	for _, l := range labels {
		for _, r := range l {
			switch bidi.LookupClass(r) {
			case bidi.R, bidi.AL, bidi.AN:
				return true
			}
		}
	}
	return false
}

// checkBidi implements the six rules of RFC 5893 section 2.
func checkBidi(l string, e *errs) {
	rs := []rune(l)
	first := bidi.LookupClass(rs[0])
	var rtl bool
	switch first {
	case bidi.R, bidi.AL:
		rtl = true
	case bidi.L:
	default:
		e.add("B1")
		return
	}
	// Last character that is not NSM.
	end := len(rs) - 1
	for end >= 0 && bidi.LookupClass(rs[end]) == bidi.NSM {
		end--
	}
	hasEN, hasAN := false, false
	for _, r := range rs {
		c := bidi.LookupClass(r)
		if rtl {
			switch c {
			case bidi.R, bidi.AL, bidi.AN, bidi.EN, bidi.ES, bidi.CS, bidi.ET, bidi.ON, bidi.BN, bidi.NSM:
			default:
				e.add("B2")
			}
		} else {
			switch c {
			case bidi.L, bidi.EN, bidi.ES, bidi.CS, bidi.ET, bidi.ON, bidi.BN, bidi.NSM:
			default:
				e.add("B5")
			}
		}
		hasEN = hasEN || c == bidi.EN
		hasAN = hasAN || c == bidi.AN
	}
	if end < 0 {
		end = 0
	}
	last := bidi.LookupClass(rs[end])
	if rtl {
		if !(last == bidi.R || last == bidi.AL || last == bidi.EN || last == bidi.AN) {
			e.add("B3")
		}
		if hasEN && hasAN {
			e.add("B4")
		}
	} else if !(last == bidi.L || last == bidi.EN) {
		e.add("B6")
	}
}

// ToUnicode converts a domain name to its Unicode form. On error it still
// returns the converted string, along with an *Error.
func (p *Profile) ToUnicode(s string) (string, error) {
	var e errs
	labels := p.process(s, &e)
	return strings.Join(labels, "."), e.err()
}

// ToASCII converts a domain name to its ASCII form, encoding non-ASCII
// labels as Punycode with the "xn--" prefix. On error it returns the
// best-effort result along with an *Error.
func (p *Profile) ToASCII(s string) (string, error) {
	var e errs
	labels := p.process(s, &e)
	for i, l := range labels {
		if isASCII(l) {
			continue
		}
		enc, err := punycode.Encode(l)
		if err != nil {
			e.add("A3")
			continue
		}
		labels[i] = "xn--" + enc
	}
	if p.VerifyDNSLength {
		n := len(labels)
		total := 0
		for i, l := range labels {
			if len(l) < 1 || len(l) > 63 {
				e.add("A4_2")
			}
			total += len(l)
			if i > 0 && i < n-1 || i == n-1 && l != "" && i > 0 {
				total++
			}
		}
		if total < 1 || total > 253 {
			e.add("A4_1")
		}
	}
	return strings.Join(labels, "."), e.err()
}
