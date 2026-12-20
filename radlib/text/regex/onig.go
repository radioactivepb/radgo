package regex

import (
	"errors"
	"strconv"
	"strings"
	"sync"
	"unicode/utf16"
)

// OnigOptions are the options of CompileOniguruma. They match Oniguruma's
// ONIG_OPTION_IGNORECASE, ONIG_OPTION_EXTEND and ONIG_OPTION_MULTILINE.
type OnigOptions struct {
	IgnoreCase bool // as (?i)
	Extended   bool // as (?x): whitespace and #comments in the pattern are ignored
	DotAll     bool // as (?m): '.' also matches '\n' (Oniguruma calls this multiline)
}

// ErrOnigUnsupported is wrapped by the error CompileOniguruma returns for
// Oniguruma syntax this package does not implement:
// \K, absent operators (?~...), conditionals (?(cond)...) and
// backreferences with a nest level (\k<n+level>).
var ErrOnigUnsupported = errors.New("regex: unsupported Oniguruma syntax")

// CompileOniguruma compiles a pattern written in Oniguruma's default
// syntax, the regular expressions of TextMate grammars (as
// vscode-oniguruma runs them) and of Ruby.
//
// The result is an ordinary Regexp with the g and u flags: ExecUTF16
// searches from lastIndex, and \G matches exactly there. Compared with
// the ECMAScript syntax of Compile:
//
//   - ^ and $ match at every line start and end; '\n' is the only line
//     terminator, and '.' matches anything but '\n'.
//   - \A, \z and \Z (end, or before a final '\n') anchor to the input;
//     \G anchors to the search start.
//   - Atomic groups (?>...), possessive quantifiers (*+ ++ ?+), nested
//     quantifiers (a{2}+), and {,n}.
//   - \w, \d, \s, \b and the POSIX brackets ([[:alpha:]], [[:^space:]])
//     are Unicode-aware; \h is a hex digit.
//   - Classes nest ([a-z[0-9]]) and intersect ([a-z&&[^aeiou]]).
//   - Inline options (?imx-imx) apply to the end of the enclosing group,
//     including later alternatives; (?m) is dot-all.
//   - \p{...} takes POSIX class names, general categories, scripts and
//     binary properties, loosely matched (\p{greek}, \p{^Alpha}).
//   - Named groups may share names, and unnamed groups still capture
//     when named ones exist (ONIG_OPTION_CAPTURE_GROUP, as TextMate
//     grammars use). A backreference to a group that did not take part in
//     the match fails, and captures inside a repetition keep the value of
//     the last iteration that set them.
//   - Subexpression calls (\g<name>, \g<1>, \g<-1>, \g<0>) are expanded
//     when compiling, recursion included, to a nesting depth of 20.
//   - Escaped punctuation is literal, and unbalanced ']' and '}' and a '{'
//     that does not start a quantifier are literal characters.
//
// Case-insensitive matching uses simple case folding.
func CompileOniguruma(pattern string, opts OnigOptions) (*Regexp, error) {
	op := &oparser{p: []rune(pattern), extended: opts.Extended}
	op.total = op.countGroups()
	n, err := op.disjunction()
	if err != nil {
		return nil, err
	}
	if op.i < len(op.p) {
		return nil, op.errorf("unmatched ')'")
	}
	if n, err = op.expandCalls(n); err != nil {
		return nil, err
	}
	for _, b := range op.backrefs {
		if b.refName != "" {
			b.refs = op.byName[b.refName] // shared by every reference to the name; read only
			if len(b.refs) == 0 {
				return nil, op.errorf("undefined name <%s> reference", b.refName)
			}
			continue // the numbers of named groups are valid
		}
		if r := b.refs[0]; r < 1 || r > op.ncap {
			return nil, op.errorf("invalid backref number/name")
		}
	}
	if opts.IgnoreCase || opts.DotAll {
		n = &node{kind: nModifiers, subs: []*node{n},
			addFlags: Flags{IgnoreCase: opts.IgnoreCase, DotAll: opts.DotAll}}
	}
	f := Flags{Global: true, Unicode: true, Multiline: true}
	cx := ctx{multiline: true, unicode: true, onig: true, dir: 1, memo: &setMemo{}}
	defer cx.memo.release()
	p, err := compileProg(n, cx, op.ncap)
	if err != nil {
		return nil, err
	}
	return &Regexp{source: utf16.Encode([]rune(pattern)), flags: f, prog: p, pf: newPrefilter(n, cx),
		gOnly: startsAtSearchStart(n, 0), ncap: op.ncap, names: op.names}, nil
}

