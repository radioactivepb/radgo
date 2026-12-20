package collate

import (
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"git.radon.win/radon/radlib-go/v2/unicode/norm"
)

// The rule parser is a port of ICU's CollationRuleParser (LDML
// collation rule syntax, https://www.unicode.org/reports/tr35/tr35-collation.html#Rules).

const maxImportDepth = 8

type ruleParser struct {
	b     *builder
	rules []rune
	i     int
	// load returns the rules of an imported collation, for
	// [import lang-u-co-type].
	load  func(tag string) (string, error)
	depth int
}

func isRuleWhiteSpace(c rune) bool {
	// Pattern_White_Space
	return c == ' ' || 0x9 <= c && c <= 0xd || c == 0x85 || c == 0x200e || c == 0x200f || c == 0x2028 || c == 0x2029
}

func isSyntaxChar(c rune) bool {
	return 0x21 <= c && c <= 0x7e &&
		(c <= 0x2f || 0x3a <= c && c <= 0x40 || 0x5b <= c && c <= 0x60 || 0x7b <= c)
}

func (p *ruleParser) fail(msg string) {
	panic(ruleError(msg + " at offset " + strconv.Itoa(p.i)))
}

func (p *ruleParser) skipWhiteSpace(i int) int {
	for i < len(p.rules) && isRuleWhiteSpace(p.rules[i]) {
		i++
	}
	return i
}

func (p *ruleParser) skipComment(i int) int {
	for i < len(p.rules) {
		c := p.rules[i]
		i++
		if c == '\n' || c == '\f' || c == '\r' || c == 0x85 || c == 0x2028 || c == 0x2029 {
			break
		}
	}
	return i
}

func (p *ruleParser) at(i int) rune {
	if i < len(p.rules) {
		return p.rules[i]
	}
	return 0
}

func (p *ruleParser) parse(rules string) {
	p.rules = []rune(rules)
	p.i = 0
	for p.i < len(p.rules) {
		c := p.rules[p.i]
		if isRuleWhiteSpace(c) {
			p.i++
			continue
		}
		switch c {
		case '&':
			p.parseRuleChain()
		case '[':
			p.parseSetting()
		case '#':
			p.i = p.skipComment(p.i + 1)
		case '@':
			p.b.set.backwards = true
			p.i++
		case '!':
			// Thai/Lao reversal: accepted and ignored (the root has
			// equivalent contractions).
			p.i++
		default:
			p.fail("expected a reset or setting or comment")
		}
	}
}

func (p *ruleParser) parseRuleChain() {
	resetStrength := p.parseResetAndPosition()
	first := true
	for {
		result := p.parseRelationOperator()
		if result < 0 {
			if p.at(p.i) == '#' && p.i < len(p.rules) {
				p.i = p.skipComment(p.i + 1)
				continue
			}
			if first {
				p.fail("reset not followed by a relation")
			}
			return
		}
		strength := result & 0xf
		if resetStrength < bIdentical {
			if first {
				if strength != resetStrength {
					p.fail("reset-before strength differs from its first relation")
				}
			} else if strength < resetStrength {
				p.fail("reset-before strength followed by a stronger relation")
			}
		}
		i := p.i + result>>8
		if result&starredFlag == 0 {
			p.parseRelationStrings(strength, i)
		} else {
			p.parseStarredCharacters(strength, i)
		}
		first = false
	}
}

const starredFlag = 0x10

func (p *ruleParser) parseResetAndPosition() int {
	i := p.skipWhiteSpace(p.i + 1)
	resetStrength := bIdentical
	const before = "[before"
	if p.hasPrefix(i, before) {
		j := i + len(before)
		if j < len(p.rules) && isRuleWhiteSpace(p.rules[j]) {
			j = p.skipWhiteSpace(j + 1)
			if j+1 < len(p.rules) && '1' <= p.rules[j] && p.rules[j] <= '3' && p.rules[j+1] == ']' {
				resetStrength = bPrimary + int(p.rules[j]-'1')
				i = p.skipWhiteSpace(j + 2)
			}
		}
	}
	if i >= len(p.rules) {
		p.fail("reset without position")
	}
	var str []rune
	if p.rules[i] == '[' {
		i, str = p.parseSpecialPosition(i)
	} else {
		i, str = p.parseTailoringString(i)
	}
	p.b.addReset(resetStrength, str)
	p.i = i
	return resetStrength
}

