package regex

import (
	"sort"
	"sync"
)

// The matcher is a backtracking bytecode machine. Choice points, and the
// old values of everything a path writes (captures, counters), go on an
// explicit stack on the heap, so matching never recurses: nesting depth
// and iteration counts are bounded only by memory (maxStack).

type opcode uint8

const (
	opMatch    opcode = iota
	opChar            // test[arg]
	opLit             // the literal code unit or code point arg (case-sensitive)
	opString          // the case-sensitive literal strs16[arg] (code units)
	opStrClass        // strClass[arg]
	opSplit           // try x, then y
	opJmp             // goto x
	opGroupIn         // reg[arg] = pos
	opGroupOut        // set group x from reg[arg] and pos
	opRepInit         // reg[arg] = 0 (count), reg[arg+1] = -1 (iteration start)
	opRepCheck        // count vs min x / max y; body at pc+1, exit z
	opRepBody         // reg[arg+1] = pos; clear captures x+1..x+y
	opRepEnd          // empty check against min x; count++; goto z
	opStar            // test[arg] repeated min x .. max y, greedy flag
	opBOL             // ^ (multiline flag)
	opEOL             // $
	opWordB           // \b (flag: negated), ctx[arg]
	opLook            // lookaround: body at pc+1, continue at z; look[arg]
	opLookEnd         // body of look[arg] matched
	opBackref         // backref[arg]
	opGPos            // \G: pos is where the search started
)

type inst struct {
	op      opcode
	flag    bool // greedy, multiline, negate
	back    bool // reads backwards (inside lookbehind)
	arg     int32
	x, y, z int32
}

type strClass struct {
	cx       ctx
	byFirst  map[rune][][]rune
	single   charTest
	cost     int // units charged for single outside ASCII (see compiler.test)
	hasEmpty bool
}

type lookInfo struct {
	negate       bool
	atomic       bool // an atomic group: keep the position the body reached
	cont         int  // the instruction after the look
	reg          int  // holds the marker's stack index
	capLo, capHi int  // capture slots [capLo, capHi) the body can write
}

type backrefInfo struct {
	refs []int
	cx   ctx
	onig bool // a reference to a group that did not match fails
}

type prog struct {
	insts    []inst
	tests    []charTest
	ascii    [][2]uint64 // ascii[i]: tests[i] for code points below 128
	cost     []uint8     // cost[i]: units charged for tests[i] outside ASCII (see compiler.test)
	strs     []strClass
	looks    []lookInfo
	backrefs []backrefInfo
	ctxs     []ctx
	strs16   [][]uint16
	nreg     int
	unicode  bool
	vms      sync.Pool // *vm, reused between searches
	leadPC   int       // the opStar of leadLoop, or -1
}

func (p *prog) getVM(ncaps int) *vm {
	if m, ok := p.vms.Get().(*vm); ok {
		return m
	}
	return &vm{p: p, caps: make([]int, ncaps), regs: make([]int, p.nreg)}
}

// putVM keeps a machine for reuse. Stacks a search grew unusually large
// are dropped, but the machine and its capture and register slices,
// which are as large as the pattern has groups, are kept, so that a
// pattern with thousands of groups does not allocate them on every call.
func (p *prog) putVM(m *vm) {
	if cap(m.stack) > 1<<16 {
		m.stack = nil
	}
	if cap(m.pos) > 1<<16 {
		m.pos = nil
	}
	if cap(m.snaps) > 1<<16 {
		m.snaps = nil
	}
	m.in = nil
	p.vms.Put(m)
}

// maxInsts bounds the program size; larger patterns are syntax errors.
const maxInsts = 1 << 22

// instsPerStep is how many instructions the matcher runs for one step of
// the work budgets, on top of the steps for backtracking and loop
// iterations. Without it the time of a step was not bounded: between two
// backtracks a path can run through any number of instructions, so a
// large pattern (which also gets the largest per-character allowance)
// could make each step cost 270 ns instead of 30 to 60 (security R6).
const instsPerStep = 4

// maxStack bounds the backtrack stack (16 bytes an entry, so 256 MB);
// past it ExecUTF16 returns ErrStackLimit. (?:a|b)* gets millions of
// iterations before that.
const maxStack = 1 << 24

func b2i(b bool) int32 {
	if b {
		return 1
	}
	return 0
}

func (cm *compiler) emit(in inst) int {
	p := cm.prog
	p.insts = append(p.insts, in)
	return len(p.insts) - 1
}

func (cm *compiler) reg(n int) int {
	r := cm.prog.nreg
	cm.prog.nreg += n
	return r
}

// test adds a character test and its cost (see charTest), and returns
// its index. A test of a character outside ASCII is charged one unit of
// the work scanned charges, one eighth of a step, besides the unit for
// the character its caller may charge, plus cost (security R6: a step
// that tested 8 characters through a binary search or a case fold could
// take 100 to 1,500 ns; with the extra units it takes 20 to 50, as a step
// over ASCII does). ASCII is answered from a table.
func (cm *compiler) test(t charTest, cost int) int32 {
	cm.prog.tests = append(cm.prog.tests, t)
	cm.prog.cost = append(cm.prog.cost, uint8(min(1+cost, 255)))
	var tab [2]uint64
	for c := rune(0); c < 128; c++ {
		if t(c) {
			tab[c>>6] |= 1 << (c & 63)
		}
	}
	cm.prog.ascii = append(cm.prog.ascii, tab)
	return int32(len(cm.prog.tests) - 1)
}

