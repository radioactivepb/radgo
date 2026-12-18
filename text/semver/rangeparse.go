package semver

import (
	"regexp"
	"strconv"
	"strings"
)

// Range parsing follows node-semver 7.7.2's Range constructor step by
// step (classes/range.js): the same expressions (internal/re.js) and the
// same replacement callbacks, so that what is accepted, how it desugars
// and Range.String all agree with node-semver's Range.range. The
// expressions run on Go's regexp package, which matches in time linear in
// the input (RE2) and has the leftmost-first submatch semantics of
// JavaScript's, so there is no catastrophic backtracking (node-semver's
// CVE-2022-25883). node-semver bounds some repetitions ("\s{0,1}",
// "\d{0,256}") to limit its backtracking; the input is collapsed to single
// spaces first, so for blanks this is the same, and identifiers longer
// than 250 bytes, which node-semver refuses inside a range, are only
// possible here when Options.MaxLength is raised.

const (
	srcNumID     = `0|[1-9]\d*`
	srcNumIDL    = `\d+`
	srcNonNum    = `\d*[a-zA-Z-][a-zA-Z0-9-]*`
	srcPreIDS    = `(?:` + srcNonNum + `|` + srcNumID + `)`
	srcPreIDSL   = `(?:` + srcNonNum + `|` + srcNumIDL + `)`
	srcPre       = `(?:-(` + srcPreIDS + `(?:\.` + srcPreIDS + `)*))`
	srcPreL      = `(?:-?(` + srcPreIDSL + `(?:\.` + srcPreIDSL + `)*))`
	srcMain      = `(` + srcNumID + `)\.(` + srcNumID + `)\.(` + srcNumID + `)`
	srcFullPlain = `v?` + srcMain + srcPre + `?` + srcBuild + `?`
	srcGTLT      = `((?:<|>)?=?)`
	srcXID       = srcNumID + `|x|X|\*`
	srcXIDL      = srcNumIDL + `|x|X|\*`
	srcXPlain    = `[v=\s]*(` + srcXID + `)(?:\.(` + srcXID + `)(?:\.(` + srcXID + `)(?:` + srcPre + `)?` + srcBuild + `?)?)?`
	srcXPlainL   = `[v=\s]*(` + srcXIDL + `)(?:\.(` + srcXIDL + `)(?:\.(` + srcXIDL + `)(?:` + srcPreL + `)?` + srcBuild + `?)?)?`
)

// rangeREs holds the expressions of one grammar (default or loose).
type rangeREs struct {
	hyphen, xrange, tilde, caret, comparator *regexp.Regexp
}

var (
	reComparatorTrim = regexp.MustCompile(`(\s*)` + srcGTLT + `\s*(` + srcLoosePlain + `|` + srcXPlain + `)`)
	reTildeTrim      = regexp.MustCompile(`(\s*)(?:~>?)\s+`)
	reCaretTrim      = regexp.MustCompile(`(\s*)(?:\^)\s+`)
	reStar           = regexp.MustCompile(`(<|>)?=?\s*\*`)
	reGTE0           = regexp.MustCompile(`^\s*>=\s*0\.0\.0\s*$`)
	reGTE0Pre        = regexp.MustCompile(`^\s*>=\s*0\.0\.0-0\s*$`)
	reBlanks         = regexp.MustCompile(`\s+`)

	reStrict = rangeREs{
		hyphen:     regexp.MustCompile(`^\s*(` + srcXPlain + `)\s+-\s+(` + srcXPlain + `)\s*$`),
		xrange:     regexp.MustCompile(`^` + srcGTLT + `\s*` + srcXPlain + `$`),
		tilde:      regexp.MustCompile(`^(?:~>?)` + srcXPlain + `$`),
		caret:      regexp.MustCompile(`^(?:\^)` + srcXPlain + `$`),
		comparator: regexp.MustCompile(`^` + srcGTLT + `\s*(` + srcFullPlain + `)$|^$`),
	}
	reLooseRange = rangeREs{
		hyphen:     regexp.MustCompile(`^\s*(` + srcXPlainL + `)\s+-\s+(` + srcXPlainL + `)\s*$`),
		xrange:     regexp.MustCompile(`^` + srcGTLT + `\s*` + srcXPlainL + `$`),
		tilde:      regexp.MustCompile(`^(?:~>?)` + srcXPlainL + `$`),
		caret:      regexp.MustCompile(`^(?:\^)` + srcXPlainL + `$`),
		comparator: regexp.MustCompile(`^` + srcGTLT + `\s*(` + srcLoosePlain + `)$|^$`),
	}
)

