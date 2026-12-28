package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"git.radon.win/radon/radgo/radlib/text/vt"
	"git.radon.win/radon/radgo/radlib/text/vt/keys"
)

// session is what record_kitty.py writes for one screen of a test.
type session struct {
	Test                   string
	Screen                 int
	Cols, Rows, Scrollback int
	CellW, CellH           int
	Whole                  bool
	Events                 []event

	Keys  []keyCase
	Mods  map[string]int
	Names map[string]int
}

// event is a step of a session: output or a new size, and what kitty's screen
// showed after it.
type event struct {
	Out        []byte
	Cols, Rows int
	X, Y       *int
	Lines      []recordedLine // nil: as before
	Reply      []byte
	Images     *struct {
		Count int
		Shown []shownImage
	}
	Sized [][]int
}

type recordedLine struct {
	Text  []string
	Style [][]any
}

type shownImage struct {
	Z    int
	Dest [4]int
	Src  [4]float64
}

type keyCase struct {
	Key   map[string]any
	Bytes []byte
}

// playKitty plays a recording of kitty's tests to a Screen and returns the
// results by test, with the first thing that differs for each that does.
func playKitty(file string) (map[string]result, map[string]string, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	all, why := map[string]result{}, map[string]string{}
	r := bufio.NewReader(f)
	for {
		line, err := r.ReadBytes('\n')
		if len(line) > 0 {
			var s session
			if err := json.Unmarshal(line, &s); err != nil {
				return nil, nil, err
			}
			if s.Keys != nil {
				playKeys(&s, all, why)
			} else {
				name := fmt.Sprintf("%s/%d", s.Test, s.Screen)
				all[name] = pass
				if w := s.play(); w != "" {
					all[name], why[name] = fail, w
				}
			}
		}
		if err == io.EOF {
			return all, why, nil
		} else if err != nil {
			return nil, nil, err
		}
	}
}

// play returns the first thing that differs, or "".
func (ses *session) play() string {
	var said []byte
	s := vt.NewScreen(ses.Cols, ses.Rows, &vt.Options{
		Scrollback: ses.Scrollback, TextSizing: true, FileMedia: true,
		OnReply: func(b []byte) { said = append(said, b...) },
	})
	s.SetGraphemeDefault(true)
	s.SetCellPixels(ses.CellW, ses.CellH)
	s.SetColors(&vt.Colors{Foreground: 0xdddddd, Cursor: 0xcccccc})
	var lines []recordedLine
	full := false
	for i, e := range ses.Events {
		said = said[:0]
		if e.Cols > 0 {
			s.Resize(e.Cols, e.Rows)
		} else {
			ses.write(s, e.Out, full)
		}
		if e.X == nil {
			continue
		}
		if e.Lines != nil {
			lines = e.Lines
		}
		cols, _ := s.Size()
		full = *e.X == cols
		if w := e.differs(ses, s, lines, string(said)); w != "" {
			did := fmt.Sprintf("%.300q", e.Out)
			if e.Cols > 0 {
				did = fmt.Sprintf("size %dx%d", e.Cols, e.Rows)
			}
			return fmt.Sprintf("step %d, %s: %s", i, did, w)
		}
	}
	return ""
}

// write plays output, but does itself what kitty does otherwise than xterm,
// which the Screen follows: a test goes on after that.
// full tells that kitty's cursor is past the last column.
func (*session) write(s *vt.Screen, b []byte, full bool) {
	cols, _ := s.Size()
	switch seq := string(b); {
	case full && (seq == "\b" || cub.MatchString(seq)):
		n := 1
		if m := cub.FindStringSubmatch(seq); m != nil && m[1] != "" {
			n, _ = strconv.Atoi(m[1])
		}
		b = fmt.Appendf(nil, "\x1b[%dG", max(cols-n, 0)+1)
	case seq == "\x1b[?1049h":
		b = []byte("\x1b[?1049h\x1b[m\x1b[H")
	}
	s.Write(b)
}

var cub = regexp.MustCompile(`^\x1b\[(\d*)D$`)

