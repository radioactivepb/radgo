package ansi

import (
	"slices"
	"strings"
)

// state is the SGR styling and OSC 8 link in force after some sequences.
type state struct {
	on   [10]bool // SGR 1 to 9 (on[0] unused)
	ul   string   // underline style: "4:n" or "21"; "" with on[4] for plain
	over bool     // 53
	fg   string   // the parameters that set it, such as "31" or "38;5;9"
	bg   string
	ulc  string
	// extra holds other codes in force (fonts, framed, ideogram,
	// superscript), replayed as they came; more forces a reset only.
	extra []string
	more  bool
	link  string // the OSC 8 sequence that opened the current link
}

const maxExtra = 16

// extraGroup returns the code that turns off code n, for the codes kept
// in extra, or -1.
func extraGroup(n int) int {
	switch {
	case n >= 11 && n <= 19:
		return 10
	case n == 20: // Fraktur, ended by 23 with italic
		return 23
	case n == 26:
		return 50
	case n == 51 || n == 52:
		return 54
	case n >= 60 && n <= 64:
		return 65
	case n == 73 || n == 74:
		return 75
	}
	return -1
}

const (
	resetSGR = "\x1b[0m"
	linkEnd  = "\x1b]8;;\x1b\\"
)

func (st *state) styled() bool {
	if st.over || st.ul != "" || st.fg != "" || st.bg != "" || st.ulc != "" || len(st.extra) > 0 || st.more {
		return true
	}
	for _, b := range st.on {
		if b {
			return true
		}
	}
	return false
}

// close returns what ends the styling and link in force.
func (st *state) close() string {
	s := ""
	if st.styled() {
		s = resetSGR
	}
	if st.link != "" {
		s += linkEnd
	}
	return s
}

// open returns what starts the styling and link in force again.
func (st *state) open() string {
	var p []string
	for i := 1; i < len(st.on); i++ {
		if st.on[i] && !(i == 4 && st.ul != "") {
			p = append(p, string(rune('0'+i)))
		}
	}
	for _, v := range []string{st.ul, st.fg, st.bg, st.ulc} {
		if v != "" {
			p = append(p, v)
		}
	}
	if st.over {
		p = append(p, "53")
	}
	p = append(p, st.extra...)
	s := ""
	if len(p) > 0 {
		s = "\x1b[" + strings.Join(p, ";") + "m"
		if len(s) > MaxSequence {
			// Together they are too long to be read as a sequence; each
			// alone is no longer than the one it came from.
			s = "\x1b[" + strings.Join(p, "m\x1b[") + "m"
		}
	}
	return s + st.link
}

// apply updates the state for one escape sequence.
func (st *state) apply(seq string) {
	switch {
	case len(seq) >= 3 && seq[1] == '[' && seq[len(seq)-1] == 'm':
		st.sgr(seq[2 : len(seq)-1])
	case strings.HasPrefix(seq, "\x1b]8;"):
		body := strings.TrimSuffix(strings.TrimSuffix(seq[4:], "\a"), "\x1b\\")
		if i := strings.IndexByte(body, ';'); i >= 0 && body[i+1:] != "" {
			st.link = seq
		} else {
			st.link = ""
		}
	}
}

func (st *state) sgr(params string) {
	if params != "" && (params[0] < '0' || params[0] > ';') {
		return // a private form such as CSI > 4 m (modifyOtherKeys)
	}
	for _, c := range params {
		if (c < '0' || c > '9') && c != ';' && c != ':' {
			return // intermediates: not SGR
		}
	}
	ps := strings.Split(params, ";")
	for i := 0; i < len(ps); i++ {
		p := ps[i]
		head, sub, colon := strings.Cut(p, ":")
		n := atoi(head)
		switch {
		case n == 0:
			on := st.link
			*st = state{link: on}
		case n >= 1 && n <= 9:
			st.on[n] = true
			if n == 4 {
				st.ul = ""
				if colon {
					if sub == "0" {
						st.on[4] = false
					} else {
						st.ul = p
					}
				}
			}
		case n == 21:
			st.on[4], st.ul = true, "21"
		case n == 22:
			st.on[1], st.on[2] = false, false
		case n == 23:
			st.on[3] = false
			st.dropGroup(23)
		case n == 24:
			st.on[4], st.ul = false, ""
		case n == 25:
			st.on[5], st.on[6] = false, false
		case n >= 27 && n <= 29:
			st.on[n-20] = false
		case n >= 30 && n <= 37, n >= 90 && n <= 97:
			st.fg = head
		case n == 39:
			st.fg = ""
		case n >= 40 && n <= 47, n >= 100 && n <= 107:
			st.bg = head
		case n == 49:
			st.bg = ""
		case n == 53:
			st.over = true
		case n == 55:
			st.over = false
		case n == 59:
			st.ulc = ""
		case n == 38 || n == 48 || n == 58:
			v := p
			if !colon {
				// The semicolon form takes the next 2 or 4 parameters.
				k := 0
				if i+1 < len(ps) {
					switch atoi(ps[i+1]) { // terminals read "05" as 5
					case 5:
						k = 2
					case 2:
						k = 4
					}
				}
				if k == 0 || i+k >= len(ps) {
					// Not a colour. Terminals ignore it but differ in
					// where they read on, so reset to be safe; a kind
					// they do not know is skipped, as text/vt does.
					st.more = true
					if i++; k > 0 {
						i = len(ps)
					}
					continue
				}
				v = strings.Join(ps[i:i+k+1], ";")
				i += k
			}
			switch n {
			case 38:
				st.fg = v
			case 48:
				st.bg = v
			default:
				st.ulc = v
			}
		case n == 10 || n == 50 || n == 54 || n == 65 || n == 75:
			st.dropGroup(n)
		case extraGroup(n) >= 0:
			// Codes of one group replace each other.
			st.dropGroup(extraGroup(n))
			if len(st.extra) < maxExtra {
				st.extra = append(st.extra, head)
			} else {
				st.more = true
			}
		case n > 0:
			st.more = true // a code we do not know: reset to be safe
		}
	}
}

// dropGroup removes the extra codes that code off turns off.
func (st *state) dropGroup(off int) {
	st.extra = slices.DeleteFunc(st.extra, func(e string) bool { return extraGroup(atoi(e)) == off })
}

// atoi reads a decimal SGR parameter; empty is 0, and too long a number
// is -1 (no such code).
func atoi(s string) int {
	if len(s) > 4 {
		return -1
	}
	n := 0
	for _, c := range []byte(s) {
		if c < '0' || c > '9' {
			return -1
		}
		n = n*10 + int(c-'0')
	}
	return n
}