// MustCompileOniguruma is CompileOniguruma with default options that
// panics on error.
func MustCompileOniguruma(pattern string) *Regexp {
	re, err := CompileOniguruma(pattern, OnigOptions{})
	if err != nil {
		panic(err)
	}
	return re
}

type oparser struct {
	p        []rune
	i        int
	extended bool
	ncap     int
	total    int // capture groups in the whole pattern
	names    []string
	byName   map[string][]int // group numbers of each name, in pattern order
	backrefs []*node
	calls    []*node
	groups   map[int]*node // capture groups, for subexpression calls
	depth    int
}

func (op *oparser) errorf(format string, args ...any) error {
	msg := format
	if len(args) > 0 {
		msg = sprintf(format, args...)
	}
	return &SyntaxError{Msg: msg, Pos: op.i}
}

// countGroup fails once the pattern has DefaultMaxCaptureGroups.
func (op *oparser) countGroup() error {
	if op.ncap >= DefaultMaxCaptureGroups {
		return tooLarge(sprintf("more than %d capture groups", DefaultMaxCaptureGroups), op.i)
	}
	return nil
}

// countBackref fails once the pattern has DefaultMaxBackreferences.
func (op *oparser) countBackref() error {
	if len(op.backrefs) >= DefaultMaxBackreferences {
		return tooLarge(sprintf("more than %d backreferences", DefaultMaxBackreferences), op.i)
	}
	return nil
}

func (op *oparser) unsupported(what string) error {
	return &onigError{SyntaxError{Msg: "unsupported " + what, Pos: op.i}}
}

type onigError struct{ SyntaxError }

func (e *onigError) Unwrap() error { return ErrOnigUnsupported }

func sprintf(format string, args ...any) string {
	// A tiny formatter for the few messages here (%s and %d).
	var b strings.Builder
	k := 0
	for i := 0; i < len(format); i++ {
		if format[i] == '%' && i+1 < len(format) && k < len(args) {
			switch v := args[k].(type) {
			case string:
				b.WriteString(v)
			case int:
				b.WriteString(strconv.Itoa(v))
			case rune:
				b.WriteRune(v)
			}
			k++
			i++
			continue
		}
		b.WriteByte(format[i])
	}
	return b.String()
}

func (op *oparser) peek() rune {
	if op.i < len(op.p) {
		return op.p[op.i]
	}
	return -1
}

func (op *oparser) peekAt(k int) rune {
	if op.i+k < len(op.p) {
		return op.p[op.i+k]
	}
	return -1
}

func (op *oparser) eat(c rune) bool {
	if op.peek() == c {
		op.i++
		return true
	}
	return false
}

func (op *oparser) lookingAt(s string) bool {
	k := 0
	for _, c := range s {
		if op.peekAt(k) != c {
			return false
		}
		k++
	}
	return true
}

// countGroups counts the capturing groups of the whole pattern, which
// decides whether \nn is a backreference or an octal escape.
func (op *oparser) countGroups() int {
	n := 0
	inClass := 0
	ext := op.extended
	for i := 0; i < len(op.p); i++ {
		c := op.p[i]
		switch {
		case c == '\\':
			i++
		case c == '[':
			inClass++
		case c == ']' && inClass > 0:
			inClass--
		case inClass > 0:
		case ext && c == '#':
			for i < len(op.p) && op.p[i] != '\n' {
				i++
			}
		case c == '(':
			if i+1 < len(op.p) && op.p[i+1] == '?' {
				if i+2 < len(op.p) && (op.p[i+2] == '<' || op.p[i+2] == '\'') &&
					i+3 < len(op.p) && op.p[i+3] != '=' && op.p[i+3] != '!' {
					n++
				}
				continue
			}
			n++
		}
	}
	return n
}

// skipSpace skips whitespace and comments in extended mode.
func (op *oparser) skipSpace() {
	if !op.extended {
		return
	}
	for op.i < len(op.p) {
		switch c := op.p[op.i]; {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v':
			op.i++
		case c == '#':
			for op.i < len(op.p) && op.p[op.i] != '\n' {
				op.i++
			}
		default:
			return
		}
	}
}

func (op *oparser) disjunction() (*node, error) {
	op.depth++
	defer func() { op.depth-- }()
	if op.depth > maxNesting {
		return nil, op.errorf("pattern nests too deeply")
	}
	saveExt := op.extended
	defer func() { op.extended = saveExt }()
	var alts []*node
	for {
		a, err := op.alternative()
		if err != nil {
			return nil, err
		}
		alts = append(alts, a)
		if !op.eat('|') {
			break
		}
	}
	if len(alts) == 1 {
		return alts[0], nil
	}
	return &node{kind: nAlt, subs: alts}, nil
}