// differs compares the screen after e with kitty's, whose lines are given.
func (e *event) differs(ses *session, s *vt.Screen, lines []recordedLine, said string) string {
	cols, rows := s.Size()
	if rows != len(lines) {
		return fmt.Sprintf("%d rows, kitty has %d", rows, len(lines))
	}
	for y, l := range lines {
		row := s.Line(y)
		var ours, theirs []string
		style := ""
		for x := range cols {
			c := row[x]
			t := s.CellText(c)
			if _, ok := s.SizedText(c); ok {
				t = "?" // compared below
			}
			ours, theirs = append(ours, plain(t)), append(theirs, plain(l.Text[x]))
			a, b := styleOf(s, c.Style), kittyStyle(l.Style[x])
			if plain(t) == " " && plain(l.Text[x]) == " " { // of an empty cell only the background shows
				a, b = colorOf(c.Style.BG), kittyColor(l.Style[x][7])
			}
			if style == "" && a != b {
				style = fmt.Sprintf("row %d column %d is %s, in kitty %s", y, x, strings.TrimSpace(a), strings.TrimSpace(b))
			}
		}
		if len(e.Sized) == 0 && strings.Join(ours, "\x00") != strings.Join(theirs, "\x00") {
			return fmt.Sprintf("row %d is %+q, in kitty %+q", y, ours, theirs)
		}
		if style != "" {
			return style
		}
	}
	x, y := s.Cursor()
	if kx := min(*e.X, cols-1); x != kx || y != *e.Y {
		return fmt.Sprintf("the cursor is at %d,%d, in kitty at %d,%d", x, y, kx, *e.Y)
	}
	if !asked.Match(e.Out) && !sameReply(said, string(e.Reply)) {
		return fmt.Sprintf("the answer is %q, in kitty %q", said, e.Reply)
	}
	if w := e.sizedDiffers(s); w != "" {
		return w
	}
	if e.Images != nil {
		var ours []shownImage
		for _, v := range s.Images(0) {
			b := v.Image.Pix.Bounds()
			w, h := float64(b.Dx()), float64(b.Dy())
			cw, ch := ses.CellW, ses.CellH
			x, y := v.Col*cw+v.X, v.Row*ch+v.Y
			ours = append(ours, shownImage{int(v.Z), [4]int{x, y, x + v.W, y + v.H}, [4]float64{
				round(float64(v.Src.Min.X) / w), round(float64(v.Src.Min.Y) / h), round(float64(v.Src.Max.X) / w), round(float64(v.Src.Max.Y) / h)}})
		}
		// kitty also lists those beside the screen.
		shown := slices.DeleteFunc(slices.Clone(e.Images.Shown), func(i shownImage) bool {
			return i.Dest[2] <= 0 || i.Dest[0] >= cols*ses.CellW
		})
		if a, b := fmt.Sprint(ours), fmt.Sprint(shown); a != b && len(ours)+len(shown) > 0 {
			return fmt.Sprintf("images %s, in kitty %s", a, b)
		}
	}
	return ""
}

func round(f float64) float64 { return float64(int(f*10000+0.5)) / 10000 }

// sizedDiffers compares the text of other sizes (OSC 66).
func (e *event) sizedDiffers(s *vt.Screen) string {
	cols, rows := s.Size()
	var ours [][]int
	for y := range rows {
		for x := range cols {
			if t, ok := s.SizedText(s.Line(y)[x]); ok {
				ours = append(ours, []int{x, y, t.Width, t.Scale, t.Num, t.Den, int(t.VAlign), int(t.HAlign), t.Col, t.Row})
			}
		}
	}
	theirs := slices.Clone(e.Sized)
	for i, t := range theirs {
		if t[5] == 0 { // no denominator: no fraction
			theirs[i] = slices.Clone(t)
			theirs[i][4] = 0
		}
	}
	if a, b := fmt.Sprint(ours), fmt.Sprint(theirs); a != b {
		return fmt.Sprintf("text of other sizes is %s, in kitty %s", a, b)
	}
	return ""
}

// plain makes the ways to say that a cell is empty the same.
func plain(t string) string {
	if strings.HasPrefix(t, "\t") {
		return " "
	}
	switch t {
	case "", "\x00", "\u00a0": // kitty has a no-break space for the _ of DEC's line drawing
		return " "
	}
	return t
}

// styleOf and kittyStyle write a style in the same way.
func styleOf(s *vt.Screen, st vt.Style) string {
	has := func(a vt.Attr) bool { return st.Attr&a != 0 }
	ul, _ := s.UnderlineColor(st)
	return fmt.Sprintln(has(vt.AttrBold), has(vt.AttrFaint), has(vt.AttrItalic), has(vt.AttrReverse), has(vt.AttrStrike), int(st.Attr.Underline()),
		colorOf(st.FG), colorOf(st.BG), colorOf(ul))
}

func colorOf(c vt.Color) string {
	if n, ok := c.Index(); ok {
		return fmt.Sprint(n)
	}
	if r, g, b, ok := c.RGB(); ok {
		return fmt.Sprintf("#%02x%02x%02x", r, g, b)
	}
	return "-"
}

func kittyStyle(v []any) string {
	out := append([]any(nil), v...)
	for i := 6; i < 9; i++ {
		out[i] = kittyColor(v[i])
	}
	return fmt.Sprintln(out...)
}

func kittyColor(v any) string {
	switch n := uint32(v.(float64)); n & 0xff {
	case 1:
		return fmt.Sprint(n >> 8)
	case 2:
		return fmt.Sprintf("#%06x", n>>8)
	}
	return "-"
}

// asked are queries that kitty answers outside of its Screen, so not in its
// tests: colours, pointer shapes, DA1, sizes.
var asked = regexp.MustCompile(`\x1b\](21|22);|\x1b\[0?c|\x1b\[\?2048h`)

// sameReply compares answers, but not the words of the graphics protocol's
// errors, which are for people.
func sameReply(a, b string) bool {
	return replyWords.ReplaceAllString(a, "$1") == replyWords.ReplaceAllString(b, "$1")
}

var replyWords = regexp.MustCompile(`(\x1b_G[^;]*;E[A-Z0-9]+):[^\x1b]*`)