func (p *ruleParser) hasPrefix(i int, s string) bool {
	for _, c := range s {
		if i >= len(p.rules) || p.rules[i] != c {
			return false
		}
		i++
	}
	return true
}

// parseRelationOperator returns -1 or the strength | starredFlag |
// operator length << 8.
func (p *ruleParser) parseRelationOperator() int {
	p.i = p.skipWhiteSpace(p.i)
	if p.i >= len(p.rules) {
		return -1
	}
	i := p.i
	c := p.rules[i]
	i++
	var strength int
	switch c {
	case '<':
		strength = bPrimary
		for k := 0; k < 3 && p.at(i) == '<'; k++ {
			i++
			strength++
		}
		if p.at(i) == '*' {
			i++
			strength |= starredFlag
		}
	case ';':
		strength = bSecondary
	case ',':
		strength = bTertiary
	case '=':
		strength = bIdentical
		if p.at(i) == '*' {
			i++
			strength |= starredFlag
		}
	default:
		return -1
	}
	return (i-p.i)<<8 | strength
}

func (p *ruleParser) parseRelationStrings(strength, i int) {
	var prefix, str, extension []rune
	i, str = p.parseTailoringString(i)
	if p.at(i) == '|' && i < len(p.rules) {
		prefix = str
		i, str = p.parseTailoringString(i + 1)
	}
	if p.at(i) == '/' && i < len(p.rules) {
		i, extension = p.parseTailoringString(i + 1)
	}
	if len(prefix) > 0 {
		if !nfcBoundaryBefore(prefix[0]) || !nfcBoundaryBefore(str[0]) {
			p.fail("in 'prefix|str', prefix and str must each start with an NFC boundary")
		}
	}
	p.b.addRelation(strength, prefix, str, extension)
	p.i = i
}

// nfcBoundaryBefore reports whether NFC text always has a boundary
// before c: c is a starter that does not combine with a preceding
// character.
func nfcBoundaryBefore(c rune) bool {
	if norm.CombiningClass(c) != 0 {
		return false
	}
	if d := norm.Decomposition(c, false); d != nil && norm.CombiningClass(d[0]) != 0 {
		return false
	}
	// Characters that compose with a preceding starter: Hangul medial
	// vowels and trailing consonants, and the second halves of
	// canonical pairs (such as U+0B3E or U+0CD5).
	if 0x1161 <= c && c <= 0x11c2 {
		return false
	}
	return !composesBackward(c)
}

func (p *ruleParser) parseStarredCharacters(strength, i int) {
	i, raw := p.parseString(p.skipWhiteSpace(i))
	if len(raw) == 0 {
		p.fail("missing starred-relation string")
	}
	prev := rune(-1)
	j := 0
	for {
		for ; j < len(raw); j++ {
			c := raw[j]
			if !nfdInert(c) {
				p.fail("starred-relation string is not all NFD-inert")
			}
			p.b.addRelation(strength, nil, []rune{c}, nil)
			prev = c
		}
		if p.at(i) != '-' || i >= len(p.rules) {
			break
		}
		if prev < 0 {
			p.fail("range without start in starred-relation string")
		}
		i, raw = p.parseString(i + 1)
		if len(raw) == 0 {
			p.fail("range without end in starred-relation string")
		}
		c := raw[0]
		if c < prev {
			p.fail("range start greater than end in starred-relation string")
		}
		for prev++; prev <= c; prev++ {
			if !nfdInert(prev) {
				p.fail("starred-relation string range is not all NFD-inert")
			}
			if 0xd800 <= prev && prev <= 0xdfff {
				p.fail("starred-relation string range contains a surrogate")
			}
			if 0xfffd <= prev && prev <= 0xffff {
				p.fail("starred-relation string range contains U+FFFD, U+FFFE or U+FFFF")
			}
			p.b.addRelation(strength, nil, []rune{prev}, nil)
		}
		prev = -1
		j = 1
	}
	p.i = p.skipWhiteSpace(i)
}