func (op *oparser) alternative() (*node, error) {
	var seq []*node
	for {
		op.skipSpace()
		c := op.peek()
		if c < 0 || c == '|' || c == ')' {
			break
		}
		// Inline options (?imx-imx) without a colon apply to the rest of
		// the enclosing group, alternatives included.
		if c == '(' && op.peekAt(1) == '?' {
			if add, rem, n, ok := op.inlineOptions(); ok {
				op.i += n
				if add.extended {
					op.extended = true
				}
				if rem.extended {
					op.extended = false
				}
				rest, err := op.disjunction()
				if err != nil {
					return nil, err
				}
				if add.flags != (Flags{}) || rem.flags != (Flags{}) {
					rest = &node{kind: nModifiers, subs: []*node{rest}, addFlags: add.flags, removeFlags: rem.flags}
				}
				seq = append(seq, rest)
				break
			}
		}
		t, err := op.term()
		if err != nil {
			return nil, err
		}
		if t != nil {
			seq = append(seq, t)
		}
	}
	switch len(seq) {
	case 0:
		return &node{kind: nEmpty}, nil
	case 1:
		return seq[0], nil
	}
	return &node{kind: nSeq, subs: seq}, nil
}

type optSet struct {
	flags    Flags
	extended bool
}

// inlineOptions recognizes "(?imx-imx" followed by ')' (ok, with n the
// length including ')') at the current position.
func (op *oparser) inlineOptions() (add, rem optSet, n int, ok bool) {
	k := 2
	neg := false
	any := false
	for {
		c := op.peekAt(k)
		cur := &add
		if neg {
			cur = &rem
		}
		switch c {
		case 'i':
			cur.flags.IgnoreCase = true
		case 'm':
			cur.flags.DotAll = true
		case 'x':
			cur.extended = true
		case '-':
			if neg {
				return add, rem, 0, false
			}
			neg = true
			k++
			continue
		case ')':
			return add, rem, k + 1, any || neg
		default:
			return add, rem, 0, false
		}
		any = true
		k++
	}
}

func (op *oparser) term() (*node, error) {
	capBefore := op.ncap
	_ = capBefore
	atom, err := op.atom()
	if err != nil || atom == nil {
		return atom, err
	}
	switch atom.kind {
	case nStart, nEnd, nWordB, nNotWordB, nBOS, nEOS, nSearchStart:
		// Anchors take no quantifier in Oniguruma; a following quantifier
		// is an error there too.
		op.skipSpace()
		if c := op.peek(); c == '*' || c == '+' || c == '?' {
			return nil, op.errorf("target of repeat operator is invalid")
		}
		return atom, nil
	}
	for {
		op.skipSpace()
		lo, hi, braced, ok := op.quantifier()
		if !ok {
			return atom, nil
		}
		r := &node{kind: nRepeat, min: lo, max: hi, greedy: true, subs: []*node{atom}}
		switch {
		case op.peek() == '?' && !(braced && lo == hi):
			op.i++
			r.greedy = false
		case op.peek() == '+' && !braced:
			op.i++
			r = &node{kind: nAtomic, subs: []*node{r}}
		}
		atom = r
	}
}

// quantifier parses * + ? {n} {n,} {,m} {n,m}.
func (op *oparser) quantifier() (lo, hi int, braced, ok bool) {
	switch op.peek() {
	case '*':
		op.i++
		return 0, -1, false, true
	case '+':
		op.i++
		return 1, -1, false, true
	case '?':
		op.i++
		return 0, 1, false, true
	case '{':
		save := op.i
		op.i++
		num := func() (int, bool) {
			st := op.i
			v := 0
			for op.peek() >= '0' && op.peek() <= '9' {
				if v < 100000 {
					v = v*10 + int(op.peek()-'0')
				}
				op.i++
			}
			return v, op.i > st
		}
		a, hasA := num()
		if op.eat('}') {
			if hasA {
				return a, a, true, true
			}
			op.i = save
			return 0, 0, false, false
		}
		if !op.eat(',') {
			op.i = save
			return 0, 0, false, false
		}
		b, hasB := num()
		if !op.eat('}') || !hasA && !hasB {
			op.i = save
			return 0, 0, false, false
		}
		if !hasB {
			b = -1
		}
		if b >= 0 && b < a {
			a, b = b, a // Oniguruma swaps an inverted interval
		}
		return a, b, true, true
	}
	return 0, 0, false, false
}

