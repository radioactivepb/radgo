package shape

// A table-driven Ragel scanner, interpreting the tables that Ragel
// generated for HarfBuzz's syllable machines (see genmachines.go), with
// the same control flow as Ragel's -T1 output.

type ragelMachine struct {
	transKeys        []uint8
	keySpans         []uint16
	indexOffsets     []uint16
	indicies         []uint16
	transTargs       []uint16
	transActions     []uint16
	toStateActions   []uint16
	fromStateActions []uint16
	eofTrans         []uint16
	start            int
	tsAction         uint16 // from-state action that sets ts = p
	ts0Action        uint16 // to-state action that sets ts = 0
	action           func(s *ragelScan, a int)
}

// ragelScan is a scanner's state. Positions index the scanned sequence;
// pos maps them to buffer indices when the sequence skips glyphs (USE).
type ragelScan struct {
	p, pe, ts, te, act, cs int
	info                   []glyphInfo
	pos                    []int // nil: identity; else len(seq)+1 entries
	serial                 uint8
	broken                 bool
}

func (s *ragelScan) index(i int) int {
	if s.pos == nil {
		return i
	}
	return s.pos[i]
}

func (s *ragelScan) found(typ uint8) {
	for i := s.index(s.ts); i < s.index(s.te); i++ {
		s.info[i].syllable = s.serial<<4 | typ
	}
	s.serial++
	if s.serial == 16 {
		s.serial = 1
	}
}

// joinerRun emits one-joiner syllables for all but the last joiner of a
// run (p is on it) and rescans from that one, as HarfBuzz's
// found_joiner_run does.
func (s *ragelScan) joinerRun(typ uint8) {
	for s.te = s.ts + 1; s.te <= s.p; s.ts, s.te = s.ts+1, s.te+1 {
		s.found(typ)
	}
	s.p--
}

// run scans n items whose categories cat returns, marking syllables in
// info. It reports whether a broken syllable was found.
func (m *ragelMachine) run(info []glyphInfo, pos []int, n int, cat func(i int) uint8) bool {
	s := &ragelScan{info: info, pos: pos, serial: 1, cs: m.start, pe: n}
	eof := n
	trans := 0
	if s.p == s.pe {
		goto testEOF
	}
resume:
	if m.fromStateActions[s.cs] == m.tsAction {
		s.ts = s.p
	}
	{
		keys := m.transKeys[s.cs<<1:]
		inds := m.indicies[m.indexOffsets[s.cs]:]
		slen := int(m.keySpans[s.cs])
		c := cat(s.p)
		if slen > 0 && keys[0] <= c && c <= keys[1] {
			trans = int(inds[c-keys[0]])
		} else {
			trans = int(inds[slen])
		}
	}
eofTrans:
	s.cs = int(m.transTargs[trans])
	if a := m.transActions[trans]; a != 0 {
		m.action(s, int(a))
	}
	if m.toStateActions[s.cs] == m.ts0Action {
		s.ts = 0
	}
	s.p++
	if s.p < s.pe {
		goto resume
	}
	if s.p > s.pe {
		return s.broken
	}
testEOF:
	if s.p == eof && m.eofTrans[s.cs] > 0 {
		trans = int(m.eofTrans[s.cs]) - 1
		goto eofTrans
	}
	return s.broken
}
