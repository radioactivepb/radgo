package vt

import (
	"math"
	"strconv"
	"time"

	"git.radon.win/radon/radgo/radlib/text/vt/keys"
)

// Colors are the theme colours programs may ask about (OSC 4, 10-12, 17, 19),
// as 0xRRGGBB. Set all of them: one left 0 is answered as black.
type Colors struct {
	Foreground, Background, Cursor uint32
	// Selection and SelectionFG are the selection's colours (OSC 17, 19).
	Selection, SelectionFG uint32
	Palette                [256]uint32
}

// SetColors tells the screen what the theme's colours are, so it can
// answer colour queries. c must not be modified afterwards. A program that
// asked (mode 2031) is told when the theme turns from dark to light or
// back.
func (s *Screen) SetColors(c *Colors) {
	was := s.colors
	s.colors = c
	if s.modes.ColorSchemeReport && was != nil && c != nil && was.Dark() != c.Dark() {
		s.reportColorScheme()
	}
}

// Dark reports whether the background is dark: its relative luminance is
// below that of mid grey.
func (c *Colors) Dark() bool {
	lin := func(v uint32) float64 {
		x := float64(v&0xff) / 255
		if x <= 0.04045 {
			return x / 12.92
		}
		return math.Pow((x+0.055)/1.055, 2.4)
	}
	b := c.Background
	l := 0.2126*lin(b>>16) + 0.7152*lin(b>>8) + 0.0722*lin(b)
	return l < 0.18
}

// reportColorScheme answers CSI ? 996 n: CSI ? 997 ; 1 n for a dark
// theme, 2 for a light one.
func (s *Screen) reportColorScheme() {
	if s.colors == nil || s.colors.Dark() {
		s.send("\x1b[?997;1n")
	} else {
		s.send("\x1b[?997;2n")
	}
}

// syncTimeout is how long synchronized output (mode 2026) may hold the
// display. A program that dies mid-update must not freeze the picture.
const syncTimeout = 150 * time.Millisecond

// SyncHold reports how much longer drawing should wait because the
// program is in the middle of a synchronized update (mode 2026). Zero
// means draw now.
func (s *Screen) SyncHold(now time.Time) time.Duration {
	if !s.modes.SyncOutput {
		return 0
	}
	return max(s.syncStart.Add(syncTimeout).Sub(now), 0)
}

// oscTerminator returns what ended the OSC being handled, so that replies
// can end the same way.
func (s *Screen) oscTerminator() string {
	if s.parser != nil && s.parser.oscBEL {
		return "\a"
	}
	return "\x1b\\"
}

// colorSpec formats a colour the way xterm reports it.
func colorSpec(c uint32) string {
	const hex = "0123456789abcdef"
	b := []byte("rgb:")
	for shift := 16; shift >= 0; shift -= 8 {
		v := byte(c >> shift)
		// 8 bits scale to 16 by repeating the byte.
		b = append(b, hex[v>>4], hex[v&15], hex[v>>4], hex[v&15])
		if shift > 0 {
			b = append(b, '/')
		}
	}
	return string(b)
}

// modeState returns 1 if a mode is set, 2 if it is reset and 0 if it is
// one we don't know.
func (s *Screen) modeState(mode int, private bool) int {
	b := func(on bool) int {
		if on {
			return 1
		}
		return 2
	}
	if !private {
		switch mode {
		case 4:
			return b(s.insert)
		case 8:
			if !s.bidi.on {
				return 4 // the order is the program's, always
			}
			return b(!s.bidiMode().explicit)
		case 20:
			return b(s.modes.Newline)
		}
		return 0
	}
	switch mode {
	case 1:
		return b(s.modes.AppCursor)
	case 66:
		return b(s.modes.AppKeypad)
	case 6:
		return b(s.cur.origin)
	case 69:
		return b(s.leftRight)
	case 7:
		return b(s.autowrap)
	case 25:
		return b(s.modes.CursorVisible)
	case 5:
		return b(s.modes.ReverseVideo)
	case 9:
		return b(s.modes.Mouse == MousePress)
	case 12:
		return b(s.modes.CursorBlink)
	case 47, 1047, 1049:
		return b(s.modes.AltScreen)
	case 1000:
		return b(s.modes.Mouse == MouseClick)
	case 1002:
		return b(s.modes.Mouse == MouseDrag)
	case 1003:
		return b(s.modes.Mouse == MouseMotion)
	case 1004:
		return b(s.modes.FocusReport)
	case 1006:
		return b(s.modes.MouseEncoding == keys.FormatSGR)
	case 1005:
		return b(s.modes.MouseEncoding == keys.FormatUTF8)
	case 1015:
		return b(s.modes.MouseEncoding == keys.FormatURXVT)
	case 1016:
		return b(s.modes.MouseEncoding == keys.FormatSGRPixels)
	case 1007:
		return b(s.modes.AltScroll)
	case 2004:
		return b(s.modes.BracketedPaste)
	case 2026:
		return b(s.modes.SyncOutput)
	case 2027:
		return b(s.modes.GraphemeCluster)
	case 2031:
		return b(s.modes.ColorSchemeReport)
	case 2501:
		if s.bidi.on {
			return b(s.bidiMode().auto)
		}
	case 2048:
		return b(s.modes.InBandResize)
	}
	return 0
}

