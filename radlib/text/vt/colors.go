package vt

import (
	"bytes"
	"strconv"
	"strings"
)

// Programs may change the theme's colours for their own screen: OSC 4 sets
// palette entries, OSC 10/11/12 the foreground, background and cursor, and
// OSC 104/110/111/112 put them back. pywal, base16-shell and vim's cursor
// colours rely on this.

// ColorOverrides are the colours a program set, on top of the theme.
type ColorOverrides struct {
	Foreground, Background, Cursor          uint32
	HasForeground, HasBackground, HasCursor bool
	Selection, SelectionFG                  uint32 // OSC 17, 19
	HasSelection, HasSelectionFG            bool
	Palette                                 [256]uint32
	HasPalette                              [256]bool
}

// empty reports whether nothing is overridden.
func (o *ColorOverrides) empty() bool {
	if o.HasForeground || o.HasBackground || o.HasCursor || o.HasSelection || o.HasSelectionFG {
		return false
	}
	for _, h := range o.HasPalette {
		if h {
			return false
		}
	}
	return true
}

// ColorOverrides returns the colours programs set and a number that changes
// whenever they do. It returns nil when nothing is overridden. The result
// must not be modified, and is valid until the next Write.
func (s *Screen) ColorOverrides() (*ColorOverrides, uint64) {
	return s.over, s.overGen
}

// overrides returns the override set, making one if needed.
func (s *Screen) overrides() *ColorOverrides {
	if s.over == nil {
		s.over = &ColorOverrides{}
	} else {
		// Copy so that a caller holding the old one sees it unchanged.
		c := *s.over
		s.over = &c
	}
	return s.over
}

// changedColors notes that the colours changed and everything must be
// drawn again.
func (s *Screen) changedColors() {
	if s.over != nil && s.over.empty() {
		s.over = nil
	}
	s.overGen++
	s.markAllDirty()
}

// resetColors drops every override (RIS).
func (s *Screen) resetColors() {
	s.colorStack = nil
	if s.over != nil {
		s.over = nil
		s.overGen++
	}
}

// maxColorStack is how deep the colour stack goes, as in xterm.
const maxColorStack = 10

// pushColors saves the colours programs set (XTPUSHCOLORS, kitty's OSC
// 30001): onto the stack, or into slot n (1-10) when given. A full stack
// drops its oldest entry.
func (s *Screen) pushColors(n int) {
	cur := s.over // never changed in place (see overrides), so kept as is
	switch {
	case n <= 0:
		if len(s.colorStack) == maxColorStack {
			s.colorStack = append(s.colorStack[:0], s.colorStack[1:]...)
		}
		s.colorStack = append(s.colorStack, cur)
	case n <= maxColorStack:
		for len(s.colorStack) < n {
			s.colorStack = append(s.colorStack, nil)
		}
		s.colorStack[n-1] = cur
	}
}

// popColors puts back the colours last pushed (XTPOPCOLORS, OSC 30101),
// or those in slot n (1-10), which drops the slots above it as xterm does.
func (s *Screen) popColors(n int) {
	if n <= 0 {
		n = len(s.colorStack)
	}
	if n < 1 || n > len(s.colorStack) {
		return
	}
	s.over = s.colorStack[n-1]
	s.colorStack = s.colorStack[:n-1]
	s.changedColors()
}

// dynamicColor returns colour code (10, 11, 12, 17, 19) as the program
// sees it.
func (s *Screen) dynamicColor(code int) (uint32, bool) {
	o := s.over
	switch code {
	case 10:
		if o != nil && o.HasForeground {
			return o.Foreground, true
		}
		if s.colors != nil {
			return s.colors.Foreground, true
		}
	case 11:
		if o != nil && o.HasBackground {
			return o.Background, true
		}
		if s.colors != nil {
			return s.colors.Background, true
		}
	case 12:
		if o != nil && o.HasCursor {
			return o.Cursor, true
		}
		if s.colors != nil {
			return s.colors.Cursor, true
		}
	case 17:
		if o != nil && o.HasSelection {
			return o.Selection, true
		}
		if s.colors != nil {
			return s.colors.Selection, true
		}
	case 19:
		if o != nil && o.HasSelectionFG {
			return o.SelectionFG, true
		}
		if s.colors != nil {
			return s.colors.SelectionFG, true
		}
	}
	return 0, false
}