func (op *oparser) atom() (*node, error) {
	c := op.peek()
	switch c {
	case '^':
		op.i++
		return &node{kind: nStart}, nil
	case '$':
		op.i++
		return &node{kind: nEnd}, nil
	case '.':
		op.i++
		return &node{kind: nAny}, nil
	case '(':
		return op.group()
	case '[':
		set, inv, err := op.class()
		if err != nil {
			return nil, err
		}
		return &node{kind: nClass, set: set, invert: inv}, nil
	case '\\':
		op.i++
		return op.escape()
	case '*', '+', '?':
		return nil, op.errorf("target of repeat operator is not specified")
	case '{':
		if _, _, _, ok := op.quantifierAt(); ok {
			return nil, op.errorf("target of repeat operator is not specified")
		}
	}
	op.i++
	return &node{kind: nChar, c: c}, nil
}

func (op *oparser) quantifierAt() (int, int, bool, bool) {
	save := op.i
	lo, hi, b, ok := op.quantifier()
	op.i = save
	return lo, hi, b, ok
}

func (op *oparser) group() (*node, error) {
	op.i++ // (
	if !op.eat('?') {
		if err := op.countGroup(); err != nil {
			return nil, err
		}
		op.ncap++
		idx := op.ncap
		op.names = append(op.names, "")
		d, err := op.disjunction()
		if err != nil {
			return nil, err
		}
		if !op.eat(')') {
			return nil, op.errorf("end pattern with unmatched parenthesis")
		}
		n := &node{kind: nGroup, group: idx, subs: []*node{d}}
		op.addGroup(n)
		return n, nil
	}
	c := op.peek()
	var n *node
	switch {
	case c == '#':
		for op.i < len(op.p) && op.p[op.i] != ')' {
			op.i++
		}
		if !op.eat(')') {
			return nil, op.errorf("end pattern in group")
		}
		return nil, nil
	case c == ':':
		op.i++
		n = &node{kind: nGroup}
	case c == '>':
		op.i++
		n = &node{kind: nAtomic}
	case c == '=' || c == '!':
		op.i++
		n = &node{kind: nLook, ahead: true, negate: c == '!'}
	case c == '<' && (op.peekAt(1) == '=' || op.peekAt(1) == '!'):
		n = &node{kind: nLook, negate: op.peekAt(1) == '!'}
		op.i += 2
	case c == '<' || c == '\'':
		op.i++
		end := '>'
		if c == '\'' {
			end = '\''
		}
		name, err := op.name(end)
		if err != nil {
			return nil, err
		}
		if err := op.countGroup(); err != nil {
			return nil, err
		}
		op.ncap++
		op.names = append(op.names, name)
		if op.byName == nil {
			op.byName = map[string][]int{}
		}
		op.byName[name] = append(op.byName[name], op.ncap)
		n = &node{kind: nGroup, group: op.ncap}
	case c == '~':
		return nil, op.unsupported("absent operator")
	case c == '(':
		return nil, op.unsupported("conditional")
	default:
		// (?imx-imx:subexp)
		add, rem := optSet{}, optSet{}
		neg := false
		for {
			c := op.peek()
			cur := &add
			if neg {
				cur = &rem
			}
			switch c {
			case 'i':
				cur.flags.IgnoreCase = true
			case 'm':
				cur.flags.DotAll = true
			case 'x':
				cur.extended = true
			case '-':
				if neg {
					return nil, op.errorf("undefined group option")
				}
				neg = true
				op.i++
				continue
			case ':':
				op.i++
				saveExt := op.extended
				if add.extended {
					op.extended = true
				}
				if rem.extended {
					op.extended = false
				}
				d, err := op.disjunction()
				op.extended = saveExt
				if err != nil {
					return nil, err
				}
				if !op.eat(')') {
					return nil, op.errorf("end pattern with unmatched parenthesis")
				}
				return &node{kind: nModifiers, subs: []*node{d}, addFlags: add.flags, removeFlags: rem.flags}, nil
			default:
				return nil, op.errorf("undefined group option")
			}
			op.i++
		}
	}
	d, err := op.disjunction()
	if err != nil {
		return nil, err
	}
	if !op.eat(')') {
		return nil, op.errorf("end pattern with unmatched parenthesis")
	}
	n.subs = []*node{d}
	if n.kind == nGroup && n.group > 0 {
		op.addGroup(n)
	}
	return n, nil
}

