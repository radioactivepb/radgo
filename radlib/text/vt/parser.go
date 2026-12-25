package vt

import (
	"bytes"
	"unicode/utf8"
)

// handler receives decoded actions from the parser.
type handler interface {
	print(r rune)
	// printASCII prints a run of printable ASCII (0x20-0x7e), as print
	// would one byte at a time.
	printASCII(run []byte)
	execute(b byte)
	csi(p *params, inter []byte, private byte, final byte)
	esc(inter []byte, final byte)
	osc(data []byte)
	dcs(data []byte)
	apc(data []byte)
	// apcLimit is how long the APC string that begins with head, its
	// first maxStr bytes, may get. Less than maxStr counts as maxStr.
	apcLimit(head []byte) int
	// apcDropped is told of an APC string that got too long, with what
	// was kept of it. apc is not called for it.
	apcDropped(head []byte)
}

type pstate uint8

const (
	stGround pstate = iota
	stEscape
	stEscapeInter
	stCSI
	stCSIIgnore
	stOSC
	stString // SOS, PM: swallowed until ST
	stDCS    // collected for sixel
	stAPC    // collected for kitty graphics
)

const maxParams = 32

// maxInter bounds the intermediate bytes of an escape or control
// sequence. Real ones have at most two; a sequence with more is ignored,
// so a stream of intermediates cannot grow memory.
const maxInter = 4

// params holds CSI parameters. Sub-parameters (colon separated) are flattened
// into the same list; colon marks which ones followed a colon.
type params struct {
	vals  [maxParams]int
	colon [maxParams]bool
	n     int
	cur   int
	have  bool
	over  bool // there were more, which are left out
}

// reset sets p back to params{}. Only what was used is cleared: every
// escape sequence comes by here, and most have one or two parameters.
func (p *params) reset() {
	for i := range min(p.n+1, maxParams) {
		p.vals[i], p.colon[i] = 0, false
	}
	p.n, p.cur, p.have, p.over = 0, 0, false, false
}

func (p *params) digit(d int) {
	if p.cur < 1<<20 {
		p.cur = p.cur*10 + d
	}
	p.have = true
}

func (p *params) next(isColon bool) {
	if p.n < maxParams {
		p.vals[p.n] = p.cur
		if p.n+1 < maxParams {
			p.colon[p.n+1] = isColon
		}
		p.n++
	} else {
		p.over = true
	}
	p.cur, p.have = 0, false
}

func (p *params) finish() {
	if p.have || p.n > 0 {
		p.next(false)
	}
}

// get returns parameter i, or def if missing or zero.
func (p *params) get(i, def int) int {
	if i >= p.n || p.vals[i] == 0 {
		return def
	}
	return p.vals[i]
}

type parser struct {
	h       handler
	state   pstate
	p       params
	inter   []byte
	private byte
	osc     []byte
	str     []byte // DCS/APC payload
	strEsc  bool   // saw ESC inside a string state, expecting '\'
	strMax  int    // how long str may get, once it has reached maxStr; 0 before
	strOver bool   // the DCS or APC outgrew that and will be dropped
	escOver bool   // the escape sequence had too many intermediates
	oscBEL  bool   // the OSC being dispatched ended with BEL, not ST
	oscOver bool   // the OSC outgrew maxOSC and will be dropped
	stop    bool   // write is to return after this step: see pictureWait
	utf8buf [utf8.UTFMax]byte
	utf8n   int
	utf8len int

	tr      *tracing // see trace.go; nil without a tracer
	unknown bool     // the handler does not know what it was given last
}

func newParser(h handler) *parser { return &parser{h: h} }

// fastPath handles what most output is made of without a step for each
// byte: runs of printable ASCII go to the handler in one call, and
// characters, controls and CSI sequences that are whole in the data given
// to write are read in one go, and REP counts rows instead of printing each
// (see rep.go). Tests turn it off to compare with a step at a time.
var fastPath = true

// write takes data apart and returns how much of it, which is less than all
// only when a handler has set stop.
func (ps *parser) write(data []byte) int {
	if ps.tr != nil {
		return ps.writeTraced(data)
	}
	for i := 0; i < len(data); {
		if ps.state == stGround && ps.utf8len == 0 && fastPath {
			if n := ps.fast(data[i:]); n > 0 {
				i += n
				continue
			}
		}
		// Image payloads are big: copy runs of plain bytes in one go.
		if (ps.state == stDCS || ps.state == stAPC) && !ps.strEsc {
			j := i
			for j < len(data) && data[j] >= 0x20 && data[j] != 0x7f {
				j++
			}
			if j > i {
				ps.addStr(data[i:j])
				i = j
				continue
			}
		}
		ps.step(data[i])
		i++
		if ps.stop {
			ps.stop = false
			return i
		}
	}
	return len(data)
}

