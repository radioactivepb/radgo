package regex

import (
	"fmt"
	"strings"
	"sync"
	"unicode/utf16"
)

// Flags are the RegExp flags.
type Flags struct {
	HasIndices  bool // d
	Global      bool // g
	IgnoreCase  bool // i
	Multiline   bool // m
	DotAll      bool // s
	Unicode     bool // u
	UnicodeSets bool // v
	Sticky      bool // y
}

// ParseFlags parses a flags string such as "gimsuy".
func ParseFlags(s string) (Flags, error) {
	var f Flags
	seen := map[rune]bool{}
	for _, c := range s {
		if seen[c] {
			return f, &SyntaxError{Msg: fmt.Sprintf("duplicate flag %q", c)}
		}
		seen[c] = true
		switch c {
		case 'd':
			f.HasIndices = true
		case 'g':
			f.Global = true
		case 'i':
			f.IgnoreCase = true
		case 'm':
			f.Multiline = true
		case 's':
			f.DotAll = true
		case 'u':
			f.Unicode = true
		case 'v':
			f.UnicodeSets = true
		case 'y':
			f.Sticky = true
		default:
			return f, &SyntaxError{Msg: fmt.Sprintf("invalid flag %q", c)}
		}
	}
	if f.Unicode && f.UnicodeSets {
		return f, &SyntaxError{Msg: "flags u and v together"}
	}
	return f, nil
}

// String returns the flags in canonical order ("dgimsuvy").
func (f Flags) String() string {
	var b strings.Builder
	for _, x := range []struct {
		on bool
		c  byte
	}{{f.HasIndices, 'd'}, {f.Global, 'g'}, {f.IgnoreCase, 'i'}, {f.Multiline, 'm'}, {f.DotAll, 's'},
		{f.Unicode, 'u'}, {f.UnicodeSets, 'v'}, {f.Sticky, 'y'}} {
		if x.on {
			b.WriteByte(x.c)
		}
	}
	return b.String()
}

// SyntaxError reports an invalid pattern.
type SyntaxError struct {
	Msg string
	Pos int // index into the pattern, in pattern characters

	err error // what Unwrap returns: ErrTooLarge for a pattern over a limit
}

// Error returns the error message.
func (e *SyntaxError) Error() string { return "regex: " + e.Msg }

// Unwrap returns ErrTooLarge when the pattern has more capture groups or
// backreferences than the package allows, and nil otherwise.
func (e *SyntaxError) Unwrap() error { return e.err }

// tooLarge returns a SyntaxError at pos that wraps ErrTooLarge.
func tooLarge(msg string, pos int) error {
	return &SyntaxError{Msg: msg, Pos: pos, err: ErrTooLarge}
}

type nodeKind int

const (
	nChar nodeKind = iota
	nAny
	nClass
	nSeq
	nAlt
	nGroup
	nRepeat
	nStart
	nEnd
	nWordB
	nNotWordB
	nLook
	nBackref
	nModifiers
	nEmpty
	// Oniguruma only (see onig.go).
	nAtomic      // (?>...): matches like a group, then never backtracks into it
	nSearchStart // \G: the position the search started at
	nBOS         // \A: start of input
	nEOS         // \z: end of input
	nCall        // \g<name>: replaced by the group's pattern before compiling
)

type node struct {
	kind     nodeKind
	c        rune
	set      *charSet
	invert   bool
	subs     []*node
	group    int // nGroup: capture index (1-based), or 0 for non-capturing
	min, max int // nRepeat; max -1 = unbounded
	greedy   bool
	// possessive: a greedy single-character loop that never gives
	// characters back (see possessify)
	possessive bool
	lead       bool // the loop leadLoop found
	ahead      bool // nLook
	negate     bool // nLook
	refs       []int
	refName    string
	// nRepeat: captures inside the atom, cleared on each iteration
	parenIndex, parenCount int
	// nModifiers
	addFlags, removeFlags Flags
}

type parser struct {
	p        []rune // pattern characters (code units, or code points in u/v mode)
	i        int
	memo     *setMemo // interns case-fold closures (foldV) within this parse
	u        bool     // u or v: Unicode mode
	v        bool
	wasRange bool // the last class set operand was a range
	icase    bool // i in effect at this point (v-mode sets are folded at parse time)
	ncap     int
	names    []string // names[k] is the name of group k+1, or ""
	hasNamed bool
	backrefs []*node
	stack    []*altFrame // the open alternatives, outermost first
	ndisj    int
	named    map[string]*namedGroups
	setDepth int // nesting of v-mode class set expressions
}

// maxNesting bounds how deeply groups, lookarounds and nested classes
// may nest. Parsing, compiling and matching all recurse on the nesting,
// and Go cannot recover from running out of stack.
const maxNesting = 2000