func (op *oparser) addGroup(n *node) {
	if op.groups == nil {
		op.groups = map[int]*node{}
	}
	op.groups[n.group] = n
}

// maxCallDepth bounds how deeply subexpression calls (\g<name>) are
// expanded; a call nested deeper fails to match. Calls are expanded at
// compile time, so recursive patterns such as balanced brackets match up to
// this nesting.
const maxCallDepth = 20

// maxCallNodes bounds the total size of the expansion.
const maxCallNodes = 50000

// expandCalls replaces each subexpression call by a copy of the group it
// calls.
func (op *oparser) expandCalls(root *node) (*node, error) {
	if len(op.calls) == 0 {
		return root, nil
	}
	for _, c := range op.calls {
		if c.refName != "" {
			found := op.byName[c.refName]
			if len(found) != 1 {
				return nil, op.errorf("undefined name or multiplex definition name <%s> call", c.refName)
			}
			c.refs = []int{found[0]}
		}
		if g := c.refs[0]; g != 0 && op.groups[g] == nil {
			return nil, op.errorf("undefined group <%s> reference", strconv.Itoa(g))
		}
	}
	budget := maxCallNodes
	var expand func(n *node, depth int) *node
	expand = func(n *node, depth int) *node {
		budget--
		if n.kind == nCall {
			if depth >= maxCallDepth || budget <= 0 {
				return &node{kind: nClass, set: &charSet{}} // never matches
			}
			var target *node
			if g := n.refs[0]; g == 0 {
				target = root
			} else {
				target = op.groups[g]
			}
			return expand(target, depth+1)
		}
		if len(n.subs) == 0 {
			return n
		}
		c := *n
		c.subs = make([]*node, len(n.subs))
		for i, s := range n.subs {
			c.subs[i] = expand(s, depth)
		}
		return &c
	}
	out := expand(root, 0)
	if budget <= 0 {
		return nil, op.errorf("subexpression calls expand too far")
	}
	return out, nil
}

func (op *oparser) name(end rune) (string, error) {
	st := op.i
	for op.i < len(op.p) && op.p[op.i] != end {
		op.i++
	}
	if op.i == st || op.i >= len(op.p) {
		return "", op.errorf("invalid group name")
	}
	name := string(op.p[st:op.i])
	op.i++
	return name, nil
}

