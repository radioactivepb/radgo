package vt

import (
	"encoding/hex"
	"strconv"
	"strings"
)

// XTGETTCAP (DCS + q Pt ST) asks for terminfo capabilities by their
// hex-encoded names, separated by ';'. Each known one is answered with
// DCS 1 + r name=value ST (just the name for a boolean), each unknown one
// with DCS 0 + r name ST, and one that isn't hex with DCS 0 + r ST, without
// the program's own text. This lets programs (vim, neovim, tmux) learn the
// terminal's abilities over ssh, where its terminfo may be missing.

// termcaps are the capabilities XTGETTCAP reports: what this terminal
// does beyond xterm-256color, and the xterm-256color ones programs ask
// about most. "" marks a boolean. TN and name are Options.TermName.
var termcaps = map[string]string{
	"Co": "256", "colors": "256", "RGB": "8/8/8", "Tc": "",
	"Su": "", "am": "", "bce": "", "km": "", "mir": "", "msgr": "", "xenl": "", "ccc": "", "npc": "",
	"setrgbf": "\x1b[38:2:%p1%d:%p2%d:%p3%dm", "setrgbb": "\x1b[48:2:%p1%d:%p2%d:%p3%dm",
	"setaf":  "\x1b[%?%p1%{8}%<%t3%p1%d%e%p1%{16}%<%t9%p1%{8}%-%d%e38;5;%p1%d%;m",
	"setab":  "\x1b[%?%p1%{8}%<%t4%p1%d%e%p1%{16}%<%t10%p1%{8}%-%d%e48;5;%p1%d%;m",
	"Smulx":  "\x1b[4:%p1%dm",
	"Setulc": "\x1b[58:2::%p1%{65536}%/%d:%p1%{256}%/%{255}%&%d:%p1%{255}%&%dm",
	"Ss":     "\x1b[%p1%d q", "Se": "\x1b[2 q",
	"Sync": "\x1b[?2026%?%p1%{1}%-%tl%eh%;",
	"BE":   "\x1b[?2004h", "BD": "\x1b[?2004l", "PS": "\x1b[200~", "PE": "\x1b[201~",
	"fe": "\x1b[?1004h", "fd": "\x1b[?1004l", "kxIN": "\x1b[I", "kxOUT": "\x1b[O",
	"smxx": "\x1b[9m", "rmxx": "\x1b[29m", "Smol": "\x1b[53m", "Rmol": "\x1b[55m",
	"Ms": "\x1b]52;%p1%s;%p2%s\x1b\\",
	"XM": "\x1b[?1006;1000%?%p1%{1}%=%th%el%;",
	"xm": "\x1b[<%i%p3%d;%p1%d;%p2%d;%?%p4%tM%em%;",
	// Keys, as xterm-256color has them (keypad transmit mode).
	"kcuu1": "\x1bOA", "kcud1": "\x1bOB", "kcuf1": "\x1bOC", "kcub1": "\x1bOD",
	"khome": "\x1bOH", "kend": "\x1bOF", "kbs": "\x7f", "kdch1": "\x1b[3~", "kich1": "\x1b[2~",
	"kpp": "\x1b[5~", "knp": "\x1b[6~", "kcbt": "\x1b[Z", "kent": "\x1bOM",
	"kf1": "\x1bOP", "kf2": "\x1bOQ", "kf3": "\x1bOR", "kf4": "\x1bOS",
	"kf5": "\x1b[15~", "kf6": "\x1b[17~", "kf7": "\x1b[18~", "kf8": "\x1b[19~",
	"kf9": "\x1b[20~", "kf10": "\x1b[21~", "kf11": "\x1b[23~", "kf12": "\x1b[24~",
	"kDC": "\x1b[3;2~", "kEND": "\x1b[1;2F", "kHOM": "\x1b[1;2H", "kIC": "\x1b[2;2~",
	"kLFT": "\x1b[1;2D", "kRIT": "\x1b[1;2C", "kind": "\x1b[1;2B", "kri": "\x1b[1;2A",
	"kNXT": "\x1b[6;2~", "kPRV": "\x1b[5;2~",
	"smkx": "\x1b[?1h\x1b=", "rmkx": "\x1b[?1l\x1b>",
	"smcup": "\x1b[?1049h\x1b[22;0;0t", "rmcup": "\x1b[?1049l\x1b[23;0;0t",
	"cnorm": "\x1b[?12l\x1b[?25h", "civis": "\x1b[?25l", "cvvis": "\x1b[?12;25h",
	"sitm": "\x1b[3m", "ritm": "\x1b[23m", "bold": "\x1b[1m", "dim": "\x1b[2m",
	"smul": "\x1b[4m", "rmul": "\x1b[24m", "rev": "\x1b[7m", "sgr0": "\x1b(B\x1b[m",
	"blink": "\x1b[5m", "invis": "\x1b[8m", "smso": "\x1b[7m", "rmso": "\x1b[27m",
	"clear": "\x1b[H\x1b[2J", "E3": "\x1b[3J", "el": "\x1b[K", "el1": "\x1b[1K", "ed": "\x1b[J",
	"cup": "\x1b[%i%p1%d;%p2%dH", "home": "\x1b[H",
	"hpa": "\x1b[%i%p1%dG", "vpa": "\x1b[%i%p1%dd",
	"csr": "\x1b[%i%p1%d;%p2%dr", "sc": "\x1b7", "rc": "\x1b8",
	"bel": "\x07", "flash": "\x1b[?5h$<100/>\x1b[?5l",
	"indn": "\x1b[%p1%dS", "rin": "\x1b[%p1%dT",
	"ich": "\x1b[%p1%d@", "dch": "\x1b[%p1%dP", "ech": "\x1b[%p1%dX",
	"il": "\x1b[%p1%dL", "dl": "\x1b[%p1%dM", "rep": "%p1%c\x1b[%p2%{1}%-%db",
	"u6": "\x1b[%i%d;%dR", "u7": "\x1b[6n", "u8": "\x1b[?%[;0123456789]c", "u9": "\x1b[c",
	"cols": "80", "lines": "24", "it": "8", "pairs": "32767",
}

// xtgettcap answers DCS + q names ST.
func (s *Screen) xtgettcap(pt []byte) {
	for _, h := range strings.Split(string(pt), ";") {
		name, err := hex.DecodeString(h)
		if err != nil || len(name) == 0 {
			s.send("\x1bP0+r\x1b\\")
			continue
		}
		v, ok := termcaps[string(name)]
		if n := string(name); n == "TN" || n == "name" {
			v, ok = s.termName, true
		}
		switch {
		case !ok:
			s.send("\x1bP0+r" + h + "\x1b\\")
		case v == "":
			s.send("\x1bP1+r" + h + "\x1b\\")
		default:
			if string(name) == "cols" || string(name) == "lines" {
				// The real size, not the terminfo default.
				v = strconv.Itoa(s.cols)
				if string(name) == "lines" {
					v = strconv.Itoa(s.rows)
				}
			}
			s.send("\x1bP1+r"+h+"=", strings.ToUpper(hex.EncodeToString([]byte(v))), "\x1b\\")
		}
	}
}