// nullSet is the text of the comparator that matches nothing.
const nullSet = "<0.0.0-0"

// rangeParser holds the state of one ParseRange call.
type rangeParser struct {
	opt   *Options
	re    *rangeREs
	drop  bool   // drop invalid comparators as node-semver's loose mode does (tests only)
	src   string // the input, for errors
	off   int    // offset in src of the || alternative being parsed
	count int    // comparators so far
}

// errAt returns a *SyntaxError at the current alternative.
func (p *rangeParser) errAt(msg string, err error) error {
	return syntaxError(p.src, p.off, msg, err)
}

// group returns submatch k of m in s, or "" if it did not take part.
func group(s string, m []int, k int) string {
	if m[2*k] < 0 {
		return ""
	}
	return s[m[2*k]:m[2*k+1]]
}

// isX is node-semver's isX: a missing, "x", "X" or "*" part.
func isX(id string) bool { return id == "" || id == "x" || id == "X" || id == "*" }

// plus1 returns the decimal digit string d plus one, as JavaScript's
// `+d + 1` would print it for safe integers (leading zeros dropped).
func (p *rangeParser) plus1(d string) (string, error) {
	n, ok := parseUint(d)
	if ok {
		n, ok = inc(n)
	}
	if !ok {
		return "", p.errAt("version number "+strconv.Quote(stripZeros(d))+" + 1 overflows uint64", ErrOverflow)
	}
	return strconv.FormatUint(n, 10), nil
}

func parseRange(s string, o *Options) (Range, error) { return parseRangeDrop(s, o, false) }

// parseRangeDrop is parseRange; with drop and the NPMLoose dialect it
// drops comparators it cannot parse, and alternatives left empty, as
// node-semver does. That mode is only for the conformance test, which
// uses it to compare everything else with node-semver.
func parseRangeDrop(s string, o *Options, drop bool) (Range, error) {
	var re *rangeREs
	switch o.Dialect {
	case Strict, NPM:
		re = &reStrict
	case NPMLoose:
		re = &reLooseRange
	case GoModule:
		return Range{}, syntaxError(s, 0, "the go-module dialect has no ranges", ErrUnsupported)
	default:
		return Range{}, syntaxError(s, 0, "unknown dialect "+o.Dialect.String(), ErrUnsupported)
	}
	if len(s) > o.MaxRangeLength {
		return Range{}, syntaxError(s, o.MaxRangeLength, "range longer than "+strconv.Itoa(o.MaxRangeLength)+" bytes", ErrTooLarge)
	}
	// range.trim().replace(/\s+/g, ' '), keeping where each byte came
	// from for error offsets. JavaScript's \s also matches Unicode
	// spaces; no range token can hold a byte above 0x7F, so such input
	// is rejected here rather than trimmed.
	raw := make([]byte, 0, len(s))
	pos := make([]int, 0, len(s)+1)
	i, j := trimBlanks(s)
	for k := i; k < j; k++ {
		c := s[k]
		if c >= 0x80 {
			return Range{}, syntaxError(s, k, "unexpected "+quoteChar(s, k)+" in range", ErrInvalid)
		}
		if isBlank(c) {
			if raw[len(raw)-1] == ' ' {
				continue
			}
			c = ' '
		}
		raw = append(raw, c)
		pos = append(pos, k)
	}
	pos = append(pos, j)

	p := &rangeParser{opt: o, re: re, src: s, drop: drop && re == &reLooseRange}
	var sets [][]Comparator
	rest := string(raw)
	at := 0
	for {
		part, after, more := strings.Cut(rest, "||")
		pi, pj := trimBlanks(part)
		p.off = pos[at+pi]
		set, err := p.parseSet(part[pi:pj])
		if err != nil {
			return Range{}, err
		}
		if set != nil {
			sets = append(sets, set)
		}
		if !more {
			break
		}
		at += len(part) + 2
		rest = after
	}

	if len(sets) == 0 {
		return Range{}, syntaxError(s, 0, "no valid comparator", ErrInvalid)
	}
	if len(sets) > 1 {
		first := sets[0]
		kept := sets[:0]
		for _, set := range sets {
			if !isNullSet(set) {
				kept = append(kept, set)
			}
		}
		sets = kept
		if len(sets) == 0 {
			sets = [][]Comparator{first}
		} else if len(sets) > 1 {
			for _, set := range sets {
				if len(set) == 0 {
					sets = [][]Comparator{set}
					break
				}
			}
		}
	}
	return Range{sets: sets, includePrerelease: o.IncludePrerelease}, nil
}