// altFrame is one alternative of a disjunction. The frames form a tree
// (parent is the enclosing alternative, nil at the top), so a group
// records where it lies with one pointer instead of a copy of its path.
type altFrame struct {
	parent *altFrame
	disj   int  // the disjunction's id, unique within the pattern
	depth  int  // index in parser.stack while open
	open   bool // still being parsed: on parser.stack
}

// namedGroups are the capture groups that share a name, in pattern order.
// Every named backreference to the name shares idx.
type namedGroups struct {
	idx  []int     // group numbers
	last *altFrame // the alternative the last of them is in
}

// exclusive reports whether a group in alternative f, which lies before
// the current point of the parse, and a group at the current point lie
// in different alternatives of some disjunction, so that at most one of
// them can take part in a match.
//
// The closest common ancestor of the two is the nearest open frame above
// f. If f itself is open, the current point lies inside it. Otherwise the
// two diverge just below that frame, and they are exclusive exactly when
// the closed frame on f's side and the open frame on the current side
// are alternatives of the same disjunction.
func (ps *parser) exclusive(f *altFrame) bool {
	var child *altFrame
	for f != nil && !f.open {
		child, f = f, f.parent
	}
	if child == nil {
		return false
	}
	d := child.depth
	return d < len(ps.stack) && ps.stack[d].disj == child.disj
}

// countBackref fails once the pattern has DefaultMaxBackreferences.
func (ps *parser) countBackref() error {
	if len(ps.backrefs) >= DefaultMaxBackreferences {
		return tooLarge(sprintf("more than %d backreferences", DefaultMaxBackreferences), ps.i)
	}
	return nil
}

func (ps *parser) errorf(format string, args ...any) error {
	return &SyntaxError{Msg: fmt.Sprintf(format, args...), Pos: ps.i}
}

func (ps *parser) eof() bool { return ps.i >= len(ps.p) }

func (ps *parser) peek() rune {
	if ps.i < len(ps.p) {
		return ps.p[ps.i]
	}
	return -1
}

func (ps *parser) peekAt(k int) rune {
	if ps.i+k < len(ps.p) {
		return ps.p[ps.i+k]
	}
	return -1
}

func (ps *parser) eat(c rune) bool {
	if ps.peek() == c {
		ps.i++
		return true
	}
	return false
}

func (ps *parser) lookingAt(s string) bool {
	for k, c := range []rune(s) {
		if ps.peekAt(k) != c {
			return false
		}
	}
	return true
}

// patternChars converts a pattern to the units the grammar works on.
func patternChars(src []uint16, unicode bool) []rune {
	out := make([]rune, 0, len(src))
	for i := 0; i < len(src); i++ {
		c := rune(src[i])
		if unicode && utf16.IsSurrogate(c) && c < 0xDC00 && i+1 < len(src) && src[i+1] >= 0xDC00 && src[i+1] <= 0xDFFF {
			c = utf16.DecodeRune(c, rune(src[i+1]))
			i++
		}
		out = append(out, c)
	}
	return out
}

// prescan counts capturing groups and notes whether named groups exist,
// as backreferences may refer forward.
func (ps *parser) prescan() {
	inClass := false
	for i := 0; i < len(ps.p); i++ {
		switch c := ps.p[i]; {
		case c == '\\':
			i++
		case c == '[' && !ps.v:
			inClass = true
		case c == ']' && !ps.v:
			inClass = false
		case c == '(' && !inClass:
			if i+1 < len(ps.p) && ps.p[i+1] == '?' {
				if i+2 < len(ps.p) && ps.p[i+2] == '<' && i+3 < len(ps.p) && ps.p[i+3] != '=' && ps.p[i+3] != '!' {
					ps.hasNamed = true
					ps.ncap++
				}
				continue
			}
			ps.ncap++
		}
	}
}

func parse(src []uint16, f Flags) (*node, *parser, error) {
	ps := &parser{u: f.Unicode || f.UnicodeSets, v: f.UnicodeSets, icase: f.IgnoreCase, memo: &setMemo{}}
	defer ps.memo.release()
	ps.p = patternChars(src, ps.u)
	ps.prescan()
	total := ps.ncap
	ps.ncap = 0
	ps.names = make([]string, total)
	n, err := ps.disjunction()
	if err != nil {
		return nil, nil, err
	}
	if !ps.eof() {
		if ps.peek() == ')' {
			return nil, nil, ps.errorf("unmatched ')'")
		}
		return nil, nil, ps.errorf("unexpected character")
	}
	// Resolve named backreferences.
	for _, b := range ps.backrefs {
		if b.refName == "" {
			if b.refs[0] > ps.ncap {
				return nil, nil, ps.errorf("backreference to nonexistent group")
			}
			continue
		}
		if g := ps.named[b.refName]; g != nil {
			b.refs = g.idx // shared by every reference to the name; read only
		}
		if len(b.refs) == 0 {
			return nil, nil, ps.errorf("reference to undefined group name %q", b.refName)
		}
	}
	return n, ps, nil
}

