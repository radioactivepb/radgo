package vt

import (
	"slices"
	"strconv"
	"time"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/text/vt/keys"
	"git.radon.win/radon/radgo/radlib/unicode/segment"
)

// Control functions: C0 controls, ESC, CSI and OSC sequences, modes,
// scrolling, erasing and SGR.

func (s *Screen) execute(b byte) {
	s.control(b)
	if s.sized.any {
		s.settleX()
	}
}

func (s *Screen) control(b byte) {
	s.gb = segment.GraphemePlain // a control ends the cluster before it
	if b == '\r' {
		s.rowTurns()
	}
	s.lastAtEdge = false
	resized := s.edit.step == stepResized
	s.breakStep(b)
	switch b {
	case 0x07: // BEL
		s.bell = true
	case 0x08: // BS
		if s.cur.x > 0 && s.cur.x != s.left {
			s.cur.x--
		}
		s.cur.wrapNext = false
	case 0x09: // HT
		s.tabForward(1)
	case 0x0a, 0x0b, 0x0c: // LF, VT, FF
		s.promptLFs++
		s.backTo.set = false
		if d := &s.prompt; d.set {
			d.first = false
			if d.lfs++; d.lfs > d.own && !d.moved {
				// Not the prompt's own: see promptDraw.moved. What the
				// shell drew is all there, so what is held is decided.
				d.moved = true
				s.settleHeld(true)
				if !s.pasteSeen {
					s.copies = nil // for all that is known, a command runs: see atPrompt
				}
				if s.edit.step != 2 || !s.atReadline() || !s.inEdit(s.edit.at) {
					s.settleCleared(0) // or it waits for what comes: see editDraws
				}
			}
		}
		if resized {
			s.toLineEnd()
		}
		if s.cutLine != nil {
			s.endCutLine()
		}
		s.index()
		if d := &s.prompt; d.moved {
			d.before, d.after = d.after, Pos{Line: s.hist.total + int64(s.cur.y)}
		}
		s.cur.wrapNext = false
		if s.modes.Newline {
			s.carriageReturn()
		}
	case 0x0d: // CR
		s.unended()
		s.carriageReturn()
	case 0x0e: // SO: use G1
		s.cur.gl = 1
	case 0x0f: // SI: use G0
		s.cur.gl = 0
	case 0x00: // NUL is only padding
	default:
		s.unknown()
	}
}

// tabForward goes to the nth tab stop from here. A pending wrap stays, as in
// xterm: a tab after a full row must not have the next character replace the
// row's last one.
func (s *Screen) tabForward(n int) {
	for edge := s.edge(); n > 0 && s.cur.x < edge; n-- {
		x := s.cur.x + 1
		for x < edge && !s.tabs[x] {
			x++
		}
		s.cur.x = x
	}
}

func (s *Screen) tabBackward(n int) {
	for first := s.originX(); n > 0 && s.cur.x > first; n-- {
		x := s.cur.x - 1
		for x > first && !s.tabs[x] {
			x--
		}
		s.cur.x = x
	}
	s.cur.wrapNext = false
}

// index moves the cursor down one line, scrolling at the region bottom.
// Left or right of the margins it stays there.
func (s *Screen) index() {
	s.cur.wrapNext = false
	if s.cur.y == s.bot {
		if s.inColumns() {
			s.scrollUpColumns(s.top, s.bot, 1)
		}
	} else if s.cur.y < s.rows-1 {
		s.cur.y++
	}
}

// indexN moves the cursor down n lines, as index does n times, but looks at
// the images once. One taller than a row that leaves the scroll region
// goes on with the lines; line by line it stops above the region.
func (s *Screen) indexN(n int) {
	if s.cur.y > s.bot {
		s.cur.y = min(s.cur.y+n, s.rows-1)
		return
	}
	down := min(n, s.bot-s.cur.y)
	s.cur.y += down
	n -= down
	if s.top > 0 || s.buf != s.primary || s.margined() {
		if n > 0 && s.inColumns() {
			s.scrollUpColumns(s.top, s.bot, n)
		}
		return
	}
	s.holdBelow(s.bot, n)
	for n > 0 { // every row goes into the history
		k := min(n, s.bot-s.top+1)
		s.scrollRows(s.top, s.bot, k)
		n -= k
	}
}

// holdBelow keeps the images below row bot of the main screen where they
// are while n lines above them go into the history, which shifts the line
// numbers. Those that are only partly below it stay too.
func (s *Screen) holdBelow(bot, n int) {
	if bot >= s.rows-1 || n <= 0 {
		return
	}
	base := s.hist.total
	s.gfx.empty = emptyRows{}
	for _, p := range s.gfx.placements {
		if r := p.line - base; !p.alt && r+int64(p.Rows)-1 > int64(bot) && r < int64(s.rows) {
			p.line += int64(n)
		}
	}
}

func (s *Screen) reverseIndex() {
	s.prompt.turn.set = false
	s.cur.wrapNext = false
	if s.cur.y == s.top {
		if s.inColumns() {
			s.scrollDownColumns(s.top, s.bot, 1)
		}
	} else if s.cur.y > 0 {
		s.cur.y--
	}
}

func (s *Screen) scrollUp(top, bot, n int) {
	if top == 0 && s.buf == s.primary {
		s.holdBelow(bot, min(n, bot-top+1))
	}
	s.scrollRows(top, bot, n)
}