// paletteEntry returns palette colour n as the program sees it.
func (s *Screen) paletteEntry(n int) (uint32, bool) {
	if o := s.over; o != nil && o.HasPalette[n] {
		return o.Palette[n], true
	}
	if s.colors != nil {
		return s.colors.Palette[n], true
	}
	return 0, false
}

// oscColor handles "OSC 4 ; n ; spec ; n ; spec ..." for the palette and
// "OSC 10 ; spec ; spec ..." for foreground, background and cursor, and
// so on up to 19 (each further spec is the next code; 13-16 and 18 are
// skipped). OSC 17 and 19 are the selection's background and text. A spec
// of "?" asks for the colour.
func (s *Screen) oscColor(code int, args []byte) {
	fields := bytes.Split(args, []byte{';'})
	changed, asks := false, false
	if code == 4 {
		for i := 0; i+1 < len(fields); i += 2 {
			n, err := strconv.Atoi(string(fields[i]))
			if err != nil || n < 0 || n > 255 {
				continue
			}
			if string(fields[i+1]) == "?" {
				asks = true
				if c, ok := s.paletteEntry(n); ok {
					s.send("\x1b]4;" + strconv.Itoa(n) + ";" + colorSpec(c) + s.oscTerminator())
				}
				continue
			}
			if c, ok := ParseColorSpec(string(fields[i+1])); ok {
				o := s.overrides()
				o.Palette[n], o.HasPalette[n] = c, true
				changed = true
			}
		}
	} else {
		for i, f := range fields {
			n := code + i
			if n > 19 {
				break
			}
			if n > 12 && n != 17 && n != 19 {
				continue
			}
			if string(f) == "?" {
				asks = true
				if c, ok := s.dynamicColor(n); ok {
					s.send("\x1b]" + strconv.Itoa(n) + ";" + colorSpec(c) + s.oscTerminator())
				}
				continue
			}
			c, ok := ParseColorSpec(string(f))
			if !ok {
				continue
			}
			o := s.overrides()
			switch n {
			case 10:
				o.Foreground, o.HasForeground = c, true
			case 11:
				o.Background, o.HasBackground = c, true
			case 12:
				o.Cursor, o.HasCursor = c, true
			case 17:
				o.Selection, o.HasSelection = c, true
			case 19:
				o.SelectionFG, o.HasSelectionFG = c, true
			}
			changed = true
		}
	}
	if changed {
		s.changedColors()
	} else if !asks {
		s.unknown()
	}
}

// oscResetColor handles OSC 104 ; n ; n ... (no n: the whole palette) and
// OSC 110, 111, 112, 117 and 119.
func (s *Screen) oscResetColor(code int, args []byte) {
	if s.over == nil {
		return
	}
	o := s.overrides()
	switch code {
	case 104:
		if len(bytes.TrimSpace(args)) == 0 {
			o.HasPalette = [256]bool{}
			break
		}
		for _, f := range bytes.Split(args, []byte{';'}) {
			if n, err := strconv.Atoi(string(f)); err == nil && n >= 0 && n <= 255 {
				o.HasPalette[n] = false
			}
		}
	case 110:
		o.HasForeground = false
	case 111:
		o.HasBackground = false
	case 112:
		o.HasCursor = false
	case 117:
		o.HasSelection = false
	case 119:
		o.HasSelectionFG = false
	}
	s.changedColors()
}

