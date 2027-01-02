package vt

import (
	"bytes"
	"encoding/base64"
	"strconv"
	"strings"
)

// Smaller pieces of xterm and kitty: selective erase, the modifier-key
// query, the pointer shape query and the colour queries.

// selectiveEraseLine is DECSEL (CSI ? Ps K): EL that leaves characters
// protected with DECSCA.
func (s *Screen) selectiveEraseLine(mode int) {
	from, to := 0, s.cols
	switch mode {
	case 0:
		from = s.cur.x
	case 1:
		to = s.cur.x + 1
	case 2:
	default:
		s.unknown()
		return
	}
	s.eraseUnprotected(s.cur.y, from, to)
	s.cur.wrapNext = false
}

// selectiveEraseDisplay is DECSED (CSI ? Ps J): ED for unprotected
// characters only.
func (s *Screen) selectiveEraseDisplay(mode int) {
	switch mode {
	case 0:
		s.eraseUnprotected(s.cur.y, s.cur.x, s.cols)
		for y := s.cur.y + 1; y < s.rows; y++ {
			s.eraseUnprotected(y, 0, s.cols)
		}
	case 1:
		s.eraseUnprotected(s.cur.y, 0, s.cur.x+1)
		for y := 0; y < s.cur.y; y++ {
			s.eraseUnprotected(y, 0, s.cols)
		}
	case 2:
		for y := 0; y < s.rows; y++ {
			s.eraseUnprotected(y, 0, s.cols)
		}
	default:
		s.unknown()
		return
	}
	s.cur.wrapNext = false
}

func (s *Screen) eraseUnprotected(y, from, to int) {
	line := s.buf.lines[y]
	to = min(to, s.rowCols(y))
	for x := from; x < to; x++ {
		if line[x].Style.Attr&AttrProtected == 0 {
			s.setCell(x, y, blank(s.cur.style))
		}
	}
}

// queryModKeys answers XTQMODKEYS (CSI ? Pp m) with CSI > Pp ; Pv m for
// the resources this terminal has: modifyCursorKeys and modifyFunctionKeys are
// fixed at xterm's default (2: modifiers as a parameter), modifyKeyboard
// at 0, and modifyOtherKeys is what the program set. No parameter asks
// for all of them.
func (s *Screen) queryModKeys(p *params) {
	values := map[int]int{0: 0, 1: 2, 2: 2, 4: int(s.modes.ModifyOtherKeys)}
	ask := []int{0, 1, 2, 4}
	if p.n > 0 {
		ask = []int{p.vals[0]}
	}
	for _, r := range ask {
		if v, ok := values[r]; ok {
			s.send("\x1b[>" + strconv.Itoa(r) + ";" + strconv.Itoa(v) + "m")
		}
	}
}

// osc22Query answers kitty's OSC 22 ; ?name,name... with 1 or 0 for each:
// whether the shape can be shown. __current__ and __default__ ask for the
// shape in use and the default one, __grabbed__ for the one shown while
// the program has the mouse. A shape the front end doesn't know is not the
// one in use, whatever the program set, so its name is not in the answer.
func (s *Screen) osc22Query(names string) {
	var out []string
	for _, n := range strings.Split(names, ",") {
		switch n = strings.TrimSpace(n); n {
		case "__current__":
			if s.pointerShape != "" && s.pointerCanShow(s.pointerShape) {
				out = append(out, s.pointerShape)
			} else {
				out = append(out, "default")
			}
		case "__default__":
			out = append(out, "text")
		case "__grabbed__":
			out = append(out, "default")
		default:
			if s.pointerCanShow(n) {
				out = append(out, "1")
			} else {
				out = append(out, "0")
			}
		}
	}
	s.send("\x1b]22;", strings.Join(out, ","), s.oscTerminator())
}

// pointerCanShow reports whether name has the form of a cursor name (the
// letters, digits, - and _ of CSS and X11 names) and the front end knows it.
func (s *Screen) pointerCanShow(name string) bool {
	for _, r := range name {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '-' && r != '_' {
			return false
		}
	}
	return s.pointerKnown != nil && s.pointerKnown(name)
}