// nfdInert: c is unchanged by NFD and does not interact with its
// neighbors (ccc 0, no decomposition, does not compose backward).
func nfdInert(c rune) bool {
	return norm.CombiningClass(c) == 0 && norm.Decomposition(c, false) == nil && !composesBackward(c) &&
		!(0x1161 <= c && c <= 0x11c2)
}

func (p *ruleParser) parseTailoringString(i int) (int, []rune) {
	i, raw := p.parseString(p.skipWhiteSpace(i))
	if len(raw) == 0 {
		p.i = i
		p.fail("missing relation string")
	}
	return p.skipWhiteSpace(i), raw
}

func (p *ruleParser) parseString(i int) (int, []rune) {
	var raw []rune
	for i < len(p.rules) {
		c := p.rules[i]
		i++
		if isSyntaxChar(c) {
			if c == '\'' {
				if p.at(i) == '\'' && i < len(p.rules) {
					raw = append(raw, '\'')
					i++
					continue
				}
				for {
					if i == len(p.rules) {
						p.i = i
						p.fail("quoted literal text missing terminating apostrophe")
					}
					c = p.rules[i]
					i++
					if c == '\'' {
						if p.at(i) == '\'' && i < len(p.rules) {
							i++
						} else {
							break
						}
					}
					raw = append(raw, c)
				}
			} else if c == '\\' {
				if i == len(p.rules) {
					p.i = i
					p.fail("backslash escape at the end of the rule string")
				}
				raw = append(raw, p.rules[i])
				i++
			} else {
				i--
				break
			}
		} else if isRuleWhiteSpace(c) {
			i--
			break
		} else {
			raw = append(raw, c)
		}
	}
	for _, c := range raw {
		if 0xd800 <= c && c <= 0xdfff {
			p.i = i
			p.fail("string contains an unpaired surrogate")
		}
		if 0xfffd <= c && c <= 0xffff {
			p.i = i
			p.fail("string contains U+FFFD, U+FFFE or U+FFFF")
		}
	}
	return i, raw
}

func (p *ruleParser) parseSpecialPosition(i int) (int, []rune) {
	j, raw := p.readWords(i + 1)
	if j > i && p.at(j) == ']' && raw != "" {
		j++
		for pos, name := range positionNames {
			if raw == name {
				return j, []rune{posLead, posBase + rune(pos)}
			}
		}
		if raw == "top" {
			return j, []rune{posLead, posBase + posLastRegular}
		}
		if raw == "variable top" {
			return j, []rune{posLead, posBase + posLastVariable}
		}
	}
	p.i = i
	p.fail("not a valid special reset position")
	return 0, nil
}

// readWords reads words separated by white space up to a syntax
// character other than - and _; it returns 0 at the end of the rules.
func (p *ruleParser) readWords(i int) (int, string) {
	var sb strings.Builder
	i = p.skipWhiteSpace(i)
	for {
		if i >= len(p.rules) {
			return 0, ""
		}
		c := p.rules[i]
		if isSyntaxChar(c) && c != '-' && c != '_' {
			s := sb.String()
			return i, strings.TrimSuffix(s, " ")
		}
		if isRuleWhiteSpace(c) {
			sb.WriteByte(' ')
			i = p.skipWhiteSpace(i + 1)
		} else {
			sb.WriteRune(c)
			i++
		}
	}
}