func (ps *parser) disjunction() (*node, error) {
	var alts []*node
	ps.ndisj++
	if len(ps.stack) >= maxNesting {
		return nil, ps.errorf("regular expression too deeply nested")
	}
	var parent *altFrame
	if len(ps.stack) > 0 {
		parent = ps.stack[len(ps.stack)-1]
	}
	depth, id := len(ps.stack), ps.ndisj
	ps.stack = append(ps.stack, nil)
	defer func() { ps.stack = ps.stack[:depth] }()
	for {
		f := &altFrame{parent: parent, disj: id, depth: depth, open: true}
		ps.stack[depth] = f
		a, err := ps.alternative()
		f.open = false
		if err != nil {
			return nil, err
		}
		alts = append(alts, a)
		if !ps.eat('|') {
			break
		}
	}
	if len(alts) == 1 {
		return alts[0], nil
	}
	return &node{kind: nAlt, subs: alts}, nil
}

func (ps *parser) alternative() (*node, error) {
	seq := &node{kind: nSeq}
	for !ps.eof() && ps.peek() != '|' && ps.peek() != ')' {
		t, err := ps.term()
		if err != nil {
			return nil, err
		}
		if t != nil {
			seq.subs = append(seq.subs, t)
		}
	}
	if len(seq.subs) == 1 {
		return seq.subs[0], nil
	}
	if len(seq.subs) == 0 {
		return &node{kind: nEmpty}, nil
	}
	return seq, nil
}

func isSyntaxChar(c rune) bool { return c >= 0 && strings.ContainsRune("^$\\.*+?()[]{}|", c) }

func (ps *parser) term() (*node, error) {
	start := ps.i
	capBefore := ps.ncap
	var atom *node
	quantifiable := true
	c := ps.peek()
	switch {
	case c == '^':
		ps.i++
		return &node{kind: nStart}, nil
	case c == '$':
		ps.i++
		return &node{kind: nEnd}, nil
	case c == '\\' && ps.peekAt(1) == 'b':
		ps.i += 2
		return &node{kind: nWordB}, nil
	case c == '\\' && ps.peekAt(1) == 'B':
		ps.i += 2
		return &node{kind: nNotWordB}, nil
	case ps.lookingAt("(?=") || ps.lookingAt("(?!") || ps.lookingAt("(?<=") || ps.lookingAt("(?<!"):
		behind := ps.peekAt(2) == '<'
		neg := ps.peekAt(2) == '!' || behind && ps.peekAt(3) == '!'
		if behind {
			ps.i += 4
		} else {
			ps.i += 3
		}
		d, err := ps.disjunction()
		if err != nil {
			return nil, err
		}
		if !ps.eat(')') {
			return nil, ps.errorf("missing ')'")
		}
		atom = &node{kind: nLook, ahead: !behind, negate: neg, subs: []*node{d}}
		// Annex B: lookaheads are quantifiable outside Unicode mode.
		quantifiable = !ps.u && !behind
		if !quantifiable {
			if q := ps.peek(); q == '*' || q == '+' || q == '?' || q == '{' && ps.isBracedQuantifier() {
				return nil, ps.errorf("nothing to repeat")
			}
			return atom, nil
		}
	default:
		var err error
		atom, err = ps.atom()
		if err != nil {
			return nil, err
		}
	}
	_ = start
	// Quantifier.
	min, max := -1, -1
	switch ps.peek() {
	case '*':
		min, max = 0, -1
		ps.i++
	case '+':
		min, max = 1, -1
		ps.i++
	case '?':
		min, max = 0, 1
		ps.i++
	case '{':
		save := ps.i
		if lo, hi, ok := ps.bracedQuantifier(); ok {
			min, max = lo, hi
			if max != -1 && max < min {
				return nil, ps.errorf("numbers out of order in {} quantifier")
			}
		} else {
			ps.i = save
		}
	}
	if min < 0 {
		return atom, nil
	}
	greedy := !ps.eat('?')
	return &node{kind: nRepeat, min: min, max: max, greedy: greedy, subs: []*node{atom},
		parenIndex: capBefore, parenCount: ps.ncap - capBefore}, nil
}

func (ps *parser) isBracedQuantifier() bool {
	save := ps.i
	_, _, ok := ps.bracedQuantifier()
	ps.i = save
	return ok
}

// bracedQuantifier parses {n}, {n,} or {n,m}. Values beyond int range
// saturate.
func (ps *parser) bracedQuantifier() (int, int, bool) {
	if !ps.eat('{') {
		return 0, 0, false
	}
	num := func() (int, bool) {
		if ps.peek() < '0' || ps.peek() > '9' {
			return 0, false
		}
		v := 0
		for ps.peek() >= '0' && ps.peek() <= '9' {
			// Saturate at 1<<30 (more than any input can match) without
			// overflowing a 32-bit int (below 1<<27, v*10+9 fits).
			if v >= 1<<27 {
				v = 1 << 30
			} else {
				v = v*10 + int(ps.peek()-'0')
			}
			ps.i++
		}
		return v, true
	}
	lo, ok := num()
	if !ok {
		return 0, 0, false
	}
	hi := lo
	if ps.eat(',') {
		if ps.peek() == '}' {
			hi = -1
		} else if hi, ok = num(); !ok {
			return 0, 0, false
		}
	}
	if !ps.eat('}') {
		return 0, 0, false
	}
	return lo, hi, true
}