// escape parses an escape outside a class, after the backslash.
func (op *oparser) escape() (*node, error) {
	c := op.peek()
	if c < 0 {
		return nil, op.errorf("end pattern at escape")
	}
	switch c {
	case 'A':
		op.i++
		return &node{kind: nBOS}, nil
	case 'z':
		op.i++
		return &node{kind: nEOS}, nil
	case 'Z':
		op.i++
		// (?=\n?\z)
		nlOpt := &node{kind: nRepeat, min: 0, max: 1, greedy: true, subs: []*node{{kind: nChar, c: '\n'}}}
		return &node{kind: nLook, ahead: true, subs: []*node{{kind: nSeq, subs: []*node{nlOpt, {kind: nEOS}}}}}, nil
	case 'G':
		op.i++
		return &node{kind: nSearchStart}, nil
	case 'b':
		op.i++
		return &node{kind: nWordB}, nil
	case 'B':
		op.i++
		return &node{kind: nNotWordB}, nil
	case 'K':
		return nil, op.unsupported(`\K`)
	case 'N':
		op.i++
		s := &charSet{}
		s.add('\n')
		return &node{kind: nClass, set: s, invert: true}, nil
	case 'O':
		op.i++
		return &node{kind: nClass, set: &charSet{}, invert: true}, nil
	case 'g':
		op.i++
		if op.peek() != '<' && op.peek() != '\'' {
			return &node{kind: nChar, c: 'g'}, nil
		}
		end := '>'
		if op.peek() == '\'' {
			end = '\''
		}
		op.i++
		name, err := op.name(end)
		if err != nil {
			return nil, err
		}
		call := &node{kind: nCall, refName: name}
		if v, err := strconv.Atoi(name); err == nil {
			switch {
			case strings.HasPrefix(name, "-"):
				v = op.ncap + 1 + v
			case strings.HasPrefix(name, "+"):
				v = op.ncap + v
			}
			call.refName = ""
			call.refs = []int{v}
		}
		op.calls = append(op.calls, call)
		return call, nil
	case 'R':
		op.i++
		// (?>\r\n|[\n\v\f\r\x85  ])
		crlf := &node{kind: nSeq, subs: []*node{{kind: nChar, c: '\r'}, {kind: nChar, c: '\n'}}}
		s := &charSet{}
		for _, r := range []rune{'\n', '\v', '\f', '\r', 0x85, 0x2028, 0x2029} {
			s.add(r)
		}
		return &node{kind: nAtomic, subs: []*node{{kind: nAlt, subs: []*node{crlf, {kind: nClass, set: s}}}}}, nil
	case 'X':
		op.i++
		// An approximation of an extended grapheme cluster: (?>\P{M}\p{M}*|\p{M}+)
		m := propSet("gc=M")
		return &node{kind: nAtomic, subs: []*node{{kind: nAlt, subs: []*node{
			{kind: nSeq, subs: []*node{{kind: nClass, set: m, invert: true},
				{kind: nRepeat, min: 0, max: -1, greedy: true, subs: []*node{{kind: nClass, set: m}}}}},
			{kind: nRepeat, min: 1, max: -1, greedy: true, subs: []*node{{kind: nClass, set: m}}},
		}}}}, nil
	case 'k':
		op.i++
		if op.peek() != '<' && op.peek() != '\'' {
			return &node{kind: nChar, c: 'k'}, nil
		}
		end := '>'
		if op.peek() == '\'' {
			end = '\''
		}
		op.i++
		name, err := op.name(end)
		if err != nil {
			return nil, err
		}
		if strings.ContainsAny(name, "+") || strings.Contains(name[1:], "-") {
			return nil, op.unsupported("backreference with level")
		}
		if v, err := strconv.Atoi(name); err == nil {
			if v < 0 {
				v = op.ncap + 1 + v
			}
			if err := op.countBackref(); err != nil {
				return nil, err
			}
			b := &node{kind: nBackref, refs: []int{v}}
			op.backrefs = append(op.backrefs, b)
			return b, nil
		}
		if err := op.countBackref(); err != nil {
			return nil, err
		}
		b := &node{kind: nBackref, refName: name}
		op.backrefs = append(op.backrefs, b)
		return b, nil
	}
	if c >= '1' && c <= '9' {
		save := op.i
		v := 0
		for op.peek() >= '0' && op.peek() <= '9' {
			if v < 100000 {
				v = v*10 + int(op.peek()-'0')
			}
			op.i++
		}
		if v <= 9 || v <= op.total {
			if err := op.countBackref(); err != nil {
				return nil, err
			}
			b := &node{kind: nBackref, refs: []int{v}}
			op.backrefs = append(op.backrefs, b)
			return b, nil
		}
		op.i = save
		if c >= '8' {
			op.i++
			return &node{kind: nChar, c: c}, nil
		}
		// Octal.
		r := rune(0)
		for k := 0; k < 3 && op.peek() >= '0' && op.peek() <= '7'; k++ {
			r = r*8 + op.peek() - '0'
			op.i++
		}
		return &node{kind: nChar, c: r}, nil
	}
	if set, inv, ok, err := op.setEscape(); err != nil {
		return nil, err
	} else if ok {
		return &node{kind: nClass, set: set, invert: inv}, nil
	}
	r, err := op.charEscape(false)
	if err != nil {
		return nil, err
	}
	return &node{kind: nChar, c: r}, nil
}

// setEscape parses \w \W \d \D \s \S \h \H \p{} \P{} after the backslash.
func (op *oparser) setEscape() (*charSet, bool, bool, error) {
	c := op.peek()
	var s *charSet
	inv := false
	switch c {
	case 'w', 'W':
		s, inv = onigWordSet(), c == 'W'
	case 'd', 'D':
		s, inv = propSet("gc=Nd"), c == 'D'
	case 's', 'S':
		s, inv = onigPosix("space"), c == 'S'
	case 'h', 'H':
		s, inv = onigPosix("xdigit"), c == 'H'
	case 'p', 'P':
		if op.peekAt(1) != '{' {
			return nil, false, false, nil
		}
		op.i += 2
		st := op.i
		for op.i < len(op.p) && op.p[op.i] != '}' {
			op.i++
		}
		if op.i >= len(op.p) {
			return nil, false, false, op.errorf("invalid character property name")
		}
		body := string(op.p[st:op.i])
		op.i++
		inv = c == 'P'
		if strings.HasPrefix(body, "^") {
			body = body[1:]
			inv = !inv
		}
		set, err := onigProperty(body)
		if err != nil {
			return nil, false, false, op.errorf("invalid character property name {%s}", body)
		}
		return set, inv, true, nil
	default:
		return nil, false, false, nil
	}
	op.i++
	return s, inv, true, nil
}