// oscSpecialColor handles OSC 5 ; n ; spec: xterm's colours for bold,
// underline, blink, reverse and italic text (0-4). Those are drawn in the text's
// own colour, so a query is answered with the foreground and a
// set is ignored.
func (s *Screen) oscSpecialColor(args []byte) {
	fields := bytes.Split(args, []byte{';'})
	asks := false
	for i := 0; i+1 < len(fields); i += 2 {
		n, err := strconv.Atoi(string(fields[i]))
		if err != nil || n < 0 || n > 4 || string(fields[i+1]) != "?" {
			continue
		}
		asks = true
		if c, ok := s.dynamicColor(10); ok {
			s.send("\x1b]5;" + strconv.Itoa(n) + ";" + colorSpec(c) + s.oscTerminator())
		}
	}
	if !asks {
		s.unknown()
	}
}

// oscPointerColor handles OSC 13 and 14, the pointer's foreground and
// background. The pointer is the desktop's own, so these are answered
// with the text colours as xterm's defaults are, and not set.
func (s *Screen) oscPointerColor(code int, args []byte) {
	if string(args) != "?" {
		s.unknown()
		return
	}
	if c, ok := s.dynamicColor(code - 3); ok { // 13 -> 10, 14 -> 11
		s.send("\x1b]" + strconv.Itoa(code) + ";" + colorSpec(c) + s.oscTerminator())
	}
}

// osc21 is kitty's colour protocol: OSC 21 ; key=value ; ... where a value
// of ? asks for the colour, an empty one resets it and anything else sets
// it. The keys known are foreground, background, cursor,
// selection_background, selection_foreground and 0 to 255. Every query in
// one request is answered in one reply, as kitty does; an unknown key is
// answered with unknown= and the key in base64 without padding, as kitty
// has it, so that the reply never holds the program's own text.
func (s *Screen) osc21(args []byte) {
	var answers []string
	changed, known := false, false
	for _, f := range strings.Split(string(args), ";") {
		key, val, ok := strings.Cut(f, "=")
		if !ok || key == "" {
			continue
		}
		code, palette := osc21Code(key)
		known = known || palette || code != 0 || val == "?" // which is answered
		switch {
		case val == "?":
			if !palette && code == 0 {
				answers = append(answers, "unknown="+base64.RawStdEncoding.EncodeToString([]byte(key)))
				continue
			}
			c, ok := uint32(0), false
			if palette {
				c, ok = s.paletteEntry(code)
			} else {
				c, ok = s.dynamicColor(code)
			}
			a := key + "="
			if ok {
				a += "rgb:" + hex2(c>>16) + "/" + hex2(c>>8) + "/" + hex2(c)
			}
			answers = append(answers, a)
		case !palette && code == 0:
		case val == "":
			if s.over == nil {
				continue
			}
			o := s.overrides()
			if palette {
				o.HasPalette[code] = false
			} else {
				*osc21Has(o, code) = false
			}
			changed = true
		default:
			c, ok := ParseColorSpec(val)
			if !ok {
				continue
			}
			o := s.overrides()
			if palette {
				o.Palette[code], o.HasPalette[code] = c, true
			} else {
				*osc21Value(o, code), *osc21Has(o, code) = c, true
			}
			changed = true
		}
	}
	if !known {
		s.unknown()
	}
	if len(answers) > 0 {
		s.send("\x1b]21;", strings.Join(answers, ";"), s.oscTerminator())
	}
	if changed {
		s.changedColors()
	}
}

// osc21Code maps a kitty colour key to an OSC 10-19 code, or to a palette
// entry (palette true). 0 is an unknown key.
func osc21Code(key string) (int, bool) {
	switch key {
	case "foreground":
		return 10, false
	case "background":
		return 11, false
	case "cursor":
		return 12, false
	case "selection_background":
		return 17, false
	case "selection_foreground":
		return 19, false
	}
	if n, err := strconv.Atoi(key); err == nil && n >= 0 && n <= 255 {
		return n, true
	}
	return 0, false
}

func osc21Value(o *ColorOverrides, code int) *uint32 {
	switch code {
	case 10:
		return &o.Foreground
	case 11:
		return &o.Background
	case 12:
		return &o.Cursor
	case 17:
		return &o.Selection
	}
	return &o.SelectionFG
}

func osc21Has(o *ColorOverrides, code int) *bool {
	switch code {
	case 10:
		return &o.HasForeground
	case 11:
		return &o.HasBackground
	case 12:
		return &o.HasCursor
	case 17:
		return &o.HasSelection
	}
	return &o.HasSelectionFG
}

func hex2(v uint32) string {
	const digits = "0123456789abcdef"
	return string([]byte{digits[v>>4&15], digits[v&15]})
}