func (ps *parser) atom() (*node, error) {
	c := ps.peek()
	switch c {
	case '.':
		ps.i++
		return &node{kind: nAny}, nil
	case '(':
		return ps.group()
	case '[':
		ps.i++
		set, invert, err := ps.class()
		if err != nil {
			return nil, err
		}
		return &node{kind: nClass, set: set, invert: invert}, nil
	case '\\':
		ps.i++
		return ps.atomEscape()
	case '*', '+', '?':
		return nil, ps.errorf("nothing to repeat")
	case ')', '|':
		return nil, ps.errorf("unexpected %q", c)
	case '{':
		if ps.u || ps.isBracedQuantifier() {
			return nil, ps.errorf("nothing to repeat")
		}
	case '}', ']':
		if ps.u {
			return nil, ps.errorf("lone %q", c)
		}
	}
	ps.i++
	return &node{kind: nChar, c: c}, nil
}

func (ps *parser) group() (*node, error) {
	ps.i++ // (
	if ps.eat('?') {
		switch {
		case ps.eat(':'):
			d, err := ps.disjunction()
			if err != nil {
				return nil, err
			}
			if !ps.eat(')') {
				return nil, ps.errorf("missing ')'")
			}
			return &node{kind: nGroup, subs: []*node{d}}, nil
		case ps.peek() == '<':
			ps.i++
			name, err := ps.groupName()
			if err != nil {
				return nil, err
			}
			if ps.ncap >= DefaultMaxCaptureGroups {
				return nil, tooLarge(sprintf("more than %d capture groups", DefaultMaxCaptureGroups), ps.i)
			}
			// Groups that share a name must lie in different alternatives.
			// Checking against the last of them is enough: they are
			// pairwise exclusive already, and a group the current point can
			// take part with alongside an earlier one would also be able to
			// alongside every later one.
			here := ps.stack[len(ps.stack)-1]
			g := ps.named[name]
			if g == nil {
				if ps.named == nil {
					ps.named = map[string]*namedGroups{}
				}
				g = &namedGroups{}
				ps.named[name] = g
			} else if !ps.exclusive(g.last) {
				return nil, ps.errorf("duplicate group name %q", name)
			}
			g.last = here
			ps.ncap++
			g.idx = append(g.idx, ps.ncap)
			idx := ps.ncap
			ps.names[idx-1] = name
			d, err := ps.disjunction()
			if err != nil {
				return nil, err
			}
			if !ps.eat(')') {
				return nil, ps.errorf("missing ')'")
			}
			return &node{kind: nGroup, group: idx, subs: []*node{d}}, nil
		default:
			return ps.modifiers()
		}
	}
	if ps.ncap >= DefaultMaxCaptureGroups {
		return nil, tooLarge(sprintf("more than %d capture groups", DefaultMaxCaptureGroups), ps.i)
	}
	ps.ncap++
	idx := ps.ncap
	d, err := ps.disjunction()
	if err != nil {
		return nil, err
	}
	if !ps.eat(')') {
		return nil, ps.errorf("missing ')'")
	}
	return &node{kind: nGroup, group: idx, subs: []*node{d}}, nil
}

// modifiers parses (?ims-ims:...).
func (ps *parser) modifiers() (*node, error) {
	var add, rem Flags
	seen := map[rune]bool{}
	set := func(f *Flags, c rune) bool {
		if seen[c] {
			return false
		}
		seen[c] = true
		switch c {
		case 'i':
			f.IgnoreCase = true
		case 'm':
			f.Multiline = true
		case 's':
			f.DotAll = true
		default:
			return false
		}
		return true
	}
	nadd, nrem := 0, 0
	for c := ps.peek(); c == 'i' || c == 'm' || c == 's'; c = ps.peek() {
		if !set(&add, c) {
			return nil, ps.errorf("invalid modifiers")
		}
		nadd++
		ps.i++
	}
	if ps.eat('-') {
		for c := ps.peek(); c == 'i' || c == 'm' || c == 's'; c = ps.peek() {
			if !set(&rem, c) {
				return nil, ps.errorf("invalid modifiers")
			}
			nrem++
			ps.i++
		}
		if nadd == 0 && nrem == 0 {
			return nil, ps.errorf("invalid modifiers")
		}
	}
	if !ps.eat(':') {
		return nil, ps.errorf("invalid group")
	}
	saved := ps.icase
	if add.IgnoreCase {
		ps.icase = true
	}
	if rem.IgnoreCase {
		ps.icase = false
	}
	d, err := ps.disjunction()
	ps.icase = saved
	if err != nil {
		return nil, err
	}
	if !ps.eat(')') {
		return nil, ps.errorf("missing ')'")
	}
	return &node{kind: nModifiers, addFlags: add, removeFlags: rem, subs: []*node{d}}, nil
}