// charEscape parses a character escape after the backslash.
func (op *oparser) charEscape(inClass bool) (rune, error) {
	c := op.peek()
	op.i++
	switch c {
	case 't':
		return '\t', nil
	case 'n':
		return '\n', nil
	case 'r':
		return '\r', nil
	case 'f':
		return '\f', nil
	case 'v':
		return '\v', nil
	case 'a':
		return 7, nil
	case 'e':
		return 0x1B, nil
	case 'b':
		if inClass {
			return '\b', nil
		}
	case 'x':
		if op.eat('{') {
			v, n := 0, 0
			for hexVal(op.peek()) >= 0 && n < 8 {
				v = v*16 + hexVal(op.peek())
				op.i++
				n++
			}
			if n == 0 || !op.eat('}') || v > 0x10FFFF {
				return 0, op.errorf("invalid code point value")
			}
			return rune(v), nil
		}
		v, n := 0, 0
		for hexVal(op.peek()) >= 0 && n < 2 {
			v = v*16 + hexVal(op.peek())
			op.i++
			n++
		}
		return rune(v), nil
	case 'u':
		v := 0
		for k := 0; k < 4; k++ {
			h := hexVal(op.peekAt(k))
			if h < 0 {
				return 'u', nil
			}
			v = v*16 + h
		}
		op.i += 4
		return rune(v), nil
	case '0':
		r := rune(0)
		for k := 0; k < 2 && op.peek() >= '0' && op.peek() <= '7'; k++ {
			r = r*8 + op.peek() - '0'
			op.i++
		}
		return r, nil
	case 'c':
		if x := op.peek(); x >= 0 {
			op.i++
			return x & 0x1F, nil
		}
		return 0, op.errorf("end pattern at control")
	case 'C', 'M':
		if op.peek() == '-' {
			return 0, op.unsupported(`\C- and \M- escapes`)
		}
	}
	// Any other escaped character stands for itself.
	return c, nil
}

// class parses a bracket expression; op.p[op.i] is '['.
func (op *oparser) class() (*charSet, bool, error) {
	op.depth++
	defer func() { op.depth-- }()
	if op.depth > maxNesting {
		return nil, false, op.errorf("pattern nests too deeply")
	}
	op.i++ // [
	inv := op.eat('^')
	acc := &charSet{}
	var inter *charSet // the left side of && once one was seen
	first := true
	for {
		c := op.peek()
		if c < 0 {
			return nil, false, op.errorf("premature end of char-class")
		}
		if c == ']' && !first {
			op.i++
			break
		}
		first = false
		if c == '&' && op.peekAt(1) == '&' {
			op.i += 2
			if inter == nil {
				inter = acc
			} else {
				inter = inter.intersect(acc)
			}
			acc = &charSet{}
			continue
		}
		set, lo, err := op.classAtom()
		if err != nil {
			return nil, false, err
		}
		if set != nil {
			if op.peek() == '-' && op.peekAt(1) != ']' && op.peekAt(1) != '[' {
				return nil, false, op.errorf("unmatched range specifier in char-class")
			}
			acc.addSet(set)
			continue
		}
		// A range?
		if op.peek() == '-' && op.peekAt(1) != ']' && op.peekAt(1) >= 0 {
			save := op.i
			op.i++
			if op.peek() == '[' {
				// "a-[" : '-' is literal before a nested class.
				op.i = save
				acc.add(lo)
				continue
			}
			set2, hi, err := op.classAtom()
			if err != nil {
				return nil, false, err
			}
			if set2 != nil {
				return nil, false, op.errorf("char-class value at end of range")
			}
			if hi < lo {
				return nil, false, op.errorf("empty range in char class")
			}
			acc.addRange(lo, hi)
			continue
		}
		acc.add(lo)
	}
	if inter != nil {
		acc = inter.intersect(acc)
	}
	acc.normalize()
	return acc, inv, nil
}

// classAtom parses one class item: a set (returned as non-nil) or a
// single character.
func (op *oparser) classAtom() (*charSet, rune, error) {
	c := op.peek()
	switch c {
	case '[':
		if op.peekAt(1) == ':' {
			if s, ok := op.posixBracket(); ok {
				return s, 0, nil
			}
		}
		s, inv, err := op.class()
		if err != nil {
			return nil, 0, err
		}
		if inv {
			s = s.complement()
		}
		return s, 0, nil
	case '\\':
		op.i++
		if op.peek() < 0 {
			return nil, 0, op.errorf("end pattern at escape")
		}
		if s, inv, ok, err := op.setEscape(); err != nil {
			return nil, 0, err
		} else if ok {
			if inv {
				s = s.complement()
			}
			return s, 0, nil
		}
		r, err := op.charEscape(true)
		return nil, r, err
	}
	op.i++
	return nil, c, nil
}

