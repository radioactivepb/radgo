package keys

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

// Input is one decoded unit of terminal input, as [Decoder] reports it.
// Exactly one of these holds: Key is set (a key that is not a character,
// such as KeyUp or KeyEnter), Rune is set (a character, possibly with
// Ctrl or Alt), Paste or Truncated is set (bracketed paste), or Reply is
// set (an answer to a query).
type Input struct {
	// Key is one of the Key... constants, or 0.
	Key Code
	// Rune is the character typed, or for Ctrl and Alt combinations the
	// character held with them: Ctrl+A is Rune 'a' with Mods.Ctrl.
	Rune rune
	// Mods are the modifiers held, as far as the bytes tell.
	Mods Mods
	// Pasted reports a bracketed paste, whose text is Paste (it may be
	// empty).
	Pasted bool
	// Paste is the text of a bracketed paste.
	Paste string
	// Truncated reports that the paste was longer than MaxPaste and the
	// rest was dropped.
	Truncated bool
	// Reply is a terminal's answer to a query (DA1, DECRPM, cursor
	// position, window size, OSC), as received. It aliases no input buffer.
	Reply []byte
}

// Limits of the decoder.
const (
	// DefaultMaxPaste is the paste size kept when Decoder.MaxPaste is 0.
	DefaultMaxPaste = 1 << 20
	// MaxInputSequence is the longest CSI, SS3 or reply the decoder
	// reads, in bytes; a longer one is dropped.
	MaxInputSequence = 256
)

const (
	pasteStart = "\x1b[200~"
	pasteEnd   = "\x1b[201~"
)

// Decoder turns the bytes a terminal sends into [Input] values: UTF-8
// text, C0 controls (Ctrl+letter), ESC-prefixed Alt, CSI and SS3 keys
// with xterm modifiers, kitty's CSI u form, bracketed paste and replies
// to queries. It keeps an incomplete sequence between calls to Feed, so
// input may be split anywhere. An ESC alone is ambiguous (Esc, or the
// start of a sequence): it stays pending until more bytes come or the
// reader calls Flush after a quiet gap (50 ms is usual).
//
// Mouse reports and focus events are dropped. A cursor position report
// for row 1 reads as F3 with modifiers, as the bytes are the same. An
// OSC, DCS or APC longer than MaxInputSequence (such as a large OSC 52
// clipboard reply) is dropped up to its BEL or ST, or up to the next
// ESC, even across quiet gaps, so none of it is read as typing; keys
// that send no ESC typed before its end are dropped with it. An ESC
// alone in that state is the Esc key after a second quiet gap. An
// over-long CSI is dropped up to its final byte, the next ESC or a gap.
//
// The zero value is ready to use. A Decoder is not safe for concurrent
// use.
type Decoder struct {
	// MaxPaste is the most bytes of one paste kept; 0 or negative means
	// DefaultMaxPaste. The rest is dropped and Input.Truncated set.
	MaxPaste int

	buf       []byte // an incomplete sequence or character
	inPaste   bool
	paste     []byte
	truncated bool
	discard   bool // dropping an over-long CSI up to its final byte
	discardS  bool // dropping an over-long OSC, DCS or APC up to BEL or ST
	heldESC   bool // a Flush has seen a lone ESC while discardS
}

// Pending reports whether an incomplete sequence, character or paste is
// buffered.
func (d *Decoder) Pending() bool { return len(d.buf) > 0 || d.inPaste || d.discard || d.discardS }

// InPaste reports whether a bracketed paste has started and not yet ended.
func (d *Decoder) InPaste() bool { return d.inPaste }

// EndPaste ends a paste in progress whose end marker will not come, for
// example after a long quiet gap: it emits the text received so far as
// one paste. Bytes held because they may start the end marker are
// dropped. It does nothing when no paste is in progress.
func (d *Decoder) EndPaste(emit func(Input)) {
	if !d.inPaste {
		return
	}
	emit(Input{Pasted: true, Paste: string(d.paste), Truncated: d.truncated})
	d.inPaste, d.paste, d.truncated, d.buf = false, nil, false, nil
}