// fast handles the start of data, which isn't empty, in the ground state.
// It returns how many bytes that was, or 0 when step has to look at them.
func (ps *parser) fast(data []byte) int {
	switch b := data[0]; {
	case b >= 0x20 && b < 0x7f:
		n := 1
		for n < len(data) && data[n] >= 0x20 && data[n] < 0x7f {
			n++
		}
		ps.h.printASCII(data[:n])
		return n
	case b == 0x1b:
		if len(data) > 2 && data[1] == '[' {
			return ps.fastCSI(data)
		}
	case b == '\n' || b == '\r':
		ps.h.execute(b)
		return 1
	case b >= 0x80:
		if r, n := utf8.DecodeRune(data); n > 1 {
			ps.h.print(r)
			return n
		}
	}
	return 0
}

// fastCSI handles the CSI sequence that data, longer than its "\x1b[",
// starts with. It returns 0, having done nothing that enterEscape doesn't
// undo, for one that goes on in the next write or has anything unusual in
// it: intermediates, controls, a private marker that isn't the first byte.
func (ps *parser) fastCSI(data []byte) int {
	ps.enterEscape()
	i, private := 2, byte(0)
	if b := data[2]; b >= '<' && b <= '?' {
		i, private = 3, b
	}
	p := &ps.p
	for ; i < len(data); i++ {
		switch b := data[i]; {
		case b >= '0' && b <= '9':
			p.digit(int(b - '0'))
		case b == ';' || b == ':':
			p.next(b == ':')
		case b >= 0x40 && b <= 0x7e:
			p.finish()
			ps.h.csi(p, ps.inter, private, b)
			ps.state = stGround
			return i + 1
		default:
			ps.state = stGround
			return 0
		}
	}
	ps.state = stGround
	return 0
}

func (ps *parser) step(b byte) {
	// Continue a multi-byte UTF-8 sequence in the ground state.
	if ps.utf8len > 0 {
		if b&0xc0 == 0x80 {
			ps.utf8buf[ps.utf8n] = b
			ps.utf8n++
			if ps.utf8n == ps.utf8len {
				r, _ := utf8.DecodeRune(ps.utf8buf[:ps.utf8n])
				ps.utf8len, ps.utf8n = 0, 0
				ps.h.print(r)
			}
			return
		}
		// Broken sequence: emit a replacement and reprocess this byte.
		ps.utf8len, ps.utf8n = 0, 0
		ps.h.print(utf8.RuneError)
	}

	// String states consume almost everything.
	switch ps.state {
	case stOSC, stString, stDCS, stAPC:
		ps.stringByte(b)
		return
	}

	// These act the same from any state.
	switch b {
	case 0x18, 0x1a: // CAN, SUB abort a sequence
		ps.state = stGround
		return
	case 0x1b:
		ps.enterEscape()
		return
	}

	if b < 0x20 || b == 0x7f {
		if b != 0x7f {
			ps.h.execute(b)
		}
		return
	}

	switch ps.state {
	case stGround:
		ps.ground(b)
	case stEscape:
		ps.escape(b)
	case stEscapeInter:
		if b >= 0x20 && b <= 0x2f {
			ps.addInter(b)
		} else {
			if !ps.escOver {
				ps.h.esc(ps.inter, b)
			}
			ps.state = stGround
		}
	case stCSI:
		ps.csiByte(b)
	case stCSIIgnore:
		if b >= 0x40 && b <= 0x7e {
			ps.state = stGround
		}
	}
}

func (ps *parser) ground(b byte) {
	switch {
	case b < 0x80:
		ps.h.print(rune(b))
	case b&0xe0 == 0xc0:
		ps.startUTF8(b, 2)
	case b&0xf0 == 0xe0:
		ps.startUTF8(b, 3)
	case b&0xf8 == 0xf0:
		ps.startUTF8(b, 4)
	default:
		ps.h.print(utf8.RuneError)
	}
}

func (ps *parser) startUTF8(b byte, n int) {
	ps.utf8buf[0] = b
	ps.utf8n, ps.utf8len = 1, n
}

func (ps *parser) enterEscape() {
	ps.state = stEscape
	ps.inter = ps.inter[:0]
	ps.escOver = false
	ps.p.reset()
	ps.private = 0
}

// addInter collects an intermediate byte, up to maxInter of them.
func (ps *parser) addInter(b byte) {
	if len(ps.inter) < maxInter {
		ps.inter = append(ps.inter, b)
	} else {
		ps.escOver = true
	}
}

func (ps *parser) escape(b byte) {
	switch {
	case b == '[':
		ps.state = stCSI
	case b == ']':
		ps.state = stOSC
		ps.osc = ps.osc[:0]
		ps.oscOver = false
		ps.strEsc = false
	case b == 'P' || b == '_':
		ps.state = stDCS
		if b == '_' {
			ps.state = stAPC
		}
		ps.str = ps.str[:0]
		ps.strEsc = false
		ps.strOver, ps.strMax = false, 0
	case b == 'X' || b == '^':
		ps.state = stString
		ps.strEsc = false
	case b >= 0x20 && b <= 0x2f:
		ps.addInter(b)
		ps.state = stEscapeInter
	default:
		ps.h.esc(nil, b)
		ps.state = stGround
	}
}