// maxGuardAlts bounds the alternations that get guards; past it the
// set work at compile time is not worth it.
const maxGuardAlts = 256

// guard returns 1 + the index of a test for a branch's first
// character, or 0 when the branch may begin with anything or match empty.
func (cm *compiler) guard(fi firstInfo) int32 {
	if fi.any || fi.nullable {
		return 0
	}
	set := fi.set
	set.norm() // matching must only read it
	return cm.test(rangeTest(set.r, false)) + 1
}

// test runs character test i, from a table for ASCII.
func (p *prog) test(i int32, c rune) bool {
	if c < 128 {
		return p.ascii[i][c>>6]&(1<<(c&63)) != 0
	}
	return p.tests[i](c)
}

// ctxIndex keeps cx for an opWordB and returns its index.
func (cm *compiler) ctxIndex(cx ctx) int32 {
	cx = cx.kept()
	if cx.onig {
		cx.words = onigWords()
	}
	cm.prog.ctxs = append(cm.prog.ctxs, cx)
	return int32(len(cm.prog.ctxs) - 1)
}

func compileProg(n *node, cx ctx, ncap int) (*prog, error) {
	possessify(n, cx, endOfMatch, 0)
	if l := leadLoop(n, cx); l != nil {
		l.lead = true
	}
	cm := &compiler{ncap: ncap, prog: &prog{unicode: cx.unicode, leadPC: -1}}
	cm.gen(n, cx)
	cm.emit(inst{op: opMatch})
	if len(cm.prog.insts) > maxInsts {
		return nil, &SyntaxError{Msg: "regular expression too large"}
	}
	return cm.prog, nil
}

// litRune reports whether n is a case-sensitive single character that
// opLit can test directly.
func litRune(n *node, cx ctx) (rune, bool) {
	if n.kind == nChar && !cx.icase {
		return n.c, true
	}
	return 0, false
}