// FlushPaste emits the text of a paste in progress received so far, as
// one paste, and goes on with the paste: later text up to the end
// marker comes as another paste. Use it to show a paste that stalls.
// It does nothing when no paste is in progress or no text is waiting.
func (d *Decoder) FlushPaste(emit func(Input)) {
	if !d.inPaste || len(d.paste) == 0 {
		return
	}
	// Keep back a CR (an LF may follow) and an unfinished character.
	n := len(d.paste)
	if d.paste[n-1] == '\r' {
		n--
	}
	if r := n - 1; r >= 0 {
		for r > 0 && n-r < utf8.UTFMax && !utf8.RuneStart(d.paste[r]) {
			r--
		}
		if !utf8.FullRune(d.paste[r:n]) {
			n = r
		}
	}
	if n == 0 {
		return
	}
	emit(Input{Pasted: true, Paste: string(d.paste[:n]), Truncated: d.truncated})
	d.paste, d.truncated = append([]byte(nil), d.paste[n:]...), false
}

// Feed decodes p, calling emit for each complete input.
func (d *Decoder) Feed(p []byte, emit func(Input)) {
	if len(p) == 0 {
		return
	}
	d.heldESC = false
	if len(d.buf) > 0 {
		p = append(d.buf, p...)
		d.buf = nil
	}
	for len(p) > 0 {
		n := d.step(p, emit, false)
		if n == 0 {
			d.buf = append([]byte(nil), p...)
			return
		}
		p = p[n:]
	}
}

// Flush decodes what is pending as if no more bytes will follow it: an
// ESC alone becomes KeyEscape, ESC and one character become Alt with that
// character, and an incomplete sequence or character is dropped or
// replaced with U+FFFD. A paste in progress stays pending.
func (d *Decoder) Flush(emit func(Input)) {
	if d.inPaste {
		return // d.buf may hold the start of the end marker
	}
	d.discard = false // a quiet gap ends a dropped over-long CSI
	if d.discardS && len(d.buf) == 1 {
		// Maybe the first half of the ST that ends a dropped reply: wait
		// one more gap, then take it as the Esc key.
		if !d.heldESC {
			d.heldESC = true
			return
		}
		d.discardS, d.heldESC, d.buf = false, false, nil
		emit(Input{Key: KeyEscape})
		return
	}
	p := d.buf
	d.buf = nil
	for len(p) > 0 {
		n := d.step(p, emit, true)
		if n == 0 {
			n = len(p)
		}
		p = p[n:]
	}
}

func (d *Decoder) maxPaste() int {
	if d.MaxPaste > 0 {
		return d.MaxPaste
	}
	return DefaultMaxPaste
}

// step decodes the start of p and returns how many bytes it used, or 0
// when p holds only the start of something (never with final set).
func (d *Decoder) step(p []byte, emit func(Input), final bool) int {
	if d.inPaste {
		return d.pasteStep(p, emit, final)
	}
	if d.discardS {
		for i := 0; i < len(p); i++ {
			switch {
			case p[i] == 0x07:
				d.discardS = false
				return i + 1
			case p[i] == 0x1b && i+1 < len(p):
				d.discardS = false
				if p[i+1] == '\\' {
					return i + 2
				}
				if i == 0 {
					return d.escape(p, emit, final) // another sequence starts here
				}
				return i
			case p[i] == 0x1b:
				if i > 0 {
					return i
				}
				return 0 // ST or another sequence: wait for the next byte
			}
		}
		return len(p)
	}
	if d.discard {
		for i, c := range p {
			switch {
			case c == 0x1b && i == 0:
				d.discard = false
				return d.escape(p, emit, final) // a new sequence
			case c == 0x1b:
				return i
			case c >= 0x40 && c <= 0x7e:
				d.discard = false
				return i + 1
			}
		}
		return len(p)
	}
	c := p[0]
	switch {
	case c == 0x1b:
		return d.escape(p, emit, final)
	case c < 0x20 || c == 0x7f:
		emit(control(c))
		return 1
	case c < 0x80:
		emit(Input{Rune: rune(c)})
		return 1
	}
	if !final && !utf8.FullRune(p) {
		return 0
	}
	r, n := utf8.DecodeRune(p)
	emit(Input{Rune: r})
	return n
}