// reportMode answers DECRQM: 1 for set, 2 for reset, 4 for one that is always
// reset, 0 for a mode we don't know.
func (s *Screen) reportMode(mode int, private bool) {
	prefix := "\x1b["
	if private {
		prefix += "?"
	}
	s.send(prefix + strconv.Itoa(mode) + ";" + strconv.Itoa(s.modeState(mode, private)) + "$y")
}

// xtsave saves private modes (XTSAVE, CSI ? Pm s) for xtrestore.
func (s *Screen) xtsave(p *params) {
	for i := 0; i < p.n; i++ {
		m := p.vals[i]
		// The screen switches are left out, as xterm does: restoring one
		// would move the program between screens behind its back.
		if m == 47 || m == 1047 || m == 1049 {
			continue
		}
		if st := s.modeState(m, true); st != 0 {
			if s.savedModes == nil {
				s.savedModes = map[int]bool{}
			}
			if len(s.savedModes) < 64 || s.savedModes[m] {
				s.savedModes[m] = st == 1
			}
		}
	}
}

// xtrestore puts back modes saved by xtsave (XTRESTORE, CSI ? Pm r).
func (s *Screen) xtrestore(p *params) {
	for i := 0; i < p.n; i++ {
		on, ok := s.savedModes[p.vals[i]]
		if !ok {
			continue
		}
		one := params{n: 1}
		one.vals[0] = p.vals[i]
		s.setPrivateModes(&one, on)
	}
}

// decrqss answers DECRQSS (DCS $ q Pt ST), a request for the setting that
// control function Pt would make: DCS 1 $ r <setting> ST, or DCS 0 $ r ST
// for one we don't report.
func (s *Screen) decrqss(pt string) {
	var v string
	switch pt {
	case "m": // SGR
		v = s.sgrString(s.cur.style) + "m"
	case "r": // DECSTBM
		v = strconv.Itoa(s.top+1) + ";" + strconv.Itoa(s.bot+1) + "r"
	case "s": // DECSLRM
		v = strconv.Itoa(s.left+1) + ";" + strconv.Itoa(s.right+1) + "s"
	case " q": // DECSCUSR
		v = strconv.Itoa(s.decscusrParam()) + " q"
	case "\"q": // DECSCA
		v = "0\"q"
		if s.cur.style.Attr&AttrProtected != 0 {
			v = "1\"q"
		}
	case "*x": // DECSACE
		v = strconv.Itoa(int(s.rectExtent)) + "*x"
	case "\"p": // DECSCL: a VT220 with 7-bit controls, as DA1 says
		v = "62;1\"p"
	default:
		s.send("\x1bP0$r\x1b\\")
		return
	}
	s.send("\x1bP1$r" + v + "\x1b\\")
}

// sgrString is the SGR parameter string that recreates st from a reset,
// starting with 0 as xterm's answers do.
func (s *Screen) sgrString(st Style) string {
	b := []byte("0")
	add := func(p string) { b = append(append(b, ';'), p...) }
	for _, a := range []struct {
		bit Attr
		p   string
	}{{AttrBold, "1"}, {AttrFaint, "2"}, {AttrItalic, "3"}, {AttrBlink, "5"},
		{AttrReverse, "7"}, {AttrInvisible, "8"}, {AttrStrike, "9"}, {AttrOverline, "53"}} {
		if st.Attr&a.bit != 0 {
			add(a.p)
		}
	}
	switch u := st.Attr.Underline(); u {
	case UnderlineNone:
	case UnderlineSingle:
		add("4")
	default:
		add("4:" + strconv.Itoa(int(u)))
	}
	color := func(c Color, base int, ext string) {
		if c.IsDefault() {
			return
		}
		if i, ok := c.Index(); ok {
			switch {
			case base != 0 && i < 8:
				add(strconv.Itoa(base + int(i)))
			case base != 0 && i < 16:
				add(strconv.Itoa(base + 60 + int(i) - 8))
			default:
				add(ext + ":5:" + strconv.Itoa(int(i)))
			}
			return
		}
		r, g, bl, _ := c.RGB()
		add(ext + ":2::" + strconv.Itoa(int(r)) + ":" + strconv.Itoa(int(g)) + ":" + strconv.Itoa(int(bl)))
	}
	color(st.FG, 30, "38")
	color(st.BG, 40, "48")
	if c, ok := s.UnderlineColor(st); ok {
		color(c, 0, "58")
	}
	return string(b)
}