func (ps *parser) csiByte(b byte) {
	switch {
	case b >= '0' && b <= '9':
		ps.p.digit(int(b - '0'))
	case b == ';':
		ps.p.next(false)
	case b == ':':
		ps.p.next(true)
	case b >= '<' && b <= '?':
		if ps.p.n == 0 && !ps.p.have && ps.private == 0 {
			ps.private = b
		} else {
			ps.state = stCSIIgnore
		}
	case b >= 0x20 && b <= 0x2f:
		if len(ps.inter) < maxInter {
			ps.inter = append(ps.inter, b)
		} else {
			ps.state = stCSIIgnore
		}
	case b >= 0x40 && b <= 0x7e:
		ps.p.finish()
		ps.h.csi(&ps.p, ps.inter, ps.private, b)
		ps.state = stGround
	default:
		ps.state = stCSIIgnore
	}
}

const (
	// An OSC is usually tiny, but OSC 52 carries clipboard text. One that
	// grows past this is dropped whole: half a clipboard is worse than none.
	// One with an iTerm2 image may be as long as maxStr.
	maxOSC = 8 << 20
	// A DCS or APC (an image) can be large. One that grows past this is
	// dropped whole too: a cut-off image or query means nothing. It is
	// room for an image payload of maxPayload, base64 encoded, and its
	// control data. Only an image that says it needs more gets more: see
	// Screen.apcLimit.
	maxStr = (maxPayload+2)/3*4 + maxKittyCtrl

	// Buffers bigger than these are let go once their string ends, so a
	// screen doesn't hold on to its biggest image or clipboard forever.
	keepOSC = 64 << 10
	keepStr = 1 << 20
)

// itermFilePrefix starts an OSC with an iTerm2 image in it.
var itermFilePrefix = []byte("1337;File=")

// release drops the string buffers if a big string grew them. The
// handlers copy what they keep, so nothing refers to them.
func (ps *parser) release() {
	if cap(ps.osc) > keepOSC {
		ps.osc = nil
	}
	if cap(ps.str) > keepStr {
		ps.str = nil
	}
}

// addStr adds to a DCS or APC string. One that gets too long is let go of
// at once: it will be dropped, and may never end.
func (ps *parser) addStr(b []byte) {
	if ps.strOver {
		return
	}
	if ps.strMax == 0 {
		n := max(min(maxStr-len(ps.str), len(b)), 0)
		ps.str = append(ps.str, b[:n]...)
		if b = b[n:]; len(b) == 0 {
			return
		}
		ps.strMax = maxStr
		if ps.state == stAPC {
			ps.strMax = max(maxStr, ps.h.apcLimit(ps.str))
		}
	}
	if len(b) > ps.strMax-len(ps.str) {
		if ps.state == stAPC {
			ps.h.apcDropped(ps.str)
		}
		ps.str, ps.strOver = nil, true
		return
	}
	ps.str = append(ps.str, b...)
}

func (ps *parser) stringByte(b byte) {
	if ps.strEsc {
		ps.strEsc = false
		if b == '\\' {
			ps.endString(false)
			return
		}
		// ESC followed by something else: abort the string, start an escape.
		ps.state = stGround
		ps.release()
		ps.enterEscape()
		ps.step(b)
		return
	}
	switch b {
	case 0x07: // BEL terminates OSC (xterm extension)
		if ps.state == stOSC {
			ps.endString(true)
		}
	case 0x1b:
		ps.strEsc = true
	case 0x18, 0x1a:
		ps.state = stGround
		ps.release()
	default:
		switch ps.state {
		case stOSC:
			if b < 0x20 && b != '\t' {
				// xterm drops other controls inside an OSC string. A tab
				// is kept so notification text keeps its word breaks;
				// each user of the string cleans it for its own needs.
				return
			}
			switch {
			case ps.oscOver:
			case len(ps.osc) < maxOSC || len(ps.osc) < maxStr && bytes.HasPrefix(ps.osc, itermFilePrefix):
				ps.osc = append(ps.osc, b)
			default:
				ps.oscOver, ps.osc = true, nil
			}
		case stDCS, stAPC:
			ps.addStr([]byte{b})
		}
	}
}

func (ps *parser) endString(bel bool) {
	switch ps.state {
	case stOSC:
		ps.oscBEL = bel
		if !ps.oscOver {
			ps.h.osc(ps.osc)
		}
	case stDCS:
		if !ps.strOver {
			ps.h.dcs(ps.str)
		}
	case stAPC:
		if !ps.strOver {
			ps.h.apc(ps.str)
		}
	}
	ps.state = stGround
	ps.release()
}