func (cm *compiler) gen(n *node, cx ctx) {
	if len(cm.prog.insts) > maxInsts {
		return // too large; compileProg reports it
	}
	back := cx.dir < 0
	switch n.kind {
	case nEmpty:
	case nChar, nAny, nClass:
		if n.kind == nClass && len(n.set.strings) > 0 {
			t, cost := cm.charTest(n, cx)
			cm.prog.strs = append(cm.prog.strs, newStrClass(n, cx, t, cost))
			cm.emit(inst{op: opStrClass, arg: int32(len(cm.prog.strs) - 1), back: back})
			return
		}
		if c, ok := litRune(n, cx); ok {
			cm.emit(inst{op: opLit, arg: int32(c), back: back})
			return
		}
		cm.emit(inst{op: opChar, arg: cm.test(cm.charTest(n, cx)), back: back})
	case nSeq:
		subs := n.subs
		if back {
			subs = make([]*node, len(n.subs))
			for j, s := range n.subs {
				subs[len(subs)-1-j] = s
			}
		}
		for j := 0; j < len(subs); {
			// Runs of case-sensitive literals become one string compare.
			k := j
			for k < len(subs) {
				c, ok := litRune(subs[k], cx)
				// In Unicode mode a lone surrogate literal must not match
				// half of a pair, which a unit compare would allow.
				if !ok || cx.unicode && c >= 0xD800 && c <= 0xDFFF {
					break
				}
				k++
			}
			if k-j >= 2 {
				var u []uint16
				for _, s := range subs[j:k] {
					u = appendUnits(u, s.c)
				}
				if back {
					// Units of each character stay in order; the
					// characters were reversed above, so reverse the
					// whole run back into text order.
					u = nil
					for x := k - 1; x >= j; x-- {
						u = appendUnits(u, subs[x].c)
					}
				}
				cm.prog.strs16 = append(cm.prog.strs16, u)
				cm.emit(inst{op: opString, arg: int32(len(cm.prog.strs16) - 1), back: back})
				j = k
				continue
			}
			cm.gen(subs[j], cx)
			j++
		}
	case nAlt:
		var jumps []int
		// Guards for each split: the first set of the alternative and
		// of all later ones (suffix unions, computed once).
		var firsts, rest []firstInfo
		if !back && len(n.subs) <= maxGuardAlts {
			firsts = make([]firstInfo, len(n.subs))
			rest = make([]firstInfo, len(n.subs)+1)
			rest[len(n.subs)] = firstInfo{set: &charSet{}}
			for j := len(n.subs) - 1; j >= 0; j-- {
				firsts[j] = firstOf(n.subs[j], cx)
				rest[j] = unionFirst(firsts[j], rest[j+1])
			}
		}
		for j, s := range n.subs {
			if j < len(n.subs)-1 {
				split := cm.emit(inst{op: opSplit})
				cm.prog.insts[split].x = int32(split + 1)
				if firsts != nil {
					cm.prog.insts[split].arg = cm.guard(firsts[j])
					cm.prog.insts[split].z = cm.guard(rest[j+1])
				}
				cm.gen(s, cx)
				jumps = append(jumps, cm.emit(inst{op: opJmp}))
				cm.prog.insts[split].y = int32(len(cm.prog.insts))
			} else {
				cm.gen(s, cx)
			}
		}
		for _, j := range jumps {
			cm.prog.insts[j].x = int32(len(cm.prog.insts))
		}
	case nGroup:
		if n.group == 0 {
			cm.gen(n.subs[0], cx)
			return
		}
		r := cm.reg(1)
		cm.emit(inst{op: opGroupIn, arg: int32(r)})
		cm.gen(n.subs[0], cx)
		cm.emit(inst{op: opGroupOut, arg: int32(r), x: int32(n.group), back: back})
	case nModifiers:
		c2 := cx
		if n.addFlags.IgnoreCase {
			c2.icase = true
		}
		if n.removeFlags.IgnoreCase {
			c2.icase = false
		}
		if n.addFlags.Multiline {
			c2.multiline = true
		}
		if n.removeFlags.Multiline {
			c2.multiline = false
		}
		if n.addFlags.DotAll {
			c2.dotAll = true
		}
		if n.removeFlags.DotAll {
			c2.dotAll = false
		}
		cm.gen(n.subs[0], c2)
	case nRepeat:
		cm.genRepeat(n, cx)
	case nStart:
		cm.emit(inst{op: opBOL, flag: cx.multiline, arg: b2i(cx.onig)})
	case nEnd:
		cm.emit(inst{op: opEOL, flag: cx.multiline, arg: b2i(cx.onig)})
	case nBOS:
		cm.emit(inst{op: opBOL})
	case nEOS:
		cm.emit(inst{op: opEOL})
	case nSearchStart:
		cm.emit(inst{op: opGPos})
	case nAtomic:
		lo, hi := cm.capRange(n.subs[0])
		li := lookInfo{atomic: true, reg: cm.reg(1), capLo: 2 * lo, capHi: 2 * (hi + 1)}
		if hi < lo {
			li.capLo, li.capHi = 0, 0
		}
		cm.prog.looks = append(cm.prog.looks, li)
		k := int32(len(cm.prog.looks) - 1)
		look := cm.emit(inst{op: opLook, arg: k})
		cm.gen(n.subs[0], cx)
		cm.emit(inst{op: opLookEnd, arg: k})
		cm.prog.insts[look].z = int32(len(cm.prog.insts))
		cm.prog.looks[k].cont = len(cm.prog.insts)
	case nWordB, nNotWordB:
		cm.emit(inst{op: opWordB, flag: n.kind == nNotWordB, arg: cm.ctxIndex(cx)})
	case nLook:
		c2 := cx
		c2.dir = 1
		if !n.ahead {
			c2.dir = -1
		}
		lo, hi := cm.capRange(n.subs[0])
		li := lookInfo{negate: n.negate, reg: cm.reg(1), capLo: 2 * lo, capHi: 2 * (hi + 1)}
		if hi < lo {
			li.capLo, li.capHi = 0, 0
		}
		cm.prog.looks = append(cm.prog.looks, li)
		k := int32(len(cm.prog.looks) - 1)
		look := cm.emit(inst{op: opLook, arg: k})
		cm.gen(n.subs[0], c2)
		cm.emit(inst{op: opLookEnd, arg: k})
		cm.prog.insts[look].z = int32(len(cm.prog.insts))
		cm.prog.looks[k].cont = len(cm.prog.insts)
	case nBackref:
		cm.prog.backrefs = append(cm.prog.backrefs, backrefInfo{refs: n.refs, cx: cx.kept(), onig: cx.onig})
		cm.emit(inst{op: opBackref, arg: int32(len(cm.prog.backrefs) - 1), back: back})
	default:
		panic("regex: unknown node")
	}
}

// capRange returns the lowest and highest capture group inside n
// (hi < lo when there are none). Results are kept per node, so that
// lookarounds nested d deep cost d walks, not d*d (security R7).
func (cm *compiler) capRange(n *node) (lo, hi int) {
	if r, ok := cm.caps[n]; ok {
		return r[0], r[1]
	}
	lo, hi = 1<<30, -1
	if n.kind == nGroup && n.group > 0 {
		lo, hi = n.group, n.group
	}
	if len(n.subs) == 0 {
		return lo, hi
	}
	for _, s := range n.subs {
		l, h := cm.capRange(s)
		lo, hi = min(lo, l), max(hi, h)
	}
	if cm.caps == nil {
		cm.caps = map[*node][2]int{}
	}
	cm.caps[n] = [2]int{lo, hi}
	return lo, hi
}

func (cm *compiler) genRepeat(n *node, cx ctx) {
	body := n.subs[0]
	if n.parenCount == 0 && isSingle(body) {
		pc := cm.emit(inst{op: opStar, arg: cm.test(cm.singleTest(body, cx)), x: int32(n.min), y: int32(n.max), z: b2i(n.possessive), flag: n.greedy, back: cx.dir < 0})
		if n.lead {
			cm.prog.leadPC = pc
		}
		return
	}
	r := cm.reg(2)
	cm.emit(inst{op: opRepInit, arg: int32(r)})
	check := cm.emit(inst{op: opRepCheck, arg: int32(r), x: int32(n.min), y: int32(n.max), flag: n.greedy})
	cm.emit(inst{op: opRepBody, arg: int32(r), x: int32(n.parenIndex), y: int32(n.parenCount)})
	cm.gen(body, cx)
	cm.emit(inst{op: opRepEnd, arg: int32(r), x: int32(n.min), z: int32(check), flag: cx.onig})
	cm.prog.insts[check].z = int32(len(cm.prog.insts))
}