func isIDStart(c rune) bool {
	return c == '$' || c == '_' || propSet("bin=ID_Start").contains(c)
}

func isIDContinue(c rune) bool {
	return c == '$' || c == 0x200C || c == 0x200D || propSet("bin=ID_Continue").contains(c)
}

// groupName parses RegExpIdentifierName followed by '>'.
func (ps *parser) groupName() (string, error) {
	var name []rune
	for {
		c := ps.peek()
		if c == '>' {
			ps.i++
			break
		}
		if c < 0 {
			return "", ps.errorf("invalid group name")
		}
		ps.i++
		if c == '\\' {
			if !ps.eat('u') {
				return "", ps.errorf("invalid group name")
			}
			r, ok := ps.unicodeEscapeInName()
			if !ok {
				return "", ps.errorf("invalid group name")
			}
			c = r
		} else if !ps.u && c >= 0xD800 && c <= 0xDBFF && ps.peek() >= 0xDC00 && ps.peek() <= 0xDFFF {
			c = utf16.DecodeRune(c, ps.peek())
			ps.i++
		}
		if len(name) == 0 && !isIDStart(c) || len(name) > 0 && !isIDContinue(c) {
			return "", ps.errorf("invalid group name")
		}
		name = append(name, c)
	}
	if len(name) == 0 {
		return "", ps.errorf("empty group name")
	}
	return string(name), nil
}

// unicodeEscapeInName parses the part after \u in a group name, where
// \u{...} and surrogate pairs are always allowed.
func (ps *parser) unicodeEscapeInName() (rune, bool) {
	if ps.eat('{') {
		v, ok := ps.hexUntilBrace()
		return v, ok
	}
	v, ok := ps.hex(4)
	if !ok {
		return 0, false
	}
	if v >= 0xD800 && v <= 0xDBFF && ps.lookingAt("\\u") {
		save := ps.i
		ps.i += 2
		if lo, ok := ps.hex(4); ok && lo >= 0xDC00 && lo <= 0xDFFF {
			return utf16.DecodeRune(v, lo), true
		}
		ps.i = save
	}
	return v, true
}

func hexVal(c rune) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	}
	return -1
}

func (ps *parser) hex(n int) (rune, bool) {
	v := rune(0)
	for k := 0; k < n; k++ {
		h := hexVal(ps.peekAt(k))
		if h < 0 {
			return 0, false
		}
		v = v<<4 | rune(h)
	}
	ps.i += n
	return v, true
}

func (ps *parser) hexUntilBrace() (rune, bool) {
	v, n := rune(0), 0
	for hexVal(ps.peek()) >= 0 {
		v = v<<4 | rune(hexVal(ps.peek()))
		if v > maxRune {
			return 0, false
		}
		ps.i++
		n++
	}
	if n == 0 || !ps.eat('}') {
		return 0, false
	}
	return v, true
}

func (ps *parser) atomEscape() (*node, error) {
	c := ps.peek()
	if c < 0 {
		return nil, ps.errorf("\\ at end of pattern")
	}
	// Backreferences.
	if c >= '1' && c <= '9' {
		save := ps.i
		n := 0
		for ps.peek() >= '0' && ps.peek() <= '9' {
			if n < 1<<20 {
				n = n*10 + int(ps.peek()-'0')
			}
			ps.i++
		}
		total := len(ps.names)
		if ps.u || n <= total {
			if n > total {
				return nil, ps.errorf("backreference to nonexistent group")
			}
			if err := ps.countBackref(); err != nil {
				return nil, err
			}
			b := &node{kind: nBackref, refs: []int{n}}
			ps.backrefs = append(ps.backrefs, b)
			return b, nil
		}
		ps.i = save // Annex B: legacy octal or identity escape
	}
	if c == 'k' {
		if ps.u || ps.hasNamed {
			ps.i++
			if !ps.eat('<') {
				return nil, ps.errorf("invalid named reference")
			}
			name, err := ps.groupName()
			if err != nil {
				return nil, err
			}
			if err := ps.countBackref(); err != nil {
				return nil, err
			}
			b := &node{kind: nBackref, refName: name}
			ps.backrefs = append(ps.backrefs, b)
			return b, nil
		}
		ps.i++
		return &node{kind: nChar, c: 'k'}, nil
	}
	if set, ok, err := ps.classEscape(); err != nil {
		return nil, err
	} else if ok {
		return &node{kind: nClass, set: set}, nil
	}
	r, err := ps.characterEscape(false)
	if err != nil {
		return nil, err
	}
	return &node{kind: nChar, c: r}, nil
}