// isNullSet reports whether a normalized set is "<0.0.0-0".
func isNullSet(set []Comparator) bool {
	return len(set) == 1 && set[0].Op == OpLT && set[0].Version == Version{pre: "0"}
}

// parseSet is node-semver's Range.parseRange for one || alternative, with
// the "any" comparator represented by an empty set.
func (p *rangeParser) parseSet(r string) ([]Comparator, error) {
	var err error
	if m := p.re.hyphen.FindStringSubmatchIndex(r); m != nil {
		if r, err = p.hyphenReplace(r, m); err != nil {
			return nil, err
		}
	}
	r = reComparatorTrim.ReplaceAllString(r, "${1}${2}${3}")
	r = reTildeTrim.ReplaceAllString(r, "${1}~")
	r = reCaretTrim.ReplaceAllString(r, "${1}^")

	var parts []string
	for _, comp := range strings.Split(r, " ") {
		c, err := p.parseComparator(comp)
		if err != nil {
			return nil, err
		}
		parts = append(parts, c)
	}
	list := reBlanks.Split(strings.Join(parts, " "), -1)
	if len(list) > p.opt.MaxComparators-p.count {
		return nil, p.errAt("more than "+strconv.Itoa(p.opt.MaxComparators)+" comparators", ErrTooLarge)
	}

	gte0 := reGTE0
	if p.opt.IncludePrerelease {
		gte0 = reGTE0Pre
	}
	type entry struct {
		c   Comparator
		any bool
	}
	all := make([]entry, 0, len(list))
	for _, comp := range list {
		comp = strings.TrimSpace(comp)
		comp = gte0.ReplaceAllString(comp, "")
		if p.drop && !p.re.comparator.MatchString(comp) {
			continue
		}
		c, any, err := p.comparator(comp)
		if err != nil {
			return nil, err
		}
		all = append(all, entry{c, any})
	}
	if len(all) == 0 {
		return nil, nil // only with drop
	}
	var set []entry
	seen := make(map[Comparator]bool, len(list))
	for _, e := range all {
		c, any := e.c, e.any
		if !any && c.Op == OpLT && c.Version == (Version{pre: "0"}) {
			p.count++
			return []Comparator{c}, nil
		}
		key := c
		if any {
			key = Comparator{}
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		set = append(set, entry{c, any})
	}
	out := make([]Comparator, 0, len(set))
	for _, e := range set {
		if !e.any {
			out = append(out, e.c)
		}
	}
	p.count += len(out)
	return out, nil
}

// comparator is node-semver's Comparator constructor for one desugared
// token; any reports the "any version" comparator "".
func (p *rangeParser) comparator(comp string) (c Comparator, any bool, err error) {
	m := p.re.comparator.FindStringSubmatchIndex(comp)
	if m == nil {
		return c, false, p.errAt("invalid comparator "+strconv.Quote(truncate(comp)), ErrInvalid)
	}
	vs := group(comp, m, 2)
	if vs == "" {
		return c, true, nil
	}
	dialect := NPM
	if p.re == &reLooseRange {
		dialect = NPMLoose
	}
	v, err := parseVersion(vs, dialect, p.opt.MaxLength)
	if err != nil {
		se := err.(*SyntaxError)
		return c, false, p.errAt("version "+strconv.Quote(truncate(vs))+": "+se.Msg, se.Err)
	}
	v.build = ""
	switch group(comp, m, 1) {
	case "", "=":
		c.Op = OpEQ
	case "<":
		c.Op = OpLT
	case "<=":
		c.Op = OpLE
	case ">":
		c.Op = OpGT
	case ">=":
		c.Op = OpGE
	}
	c.Version = v
	return c, false, nil
}

// truncate shortens s for an error message.
func truncate(s string) string {
	if len(s) > maxErrInput {
		return s[:maxErrInput] + "..."
	}
	return s
}

// hyphenReplace is node-semver's hyphenReplace for a match m of the
// hyphen expression in r.
func (p *rangeParser) hyphenReplace(r string, m []int) (string, error) {
	from, fM, fm, fp, fpr := group(r, m, 1), group(r, m, 2), group(r, m, 3), group(r, m, 4), group(r, m, 5)
	to, tM, tm, tp, tpr := group(r, m, 7), group(r, m, 8), group(r, m, 9), group(r, m, 10), group(r, m, 11)
	incPr := ""
	if p.opt.IncludePrerelease {
		incPr = "-0"
	}
	switch {
	case isX(fM):
		from = ""
	case isX(fm):
		from = ">=" + fM + ".0.0" + incPr
	case isX(fp):
		from = ">=" + fM + "." + fm + ".0" + incPr
	case fpr != "":
		from = ">=" + from
	default:
		from = ">=" + from + incPr
	}
	switch {
	case isX(tM):
		to = ""
	case isX(tm):
		n, err := p.plus1(tM)
		if err != nil {
			return "", err
		}
		to = "<" + n + ".0.0-0"
	case isX(tp):
		n, err := p.plus1(tm)
		if err != nil {
			return "", err
		}
		to = "<" + tM + "." + n + ".0-0"
	case tpr != "":
		to = "<=" + tM + "." + tm + "." + tp + "-" + tpr
	case incPr != "":
		n, err := p.plus1(tp)
		if err != nil {
			return "", err
		}
		to = "<" + tM + "." + tm + "." + n + "-0"
	default:
		to = "<=" + to
	}
	return strings.TrimSpace(from + " " + to), nil
}

// parseComparator is node-semver's parseComparator: carets, tildes,
// x-ranges and stars desugared.
func (p *rangeParser) parseComparator(comp string) (string, error) {
	comp, err := p.eachToken(strings.TrimSpace(comp), p.replaceCaret)
	if err != nil {
		return "", err
	}
	comp, err = p.eachToken(strings.TrimSpace(comp), p.replaceTilde)
	if err != nil {
		return "", err
	}
	comp, err = p.eachToken(comp, p.replaceXRange)
	if err != nil {
		return "", err
	}
	comp = strings.TrimSpace(comp)
	if loc := reStar.FindStringIndex(comp); loc != nil {
		comp = comp[:loc[0]] + comp[loc[1]:]
	}
	return comp, nil
}

// eachToken is comp.split(/\s+/).map(f).join(' ').
func (p *rangeParser) eachToken(comp string, f func(string) (string, error)) (string, error) {
	toks := reBlanks.Split(comp, -1)
	for i, t := range toks {
		var err error
		if toks[i], err = f(t); err != nil {
			return "", err
		}
	}
	return strings.Join(toks, " "), nil
}

func (p *rangeParser) replaceTilde(comp string) (string, error) {
	m := p.re.tilde.FindStringSubmatchIndex(comp)
	if m == nil {
		return comp, nil
	}
	M, mi, pa, pr := group(comp, m, 1), group(comp, m, 2), group(comp, m, 3), group(comp, m, 4)
	switch {
	case isX(M):
		return "", nil
	case isX(mi):
		n, err := p.plus1(M)
		if err != nil {
			return "", err
		}
		return ">=" + M + ".0.0 <" + n + ".0.0-0", nil
	}
	n, err := p.plus1(mi)
	if err != nil {
		return "", err
	}
	switch {
	case isX(pa):
		return ">=" + M + "." + mi + ".0 <" + M + "." + n + ".0-0", nil
	case pr != "":
		return ">=" + M + "." + mi + "." + pa + "-" + pr + " <" + M + "." + n + ".0-0", nil
	}
	return ">=" + M + "." + mi + "." + pa + " <" + M + "." + n + ".0-0", nil
}

func (p *rangeParser) replaceCaret(comp string) (string, error) {
	m := p.re.caret.FindStringSubmatchIndex(comp)
	if m == nil {
		return comp, nil
	}
	M, mi, pa, pr := group(comp, m, 1), group(comp, m, 2), group(comp, m, 3), group(comp, m, 4)
	z := ""
	if p.opt.IncludePrerelease {
		z = "-0"
	}
	next := func(d string) (string, error) { return p.plus1(d) }
	switch {
	case isX(M):
		return "", nil
	case isX(mi):
		n, err := next(M)
		if err != nil {
			return "", err
		}
		return ">=" + M + ".0.0" + z + " <" + n + ".0.0-0", nil
	case isX(pa):
		if M == "0" {
			n, err := next(mi)
			if err != nil {
				return "", err
			}
			return ">=" + M + "." + mi + ".0" + z + " <" + M + "." + n + ".0-0", nil
		}
		n, err := next(M)
		if err != nil {
			return "", err
		}
		return ">=" + M + "." + mi + ".0" + z + " <" + n + ".0.0-0", nil
	}
	low := ">=" + M + "." + mi + "." + pa
	if pr != "" {
		low += "-" + pr
	} else if M == "0" {
		low += z
	}
	switch {
	case M == "0" && mi == "0":
		n, err := next(pa)
		if err != nil {
			return "", err
		}
		return low + " <" + M + "." + mi + "." + n + "-0", nil
	case M == "0":
		n, err := next(mi)
		if err != nil {
			return "", err
		}
		return low + " <" + M + "." + n + ".0-0", nil
	}
	n, err := next(M)
	if err != nil {
		return "", err
	}
	return low + " <" + n + ".0.0-0", nil
}

func (p *rangeParser) replaceXRange(comp string) (string, error) {
	comp = strings.TrimSpace(comp)
	m := p.re.xrange.FindStringSubmatchIndex(comp)
	if m == nil {
		return comp, nil
	}
	gtlt, M, mi, pa := group(comp, m, 1), group(comp, m, 2), group(comp, m, 3), group(comp, m, 4)
	xM := isX(M)
	xm := xM || isX(mi)
	xp := xm || isX(pa)
	if gtlt == "=" && xp {
		gtlt = ""
	}
	pr := ""
	if p.opt.IncludePrerelease {
		pr = "-0"
	}
	var err error
	switch {
	case xM:
		if gtlt == ">" || gtlt == "<" {
			return nullSet, nil
		}
		return "*", nil
	case gtlt != "" && xp:
		if xm {
			mi = "0"
		}
		pa = "0"
		switch gtlt {
		case ">":
			gtlt = ">="
			if xm {
				if M, err = p.plus1(M); err != nil {
					return "", err
				}
				mi = "0"
			} else {
				if mi, err = p.plus1(mi); err != nil {
					return "", err
				}
			}
		case "<=":
			gtlt = "<"
			if xm {
				if M, err = p.plus1(M); err != nil {
					return "", err
				}
			} else {
				if mi, err = p.plus1(mi); err != nil {
					return "", err
				}
			}
		}
		if gtlt == "<" {
			pr = "-0"
		}
		return gtlt + M + "." + mi + "." + pa + pr, nil
	case xm:
		n, err := p.plus1(M)
		if err != nil {
			return "", err
		}
		return ">=" + M + ".0.0" + pr + " <" + n + ".0.0-0", nil
	case xp:
		n, err := p.plus1(mi)
		if err != nil {
			return "", err
		}
		return ">=" + M + "." + mi + ".0" + pr + " <" + M + "." + n + ".0-0", nil
	}
	return comp, nil
}