// singleTest returns the one-character test of a node isSingle accepts.
func (cm *compiler) singleTest(n *node, cx ctx) (charTest, int) {
	switch n.kind {
	case nGroup:
		return cm.singleTest(n.subs[0], cx)
	case nModifiers:
		c2 := cx
		if n.addFlags.IgnoreCase {
			c2.icase = true
		}
		if n.removeFlags.IgnoreCase {
			c2.icase = false
		}
		if n.addFlags.DotAll {
			c2.dotAll = true
		}
		if n.removeFlags.DotAll {
			c2.dotAll = false
		}
		if n.addFlags.Multiline {
			c2.multiline = true
		}
		if n.removeFlags.Multiline {
			c2.multiline = false
		}
		return cm.singleTest(n.subs[0], c2)
	}
	return cm.charTest(n, cx)
}

// isSingle reports whether n always matches exactly one character.
func isSingle(n *node) bool {
	switch n.kind {
	case nChar, nAny:
		return true
	case nClass:
		return len(n.set.strings) == 0
	case nGroup:
		return n.group == 0 && isSingle(n.subs[0])
	case nModifiers:
		return isSingle(n.subs[0])
	}
	return false
}

// newStrClass prepares a v-mode class that contains strings: the longest
// strings are tried first, then single characters, then the empty string.
// Strings are indexed by their first character in match direction.
func newStrClass(n *node, cx ctx, single charTest, cost int) strClass {
	sc := strClass{cx: cx.kept(), byFirst: map[rune][][]rune{}, single: single, cost: 1 + cost}
	for _, s := range n.set.strings {
		if len(s) == 0 {
			sc.hasEmpty = true
			continue
		}
		// Strings are kept canonical, in match direction.
		seq := s
		if cx.icase || cx.dir < 0 {
			seq = make([]rune, len(s))
			for x := range s {
				if cx.dir < 0 {
					seq[x] = cx.canon(s[len(s)-1-x])
				} else {
					seq[x] = cx.canon(s[x])
				}
			}
		}
		sc.byFirst[seq[0]] = append(sc.byFirst[seq[0]], seq)
	}
	for _, l := range sc.byFirst {
		sort.SliceStable(l, func(a, b int) bool { return len(l[a]) > len(l[b]) })
	}
	return sc
}

// Backtrack stack entries.
type bkind uint8

const (
	bkChoice   bkind = iota // resume at pc a with pos b
	bkCap                   // caps[a] = b
	bkReg                   // reg[a] = b
	bkReg2                  // reg[a], reg[a+1] = b, c
	bkLook                  // marker of look a; pos b; caps snapshot index c
	bkStar                  // greedy star at pc a: matched count b, positions from c
	bkLazy                  // lazy star at pc a: pos b, count c
	bkPosTrunc              // truncate the position stack to a
)

type entry struct {
	kind    bkind
	a, b, c int32
}

// vm is the per-match machine state.
type vm struct {
	p     *prog
	in    []uint16
	caps  []int
	regs  []int
	stack []entry
	pos   []int32 // positions of greedy single-character repeats (Unicode mode)
	snaps []int   // capture snapshots for lookaround, back to back
	steps int
	units int // work below one step not yet in steps (see charge)
	limit int
	err   error
	gpos  int // where the search started, for \G
	// capLo and capHi bound the captures written since the last
	// reset, so that a failed attempt resets only those. (Copying a
	// lookaround snapshot back only restores values from that range or
	// -1, so it needs no marking.)
	capLo, capHi int
	// leadEnd is where the leading loop (prog.leadPC) stopped in the
	// last attempt, -1 if it did not run.
	leadEnd int
}

func (m *vm) push(e entry) bool {
	if len(m.stack) >= maxStack {
		m.err = errStackLimit
		return false
	}
	m.stack = append(m.stack, e)
	return true
}

func (m *vm) dirtyCaps(lo, hi int) {
	m.capLo = min(m.capLo, lo)
	m.capHi = max(m.capHi, hi)
}

// resetCaps sets the written captures back to -1.
func (m *vm) resetCaps() {
	for x := m.capLo; x < m.capHi; x++ {
		m.caps[x] = -1
	}
	m.capLo, m.capHi = len(m.caps), 0
}

func (m *vm) setCap(i, v int) {
	if m.caps[i] != v {
		m.push(entry{kind: bkCap, a: int32(i), b: int32(m.caps[i])})
		m.caps[i] = v
		m.dirtyCaps(i, i+1)
	}
}

func (m *vm) setReg(i, v int) {
	if m.regs[i] != v {
		m.push(entry{kind: bkReg, a: int32(i), b: int32(m.regs[i])})
		m.regs[i] = v
	}
}

func (m *vm) step() bool {
	m.steps++
	if m.limit > 0 && m.steps > m.limit {
		m.err = errBacktrackLimit
		return false
	}
	return true
}