// scrollRows is scrollUp without holdBelow.
func (s *Screen) scrollRows(top, bot, n int) {
	if s.rep.on && top == 0 && s.buf == s.primary && (s.rep.in || !s.rep.live) {
		s.repaintScrolls(min(n, bot-top+1))
	}
	up := n // images can be taller than the region
	n = min(n, bot-top+1)
	lines := s.buf.lines
	if s.sized.any {
		defer func() {
			s.unjoinWide(top)
			s.unjoinWide(bot + 1)
		}()
		s.splitSized(bot+1, 0, s.cols-1)
		if top > 0 || s.buf != s.primary {
			s.splitSized(top, 0, s.cols-1)
			s.splitSized(top+n, 0, s.cols-1)
		}
	}
	if top == 0 && s.buf == s.primary {
		// Lines going into history are kept; lines falling out of it
		// come back as the new blank lines.
		b := blank(s.cur.style)
		if n == 1 {
			// The common case: one line, without a slice of spares. Only
			// the part before its trailing blanks needs blanking when
			// those are the blank wanted.
			l := s.hist.push(lines[0])
			s.scrolled++
			copy(lines[top:], lines[top+1:bot+1])
			if len(l) == s.cols && l[len(l)-1] == b {
				lines[bot] = reuseLine(l[:s.hist.fillFrom], s.hist.fillFrom, s.cur.style)[:s.cols]
			} else {
				lines[bot] = reuseLine(l, s.cols, s.cur.style)
			}
		} else {
			var spare [][]Cell
			for y := 0; y < n; y++ {
				if old := s.hist.push(lines[y]); old != nil {
					spare = append(spare, old)
				}
			}
			s.scrolled += n
			copy(lines[top:], lines[top+n:bot+1])
			for y := bot - n + 1; y <= bot; y++ {
				var l []Cell
				if len(spare) > 0 {
					l, spare = spare[0], spare[1:]
				}
				lines[y] = reuseLine(l, s.cols, s.cur.style)
			}
		}
	} else {
		s.shiftPlacements(top, bot, -up)
		rotate(lines[top:bot+1], n)
		for y := bot - n + 1; y <= bot; y++ {
			lines[y] = reuseLine(lines[y], s.cols, s.cur.style)
		}
	}
	if top == 0 && bot == s.rows-1 && n < s.rows {
		// The whole screen moved up: so do the rows that changed, and
		// the front end can move what it drew rather than draw it again
		// (see Shifted).
		copy(s.dirty, s.dirty[n:])
		for y := s.rows - n; y < s.rows; y++ {
			s.dirty[y] = true
		}
		s.shift += n
		return
	}
	for y := top; y <= bot; y++ {
		s.dirty[y] = true
	}
}

func (s *Screen) scrollDown(top, bot, n int) {
	n = min(n, bot-top+1)
	if s.sized.any {
		defer s.unjoinWide(bot + 1)
		s.splitSized(top, 0, s.cols-1)
		if bot < s.rows-1 { // over the edge of the screen they can go in part
			s.splitSized(bot+1-n, 0, s.cols-1)
			s.splitSized(bot+1, 0, s.cols-1)
		}
	}
	lines := s.buf.lines
	s.shiftPlacements(top, bot, n)
	rotate(lines[top:bot+1], bot-top+1-n)
	for y := top; y < top+n; y++ {
		lines[y] = reuseLine(lines[y], s.cols, s.cur.style)
	}
	for y := top; y <= bot; y++ {
		s.dirty[y] = true
	}
}

func (s *Screen) esc(inter []byte, final byte) {
	s.escape(inter, final)
	if s.sized.any {
		s.settleX()
	}
}

func (s *Screen) escape(inter []byte, final byte) {
	if len(inter) == 0 { // not a choice of character set, which is style
		s.edit.step, s.edit.start, s.edit.back, s.edit.erased, s.edit.home = 0, false, false, false, false
	}
	if len(inter) > 0 {
		switch {
		case len(inter) == 1 && inter[0] >= '(' && inter[0] <= '+':
			// Designate G0 to G3 (ESC ( ) * +). Only DEC Special Graphics
			// differs from ASCII here; national sets (ESC ( A ...) are
			// treated as ASCII.
			cs := charsetASCII
			if final == '0' {
				cs = charsetDECGraphics
			}
			s.cur.charset[inter[0]-'('] = cs
		case inter[0] == '#' && final == '8':
			// DECALN fills the screen with E.
			for y := range s.buf.lines {
				for x := range s.buf.lines[y] {
					s.buf.lines[y][x] = Cell{Rune: 'E', Width: 1}
				}
			}
			// It also resets the margins and homes the cursor.
			s.top, s.bot = 0, s.rows-1
			s.resetColumns()
			s.cur.x, s.cur.y, s.cur.wrapNext = 0, 0, false
			s.markAllDirty()
		case len(inter) == 1 && inter[0] == '#' && final >= '3' && final <= '6':
			s.setLineSize([...]LineSize{LineTallTop, LineTallBottom, LineNormal, LineWide}[final-'3'])
		case len(inter) == 1 && (inter[0] == ' ' && final == 'F' || inter[0] == '%' && final == 'G'):
			// 7-bit controls and UTF-8: as it is anyway.
		default: // 96-character sets and so on
			s.unknown()
		}
		return
	}
	switch final {
	case '7':
		s.saveCursor()
	case '8':
		s.restoreCursor()
	case '6': // DECBI
		s.backIndex()
	case '9': // DECFI
		s.forwardIndex()
	case 'D':
		s.index()
	case 'E':
		s.index()
		s.carriageReturn()
	case 'M':
		s.reverseIndex()
	case 'H':
		s.tabs[s.cur.x] = true
	case 'c':
		s.reset()
	case 'N': // SS2: the next character from G2
		s.cur.ss = 2
	case 'O': // SS3: from G3
		s.cur.ss = 3
	case 'n': // LS2: G2 in use
		s.cur.gl = 2
	case 'o': // LS3
		s.cur.gl = 3
	case '=':
		s.modes.AppKeypad = true // DECKPAM
	case '>':
		s.modes.AppKeypad = false // DECKPNM
	case '\\': // the end of a string that has been cut short
	default:
		s.unknown()
	}
}

func (s *Screen) saveCursor() {
	s.repaintSettle()
	s.buf.saved = s.cur
}

func (s *Screen) restoreCursor() {
	s.cur = s.buf.saved
	s.prompt.turn.set = false
	s.cur.x = clamp(s.cur.x, 0, s.cols-1)
	s.cur.y = clamp(s.cur.y, 0, s.rows-1)
	if s.cur.origin {
		// The region and the margins can be others than when it was saved.
		x := s.cur.x
		s.cur.x = clamp(x, s.left, s.right)
		s.cur.y = clamp(s.cur.y, s.top, s.bot)
		s.cur.wrapNext = s.cur.wrapNext && s.cur.x == x
	}
}

// maxTitles bounds the title stack, as in xterm.
const maxTitles = 10

// maxTitle bounds a window title in bytes.
const maxTitle = 4096

// cleanTitle makes a window title from what a program sent: valid UTF-8
// with no C0 or C1 controls, at most maxTitle bytes and never cut inside a
// character. The title goes to the compositor, the tab bar, the session
// file and the screen reader, none of which should see raw bytes.
func cleanTitle(b []byte) string {
	out := make([]byte, 0, min(len(b), maxTitle))
	for i := 0; i < len(b); {
		r, size := utf8.DecodeRune(b[i:])
		i += size
		if r == utf8.RuneError && size <= 1 {
			r, size = utf8.RuneError, 3
		}
		if isControlRune(r) {
			continue
		}
		if len(out)+size > maxTitle {
			break
		}
		out = utf8.AppendRune(out, r)
	}
	return string(out)
}

