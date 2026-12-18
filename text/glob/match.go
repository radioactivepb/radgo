package glob

import (
	"unicode"
)

// The matcher is a nondeterministic automaton simulated one name
// character at a time (DESIGN.md, "Matching algorithm and its bound").
// Instructions are the pattern's items in order, with split and jump
// instructions for braces. A thread is an instruction and, at a '*', a
// note on how the run of stars it belongs to is being read:
//
//	noteS    as a single '*': any characters but '/'
//	noteD2B  as "**" (two or more stars at element boundaries), at an
//	         element boundary
//	noteD2M  as "**", inside an element
//
// A one-star run that started at an element boundary may still become
// "**" if more stars follow; that guess (d1 in DESIGN.md) consumes
// nothing and lives only in the closure, as the context preStarD1.

const (
	opChar = iota
	opAny
	opClass
	opStar
	opSlash
	opSplit
	opJmp
	opMatch
)

type inst struct {
	op   uint8
	lit  string
	r    rune
	cls  *class
	esc  bool  // opSlash: written "\/"
	next []int // opSplit: targets; opJmp: next[0]
}

// Notes of star threads; other threads have note 0.
const (
	noteS = iota
	noteD2B
	noteD2M
	numNotes
)

// Contexts: what precedes an instruction reached through the closure.
const (
	preBoundary = iota // the start, or a '/'
	preOther           // a character, '?' or class
	preStarS
	preStarD1
	preStarD2B
	preStarD2M
	numPre
)

// prog is a compiled matcher.
type prog struct {
	insts       []inst
	bytes       bool // characters are bytes
	fold        bool // case-insensitive: Unicode simple folding, or ASCII in byte mode
	explicitDot bool
}

// compile builds a prog from parsed nodes.
func compile(nodes []node, bytes, fold, explicitDot bool) *prog {
	p := &prog{bytes: bytes, fold: fold, explicitDot: explicitDot}
	p.emitSeq(nodes)
	p.insts = append(p.insts, inst{op: opMatch})
	return p
}

func (p *prog) emitSeq(nodes []node) {
	for _, nd := range nodes {
		if !nd.alt {
			in := inst{lit: nd.it.lit, r: nd.it.r, cls: nd.it.cls, esc: nd.it.esc}
			switch nd.it.kind {
			case itemChar:
				in.op = opChar
			case itemAny:
				in.op = opAny
			case itemClass:
				in.op = opClass
			case itemStar:
				in.op = opStar
			case itemSlash:
				in.op = opSlash
			}
			p.insts = append(p.insts, in)
			continue
		}
		split := len(p.insts)
		p.insts = append(p.insts, inst{op: opSplit})
		var targets, jmps []int
		for _, a := range nd.alts {
			targets = append(targets, len(p.insts))
			p.emitSeq(a)
			jmps = append(jmps, len(p.insts))
			p.insts = append(p.insts, inst{op: opJmp})
		}
		p.insts[split].next = targets
		for _, j := range jmps {
			p.insts[j].next = []int{len(p.insts)}
		}
	}
}

// machine holds the state sets of one match.
type machine struct {
	p          *prog
	cur, nxt   []int32 // states: pc*numNotes + note
	seenState  []uint32
	seenClos   []uint32
	gen        uint32
	stack      []int32
	matchState bool
}

func newMachine(p *prog) *machine {
	n := len(p.insts)
	return &machine{p: p, seenState: make([]uint32, n*numNotes), seenClos: make([]uint32, n*numPre)}
}

// leavePre is the context after leaving a star thread with note.
var leavePre = [numNotes]int{noteS: preStarS, noteD2B: preStarD2B, noteD2M: preStarD2M}

// addState adds the thread (pc, note) to nxt and reports whether it is
// new.
func (m *machine) addState(pc, note int) bool {
	k := pc*numNotes + note
	if m.seenState[k] == m.gen {
		return false
	}
	m.seenState[k] = m.gen
	m.nxt = append(m.nxt, int32(k))
	if m.p.insts[pc].op == opMatch {
		m.matchState = true
	}
	return true
}

// closure adds to nxt the threads reachable from instruction pc entered
// with context pre without consuming input. It uses an explicit stack,
// so its cost is bounded by the program size, not by recursion.
func (m *machine) closure(pc, pre int) {
	stack := append(m.stack[:0], int32(pc*numPre+pre))
	push := func(pc, pre int) { stack = append(stack, int32(pc*numPre+pre)) }
	for len(stack) > 0 {
		k := int(stack[len(stack)-1])
		stack = stack[:len(stack)-1]
		if m.seenClos[k] == m.gen {
			continue
		}
		m.seenClos[k] = m.gen
		pc, pre := k/numPre, k%numPre
		in := &m.p.insts[pc]
		switch in.op {
		case opSplit:
			for i := len(in.next) - 1; i >= 0; i-- {
				push(in.next[i], pre)
			}
		case opJmp:
			push(in.next[0], pre)
		case opStar:
			note := noteS
			switch pre {
			case preBoundary:
				push(pc+1, preStarD1) // the run may go on as "**"
			case preStarD1, preStarD2B:
				note = noteD2B
			case preStarD2M:
				note = noteD2M
			}
			if m.addState(pc, note) {
				push(pc+1, leavePre[note])
			}
		case opSlash:
			switch {
			case in.esc:
				// "**\/" is a "**" that may cross '/' followed by a
				// literal '/', with no zero-directory shortcut: git's
				// wildmatch skips the '/' only when written plainly.
				if pre != preStarD1 {
					m.addState(pc, 0)
				}
			case pre == preStarD2B:
				// "**/": the doublestar has consumed whole elements;
				// the '/' is part of them.
				push(pc+1, preBoundary)
			case pre == preBoundary || pre == preOther || pre == preStarS:
				m.addState(pc, 0)
			}
		case opMatch:
			if pre != preStarD1 {
				m.addState(pc, 0)
			}
		default: // character, '?', class
			if pre <= preStarS {
				m.addState(pc, 0)
			}
		}
	}
	m.stack = stack
}