// ParseColorSpec reads a colour the way xterm does (XParseColor):
// "rgb:R/G/B" with 1 to 4 hex digits per channel, "#RGB" with 1 to 4
// digits per channel, "rgbi:r/g/b" with floats from 0 to 1, or one of the
// common X11 colour names.
func ParseColorSpec(spec string) (uint32, bool) {
	spec = strings.TrimSpace(spec)
	switch {
	case strings.HasPrefix(spec, "rgb:"):
		parts := strings.Split(spec[4:], "/")
		if len(parts) != 3 {
			return 0, false
		}
		var c uint32
		for _, p := range parts {
			v, ok := scaleHex(p)
			if !ok {
				return 0, false
			}
			c = c<<8 | v
		}
		return c, true
	case strings.HasPrefix(spec, "rgbi:"):
		parts := strings.Split(spec[5:], "/")
		if len(parts) != 3 {
			return 0, false
		}
		var c uint32
		for _, p := range parts {
			f, err := strconv.ParseFloat(p, 64)
			if err != nil || f < 0 || f > 1 {
				return 0, false
			}
			c = c<<8 | uint32(f*255+0.5)
		}
		return c, true
	case strings.HasPrefix(spec, "#"):
		h := spec[1:]
		if len(h) == 0 || len(h)%3 != 0 || len(h) > 12 {
			return 0, false
		}
		n := len(h) / 3
		var c uint32
		for i := 0; i < 3; i++ {
			// "#RGB" style specs give the high bits, unlike rgb:.
			p := h[i*n : (i+1)*n]
			v, err := strconv.ParseUint(p, 16, 16)
			if err != nil {
				return 0, false
			}
			c = c<<8 | uint32(v<<(16-4*n)>>8)
		}
		return c, true
	}
	if c, ok := x11Colors[strings.ToLower(strings.ReplaceAll(spec, " ", ""))]; ok {
		return c, true
	}
	return 0, false
}

// scaleHex reads 1 to 4 hex digits as a fraction of their maximum and
// returns it scaled to 8 bits.
func scaleHex(p string) (uint32, bool) {
	if len(p) < 1 || len(p) > 4 {
		return 0, false
	}
	v, err := strconv.ParseUint(p, 16, 16)
	if err != nil {
		return 0, false
	}
	maxv := uint64(1)<<(4*len(p)) - 1
	return uint32((v*255 + maxv/2) / maxv), true
}

// x11Colors are the X11 colour names programs commonly use.
var x11Colors = map[string]uint32{
	"black": 0x000000, "white": 0xffffff, "red": 0xff0000, "green": 0x00ff00,
	"blue": 0x0000ff, "yellow": 0xffff00, "cyan": 0x00ffff, "magenta": 0xff00ff,
	"gray": 0xbebebe, "grey": 0xbebebe, "darkgray": 0xa9a9a9, "darkgrey": 0xa9a9a9,
	"lightgray": 0xd3d3d3, "lightgrey": 0xd3d3d3, "orange": 0xffa500, "purple": 0xa020f0,
	"pink": 0xffc0cb, "brown": 0xa52a2a, "navy": 0x000080, "darkred": 0x8b0000,
	"darkgreen": 0x006400, "darkblue": 0x00008b, "darkcyan": 0x008b8b,
	"darkmagenta": 0x8b008b, "gold": 0xffd700, "violet": 0xee82ee,
	"lightblue": 0xadd8e6, "lightgreen": 0x90ee90, "lightyellow": 0xffffe0,
	"lightcyan": 0xe0ffff, "orchid": 0xda70d6, "salmon": 0xfa8072,
	"coral": 0xff7f50, "tomato": 0xff6347, "khaki": 0xf0e68c, "beige": 0xf5f5dc,
	"ivory": 0xfffff0, "silver": 0xc0c0c0, "maroon": 0xb03060, "olive": 0x808000,
	"teal": 0x008080, "lime": 0x00ff00, "aqua": 0x00ffff, "fuchsia": 0xff00ff,
}