// classEscape parses \d \D \s \S \w \W \p{..} \P{..} after the backslash.
func (ps *parser) classEscape() (*charSet, bool, error) {
	c := ps.peek()
	switch c {
	case 'd', 'D', 's', 'S', 'w', 'W':
		ps.i++
		var s *charSet
		switch c {
		case 'd', 'D':
			s = &charSet{r: [][2]rune{{'0', '9'}}}
		case 's', 'S':
			s = whiteSpaceSet()
		case 'w', 'W':
			s = &charSet{r: [][2]rune{{'0', '9'}, {'A', 'Z'}, {'_', '_'}, {'a', 'z'}}}
			if ps.u && ps.icase {
				// WordCharacters: characters that canonicalize into the basic set.
				s.add(0x017F)
				s.add(0x212A)
			}
		}
		if ps.v && ps.icase {
			s = s.foldV(ps.memo)
		}
		if c == 'D' || c == 'S' || c == 'W' {
			return s.complement(), true, nil
		}
		return s, true, nil
	case 'p', 'P':
		if !ps.u {
			return nil, false, nil
		}
		ps.i++
		if !ps.eat('{') {
			return nil, false, ps.errorf("invalid property name")
		}
		start := ps.i
		for ps.peek() >= 0 && ps.peek() != '}' {
			ps.i++
		}
		if ps.eof() {
			return nil, false, ps.errorf("invalid property name")
		}
		body := string(ps.p[start:ps.i])
		ps.i++
		s, err := propertySet(body, ps.v)
		if err != nil {
			return nil, false, ps.errorf("%v", err)
		}
		if ps.v && ps.icase {
			s = s.foldV(ps.memo)
		}
		if c == 'P' {
			if s.mayStr {
				return nil, false, ps.errorf("negated property of strings")
			}
			s = s.complement()
		}
		return s, true, nil
	}
	return nil, false, nil
}

var (
	wsOnce sync.Once
	wsSet  *charSet
)

func whiteSpaceSet() *charSet {
	wsOnce.Do(func() {
		s := &charSet{}
		for _, r := range []rune{0x09, 0x0A, 0x0B, 0x0C, 0x0D, 0x20, 0xA0, 0x1680, 0x2028, 0x2029, 0x202F, 0x205F, 0x3000, 0xFEFF} {
			s.r = append(s.r, [2]rune{r, r})
		}
		s.r = append(s.r, [2]rune{0x2000, 0x200A})
		s.normalize()
		wsSet = s
	})
	return wsSet.clone()
}

func propertySet(body string, v bool) (*charSet, error) {
	name, value, hasValue := strings.Cut(body, "=")
	if hasValue {
		var key string
		switch name {
		case "General_Category", "gc":
			v, ok := gcAlias[value]
			if !ok {
				return nil, fmt.Errorf("invalid property value %q", value)
			}
			key = "gc=" + v
		case "Script", "sc", "Script_Extensions", "scx":
			v, ok := scAlias[value]
			if !ok {
				return nil, fmt.Errorf("invalid property value %q", value)
			}
			p := "sc="
			if name == "Script_Extensions" || name == "scx" {
				p = "scx="
			}
			key = p + v
		default:
			return nil, fmt.Errorf("invalid property name %q", name)
		}
		if s := propSet(key); s != nil {
			return s, nil
		}
		return nil, fmt.Errorf("invalid property %q", body)
	}
	if v, ok := gcAlias[name]; ok {
		return propSet("gc=" + v), nil
	}
	if v, ok := binAlias[name]; ok {
		return propSet("bin=" + v), nil
	}
	if v {
		if s := stringPropSet(name); s != nil {
			return s, nil
		}
	}
	return nil, fmt.Errorf("invalid property name %q", name)
}

// characterEscape parses CharacterEscape after the backslash. inClass
// enables the class-only forms (\b, \- and Annex B \c in classes).
func (ps *parser) characterEscape(inClass bool) (rune, error) {
	c := ps.peek()
	ps.i++
	switch c {
	case 'f':
		return '\f', nil
	case 'n':
		return '\n', nil
	case 'r':
		return '\r', nil
	case 't':
		return '\t', nil
	case 'v':
		return '\v', nil
	case 'c':
		l := ps.peek()
		if l >= 'a' && l <= 'z' || l >= 'A' && l <= 'Z' {
			ps.i++
			return l % 32, nil
		}
		if !ps.u && inClass && (l >= '0' && l <= '9' || l == '_') {
			ps.i++
			return l % 32, nil
		}
		if ps.u {
			return 0, ps.errorf("invalid unicode escape")
		}
		ps.i-- // Annex B: "\c" is a backslash followed by 'c'
		return '\\', nil
	case '0':
		if ps.peek() < '0' || ps.peek() > '9' {
			return 0, nil
		}
		if ps.u {
			return 0, ps.errorf("invalid decimal escape")
		}
		ps.i--
		return ps.legacyOctal(), nil
	case 'x':
		if v, ok := ps.hex(2); ok {
			return v, nil
		}
		if ps.u {
			return 0, ps.errorf("invalid escape")
		}
		return 'x', nil
	case 'u':
		if ps.u && ps.eat('{') {
			if v, ok := ps.hexUntilBrace(); ok {
				return v, nil
			}
			return 0, ps.errorf("invalid unicode escape")
		}
		if v, ok := ps.hex(4); ok {
			if ps.u && v >= 0xD800 && v <= 0xDBFF && ps.lookingAt("\\u") {
				save := ps.i
				ps.i += 2
				if lo, ok := ps.hex(4); ok && lo >= 0xDC00 && lo <= 0xDFFF {
					return utf16.DecodeRune(v, lo), nil
				}
				ps.i = save
			}
			return v, nil
		}
		if ps.u {
			return 0, ps.errorf("invalid unicode escape")
		}
		return 'u', nil
	}
	if inClass && c == 'b' {
		return '\b', nil
	}
	if inClass && c == '-' && ps.u {
		return '-', nil
	}
	if !ps.u && c >= '1' && c <= '7' {
		ps.i--
		return ps.legacyOctal(), nil
	}
	if ps.u {
		if isSyntaxChar(c) || c == '/' {
			return c, nil
		}
		return 0, ps.errorf("invalid escape")
	}
	if c < 0 {
		return 0, ps.errorf("\\ at end of pattern")
	}
	return c, nil // Annex B identity escape
}

