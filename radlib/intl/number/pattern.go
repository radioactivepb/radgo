package number

import "strings"

// Affix token kinds of a CLDR number pattern.
const (
	tokLiteral  = iota
	tokCurrency // ¤ (count in n: 1 display, 2 ISO code, 3 name, 5 narrow)
	tokPercent
	tokPerMille
	tokMinus
	tokPlus
	tokApprox // the approximately sign, which ICU puts where the sign goes
)

type token struct {
	kind int
	n    int
	text string
}

type subpattern struct {
	prefix, suffix []token
}

// pattern is a parsed CLDR number pattern such as "¤#,##0.00;(¤#,##0.00)".
type pattern struct {
	pos, neg        subpattern
	hasNeg          bool
	negHasMinus     bool
	primary, second int  // grouping sizes, 0 for none
	zeros           int  // count of 0 in the number body (compact patterns)
	noNumber        bool // no number body ("mille")
	fallback        bool // plain number, no affixes (compact "0")
}

func parseAffix(s string) []token {
	var out []token
	var lit strings.Builder
	flush := func() {
		if lit.Len() > 0 {
			out = append(out, token{kind: tokLiteral, text: lit.String()})
			lit.Reset()
		}
	}
	rs := []rune(s)
	for i := 0; i < len(rs); i++ {
		c := rs[i]
		switch c {
		case '\'':
			if i+1 < len(rs) && rs[i+1] == '\'' {
				lit.WriteRune('\'')
				i++
				continue
			}
			for i++; i < len(rs); i++ {
				if rs[i] == '\'' {
					if i+1 < len(rs) && rs[i+1] == '\'' {
						lit.WriteRune('\'')
						i++
						continue
					}
					break
				}
				lit.WriteRune(rs[i])
			}
		case '¤':
			flush()
			n := 1
			for i+1 < len(rs) && rs[i+1] == '¤' {
				n++
				i++
			}
			out = append(out, token{kind: tokCurrency, n: n})
		case '%':
			flush()
			out = append(out, token{kind: tokPercent})
		case '‰':
			flush()
			out = append(out, token{kind: tokPerMille})
		case '-':
			flush()
			out = append(out, token{kind: tokMinus})
		case '+':
			flush()
			out = append(out, token{kind: tokPlus})
		default:
			lit.WriteRune(c)
		}
	}
	flush()
	return out
}

// splitSub splits one subpattern into prefix, number body and suffix,
// honouring quotes.
func splitSub(s string) (prefix, body, suffix string) {
	start, end := -1, -1
	inQuote := false
	for i, c := range s {
		if c == '\'' {
			inQuote = !inQuote
			continue
		}
		if inQuote {
			continue
		}
		if strings.ContainsRune("#0123456789,.@E", c) {
			if start < 0 {
				start = i
			}
			end = i + 1
			if c == 'E' && end < len(s) && s[end] == '+' {
				end++
			}
		} else if start >= 0 && end >= 0 {
			break
		}
	}
	if start < 0 {
		return s, "", ""
	}
	return s[:start], s[start:end], s[end:]
}

func splitPattern(s string) (pos, neg string, hasNeg bool) {
	inQuote := false
	for i, c := range s {
		switch {
		case c == '\'':
			inQuote = !inQuote
		case c == ';' && !inQuote:
			return s[:i], s[i+1:], true
		}
	}
	return s, "", false
}

func parsePattern(s string) *pattern {
	p := &pattern{}
	ps, ns, hasNeg := splitPattern(s)
	pre, body, suf := splitSub(ps)
	p.pos = subpattern{parseAffix(pre), parseAffix(suf)}
	if hasNeg {
		npre, _, nsuf := splitSub(ns)
		p.neg = subpattern{parseAffix(npre), parseAffix(nsuf)}
		p.hasNeg = true
		for _, t := range append(append([]token{}, p.neg.prefix...), p.neg.suffix...) {
			if t.kind == tokMinus {
				p.negHasMinus = true
			}
		}
	}
	p.noNumber = body == ""
	p.fallback = len(p.pos.prefix) == 0 && len(p.pos.suffix) == 0
	intPart, _, _ := strings.Cut(body, ".")
	intPart, _, _ = strings.Cut(intPart, "E")
	p.zeros = strings.Count(intPart, "0")
	if k := strings.LastIndexByte(intPart, ','); k >= 0 {
		p.primary = len(intPart) - k - 1
		p.second = p.primary
		if j := strings.LastIndexByte(intPart[:k], ','); j >= 0 {
			p.second = k - j - 1
		}
	}
	return p
}

// affixes returns the prefix and suffix tokens for a sign: sign is -1 for
// negative, +1 for "show plus", 0 for no sign. It follows ICU's
// PatternStringUtils::patternInfoToStringBuilder.
func (p *pattern) affixes(sign int, approx bool) (prefix, suffix []token) {
	useNeg := p.hasNeg && (sign < 0 || (p.negHasMinus && (sign > 0 || approx)))
	sp := p.pos
	if useNeg {
		sp = p.neg
	}
	// The sign placeholder becomes "-", "+", or with approx "~-", "~+"
	// or "~".
	conv := func(ts []token) []token {
		if sign <= 0 && !approx {
			return ts
		}
		out := make([]token, 0, len(ts)+1)
		for _, t := range ts {
			if t.kind != tokMinus {
				out = append(out, t)
				continue
			}
			if approx {
				out = append(out, token{kind: tokApprox})
			}
			switch {
			case sign > 0:
				out = append(out, token{kind: tokPlus})
			case sign < 0:
				out = append(out, t)
			}
		}
		return out
	}
	pre := sp.prefix
	if !useNeg && (sign != 0 || approx) {
		pre = append([]token{{kind: tokMinus}}, pre...)
	}
	return conv(pre), conv(sp.suffix)
}