func onOff(v string) (bool, bool) {
	switch v {
	case "on":
		return true, true
	case "off":
		return false, true
	}
	return false, false
}

func (p *ruleParser) parseSetting() {
	i := p.i + 1
	j, raw := p.readWords(i)
	if j <= i || raw == "" {
		p.fail("expected a setting/option at '['")
	}
	s := p.b.set
	if p.rules[j] == ']' {
		j++
		if strings.HasPrefix(raw, "reorder") && (len(raw) == 7 || raw[7] == ' ') {
			p.parseReordering(raw)
			p.i = j
			return
		}
		if raw == "backwards 2" {
			s.backwards = true
			p.i = j
			return
		}
		var v string
		if k := strings.LastIndexByte(raw, ' '); k >= 0 {
			raw, v = raw[:k], raw[k+1:]
		}
		ok := false
		switch raw {
		case "strength":
			if len(v) == 1 {
				switch c := v[0]; {
				case '1' <= c && c <= '4':
					s.strength = Strength(c - '0')
					ok = true
				case c == 'I':
					s.strength = Identical
					ok = true
				}
			}
		case "alternate":
			switch v {
			case "non-ignorable":
				s.shifted, ok = false, true
			case "shifted":
				s.shifted, ok = true, true
			}
		case "maxVariable":
			switch v {
			case "space", "punct", "symbol", "currency":
				s.variableTop = p.b.root.groupTop(v)
				ok = true
			}
		case "caseFirst":
			switch v {
			case "off":
				s.caseFirst, ok = CaseFirstOff, true
			case "lower":
				s.caseFirst, ok = CaseFirstLower, true
			case "upper":
				s.caseFirst, ok = CaseFirstUpper, true
			}
		case "caseLevel":
			s.caseLevel, ok = onOff(v)
		case "normalization":
			// Always on: the collator compares NFD text.
			_, ok = onOff(v)
		case "numericOrdering":
			s.numeric, ok = onOff(v)
		case "hiraganaQ":
			var on bool
			on, ok = onOff(v)
			if on {
				p.fail("[hiraganaQ on] is not supported")
			}
		case "import":
			p.parseImport(v)
			p.i = j
			return
		}
		if ok {
			p.i = j
			return
		}
	} else if p.rules[j] == '[' {
		j, set := p.parseUnicodeSet(j)
		switch raw {
		case "optimize":
			p.i = j
			return
		case "suppressContractions":
			p.b.suppressContractions(set)
			p.i = j
			return
		}
	}
	p.fail("not a valid setting/option")
}

func (p *ruleParser) parseImport(tag string) {
	if p.load == nil {
		p.fail("[import] is not available")
	}
	if p.depth >= maxImportDepth {
		p.fail("[import] nested too deeply")
	}
	rules, err := p.load(tag)
	if err != nil {
		p.fail("[import " + tag + "]: " + err.Error())
	}
	sub := &ruleParser{b: p.b, load: p.load, depth: p.depth + 1}
	sub.parse(rules)
}

func (p *ruleParser) parseReordering(raw string) {
	words := strings.Fields(raw)[1:]
	if len(words) == 0 {
		p.b.set.setReorder(p.b.root, nil)
		return
	}
	codes := make([]string, 0, len(words))
	for _, w := range words {
		c, ok := p.b.root.reorderCode(w)
		if !ok {
			p.fail("unknown script or reorder code " + strconv.Quote(w))
		}
		codes = append(codes, c)
	}
	p.b.set.setReorder(p.b.root, codes)
}

// reorderCode returns the canonical form of a reorder code: a special
// group name, a four-letter script code, or "Zzzz" (others).
func (r *rootData) reorderCode(w string) (string, bool) {
	lw := strings.ToLower(w)
	for _, s := range specialGroups {
		if lw == s {
			return s, true
		}
	}
	if lw == "others" || lw == "zzzz" {
		return "Zzzz", true
	}
	if len(w) == 4 {
		c := strings.ToUpper(w[:1]) + lw[1:]
		if r.findGroup(c) >= 0 || knownScript(c) {
			return c, true
		}
	}
	return "", false
}