// legacyOctal parses up to three octal digits with value at most 0377.
func (ps *parser) legacyOctal() rune {
	v := rune(0)
	for k := 0; k < 3; k++ {
		c := ps.peek()
		if c < '0' || c > '7' {
			break
		}
		if nv := v*8 + (c - '0'); nv <= 0377 {
			v = nv
			ps.i++
		} else {
			break
		}
	}
	return v
}

// class parses a character class after '['.
func (ps *parser) class() (*charSet, bool, error) {
	invert := ps.eat('^')
	if ps.v {
		s, err := ps.classSetExpression()
		if err != nil {
			return nil, false, err
		}
		if !ps.eat(']') {
			return nil, false, ps.errorf("unterminated character class")
		}
		if invert && s.mayStr {
			return nil, false, ps.errorf("negated character class may contain strings")
		}
		return s, invert, nil
	}
	s := &charSet{}
	for {
		if ps.eof() {
			return nil, false, ps.errorf("unterminated character class")
		}
		if ps.eat(']') {
			return s, invert, nil
		}
		a, aSet, err := ps.classAtom()
		if err != nil {
			return nil, false, err
		}
		if ps.peek() == '-' && ps.peekAt(1) != ']' && ps.peekAt(1) >= 0 {
			ps.i++
			b, bSet, err := ps.classAtom()
			if err != nil {
				return nil, false, err
			}
			if aSet != nil || bSet != nil {
				if ps.u {
					return nil, false, ps.errorf("invalid character class range")
				}
				// Annex B: the '-' is literal.
				addAtom(s, a, aSet)
				s.add('-')
				addAtom(s, b, bSet)
				continue
			}
			if a > b {
				return nil, false, ps.errorf("range out of order in character class")
			}
			s.addRange(a, b)
			continue
		}
		addAtom(s, a, aSet)
	}
}

func addAtom(s *charSet, c rune, set *charSet) {
	if set != nil {
		s.addSet(set)
	} else {
		s.add(c)
	}
}

// classAtom parses one ClassAtom: a single character, or a class escape.
func (ps *parser) classAtom() (rune, *charSet, error) {
	c := ps.peek()
	ps.i++
	if c != '\\' {
		return c, nil, nil
	}
	if ps.eof() {
		return 0, nil, ps.errorf("\\ at end of pattern")
	}
	if set, ok, err := ps.classEscape(); err != nil {
		return 0, nil, err
	} else if ok {
		return 0, set, nil
	}
	if !ps.u && ps.peek() == 'k' {
		// \k is an identity escape only in a pattern without named
		// groups (IdentityEscape[+NamedCaptureGroups] excludes k).
		if ps.hasNamed {
			return 0, nil, ps.errorf("invalid escape")
		}
		ps.i++
		return 'k', nil, nil
	}
	if !ps.u && (ps.peek() == '8' || ps.peek() == '9') {
		c := ps.peek()
		ps.i++
		return c, nil, nil
	}
	r, err := ps.characterEscape(true)
	return r, nil, err
}

// ---- v-mode class set expressions ----

func isClassSetSyntax(c rune) bool { return c >= 0 && strings.ContainsRune("()[]{}/-\\|", c) }

func isClassSetReservedDouble(c rune) bool {
	return c >= 0 && strings.ContainsRune("&!#$%*+,.:;<=>?@^`~", c)
}