// nextGen starts a new state set.
func (m *machine) nextGen() {
	m.gen++
	if m.gen == 0 { // wrapped: clear the marks
		clear(m.seenState)
		clear(m.seenClos)
		m.gen = 1
	}
	m.nxt = m.nxt[:0]
	m.matchState = false
}

// start begins a match with the initial threads in cur.
func (m *machine) start() {
	m.nextGen()
	m.closure(0, preBoundary)
	m.cur, m.nxt = m.nxt, m.cur
}

// step consumes the character c (value r, bytes lit) at an element start
// or not, and reports whether any thread is left.
func (m *machine) step(r rune, lit string, elemStart bool) bool {
	m.nextGen()
	p := m.p
	hiddenDot := p.explicitDot && elemStart && r == '.'
	for _, k := range m.cur {
		pc, note := int(k)/numNotes, int(k)%numNotes
		in := &p.insts[pc]
		switch in.op {
		case opChar:
			if in.lit == lit || p.fold && p.foldEq(in.r, r) {
				m.closure(pc+1, preOther)
			}
		case opSlash:
			if r == '/' {
				m.closure(pc+1, preBoundary)
			}
		case opAny:
			if r != '/' && !hiddenDot {
				m.closure(pc+1, preOther)
			}
		case opClass:
			if r != '/' && !hiddenDot && p.classMatch(in.cls, r) {
				m.closure(pc+1, preOther)
			}
		case opStar:
			if hiddenDot {
				break
			}
			next := noteD2M
			switch {
			case note == noteS:
				if r == '/' {
					continue
				}
				next = noteS
			case r == '/':
				next = noteD2B
			}
			if m.addState(pc, next) {
				m.closure(pc+1, leavePre[next])
			}
		}
	}
	m.cur, m.nxt = m.nxt, m.cur
	return len(m.cur) > 0
}

// run feeds name to the machine from the initial state and reports
// whether any thread is left.
func (m *machine) run(name string) bool {
	m.start()
	for i := 0; i < len(name); {
		r, n := charAt(name, i, m.p.bytes)
		if !m.step(r, name[i:i+n], i == 0 || name[i-1] == '/') {
			return false
		}
		i += n
	}
	return true
}

// match reports whether the whole name matches.
func (m *machine) match(name string) bool {
	return m.run(name) && m.matchState
}

// foldEq reports whether a and b are equal under case folding.
func (p *prog) foldEq(a, b rune) bool {
	if a == b {
		return true
	}
	if p.bytes {
		return asciiLower(a) == asciiLower(b)
	}
	if a > unicode.MaxRune || b > unicode.MaxRune {
		return false
	}
	for f := unicode.SimpleFold(a); f != a; f = unicode.SimpleFold(f) {
		if f == b {
			return true
		}
	}
	return false
}

func asciiLower(r rune) rune {
	if 'A' <= r && r <= 'Z' {
		return r + 'a' - 'A'
	}
	return r
}

// classMatch reports whether r is in cls, folding case if p does.
func (p *prog) classMatch(cls *class, r rune) bool {
	in := cls.has(r)
	if !in && p.fold {
		if p.bytes {
			switch {
			case 'a' <= r && r <= 'z':
				in = cls.has(r - 'a' + 'A')
			case 'A' <= r && r <= 'Z':
				in = cls.has(r - 'A' + 'a')
			}
		} else if r <= unicode.MaxRune {
			for f := unicode.SimpleFold(r); f != r && !in; f = unicode.SimpleFold(f) {
				in = cls.has(f)
			}
		}
	}
	return in != cls.negate
}

func (cls *class) has(r rune) bool {
	for i := 0; i+1 < len(cls.ranges); i += 2 {
		if cls.ranges[i] <= r && r <= cls.ranges[i+1] {
			return true
		}
	}
	for _, name := range cls.named {
		if namedClass(name, r) {
			return true
		}
	}
	return false
}

// namedClass reports whether r is in the POSIX class name (ASCII only).
func namedClass(name string, r rune) bool {
	if r >= 0x80 {
		return false
	}
	lower := 'a' <= r && r <= 'z'
	upper := 'A' <= r && r <= 'Z'
	digit := '0' <= r && r <= '9'
	switch name {
	case "alnum":
		return lower || upper || digit
	case "alpha":
		return lower || upper
	case "blank":
		return r == ' ' || r == '\t'
	case "cntrl":
		return r < 0x20 || r == 0x7f
	case "digit":
		return digit
	case "graph":
		return r > 0x20 && r < 0x7f
	case "lower":
		return lower
	case "print":
		return r >= 0x20 && r < 0x7f
	case "punct":
		return r > 0x20 && r < 0x7f && !lower && !upper && !digit
	case "space":
		return r == ' ' || '\t' <= r && r <= '\r'
	case "upper":
		return upper
	case "xdigit":
		return digit || 'a' <= r && r <= 'f' || 'A' <= r && r <= 'F'
	}
	return false
}