// scanned charges the work of a scan that consumed n characters without
// leaving a backtrack entry for each (a possessive or failed repeat, a
// back reference): one unit for every 8 characters. Literal strings
// compared, and work over capture slots (see slotWork), are charged the
// same way. Without it
// BacktrackLimit and SearchLimit would not bound x*y over a long run of x,
// which is quadratic.
func (m *vm) scanned(n int) bool {
	m.steps += n >> 3
	if m.limit > 0 && m.steps > m.limit {
		m.err = errBacktrackLimit
		return false
	}
	return true
}

// charge adds u units of the work scanned charges, carrying what is
// left below a step to the next call, so that single character tests of a
// few units each add up.
func (m *vm) charge(u int) bool {
	if m.units += u; m.units < 8 {
		return true
	}
	n := m.units
	m.units = n & 7
	return m.scanned(n &^ 7)
}

// test runs character test i and charges its cost (see compiler.test)
// for c outside ASCII. A false return may be a limit: m.err says.
func (m *vm) test(i int32, c rune) bool {
	p := m.p
	if c < 128 {
		return p.ascii[i][c>>6]&(1<<(c&63)) != 0
	}
	if k := p.cost[i]; k != 0 && !m.charge(int(k)) {
		return false
	}
	return p.tests[i](c)
}

// slotWork converts work over n capture slots (clearing a loop's groups,
// copying or comparing a lookaround's snapshot) into the units scanned
// charges: a slot costs about half as much as a scanned character.
func slotWork(n int) int { return n >> 1 }

func readDir(in []uint16, i int, back, unicode bool) (c rune, next int, ok bool) {
	if !back {
		if i >= len(in) {
			return 0, 0, false
		}
		c = rune(in[i])
		if unicode && c >= 0xD800 && c <= 0xDBFF && i+1 < len(in) && in[i+1] >= 0xDC00 && in[i+1] <= 0xDFFF {
			return (c-0xD800)<<10 + rune(in[i+1]) - 0xDC00 + 0x10000, i + 2, true
		}
		return c, i + 1, true
	}
	if i <= 0 {
		return 0, 0, false
	}
	c = rune(in[i-1])
	if unicode && c >= 0xDC00 && c <= 0xDFFF && i-2 >= 0 && in[i-2] >= 0xD800 && in[i-2] <= 0xDBFF {
		return (rune(in[i-2])-0xD800)<<10 + c - 0xDC00 + 0x10000, i - 2, true
	}
	return c, i - 1, true
}