func (ps *parser) classSetExpression() (*charSet, error) {
	if ps.setDepth >= maxNesting {
		return nil, ps.errorf("regular expression too deeply nested")
	}
	ps.setDepth++
	defer func() { ps.setDepth-- }()
	first, err := ps.classSetOperand(true)
	if err != nil {
		return nil, err
	}
	if ps.peek() == ']' {
		if first == nil {
			return &charSet{}, nil
		}
		return first, nil
	}
	if first == nil || ps.wasRange && (ps.lookingAt("&&") || ps.lookingAt("--")) {
		return nil, ps.errorf("invalid set operation")
	}
	switch {
	case ps.lookingAt("&&"):
		acc := first
		for ps.lookingAt("&&") {
			ps.i += 2
			if ps.peek() == '&' {
				return nil, ps.errorf("invalid set operation")
			}
			o, err := ps.classSetOperand(false)
			if err != nil {
				return nil, err
			}
			if o == nil {
				return nil, ps.errorf("invalid set operation")
			}
			acc = acc.intersect(o)
		}
		if ps.peek() != ']' {
			return nil, ps.errorf("invalid set operation")
		}
		return acc, nil
	case ps.lookingAt("--"):
		// A--B--C is A--(B|C): one subtraction, not one per operand,
		// which would copy A each time (quadratic in the pattern).
		sub := &charSet{}
		for ps.lookingAt("--") {
			ps.i += 2
			o, err := ps.classSetOperand(false)
			if err != nil {
				return nil, err
			}
			if o == nil {
				return nil, ps.errorf("invalid set operation")
			}
			sub.addSet(o)
		}
		if ps.peek() != ']' {
			return nil, ps.errorf("invalid set operation")
		}
		return first.subtract(sub), nil
	}
	// Union, possibly with ranges.
	acc := &charSet{}
	if first != nil {
		acc.addSet(first)
	}
	for ps.peek() != ']' {
		if ps.eof() {
			return nil, ps.errorf("unterminated character class")
		}
		if ps.lookingAt("&&") || ps.lookingAt("--") {
			return nil, ps.errorf("invalid set operation")
		}
		o, err := ps.classSetOperand(true)
		if err != nil {
			return nil, err
		}
		if o != nil {
			acc.addSet(o)
		}
	}
	return acc, nil
}

// classSetOperand parses a nested class, a \q{...}, a class escape, a
// single character, or (when allowRange) a range.
func (ps *parser) classSetOperand(allowRange bool) (*charSet, error) {
	c := ps.peek()
	s, err := ps.classSetOperand0(allowRange)
	if err == nil && s != nil && ps.icase && c != '[' {
		s = s.foldV(ps.memo)
	}
	return s, err
}

func (ps *parser) classSetOperand0(allowRange bool) (*charSet, error) {
	ps.wasRange = false
	c := ps.peek()
	switch {
	case c == ']':
		return nil, nil
	case c == '[':
		ps.i++
		set, invert, err := ps.class()
		ps.wasRange = false
		if err != nil {
			return nil, err
		}
		if invert {
			set = set.complement()
		}
		return set, nil
	case c == '\\' && ps.peekAt(1) == 'q':
		ps.i += 2
		if !ps.eat('{') {
			return nil, ps.errorf("invalid escape")
		}
		s := &charSet{}
		var cur []rune
		for {
			if ps.eof() {
				return nil, ps.errorf("unterminated \\q")
			}
			if ps.eat('}') {
				s.addString(cur)
				break
			}
			if ps.eat('|') {
				s.addString(cur)
				cur = nil
				continue
			}
			r, err := ps.classSetCharacter()
			if err != nil {
				return nil, err
			}
			cur = append(cur, r)
		}
		return s, nil
	case c == '\\':
		save := ps.i
		ps.i++
		if set, ok, err := ps.classEscape(); err != nil {
			return nil, err
		} else if ok {
			return set, nil
		}
		ps.i = save
	}
	a, err := ps.classSetCharacter()
	if err != nil {
		return nil, err
	}
	if allowRange && ps.peek() == '-' && ps.peekAt(1) != '-' {
		ps.i++
		b, err := ps.classSetCharacter()
		if err != nil {
			return nil, err
		}
		if a > b {
			return nil, ps.errorf("range out of order in character class")
		}
		ps.wasRange = true
		return &charSet{r: [][2]rune{{a, b}}}, nil
	}
	return &charSet{r: [][2]rune{{a, a}}}, nil
}

func (ps *parser) classSetCharacter() (rune, error) {
	c := ps.peek()
	if c < 0 {
		return 0, ps.errorf("unterminated character class")
	}
	if c == '\\' {
		ps.i++
		n := ps.peek()
		if isClassSetReservedDouble(n) || n == '&' || n == '-' || n == '!' {
			ps.i++
			return n, nil
		}
		if n == 'b' {
			ps.i++
			return '\b', nil
		}
		return ps.characterEscape(true)
	}
	if isClassSetSyntax(c) {
		return 0, ps.errorf("invalid character %q in character class", c)
	}
	if isClassSetReservedDouble(c) && ps.peekAt(1) == c {
		return 0, ps.errorf("invalid set operation")
	}
	ps.i++
	return c, nil
}