func (s *Screen) osc(data []byte) {
	// OSC Ps ; Pt
	i := 0
	for i < len(data) && data[i] != ';' {
		i++
	}
	if i >= len(data) {
		// Resets may come without arguments.
		switch c := string(data); c {
		case "104", "110", "111", "112", "117", "119":
			n, _ := strconv.Atoi(c)
			s.oscResetColor(n, nil)
		case "30001": // kitty: push the colours
			s.pushColors(0)
		case "30101": // kitty: pop them
			s.popColors(0)
		default:
			s.unknown()
		}
		return
	}
	switch string(data[:i]) {
	case "0", "2":
		s.title = cleanTitle(data[i+1:])
	case "7":
		s.oscCwd(data[i+1:])
	case "133":
		s.oscPrompt(data[i+1:])
	case "8":
		s.oscLink(data[i+1:])
	case "52":
		s.oscClipboard(data[i+1:])
	case "4":
		s.oscColor(4, data[i+1:])
	case "10":
		s.oscColor(10, data[i+1:])
	case "11":
		s.oscColor(11, data[i+1:])
	case "12":
		s.oscColor(12, data[i+1:])
	case "17":
		s.oscColor(17, data[i+1:])
	case "19":
		s.oscColor(19, data[i+1:])
	case "5":
		s.oscSpecialColor(data[i+1:])
	case "13", "14":
		n, _ := strconv.Atoi(string(data[:i]))
		s.oscPointerColor(n, data[i+1:])
	case "21":
		s.osc21(data[i+1:])
	case "104", "110", "111", "112", "117", "119":
		n, _ := strconv.Atoi(string(data[:i]))
		s.oscResetColor(n, data[i+1:])
	case "9":
		s.osc9(data[i+1:])
	case "777":
		s.osc777(data[i+1:])
	case "99":
		s.osc99(data[i+1:])
	case "22":
		s.osc22(data[i+1:])
	case "1337":
		s.osc1337(data[i+1:])
	case "66":
		s.oscTextSize(data[i+1:])
	default:
		s.unknown()
	}
}

// moveTo positions the cursor, honouring origin mode.
func (s *Screen) moveTo(x, y int) {
	minY, maxY := 0, s.rows-1
	if s.cur.origin {
		y += s.top
		minY, maxY = s.top, s.bot
	}
	s.cur.y = clamp(y, minY, maxY)
	s.prompt.turn.set = false
	s.moveToColumn(x)
}

func (s *Screen) csi(p *params, inter []byte, private byte, final byte) {
	s.sequence(p, inter, private, final)
	if s.sized.any {
		s.settleX()
	}
}