// run tries a match starting at start. It returns false with m.err set
// when a limit stopped it.
func (m *vm) run(start int) bool {
	p := m.p
	insts := p.insts
	in := m.in
	uni := p.unicode
	m.stack = m.stack[:0]
	m.pos = m.pos[:0]
	m.snaps = m.snaps[:0]
	// Registers need no reset: every path writes a register (group
	// start, loop counter, lookaround mark) before it reads it.
	pc, pos := 0, start
	ticks := 0
	for {
		if ticks++; ticks == instsPerStep {
			ticks = 0
			if !m.step() {
				return false
			}
		}
		ins := &insts[pc]
		ok := true
		switch ins.op {
		case opMatch:
			m.caps[0], m.caps[1] = start, pos
			return true
		case opLit:
			c, next, more := readDir(in, pos, ins.back, uni)
			if ok = more && c == rune(ins.arg); ok {
				pos = next
				pc++
			}
		case opString:
			u := p.strs16[ins.arg]
			start := pos
			if ins.back {
				start = pos - len(u)
			}
			if ok = start >= 0 && start+len(u) <= len(in); ok {
				// A literal can be as long as the pattern: charge the
				// units compared, up to and including a mismatch, so a
				// long literal that fails on its second unit costs as
				// little as it takes.
				k := mismatch(in[start:start+len(u)], u)
				ok = k == len(u)
				if !m.scanned(min(k+1, len(u))) {
					return false
				}
			}
			if ok {
				if ins.back {
					pos = start
				} else {
					pos += len(u)
				}
				pc++
			}
		case opChar:
			c, next, more := readDir(in, pos, ins.back, uni)
			if ok = more && m.test(ins.arg, c); ok {
				pos = next
				pc++
			}
		case opStrClass:
			ok = m.strClass(ins, &pc, &pos)
		case opSplit:
			if ins.arg|ins.z != 0 {
				// Guards: skip a branch whose first character cannot
				// be the next one.
				c, _, more := readDir(in, pos, false, uni)
				xOK := ins.arg == 0 || more && m.test(ins.arg-1, c)
				yOK := ins.z == 0 || more && m.test(ins.z-1, c)
				switch {
				case !xOK && !yOK:
					ok = false
				case !xOK:
					pc = int(ins.y)
				case !yOK:
					pc = int(ins.x)
				default:
					ok = m.push(entry{kind: bkChoice, a: ins.y, b: int32(pos)})
					pc = int(ins.x)
				}
				break
			}
			ok = m.push(entry{kind: bkChoice, a: ins.y, b: int32(pos)})
			pc = int(ins.x)
		case opJmp:
			pc = int(ins.x)
		case opGroupIn:
			m.setReg(int(ins.arg), pos)
			pc++
		case opGroupOut:
			s := m.regs[ins.arg]
			g := int(ins.x)
			if ins.back {
				m.setCap(2*g, pos)
				m.setCap(2*g+1, s)
			} else {
				m.setCap(2*g, s)
				m.setCap(2*g+1, pos)
			}
			pc++
		case opRepInit:
			r := ins.arg
			if m.regs[r] != 0 || m.regs[r+1] != -1 {
				m.push(entry{kind: bkReg2, a: r, b: int32(m.regs[r]), c: int32(m.regs[r+1])})
				m.regs[r], m.regs[r+1] = 0, -1
			}
			pc++
		case opRepCheck:
			count := m.regs[ins.arg]
			min, max := int(ins.x), int(ins.y)
			switch {
			case count < min:
				pc++
			case max >= 0 && count >= max:
				pc = int(ins.z)
			case ins.flag:
				ok = m.push(entry{kind: bkChoice, a: ins.z, b: int32(pos)})
				pc++
			default:
				ok = m.push(entry{kind: bkChoice, a: int32(pc + 1), b: int32(pos)})
				pc = int(ins.z)
			}
		case opRepBody:
			if ok = m.step() && m.scanned(slotWork(2*int(ins.y))); ok {
				m.setReg(int(ins.arg)+1, pos)
				for x := 2 * (int(ins.x) + 1); x < 2*(int(ins.x)+int(ins.y)+1); x++ {
					m.setCap(x, -1)
				}
				pc++
			}
		case opRepEnd:
			r := ins.arg
			count := m.regs[r]
			if count >= int(ins.x) && pos == m.regs[r+1] {
				if ins.flag {
					// Oniguruma keeps an empty iteration (and what it
					// captured) but ends the loop there.
					pc = int(insts[ins.z].z)
					break
				}
				ok = false // an empty iteration past the minimum fails
				break
			}
			m.setReg(int(r), count+1)
			pc = int(ins.z)
		case opStar:
			ok = m.star(ins, pc, &pos)
			pc++
		case opBOL:
			if ins.arg == 0 {
				ok = pos == 0 || ins.flag && isLineTerminator(rune(in[pos-1]))
			} else {
				// Oniguruma: not after a newline that ends the input.
				ok = pos == 0 || ins.flag && in[pos-1] == '\n' && pos < len(in)
			}
			pc++
		case opEOL:
			ok = pos == len(in) || ins.flag && (ins.arg == 0 && isLineTerminator(rune(in[pos])) || in[pos] == '\n')
			pc++
		case opGPos:
			ok = pos == m.gpos
			pc++
		case opWordB:
			cx := &p.ctxs[ins.arg]
			var a, b bool
			if cx.onig {
				// \w is Unicode here, so the character on each side is a
				// whole code point: one code unit made a supplementary
				// word character (a surrogate pair) a non-word one (#438).
				// Any other code unit is looked up here: a pattern can
				// test \B many times a character.
				if pos > 0 {
					if u := in[pos-1]; u&0xF800 != 0xD800 {
						a = cx.words.has(u)
					} else if c, _, ok := readDir(in, pos, true, uni); ok {
						a = cx.isWordChar(c)
					}
				}
				if pos < len(in) {
					if u := in[pos]; u&0xF800 != 0xD800 {
						b = cx.words.has(u)
					} else if c, _, ok := readDir(in, pos, false, uni); ok {
						b = cx.isWordChar(c)
					}
				}
			} else {
				a = pos > 0 && cx.isWordChar(rune(in[pos-1]))
				b = pos < len(in) && cx.isWordChar(rune(in[pos]))
			}
			if cx.onig {
				// Oniguruma's \w outside ASCII is a table lookup
				// (wordBitmap), charged as a test.
				wide := b2i(pos > 0 && in[pos-1] >= 0x80) + b2i(pos < len(in) && in[pos] >= 0x80)
				if wide != 0 && !m.charge(int(wide)) {
					return false
				}
			}
			ok = (a != b) != ins.flag
			pc++
		case opLook:
			li := &p.looks[ins.arg]
			if !m.scanned(slotWork(li.capHi - li.capLo)) {
				return false
			}
			snap := int32(-1)
			if li.capHi > li.capLo {
				snap = int32(len(m.snaps))
				m.snaps = append(m.snaps, m.caps[li.capLo:li.capHi]...)
			}
			m.regs[li.reg] = len(m.stack)
			ok = m.push(entry{kind: bkLook, a: ins.arg, b: int32(pos), c: snap})
			ok = ok && m.push(entry{kind: bkPosTrunc, a: int32(len(m.pos))})
			pc++
		case opLookEnd:
			li := &p.looks[ins.arg]
			if !m.scanned(slotWork(li.capHi - li.capLo)) {
				return false
			}
			mark := m.regs[li.reg]
			e := m.stack[mark]
			m.pos = m.pos[:m.stack[mark+1].a]
			m.stack = m.stack[:mark]
			if !li.atomic {
				pos = int(e.b)
			}
			if li.negate {
				if e.c >= 0 {
					copy(m.caps[li.capLo:li.capHi], m.snaps[e.c:])
					m.snaps = m.snaps[:e.c]
				}
				ok = false
				break
			}
			if e.c >= 0 {
				// Backtracking past the look must put back the captures
				// it set. Keep only the ones that differ from the
				// snapshot: a snapshot per look would cost the width of
				// the look's capture range for every iteration of a
				// loop, whether or not the body wrote anything.
				saved := m.snaps[e.c:]
				for x := li.capLo; x < li.capHi && ok; x++ {
					if v := saved[x-li.capLo]; m.caps[x] != v {
						ok = m.push(entry{kind: bkCap, a: int32(x), b: int32(v)})
					}
				}
				m.snaps = m.snaps[:e.c]
				if !ok {
					break
				}
			}
			// Continue after the look.
			pc = m.lookCont(pc)
		case opBackref:
			ok = m.backref(ins, &pos)
			pc++
		}
		if m.err != nil {
			return false
		}
		if ok {
			continue
		}
		// Backtrack.
		for {
			if len(m.stack) == 0 {
				return false
			}
			e := m.stack[len(m.stack)-1]
			m.stack = m.stack[:len(m.stack)-1]
			switch e.kind {
			case bkChoice:
				if !m.step() {
					return false
				}
				pc, pos = int(e.a), int(e.b)
			case bkCap:
				m.caps[e.a] = int(e.b)
				continue
			case bkReg:
				m.regs[e.a] = int(e.b)
				continue
			case bkReg2:
				m.regs[e.a], m.regs[e.a+1] = int(e.b), int(e.c)
				continue
			case bkPosTrunc:
				m.pos = m.pos[:e.a]
				continue
			case bkLook:
				// The body failed.
				li := &p.looks[e.a]
				if e.c >= 0 {
					m.snaps = m.snaps[:e.c]
				}
				if !li.negate {
					continue
				}
				pos = int(e.b)
				pc = m.lookContOf(int(e.a))
			case bkStar:
				if !m.step() {
					return false
				}
				ins := &insts[e.a]
				n := int(e.b) - 1
				pos = m.starPos(e, n, ins.back)
				if n > int(ins.x) {
					m.stack = append(m.stack, entry{kind: bkStar, a: e.a, b: int32(n), c: e.c})
				} else if uni {
					m.pos = m.pos[:e.c]
				}
				pc = int(e.a) + 1
			case bkLazy:
				if !m.step() {
					return false
				}
				ins := &insts[e.a]
				c, next, more := readDir(in, int(e.b), ins.back, uni)
				if !more || !m.test(ins.arg, c) {
					if m.err != nil {
						return false
					}
					continue
				}
				count := int(e.c) + 1
				if ins.y < 0 || count < int(ins.y) {
					m.stack = append(m.stack, entry{kind: bkLazy, a: e.a, b: int32(next), c: int32(count)})
				}
				pos = next
				pc = int(e.a) + 1
			}
			break
		}
	}
}