// playKeys compares what keys send. Each case is a test of its own, named by
// the key, its modifiers and the flags of the protocol.
func playKeys(ses *session, all map[string]result, why map[string]string) {
	special, usual := map[int]string{}, map[rune]keys.Code{}
	for name, n := range ses.Names {
		special[n] = name
	}
	for c := keys.KeyEscape; c < keys.KeyKPHome; c++ {
		if k := keys.USKey(c, keys.Mods{}); k.Plain != 0 {
			usual[k.Plain] = c
		}
	}
	for _, c := range ses.Keys {
		num := func(name string) int { n, _ := c.Key[name].(float64); return int(n) }
		held := num("mods")
		mod := func(name string) bool { return held&ses.Mods[name] != 0 }
		k := keys.Key{Mods: keys.Mods{Shift: mod("SHIFT"), Ctrl: mod("CONTROL"), Alt: mod("ALT"), Super: mod("SUPER"), Caps: mod("CAPS_LOCK"), Num: mod("NUM_LOCK")}}
		key := string(rune(num("key")))
		if name, ok := special[num("key")]; ok {
			key = name
			k.Code = kittyKeys[name]
			k.Position = k.Code
			if u := keys.USKey(k.Code, k.Mods); u.Text != "" {
				k = u // the keypad
			}
		} else {
			k.Plain, k.Shifted = rune(num("key")), rune(num("shifted_key"))
			k.Code = usual[k.Plain]
			if k.Position = k.Code; num("alternate_key") != 0 {
				k.Position = usual[unicode.ToLower(rune(num("alternate_key")))]
			}
			if k.Typed = k.Plain; k.Mods.Shift && k.Shifted != 0 {
				k.Typed = k.Shifted
			}
			k.Text = string(k.Typed)
		}
		if t, ok := c.Key["text"].(string); ok {
			k.Text = t
		}
		if a, ok := c.Key["action"]; ok {
			k.Event = map[float64]keys.Event{1: keys.Press, 2: keys.Repeat}[a.(float64)]
			if a.(float64) != 1 && a.(float64) != 2 {
				k.Event = keys.Release
			}
		}
		modes := keys.Modes{KittyFlags: keys.KittyFlags(num("key_encoding_flags")), AppCursor: c.Key["cursor_key_mode"] == true}
		name := fmt.Sprintf("keys/%s,mods=%d,flags=%d", key, held, modes.KittyFlags)
		for _, x := range []string{"action", "text", "alternate_key"} {
			if v, ok := c.Key[x]; ok {
				name += strings.ReplaceAll(fmt.Sprintf(",%s=%v", x, v), " ", "_")
			}
		}
		if _, ok := all[name]; !ok {
			all[name] = pass
		}
		if out := keys.Encode(k, modes); string(out) != string(c.Bytes) {
			all[name], why[name] = fail, fmt.Sprintf("sends %q, in kitty %q", out, c.Bytes)
		}
	}
}

// kittyKeys are the keys that kitty has names for and its tests use.
var kittyKeys = map[string]keys.Code{
	"ESCAPE": keys.KeyEscape, "ENTER": keys.KeyEnter, "TAB": keys.KeyTab, "BACKSPACE": keys.KeyBackspace,
	"INSERT": keys.KeyInsert, "DELETE": keys.KeyDelete, "LEFT": keys.KeyLeft, "RIGHT": keys.KeyRight, "UP": keys.KeyUp, "DOWN": keys.KeyDown,
	"PAGE_UP": keys.KeyPageUp, "PAGE_DOWN": keys.KeyPageDown, "HOME": keys.KeyHome, "END": keys.KeyEnd, "CAPS_LOCK": keys.KeyCapsLock,
	"F1": keys.KeyF1, "F2": keys.KeyF2, "F3": keys.KeyF3, "F4": keys.KeyF4, "F5": keys.KeyF5, "F6": keys.KeyF6,
	"F7": keys.KeyF7, "F8": keys.KeyF8, "F9": keys.KeyF9, "F10": keys.KeyF10, "F11": keys.KeyF11, "F12": keys.KeyF12,
	"KP_0": keys.KeyKP0, "KP_1": keys.KeyKP1, "KP_ENTER": keys.KeyKPEnter,
	"KP_LEFT": keys.KeyKPLeft, "KP_RIGHT": keys.KeyKPRight, "KP_UP": keys.KeyKPUp, "KP_DOWN": keys.KeyKPDown,
	"KP_PAGE_UP": keys.KeyKPPageUp, "KP_PAGE_DOWN": keys.KeyKPPageDown, "KP_HOME": keys.KeyKPHome, "KP_END": keys.KeyKPEnd,
	"KP_INSERT": keys.KeyKPInsert, "KP_DELETE": keys.KeyKPDelete, "KP_BEGIN": keys.KeyKPBegin,
	"LEFT_SHIFT": keys.KeyLeftShift, "LEFT_CONTROL": keys.KeyLeftCtrl, "LEFT_ALT": keys.KeyLeftAlt, "RIGHT_ALT": keys.KeyRightAlt,
}