func (s *Screen) sequence(p *params, inter []byte, private byte, final byte) {
	afterCRLF := s.edit.step == 2
	if final != 'm' {
		s.edit.step, s.edit.start = 0, false
		s.edit.back = s.edit.back && (final == 'A' || final == 'J' || final == 'K')
		s.bashHomes(final == 'H' && private == 0 && p.get(0, 1) == 1 && p.get(1, 1) == 1, final == 'J')
		s.edit.erased = s.edit.erased && s.edit.back
	}
	if s.rep.in {
		s.repaintAtBottom()
	}
	if private == '?' {
		if len(inter) > 0 && (final != 'p' || inter[0] != '$' || len(inter) > 1) {
			s.unknown()
			return
		}
		switch final {
		case 'h':
			s.setPrivateModes(p, true)
		case 'l':
			s.setPrivateModes(p, false)
		case 'S':
			s.smGraphics(p)
		case 'J': // DECSED
			s.selectiveEraseDisplay(p.get(0, 0))
		case 'K': // DECSEL
			s.selectiveEraseLine(p.get(0, 0))
		case 'm': // XTQMODKEYS
			s.queryModKeys(p)
		case 'W': // DECST8C
			if p.get(0, 0) != 5 {
				s.unknown()
				return
			}
			s.resetTabs()
		case 'n':
			switch p.get(0, 0) {
			case 15: // printer: none
				s.send("\x1b[?13n")
			case 25: // user-defined keys: unlocked
				s.send("\x1b[?20n")
			case 26: // keyboard: North American, ready, LK201
				s.send("\x1b[?27;1;0;0n")
			case 996:
				s.reportColorScheme()
			case 6: // DECXCPR: the cursor position, with the page
				y := s.cur.y
				if s.cur.origin {
					y -= s.top
				}
				s.send("\x1b[?" + strconv.Itoa(y+1) + ";" + strconv.Itoa(s.cur.x-s.originX()+1) + ";1R")
			default:
				s.unknown()
			}
		case 's': // XTSAVE
			s.xtsave(p)
		case 'r': // XTRESTORE
			s.xtrestore(p)
		case 'p': // DECRQM
			if len(inter) == 0 {
				s.unknown()
				return
			}
			s.reportMode(p.get(0, 0), true)
		case 'u': // kitty keyboard protocol: report the flags
			s.kittyKeyboard(p, private)
		default:
			s.unknown()
		}
		return
	}
	if private == '=' && final == 'c' && len(inter) == 0 && p.get(0, 0) == 0 {
		s.send("\x1bP!|00000000\x1b\\") // DA3: the unit ID
		return
	}
	if (private == '<' || private == '=') && final == 'u' && len(inter) == 0 {
		s.kittyKeyboard(p, private)
		return
	}
	if private == '>' {
		switch {
		case final == 'u' && len(inter) == 0:
			s.kittyKeyboard(p, private)
		case (final == 'm' || final == 'n') && len(inter) == 0:
			s.modifyOtherKeys(p, final)
		case final == 'c' && p.get(0, 0) == 0:
			s.send("\x1b[>0;10;1c")
		case final == 'q' && len(inter) == 0 && p.get(0, 0) == 0: // XTVERSION
			s.send("\x1bP>|", s.version, "\x1b\\")
		default:
			s.unknown()
		}
		return
	}
	if private == 0 && len(inter) == 1 && inter[0] == '!' && final == 'p' {
		s.softReset()
		return
	}
	if private == 0 && len(inter) == 1 && inter[0] == '#' {
		switch final {
		case 'P': // XTPUSHCOLORS
			s.pushColors(p.get(0, 0))
		case 'Q': // XTPOPCOLORS
			s.popColors(p.get(0, 0))
		case 'R': // XTREPORTCOLORS
			s.send("\x1b[" + strconv.Itoa(len(s.colorStack)) + ";" + strconv.Itoa(len(s.colorStack)) + "#Q")
		default:
			s.unknown()
		}
		return
	}
	if private == 0 && len(inter) == 1 && inter[0] == '$' {
		if final == 'p' {
			s.reportMode(p.get(0, 0), false) // DECRQM for ANSI modes
		} else if !s.rectangle(p, final) {
			s.unknown()
		}
		return
	}
	if private == 0 && len(inter) == 1 && inter[0] == '*' && final == 'x' {
		s.selectExtent(p.get(0, 0))
		return
	}
	if private == 0 && len(inter) == 1 && inter[0] == ' ' {
		switch final {
		case 'q':
			s.decscusr(p.get(0, 0))
		case '@': // SL
			s.scrollSideways(s.left, -p.get(0, 1))
		case 'A': // SR
			s.scrollSideways(s.left, p.get(0, 1))
		case 'k': // SCP
			if v := p.get(0, 0); s.bidi.on && v <= 2 {
				m := *s.bidiMode()
				m.rtl = v == 2
				s.setBidiMode(m)
				return
			}
			s.unknown()
		default:
			s.unknown()
		}
		return
	}
	if private == 0 && len(inter) == 1 && inter[0] == '\'' {
		switch final {
		case '}': // DECIC
			s.scrollSideways(s.cur.x, p.get(0, 1))
		case '~': // DECDC
			s.scrollSideways(s.cur.x, -p.get(0, 1))
		default:
			s.unknown()
		}
		return
	}
	if private == 0 && len(inter) == 1 && inter[0] == '"' && final == 'q' { // DECSCA
		if p.get(0, 0) == 1 {
			s.cur.style.Attr |= AttrProtected
		} else {
			s.cur.style.Attr &^= AttrProtected
		}
		return
	}
	if private != 0 || len(inter) > 0 {
		s.unknown()
		return
	}

	switch final {
	case '@': // ICH
		s.insertBlanks(p.get(0, 1))
	case 'A', 'k': // CUU
		s.cursorUp(p.get(0, 1))
		s.cur.wrapNext = false
	case 'B', 'e': // CUD, VPR
		s.cur.y = clamp(s.cur.y+p.get(0, 1), 0, s.lowerBound())
		s.cur.wrapNext = false
	case 'C': // CUF
		if s.cur.x == 0 {
			s.drawnWider(p.get(0, 1))
		}
		s.cur.x = min(s.cur.x+p.get(0, 1), s.edge())
		s.cur.wrapNext = false
	case 'a': // HPR
		s.moveToColumn(s.cur.x - s.originX() + p.get(0, 1))
	case 'D', 'j': // CUB
		first := 0
		if s.cur.x >= s.left {
			first = s.left
		}
		s.cur.x = max(s.cur.x-p.get(0, 1), first)
		s.cur.wrapNext = false
	case 'E': // CNL
		s.cur.y = clamp(s.cur.y+p.get(0, 1), 0, s.lowerBound())
		s.carriageReturn()
	case 'F': // CPL
		s.cursorUp(p.get(0, 1))
		s.carriageReturn()
	case 'G', '`': // CHA, HPA
		s.moveToColumn(p.get(0, 1) - 1)
	case 'H', 'f': // CUP
		if home := p.get(0, 1) == 1 && p.get(1, 1) == 1; !s.repaints {
		} else if s.buf == s.primary {
			s.above.again = true
			if s.pend.armed && !home {
				s.redrawResize() // not a repaint: see switchScreen
			}
			if s.pend.set || s.rep.on {
				if !home && s.pend.set && s.pend.home && s.cur.y == 0 && s.cur.x > 0 {
					s.repaintFirstRow() // it was filled with blanks, not erased
				}
				s.repaintAddress(home)
			}
		} else if s.pend.set && home {
			s.redrawResize()
		}
		s.moveTo(p.get(1, 1)-1, p.get(0, 1)-1)
		if s.rep.begun && s.buf == s.primary && (s.cur.x > 0 || s.cur.y > 0) {
			s.repaintSent()
		}
	case 'I': // CHT
		s.tabForward(p.get(0, 1))
	case 'Z': // CBT
		s.tabBackward(p.get(0, 1))
	case 'J':
		s.eraseDisplay(p.get(0, 0))
		if m := p.get(0, 0); m == 0 || m == 2 {
			s.editErases(false)
		}
	case 'K':
		if s.edit.back && p.get(0, 0) == 0 {
			s.bashErases()
		}
		s.eraseLine(p.get(0, 0))
		if p.get(0, 0) == 0 {
			if afterCRLF && s.shell == ShellZsh {
				s.zshClearRow()
			}
			s.editErases(true)
		}
	case 'L': // IL
		if s.cur.y >= s.top && s.cur.y <= s.bot && s.inColumns() {
			s.scrollDownColumns(s.cur.y, s.bot, p.get(0, 1))
			s.cur.x, s.cur.wrapNext = s.left, false
		}
	case 'M': // DL
		if s.cur.y >= s.top && s.cur.y <= s.bot && s.inColumns() {
			s.scrollUpColumns(s.cur.y, s.bot, p.get(0, 1))
			if s.sized.any && s.cur.y == 0 {
				// The rows went into the history. What is left of their
				// blocks was to be deleted with them.
				s.splitSized(0, 0, s.cols-1)
			}
			s.cur.x, s.cur.wrapNext = s.left, false
		}
	case 'P': // DCH
		s.deleteChars(p.get(0, 1))
	case 'T': // SD
		s.scrollDownColumns(s.top, s.bot, p.get(0, 1))
	case 'X': // ECH
		n := min(p.get(0, 1), s.rowCols(s.cur.y)-s.cur.x)
		for i := 0; i < n; i++ {
			s.setCell(s.cur.x+i, s.cur.y, blank(s.cur.style))
		}
		s.cur.wrapNext = false
	case 'b': // REP
		if s.lastRune != 0 {
			s.repeat(min(p.get(0, 1), 65535))
		}
	case 'c': // DA: VT220 with ANSI colour, rectangles and, if there are pictures, sixel graphics
		if p.get(0, 0) != 0 {
			s.unknown()
			return
		}
		if s.noPictures {
			s.send("\x1b[?62;21;22;28c")
			return
		}
		s.send("\x1b[?62;4;21;22;28c")
	case 't': // window operations: size reports and the title stack
		switch p.get(0, 0) {
		case 22: // push the title (0 both, 2 the window title; 1 the icon name is ignored)
			if w := p.get(1, 0); w == 0 || w == 2 {
				if len(s.titles) == maxTitles {
					s.titles = s.titles[1:]
				}
				s.titles = append(s.titles, s.title)
			}
		case 23: // pop it
			if w := p.get(1, 0); (w == 0 || w == 2) && len(s.titles) > 0 {
				s.title = s.titles[len(s.titles)-1]
				s.titles = s.titles[:len(s.titles)-1]
			}
		case 14: // text area in pixels
			s.send("\x1b[4;" + strconv.Itoa(s.rows*s.cellH) + ";" + strconv.Itoa(s.cols*s.cellW) + "t")
		case 16: // cell in pixels
			s.send("\x1b[6;" + strconv.Itoa(s.cellH) + ";" + strconv.Itoa(s.cellW) + "t")
		case 18: // text area in cells
			s.send("\x1b[8;" + strconv.Itoa(s.rows) + ";" + strconv.Itoa(s.cols) + "t")
		case 19: // the screen in cells: the window is all the screen knows of
			s.send("\x1b[9;" + strconv.Itoa(s.rows) + ";" + strconv.Itoa(s.cols) + "t")
		default:
			s.unknown()
		}
	case 'S': // SU
		s.scrollUpColumns(s.top, s.bot, p.get(0, 1))
	case 'd': // VPA
		s.moveTo(s.cur.x-s.originX(), p.get(0, 1)-1)
	case 'g': // TBC
		switch p.get(0, 0) {
		case 0:
			s.tabs[s.cur.x] = false
		case 3:
			for i := range s.tabs {
				s.tabs[i] = false
			}
			s.noTabs = true
		default:
			s.unknown()
		}
	case 'h', 'l':
		other := 0
		for i := 0; i < p.n; i++ {
			switch p.vals[i] {
			case 4:
				s.insert = final == 'h'
			case 8: // BDSM
				if !s.bidi.on {
					other++
					continue
				}
				m := *s.bidiMode()
				m.explicit = final == 'l'
				s.setBidiMode(m)
			case 20: // LNM
				s.modes.Newline = final == 'h'
			default:
				other++
			}
		}
		if other == p.n {
			s.unknown()
		}
	case 'm':
		s.sgr(p)
	case 'n': // DSR
		switch p.get(0, 0) {
		case 5:
			s.send("\x1b[0n")
		case 6:
			y := s.cur.y
			if s.cur.origin {
				y -= s.top
			}
			s.send("\x1b[" + strconv.Itoa(y+1) + ";" + strconv.Itoa(s.cur.x-s.originX()+1) + "R")
		default:
			s.unknown()
		}
	case 'r': // DECSTBM
		top := p.get(0, 1) - 1
		bot := min(p.get(1, s.rows), s.rows) - 1 // xterm clamps the bottom
		if top < bot {
			s.top, s.bot = top, bot
			s.moveTo(0, 0)
		}
	case 's': // DECSLRM in mode 69, and else SCOSC
		if s.leftRight {
			s.setLeftRight(p)
		} else {
			s.saveCursor()
		}
	case 'u':
		s.restoreCursor()
	default:
		s.unknown()
	}
}