// posixBracket parses [:name:] or [:^name:].
func (op *oparser) posixBracket() (*charSet, bool) {
	k := 2
	neg := false
	if op.peekAt(k) == '^' {
		neg = true
		k++
	}
	st := k
	for op.peekAt(k) >= 'a' && op.peekAt(k) <= 'z' {
		k++
	}
	if op.peekAt(k) != ':' || op.peekAt(k+1) != ']' {
		return nil, false
	}
	name := string(op.p[op.i+st : op.i+k])
	s := onigPosix(name)
	if s == nil {
		return nil, false
	}
	op.i += k + 2
	if neg {
		s = s.complement()
	}
	return s, true
}

var (
	onigOnce   sync.Once
	onigWord   *charSet
	onigPosixM map[string]*charSet
	onigProps  map[string]string // loose name -> propertySet body
)

func onigInit() {
	onigOnce.Do(func() {
		union := func(keys ...string) *charSet {
			s := &charSet{}
			for _, k := range keys {
				s.addSet(propSet(k))
			}
			s.normalize()
			return s
		}
		rng := func(pairs ...rune) *charSet {
			s := &charSet{}
			for i := 0; i < len(pairs); i += 2 {
				s.addRange(pairs[i], pairs[i+1])
			}
			s.normalize()
			return s
		}
		onigWord = union("gc=L", "gc=M", "gc=Nd", "gc=Pc")
		space := union("gc=Zs", "gc=Zl", "gc=Zp")
		space.addSet(rng(0x09, 0x0D, 0x85, 0x85))
		space.normalize()
		cntrl := union("gc=Cc", "gc=Cf", "gc=Cn", "gc=Co", "gc=Cs")
		graph := space.clone()
		graph.addSet(union("gc=Cc", "gc=Cn", "gc=Cs"))
		graph.normalize()
		graph = graph.complement()
		print := graph.clone()
		print.addSet(propSet("gc=Zs"))
		print.normalize()
		punct := union("gc=P") // as Oniguruma 6.9.8, which vscode-oniguruma 2 ships
		blank := union("gc=Zs")
		blank.add('\t')
		blank.normalize()
		onigPosixM = map[string]*charSet{
			"alnum":  union("gc=L", "gc=M", "gc=Nd"),
			"alpha":  union("gc=L", "gc=M"),
			"ascii":  rng(0, 0x7F),
			"blank":  blank,
			"cntrl":  cntrl,
			"digit":  propSet("gc=Nd"),
			"graph":  graph,
			"lower":  propSet("gc=Ll"),
			"print":  print,
			"punct":  punct,
			"space":  space,
			"upper":  propSet("gc=Lu"),
			"xdigit": rng('0', '9', 'A', 'F', 'a', 'f'),
			"word":   onigWord,
		}
		onigProps = map[string]string{}
		for k := range gcAlias {
			onigProps[loose(k)] = k
		}
		for k := range binAlias {
			onigProps[loose(k)] = k
		}
		for k := range scAlias {
			if _, dup := onigProps[loose(k)]; !dup {
				onigProps[loose(k)] = "Script=" + k
			}
		}
	})
}

func onigWordSet() *charSet {
	onigInit()
	return onigWord
}

func onigPosix(name string) *charSet {
	onigInit()
	if s := onigPosixM[name]; s != nil {
		return s.clone()
	}
	return nil
}

// loose normalizes a property name the way Oniguruma compares them:
// case, spaces, '-' and '_' do not matter.
func loose(s string) string {
	var b strings.Builder
	for _, c := range s {
		switch {
		case c == ' ' || c == '-' || c == '_':
		case c >= 'A' && c <= 'Z':
			b.WriteRune(c + 'a' - 'A')
		default:
			b.WriteRune(c)
		}
	}
	return b.String()
}

func onigProperty(body string) (*charSet, error) {
	onigInit()
	l := loose(body)
	if s := onigPosix(l); s != nil {
		return s, nil
	}
	switch l {
	case "any":
		return (&charSet{}).complement(), nil
	case "assigned":
		return propSet("gc=Cn").complement(), nil
	}
	if s, err := propertySet(body, false); err == nil {
		return s, nil
	}
	if k, ok := onigProps[l]; ok {
		return propertySet(k, false)
	}
	return nil, errors.New("invalid property")
}