// lookCont returns the instruction after the look whose opLookEnd is at pc.
func (m *vm) lookCont(pc int) int {
	return m.lookContOf(int(m.p.insts[pc].arg))
}

func (m *vm) lookContOf(k int) int { return m.p.looks[k].cont }

// starPos returns the position after n matches of the star whose entry
// is e.
func (m *vm) starPos(e entry, n int, back bool) int {
	if m.p.unicode {
		return int(m.pos[int(e.c)+n])
	}
	// Code units: every match is one unit. e.c holds the start position.
	if back {
		return int(e.c) - n
	}
	return int(e.c) + n
}

func (m *vm) star(ins *inst, pc int, pos *int) bool {
	p := m.p
	ti := ins.arg
	min, max := int(ins.x), int(ins.y)
	i := *pos
	uni := p.unicode
	// Tests outside ASCII cost extra (see compiler.test); wide counts them.
	extra, wide := int(p.cost[ti]), 0
	if !ins.flag { // lazy: take the minimum, then one more on each backtrack
		for n := 0; n < min; n++ {
			c, next, ok := readDir(m.in, i, ins.back, uni)
			if ok && c >= 128 {
				wide++
			}
			if !ok || !p.test(ti, c) {
				m.scanned(n)
				m.charge(wide * extra)
				return false
			}
			i = next
		}
		if !m.scanned(min) || !m.charge(wide*extra) {
			return false
		}
		*pos = i
		if max < 0 || min < max {
			return m.push(entry{kind: bkLazy, a: int32(pc), b: int32(i), c: int32(min)})
		}
		return true
	}
	base := len(m.pos)
	if uni {
		m.pos = append(m.pos, int32(i))
	}
	n := 0
	for max < 0 || n < max {
		c, next, ok := readDir(m.in, i, ins.back, uni)
		if ok && c >= 128 {
			wide++
		}
		if !ok || !p.test(ti, c) {
			break
		}
		i = next
		n++
		if uni {
			m.pos = append(m.pos, int32(i))
		}
	}
	if !m.scanned(n) || !m.charge(wide*extra) {
		return false
	}
	if n < min {
		if uni {
			m.pos = m.pos[:base]
		}
		return false
	}
	*pos = i
	if pc == p.leadPC {
		m.leadEnd = i
	}
	if n > min && ins.z == 0 {
		c := int32(base)
		if !uni {
			if ins.back {
				c = int32(i + n)
			} else {
				c = int32(i - n)
			}
		}
		return m.push(entry{kind: bkStar, a: int32(pc), b: int32(n), c: c})
	}
	if uni {
		m.pos = m.pos[:base]
	}
	return true
}