func (s *Screen) upperBound() int {
	if s.cur.y >= s.top {
		return s.top
	}
	return 0
}

func (s *Screen) lowerBound() int {
	if s.cur.y <= s.bot {
		return s.bot
	}
	return s.rows - 1
}

// send writes a reply to the program. parts alternate between text the
// terminal chose (even indices) and text taken from the program's request
// or from anything else outside the terminal's control (odd indices), such
// as an echoed name or an error message. The variable parts lose every
// control character (C0, DEL, C1) and invalid UTF-8, so a request can never
// make a reply carry a newline, an ESC or a string terminator: the reply
// arrives at the pty as if typed, and at a shell prompt a newline would run
// whatever followed it. Every reply goes through here, so no new reply can
// reopen that.
func (s *Screen) send(parts ...string) {
	if s.reply == nil {
		return
	}
	n := 0
	for _, p := range parts {
		n += len(p)
	}
	b := make([]byte, 0, n)
	for i, p := range parts {
		if i%2 == 0 {
			b = append(b, p...)
		} else {
			b = appendReplySafe(b, p)
		}
	}
	s.reply(b)
}

// appendReplySafe appends v without control characters or invalid UTF-8.
func appendReplySafe(b []byte, v string) []byte {
	for i := 0; i < len(v); {
		r, size := utf8.DecodeRuneInString(v[i:])
		if (r != utf8.RuneError || size > 1) && !isControlRune(r) {
			b = append(b, v[i:i+size]...)
		}
		i += size
	}
	return b
}

// isControlRune reports whether r is a C0 or C1 control or DEL.
func isControlRune(r rune) bool { return r < 0x20 || (r >= 0x7f && r < 0xa0) }