// control decodes one C0 control byte or DEL.
func control(c byte) Input {
	switch c {
	case 0x0d:
		return Input{Key: KeyEnter}
	case 0x09:
		return Input{Key: KeyTab}
	case 0x7f:
		return Input{Key: KeyBackspace}
	case 0x08:
		return Input{Key: KeyBackspace, Mods: Mods{Ctrl: true}}
	case 0x00:
		return Input{Rune: ' ', Mods: Mods{Ctrl: true}}
	case 0x1c:
		return Input{Rune: '\\', Mods: Mods{Ctrl: true}}
	case 0x1d:
		return Input{Rune: ']', Mods: Mods{Ctrl: true}}
	case 0x1e:
		return Input{Rune: '6', Mods: Mods{Ctrl: true}}
	case 0x1f:
		return Input{Rune: '/', Mods: Mods{Ctrl: true}}
	}
	return Input{Rune: rune('a' + c - 1), Mods: Mods{Ctrl: true}}
}

// escape decodes input that starts with ESC.
func (d *Decoder) escape(p []byte, emit func(Input), final bool) int {
	if len(p) == 1 {
		if final {
			emit(Input{Key: KeyEscape})
			return 1
		}
		return 0
	}
	switch p[1] {
	case '[':
		return d.csi(p, emit, final)
	case 'O':
		if len(p) == 2 {
			if final {
				emit(Input{Rune: 'O', Mods: Mods{Alt: true}})
				return 2
			}
			return 0
		}
		if k, ok := ss3Keys[p[2]]; ok {
			emit(Input{Key: k})
		}
		return 3
	case ']', 'P', '_':
		// OSC, DCS or APC reply, ended by BEL or ST.
		for i := 2; i < len(p) && i < MaxInputSequence; i++ {
			if p[i] == 0x07 {
				emit(Input{Reply: append([]byte(nil), p[:i+1]...)})
				return i + 1
			}
			if p[i] == 0x1b && i+1 < len(p) && p[i+1] == '\\' {
				emit(Input{Reply: append([]byte(nil), p[:i+2]...)})
				return i + 2
			}
		}
		if len(p) >= MaxInputSequence {
			// Too long for a reply we want: drop it up to its end, so
			// none of it is read as typing.
			d.discardS = true
			return MaxInputSequence
		}
		if final {
			// No end came: it was Alt with ], P or _, and what follows
			// was typed.
			emit(Input{Rune: rune(p[1]), Mods: Mods{Alt: true}})
			return 2
		}
		return 0
	case 0x1b:
		emit(Input{Key: KeyEscape})
		return 1
	}
	// Alt with a character or control.
	rest := p[1:]
	var in Input
	n := 0
	switch c := rest[0]; {
	case c < 0x20 || c == 0x7f:
		in, n = control(c), 1
	case c < 0x80:
		in, n = Input{Rune: rune(c)}, 1
	default:
		if !final && !utf8.FullRune(rest) {
			return 0
		}
		var r rune
		r, n = utf8.DecodeRune(rest)
		in = Input{Rune: r}
	}
	in.Mods.Alt = true
	emit(in)
	return 1 + n
}

var ss3Keys = map[byte]Code{
	'A': KeyUp, 'B': KeyDown, 'C': KeyRight, 'D': KeyLeft, 'H': KeyHome, 'F': KeyEnd,
	'P': KeyF1, 'Q': KeyF1 + 1, 'R': KeyF1 + 2, 'S': KeyF1 + 3, 'M': KeyKPEnter,
}

var tildeKeys = map[int]Code{
	1: KeyHome, 2: KeyInsert, 3: KeyDelete, 4: KeyEnd, 5: KeyPageUp, 6: KeyPageDown, 7: KeyHome, 8: KeyEnd,
	15: KeyF1 + 4, 17: KeyF1 + 5, 18: KeyF1 + 6, 19: KeyF1 + 7, 20: KeyF1 + 8, 21: KeyF10,
	23: KeyF11, 24: KeyF12,
}

// mods decodes an xterm modifier parameter (1 + shift + 2 alt + 4 ctrl
// + 8 super).
func mods(s string) Mods {
	s, _, _ = strings.Cut(s, ":") // kitty event type
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 {
		return Mods{}
	}
	n--
	return Mods{Shift: n&1 != 0, Alt: n&2 != 0, Ctrl: n&4 != 0, Super: n&8 != 0, Caps: n&64 != 0, Num: n&128 != 0}
}