func (m *vm) strClass(ins *inst, pc, pos *int) bool {
	sc := &m.p.strs[ins.arg]
	cx := &sc.cx
	in := m.in
	i := *pos
	var cands [8]int32
	cs := cands[:0]
	c, next, ok := cx.read(in, i)
	if ok {
		// A class can hold thousands of strings with the same first
		// character; charge the characters compared to the work budgets,
		// three units each, as each costs a read and a case fold.
		work := 0
		for _, seq := range sc.byFirst[cx.canon(c)] {
			j := next
			matched := true
			for _, want := range seq[1:] {
				work += 3
				c2, n2, more := cx.read(in, j)
				if !more || cx.canon(c2) != want {
					matched = false
					break
				}
				j = n2
			}
			if matched {
				cs = append(cs, int32(j))
			}
		}
		// The work is charged after the loop, matched or not. A false
		// return here is not a mismatch: scanned set m.err, and run
		// stops on it after this instruction instead of backtracking.
		if !m.scanned(work) {
			return false
		}
		if c >= 128 && sc.cost != 0 && !m.charge(sc.cost) {
			return false
		}
		if sc.single(c) {
			cs = append(cs, int32(next))
		}
	}
	if sc.hasEmpty {
		cs = append(cs, int32(i))
	}
	if len(cs) == 0 {
		return false
	}
	for k := len(cs) - 1; k >= 1; k-- {
		if !m.push(entry{kind: bkChoice, a: int32(*pc + 1), b: cs[k]}) {
			return false
		}
	}
	*pos = int(cs[0])
	*pc++
	return true
}

func (m *vm) backref(ins *inst, pos *int) bool {
	br := &m.p.backrefs[ins.arg]
	s, e := -1, -1
	j := 0
	for ; j < len(br.refs); j++ {
		g := br.refs[j]
		if br.onig {
			g = br.refs[len(br.refs)-1-j] // the last group of that name first
		}
		if m.caps[2*g] >= 0 {
			s, e = m.caps[2*g], m.caps[2*g+1]
			break
		}
	}
	// A name can stand for thousands of groups; charge the scan like
	// characters, so it counts against the work budgets.
	if !m.scanned(j) {
		return false
	}
	if s < 0 {
		return !br.onig
	}
	ln := e - s
	i := *pos
	var from int
	if !ins.back {
		if i+ln > len(m.in) {
			return false
		}
		from = i
	} else {
		if i-ln < 0 {
			return false
		}
		from = i - ln
	}
	cx := &br.cx
	if cx.unicode && ln > 0 {
		// In u/v mode the input is code points: the reference must not
		// end (or, read backwards, start) between the halves of a
		// surrogate pair, as a lone surrogate captured by (.) would
		// otherwise match the first half of a pair (#439).
		far := from + ln
		if ins.back {
			far = from
		}
		if splitsPair(m.in, far) {
			return false
		}
	}
	// Charge the units compared, up to and including a mismatch, as
	// opString does.
	if cx.icase && cx.unicode {
		// Case folding is by code point (ECMA-262 BackreferenceMatcher
		// with Canonicalize): the two halves of a surrogate pair do not
		// fold on their own, so comparing code units never matched the
		// other case of a supplementary letter (#436). Simple case
		// folding keeps the UTF-16 length, so both sides advance
		// together and ln stays the length of the match.
		ca, cb := m.in[s:e], m.in[from:from+ln]
		for x := 0; x < ln; {
			a, na, _ := readDir(ca, x, false, true)
			b, nb, _ := readDir(cb, x, false, true)
			if na != nb || a != b && cx.canon(a) != cx.canon(b) {
				m.scanned(x + 1)
				return false
			}
			x = na
		}
	} else {
		for x := 0; x < ln; x++ {
			a, b := rune(m.in[s+x]), rune(m.in[from+x])
			if a != b && (!cx.icase || cx.canon(a) != cx.canon(b)) {
				m.scanned(x + 1) // fails either way; m.err records a limit
				return false
			}
		}
	}
	if !m.scanned(ln) {
		return false
	}
	if !ins.back {
		*pos = i + ln
	} else {
		*pos = i - ln
	}
	return true
}

// splitsPair reports whether offset k of in falls between the high and the
// low half of a surrogate pair.
func splitsPair(in []uint16, k int) bool {
	return k > 0 && k < len(in) && in[k-1] >= 0xD800 && in[k-1] <= 0xDBFF && in[k] >= 0xDC00 && in[k] <= 0xDFFF
}

func appendUnits(u []uint16, c rune) []uint16 {
	if c >= 0x10000 {
		c -= 0x10000
		return append(u, uint16(0xD800+c>>10), uint16(0xDC00+c&0x3ff))
	}
	return append(u, uint16(c))
}

// mismatch returns the index of the first unit where a and b differ, or
// len(b) if a starts with b. a must be at least as long as b.
func mismatch(a, b []uint16) int {
	for i := range b {
		if a[i] != b[i] {
			return i
		}
	}
	return len(b)
}