func (s *Screen) setPrivateModes(p *params, on bool) {
	other := 0
	for i := 0; i < p.n; i++ {
		switch p.vals[i] {
		case 1:
			s.modes.AppCursor = on
		case 66:
			s.modes.AppKeypad = on
		case 6:
			s.cur.origin = on
			s.moveTo(0, 0)
		case 69: // DECLRMM
			s.leftRight = on
			if on {
				s.normalLines()
			}
			if !on {
				s.resetColumns()
			}
		case 2501:
			if !s.bidi.on {
				other++
				continue
			}
			m := *s.bidiMode()
			m.auto = on
			s.setBidiMode(m)
		case 7:
			s.autowrap = on
			if !on {
				s.cur.wrapNext = false
			}
		case 5: // DECSCNM
			if s.modes.ReverseVideo != on {
				s.modes.ReverseVideo = on
				s.markAllDirty()
			}
		case 9: // X10 mouse
			if on {
				s.modes.Mouse = MousePress
			} else if s.modes.Mouse == MousePress {
				s.modes.Mouse = MouseOff
			}
		case 25:
			s.modes.CursorVisible = on
		case 12: // AT&T 610: cursor blinking
			s.look.blink = map[bool]int8{true: 1, false: -1}[on]
			s.applyCursorLook()
		case 47:
			s.switchScreen(on, false, false)
		case 1047:
			s.switchScreen(on, false, !on)
		case 1048:
			if on {
				s.saveCursor()
			} else {
				s.restoreCursor()
			}
		case 1049:
			// xterm clears only on the way in. Doing it on the way out too
			// lets go of the program's images.
			s.switchScreen(on, true, true)
		case 2004:
			s.modes.BracketedPaste = on
			if on && s.buf == s.primary {
				s.pasteSeen = true
				if d := &s.prompt; d.set && s.shell == ShellZsh && s.cur.x != 0 {
					// zsh turns it on when it has drawn its prompt: the
					// line breaks since the erase it started with are
					// the prompt's own.
					s.promptOwn = s.promptLFs
					d.own = s.promptOwn
					d.moved = d.lfs > d.own
				} else if s.cur.x != 0 {
					s.promptOwn = s.promptLFs
				}
			}
			if on && s.cur.x == 0 && s.buf == s.primary && !s.prompt.set {
				// bash turns it on just before it prints its prompt.
				s.promptStarts(false)
				s.prompt.guessed = true
				s.editStarts()
			}
			if !on {
				s.pasteEnds()
			}
		case 1000, 1002, 1003:
			mode := map[int]MouseMode{1000: MouseClick, 1002: MouseDrag, 1003: MouseMotion}[p.vals[i]]
			if on {
				s.modes.Mouse = mode
			} else if s.modes.Mouse == mode {
				s.modes.Mouse = MouseOff
			}
		case 1004:
			s.modes.FocusReport = on
		case 1005, 1006, 1015, 1016:
			enc := map[int]keys.MouseFormat{1005: keys.FormatUTF8, 1006: keys.FormatSGR, 1015: keys.FormatURXVT, 1016: keys.FormatSGRPixels}[p.vals[i]]
			if on {
				s.modes.MouseEncoding = enc
			} else if s.modes.MouseEncoding == enc {
				s.modes.MouseEncoding = keys.FormatX10
			}
		case 1007:
			s.modes.AltScroll = on
		case 2031:
			s.modes.ColorSchemeReport = on
		case 2026:
			if on && !s.modes.SyncOutput {
				s.syncStart = time.Now()
			}
			s.modes.SyncOutput = on
		case 2027:
			s.modes.GraphemeCluster = on
		case 2048:
			if on && !s.modes.InBandResize {
				s.sendSize() // the size now, then on every change
			}
			s.modes.InBandResize = on
		default:
			other++
		}
	}
	if other == p.n {
		s.unknown()
	}
}

func (s *Screen) switchScreen(alt, saveCursor, clear bool) {
	if alt == s.modes.AltScreen {
		return
	}
	s.settleCleared(0)
	s.repaintStop()
	if s.pend.armed && s.repaints {
		// What the console paints when a full-screen program ends has not
		// come, and the next one starts: it may come when that ends.
		s.pend, s.altSized = pendingSize{}, true
	}
	s.pend.armed = false
	if p := s.pend; p.set && !s.repaints {
		// No prompt is drawn: a full-screen program starts, or ends. It
		// has read the size the pty was given, and draws for it.
		s.pend = pendingSize{}
		editing := s.shellEditing
		s.shellEditing = false
		s.Resize(p.cols, p.rows, p.track...)
		s.shellEditing = editing
		s.resized = true
	}
	if alt {
		if saveCursor {
			s.saveCursor()
		}
		s.altSaved = saveCursor
		s.buf = s.alt
	} else {
		s.buf = s.primary
		if saveCursor {
			s.restoreCursor()
		}
	}
	if clear {
		for y := range s.alt.lines {
			s.alt.lines[y] = reuseLine(s.alt.lines[y], s.cols, Style{})
		}
		s.bidi.set[1] = bidiMode{}
		s.deletePlacements(func(p *Placement) bool { return p.alt })
		s.freeUnplaced(true)
	}
	if alt != s.modes.AltScreen {
		// Rows of the alternate screen have no line numbers of their own
		// that stay: while it is hidden its images count from its top.
		base := s.hist.total
		if !alt {
			base = -base
		}
		s.gfx.empty = emptyRows{}
		for _, p := range s.gfx.placements {
			if p.alt {
				p.line += base
			}
		}
	}
	s.modes.AltScreen = alt
	if !alt && s.altSized && s.repaints && !s.pend.set {
		// The console leaves its main screen as it was until the program
		// has gone, and paints it for the new size then. That is looked up
		// like any other repaint. armed: text before it means that none
		// comes.
		s.ResizeAtRedraw(s.cols, s.rows)
		s.pend.armed = true
	}
	if !alt {
		s.altSized = false
	}
	s.pointerShape, s.otherPointer = s.otherPointer, s.pointerShape
	s.pointerStack, s.otherStack = s.otherStack, s.pointerStack
	s.syncKeyFlags()
	s.markAllDirty()
}