// csi decodes ESC [ ... final.
func (d *Decoder) csi(p []byte, emit func(Input), final bool) int {
	i := 2
	for i < len(p) && p[i] >= 0x30 && p[i] <= 0x3f {
		i++
	}
	for i < len(p) && p[i] >= 0x20 && p[i] <= 0x2f {
		i++
	}
	if i >= MaxInputSequence {
		d.discard = true
		return i
	}
	if i >= len(p) {
		if final {
			// An ESC [ that never ended: Alt+[ and the rest as typed.
			emit(Input{Rune: '[', Mods: Mods{Alt: true}})
			return 2
		}
		return 0
	}
	f := p[i]
	if f < 0x40 || f > 0x7e {
		// Not a CSI after all: Alt+[ and go on from there.
		emit(Input{Rune: '[', Mods: Mods{Alt: true}})
		return 2
	}
	n := i + 1
	params := string(p[2:i])
	seq := p[:n]
	if params != "" && (params[0] == '?' || params[0] == '>' || params[0] == '=') || strings.ContainsAny(params, "$") ||
		len(seq) > 0 && p[i-1] == '$' {
		emit(Input{Reply: append([]byte(nil), seq...)})
		return n
	}
	ps := strings.Split(params, ";")
	arg := func(k int) string {
		if k < len(ps) {
			return ps[k]
		}
		return ""
	}
	switch f {
	case 'A', 'B', 'C', 'D', 'H', 'F', 'P', 'Q', 'S':
		emit(Input{Key: ss3Keys[f], Mods: mods(arg(1))})
	case 'R':
		if arg(0) == "" || arg(0) == "1" {
			emit(Input{Key: KeyF1 + 2, Mods: mods(arg(1))})
		} else {
			emit(Input{Reply: append([]byte(nil), seq...)})
		}
	case 'Z':
		emit(Input{Key: KeyTab, Mods: Mods{Shift: true}})
	case '~':
		num, _ := strconv.Atoi(arg(0))
		switch num {
		case 200:
			d.inPaste, d.paste, d.truncated = true, d.paste[:0], false
		case 201:
			// A paste end with no start: ignore.
		case 27:
			// xterm modifyOtherKeys: CSI 27 ; modifiers ; code ~.
			if c, err := strconv.Atoi(arg(2)); err == nil {
				codeKey(c, mods(arg(1)), emit)
			}
		default:
			if k, ok := tildeKeys[num]; ok {
				emit(Input{Key: k, Mods: mods(arg(1))})
			}
		}
	case 't': // a window report, such as the size (CSI 8 ; rows ; columns t)
		emit(Input{Reply: append([]byte(nil), seq...)})
	case 'u':
		code, _, _ := strings.Cut(arg(0), ":")
		c, err := strconv.Atoi(code)
		if err != nil {
			break
		}
		codeKey(c, mods(arg(1)), emit)
	}
	return n
}

// codeKey emits the key with Unicode code c (CSI u and modifyOtherKeys).
func codeKey(c int, m Mods, emit func(Input)) {
	switch c {
	case 13:
		emit(Input{Key: KeyEnter, Mods: m})
	case 9:
		emit(Input{Key: KeyTab, Mods: m})
	case 27:
		emit(Input{Key: KeyEscape, Mods: m})
	case 127:
		emit(Input{Key: KeyBackspace, Mods: m})
	default:
		if c >= 0x20 && c < 0xe000 && utf8.ValidRune(rune(c)) {
			emit(Input{Rune: rune(c), Mods: m})
		}
	}
}

// pasteStep reads paste content up to the end marker.
func (d *Decoder) pasteStep(p []byte, emit func(Input), final bool) int {
	i := strings.Index(string(p), pasteEnd)
	take := p
	used := len(p)
	if i >= 0 {
		take, used = p[:i], i+len(pasteEnd)
	} else if !final {
		// Keep a possible start of the end marker for the next Feed.
		keep := 0
		for k := min(len(pasteEnd)-1, len(p)); k > 0; k-- {
			if strings.HasPrefix(pasteEnd, string(p[len(p)-k:])) {
				keep = k
				break
			}
		}
		take, used = p[:len(p)-keep], len(p)-keep
		if used == 0 {
			return 0
		}
	}
	if room := d.maxPaste() - len(d.paste); len(take) > room {
		take = take[:max(room, 0)]
		d.truncated = true
	}
	d.paste = append(d.paste, take...)
	if i >= 0 {
		emit(Input{Pasted: true, Paste: string(d.paste), Truncated: d.truncated})
		d.inPaste, d.paste, d.truncated = false, nil, false
	}
	return used
}