// knownScript accepts script codes that have no characters in the root
// collation (ICU accepts and ignores them).
func knownScript(c string) bool {
	switch c {
	case "Zyyy", "Zinh", "Zmth", "Zsye", "Zsym", "Zxxx", "Hrkt", "Hira", "Hans", "Hant", "Jpan", "Kore", "Jamo", "Hanb":
		return true
	}
	return false
}

// parseUnicodeSet parses a simple UnicodeSet pattern: characters,
// ranges and escapes in brackets. It returns the index after the set
// and its code points.
func (p *ruleParser) parseUnicodeSet(i int) (int, []rune) {
	if p.at(i) != '[' {
		p.fail("expected [")
	}
	i++
	var set []rune
	prev := rune(-1)
	for {
		if i >= len(p.rules) {
			p.i = i
			p.fail("unterminated UnicodeSet")
		}
		c := p.rules[i]
		i++
		switch {
		case c == ']':
			if p.at(i) == ']' {
				// The setting's closing bracket.
				return i + 1, set
			}
			p.i = i
			p.fail("expected ] after UnicodeSet")
		case isRuleWhiteSpace(c):
			continue
		case c == '[' || c == '^' && len(set) == 0 && prev < 0 || c == '{' || c == '$':
			p.i = i
			p.fail("UnicodeSet syntax not supported")
		case c == '-' && prev >= 0:
			var hi rune
			i, hi = p.setChar(i)
			if hi < prev {
				p.i = i
				p.fail("bad UnicodeSet range")
			}
			for x := prev + 1; x <= hi; x++ {
				set = append(set, x)
			}
			prev = -1
			continue
		case c == '\\':
			i, c = p.setEscape(i)
		}
		set = append(set, c)
		prev = c
	}
}

func (p *ruleParser) setChar(i int) (int, rune) {
	i = p.skipWhiteSpace(i)
	if i >= len(p.rules) {
		p.i = i
		p.fail("unterminated UnicodeSet")
	}
	c := p.rules[i]
	if c == '\\' {
		return p.setEscape(i + 1)
	}
	return i + 1, c
}

func (p *ruleParser) setEscape(i int) (int, rune) {
	hex := func(i, n int) (int, rune) {
		if i+n > len(p.rules) {
			p.i = i
			p.fail("bad escape")
		}
		v, err := strconv.ParseUint(string(p.rules[i:i+n]), 16, 32)
		if err != nil || v > utf8.MaxRune {
			p.i = i
			p.fail("bad escape")
		}
		return i + n, rune(v)
	}
	switch p.at(i) {
	case 'u':
		return hex(i+1, 4)
	case 'U':
		return hex(i+1, 8)
	case 'x':
		if p.at(i+1) == '{' {
			end := i + 2
			for end < len(p.rules) && p.rules[end] != '}' {
				end++
			}
			_, c := hex(i+2, end-i-2)
			return end + 1, c
		}
		return hex(i+1, 2)
	}
	if i >= len(p.rules) {
		p.i = i
		p.fail("bad escape")
	}
	return i + 1, p.rules[i]
}

var (
	backwardOnce sync.Once
	backward     map[rune]bool
)

// composesBackward reports whether c is the second character of some
// canonical composition (NFC_Quick_Check=Maybe).
func composesBackward(c rune) bool {
	backwardOnce.Do(func() {
		backward = map[rune]bool{}
		for r := rune(0xc0); r < 0x30000; r++ {
			d := norm.Decomposition(r, false)
			if len(d) < 2 {
				continue
			}
			// Only primary composites compose: their NFC is the
			// character itself.
			if norm.NFC.String(string(d)) != string(r) {
				continue
			}
			// The last character of the full decomposition composes
			// with what precedes it.
			backward[d[len(d)-1]] = true
		}
	})
	return backward[c]
}