func (s *Screen) eraseDisplay(mode int) {
	if mode == 2 && s.pend.armed && s.redrawClears() {
		return
	}
	if s.rep.in && mode >= 2 {
		s.repaintErase(mode)
		if mode == 3 {
			return
		}
	} else if mode >= 2 && s.buf == s.primary {
		s.repaintSettle() // what it erases is not to come back
	}
	if mode != 1 && s.buf == s.primary {
		s.cutLine = nil // it is below the cursor
	}
	switch mode {
	case 0:
		if s.cur.x == 0 {
			s.dropUnreached()
			s.backToEndMark()
			s.backToPrompt()
			s.zshAgain()
			s.redrawStarts(redrawErasesScreen)
			s.redrawStarts(redrawErases)
		}
		if s.cur.x == 0 {
			s.promptLFs = 0 // counted from here: see promptOwn
		}
		// An erase below the prompt being edited is not a new prompt:
		// zsh erases there before it lists completions.
		s.drawnAgain()
		below := s.prompt.set && s.modes.BracketedPaste && s.hist.total+int64(s.cur.y) > s.prompt.at.Line
		if s.shell == ShellZsh && s.cur.x == 0 && s.buf == s.primary && len(s.marks) == 0 && !below && !s.pend.armed {
			// (A redraw for a new size records its start itself, when
			// it has the size: see redrawResize.)
			d := s.prompt
			sized := d.set && d.sized && s.atPrompt()
			s.promptStarts(false)
			s.prompt.own, s.prompt.first, s.prompt.sized = s.promptOwn, true, sized
			if d.unmarked && d.at == s.prompt.at {
				s.prompt.marked, s.prompt.unmarked = true, true
			}
		}
		if d, u := &s.prompt, s.up; d.moved && s.cur.x == 0 && s.buf == s.primary && s.hist.total+int64(s.cur.y) > d.at.Line {
			stopped := s.cur.y == 0 && u.to == s.hist.total && u.from-int64(u.by) <= d.at.Line
			d.lower = d.lower || !stopped
		}
		if s.cur.x == 0 && s.buf == s.primary {
			s.forgetCutFrom(s.hist.total + int64(s.cur.y))
		}
		s.inErase = true
		s.eraseLine(0)
		s.inErase = false
		if s.cur.x == 0 && s.sized.any {
			s.sizeLine(s.cur.y, LineNormal) // all of it is erased
		}
		for y := s.cur.y + 1; y < s.rows; y++ {
			s.clearLine(y)
		}
		if s.pend.armed && s.redrawSign() == redrawErasesScreen && s.buf == s.primary {
			// That was the last the shell did by its old count of
			// rows. What it draws next, a line break or nothing at
			// all as much as a character, is for the new size.
			s.redrawResize()
		}
	case 1:
		s.eraseLine(1)
		if s.sized.any && s.cur.x == s.edge() {
			s.sizeLine(s.cur.y, LineNormal)
		}
		for y := 0; y < s.cur.y; y++ {
			s.clearLine(y)
		}
	case 2:
		// (With SetClearKeeps all of the screen is kept, whoever clears.)
		gone, cut := s.lineCleared(), s.editGoesOn(s.hist.total-1)
		shell := s.buf == s.primary && !s.clearKeeps && s.promptClears()
		if !shell && s.buf == s.primary {
			s.settleCleared(0)
		}
		again := false // a prompt that is kept is drawn again, and marked: see markAgain
		if !shell && s.clearKeeps && s.buf == s.primary {
			if s.prompt.marked && s.outputState != 1 {
				again, _ = s.promptErases()
			}
			s.keepCleared()
		}
		for y := 0; y < s.rows; y++ {
			s.clearLine(y)
		}
		s.cur.wrapNext = false
		s.clearImages(false)
		if s.buf == s.primary {
			d := s.prompt
			s.dropMarks(s.hist.total, s.LastLine())
			s.clearOutput()
			if shell {
				s.prompt = d // where the shell draws again from: see promptClears
				s.prompt.unmarked = d.marked
				if s.cleared.sure {
					// Now, while the history still ends right above the rows:
					// a line that goes on in them would be cut there once the
					// shell's drawing has scrolled into it.
					s.settleCleared(0)
				}
				if gone {
					s.clearedLine(cut)
				}
			} else if again {
				s.promptStarts(d.partial)
				s.prompt.marked, s.prompt.unmarked = true, true
			}
		}
	case 3:
		s.cleared = clearedRows{}
		s.dropMarks(0, s.hist.total-1)
		s.hist.clear()
		base := s.hist.total
		s.deletePlacements(func(p *Placement) bool { return !p.alt && p.line < base })
		if !s.rep.in {
			s.freeUnplaced(false)
		}
		s.markAllDirty()
	default:
		s.unknown()
	}
}

// SetClearKeeps makes ED 2 (clear, Ctrl+L in some shells) push the main
// screen's text into the history instead of erasing it, so a clear
// loses nothing. It is off by default: what is cleared is erased and does
// not go into the history. The exception is a clear bash 5.3 sends on its
// own when the typed line has become taller than the window: the output
// above the prompt goes into the history then. A long line pasted within
// milliseconds of a Ctrl+L can look the same.
func (s *Screen) SetClearKeeps(on bool) { s.clearKeeps = on }

// keepCleared scrolls the screen's rows up to the last one with text into
// the history.
func (s *Screen) keepCleared() {
	n := 0
	for y := s.rows - 1; y >= 0 && n == 0; y-- {
		for _, c := range s.buf.lines[y] {
			if c.Rune != 0 && c.Rune != ' ' && !isPad(c.Rune) {
				n = y + 1
				break
			}
		}
	}
	if n > 0 {
		s.scrollUp(0, s.rows-1, n)
		// What is drawn on the cleared screen does not go on from it.
		s.endHistoryLine()
	}
}

func (s *Screen) clearLine(y int) {
	if s.sized.any {
		s.eraseSizedRow(y, 0, s.cols)
	}
	s.buf.lines[y] = reuseLine(s.buf.lines[y], s.cols, s.cur.style)
	s.dirty[y] = true
}

func (s *Screen) eraseLine(mode int) {
	if mode > 2 { // nothing, as in xterm
		s.unknown()
		return
	}
	from, to := 0, s.rowCols(s.cur.y)
	switch mode {
	case 0:
		from = s.cur.x
		if t := &s.prompt.turn; t.set && from == 0 && s.buf == s.primary && s.hist.total+int64(s.cur.y) == s.prompt.at.Line+t.below {
			t.erased = true
		}
		if s.repaints && s.pend.set && s.pend.home && s.cur.y == 0 && s.buf == s.primary && !s.inErase {
			s.repaintFirstRow()
			to = s.rowCols(s.cur.y)
			from = min(from, to)
		} else if from == 0 && !s.inErase {
			s.redrawStarts(redrawErases)
		}
	case 1:
		to = s.cur.x + 1
	}
	for x := from; x < to; x++ {
		s.setCell(x, s.cur.y, blank(s.cur.style))
	}
	s.cur.wrapNext = false
}

// splitWide blanks a wide character whose right half is at x: inserting or
// deleting there would otherwise separate its halves.
func (s *Screen) splitWide(line []Cell, x int) {
	if x > 0 && x < len(line) && line[x].Width == 0 && line[x-1].Width == 2 {
		line[x-1] = blank(line[x-1].Style)
		line[x] = blank(line[x].Style)
	}
}

func (s *Screen) insertBlanks(n int) {
	if s.inColumns() {
		s.insertCells(s.cur.y, s.cur.x, n)
		s.cur.wrapNext = false
	}
}

func (s *Screen) deleteChars(n int) {
	if s.inColumns() {
		s.deleteCells(s.cur.y, s.cur.x, n)
		s.cur.wrapNext = false
	}
}

// fixWideEdge blanks a wide character cut in half at the end of the line.
func (s *Screen) fixWideEdge(line []Cell) {
	if last := len(line) - 1; last >= 0 && line[last].Width == 2 {
		line[last] = blank(line[last].Style)
	}
}

func (s *Screen) sgr(p *params) {
	if p.n == 0 {
		s.cur.style = Style{Attr: s.cur.style.Attr & AttrProtected}
		return
	}
	if !s.changeStyle(&s.cur.style, p, 0) {
		s.unknown()
	}
}

// changeStyle changes st by the SGR codes in p from parameter from on, and
// reports whether it knows any of them. from is 0 for SGR itself; in a
// rectangle 0 leaves the colours alone.
func (s *Screen) changeStyle(st *Style, p *params, from int) bool {
	codes, other := 0, 0
	for i := from; i < p.n; i++ {
		v := p.vals[i]
		codes++
		// Colon-separated sub-parameters belong to the code before them
		// ("4:3", "58:2::255:0:0"). They are never codes of their own, so
		// an unknown code can't have its arguments misread as SGR 0 or 5.
		end := i + 1
		for end < p.n && p.colon[end] {
			end++
		}
		sub := p.vals[i+1 : end]
		switch v {
		case 0:
			if st.Attr &= AttrProtected; from == 0 { // DECSCA isn't SGR
				*st = Style{Attr: st.Attr}
			}
		case 1:
			st.Attr |= AttrBold
		case 2:
			st.Attr |= AttrFaint
		case 3:
			st.Attr |= AttrItalic
		case 4:
			// 4:0 none, 4:1 single, 4:2 double, 4:3 curly, 4:4 dotted,
			// 4:5 dashed; plain 4 is single, unknown styles too.
			u := UnderlineSingle
			if len(sub) > 0 {
				if sub[0] >= 0 && sub[0] <= int(UnderlineDashed) {
					u = UnderlineStyle(sub[0])
				}
			}
			st.Attr = st.Attr.WithUnderline(u)
		case 5, 6:
			st.Attr |= AttrBlink
		case 7:
			st.Attr |= AttrReverse
		case 8:
			st.Attr |= AttrInvisible
		case 9:
			st.Attr |= AttrStrike
		case 21:
			st.Attr = st.Attr.WithUnderline(UnderlineDouble)
		case 22:
			st.Attr &^= AttrBold | AttrFaint
		case 23:
			st.Attr &^= AttrItalic
		case 24:
			st.Attr = st.Attr.WithUnderline(UnderlineNone)
		case 25:
			st.Attr &^= AttrBlink
		case 27:
			st.Attr &^= AttrReverse
		case 28:
			st.Attr &^= AttrInvisible
		case 29:
			st.Attr &^= AttrStrike
		case 30, 31, 32, 33, 34, 35, 36, 37:
			st.FG = Indexed(uint8(v - 30))
		case 38:
			var c Color
			if c, end = extColor(p, i, end); c != 0 {
				st.FG = c
			}
		case 39:
			st.FG = DefaultColor
		case 40, 41, 42, 43, 44, 45, 46, 47:
			st.BG = Indexed(uint8(v - 40))
		case 48:
			var c Color
			if c, end = extColor(p, i, end); c != 0 {
				st.BG = c
			}
		case 49:
			st.BG = DefaultColor
		case 53:
			st.Attr |= AttrOverline
		case 55:
			st.Attr &^= AttrOverline
		case 58:
			var c Color
			if c, end = extColor(p, i, end); c != 0 {
				st.UL = s.internUnderline(c)
			}
		case 59:
			st.UL = 0
		case 90, 91, 92, 93, 94, 95, 96, 97:
			st.FG = Indexed(uint8(v - 90 + 8))
		case 100, 101, 102, 103, 104, 105, 106, 107:
			st.BG = Indexed(uint8(v - 100 + 8))
		default:
			other++
		}
		i = end - 1
	}
	return other < codes
}

// extColor parses the arguments of SGR 38, 48 and 58 at index i. end is
// the index after the code's colon sub-parameters. The colon form is
// "38:5:n", "38:2:r:g:b" or "38:2:colourspace:r:g:b"; the older semicolon
// form is "38;5;n" or "38;2;r;g;b", whose arguments are ordinary
// parameters. It returns the colour (0 if invalid) and the index after
// the last parameter used.
func extColor(p *params, i, end int) (Color, int) {
	if sub := p.vals[i+1 : end]; len(sub) > 0 {
		switch {
		case sub[0] == 5 && len(sub) >= 2:
			return Indexed(uint8(sub[1])), end
		case sub[0] == 2 && len(sub) >= 5:
			return RGB(uint8(sub[2]), uint8(sub[3]), uint8(sub[4])), end
		case sub[0] == 2 && len(sub) == 4:
			return RGB(uint8(sub[1]), uint8(sub[2]), uint8(sub[3])), end
		}
		return 0, end
	}
	if i+1 >= p.n {
		return 0, end
	}
	switch p.vals[i+1] {
	case 5:
		if i+2 < p.n {
			return Indexed(uint8(p.vals[i+2])), i + 3
		}
	case 2:
		if i+4 < p.n {
			return RGB(uint8(p.vals[i+2]), uint8(p.vals[i+3]), uint8(p.vals[i+4])), i + 5
		}
	default:
		return 0, i + 2
	}
	return 0, p.n
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// smGraphics answers XTSMGRAPHICS queries about sixel limits.
func (s *Screen) smGraphics(p *params) {
	item, action := p.get(0, 0), p.get(1, 0)
	if s.noPictures || action != 1 && action != 4 { // read, read maximum
		s.send("\x1b[?" + strconv.Itoa(item) + ";3;0S")
		return
	}
	switch item {
	case 1: // colour registers
		s.send("\x1b[?1;0;256S")
	case 2: // geometry
		s.send("\x1b[?2;0;" + strconv.Itoa(min(s.cols*s.cellW, maxImageSide)) + ";" + strconv.Itoa(min(s.rows*s.cellH, maxImageSide)) + "S")
	default:
		s.send("\x1b[?" + strconv.Itoa(item) + ";1;0S")
	}
}

// rotate moves the first n lines to the end, keeping the rest in order.
func rotate(lines [][]Cell, n int) {
	if n <= 0 || n >= len(lines) {
		return
	}
	slices.Reverse(lines[:n])
	slices.Reverse(lines[n:])
	slices.Reverse(lines)
}
