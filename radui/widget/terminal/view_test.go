package terminal

import (
	"bytes"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/text/vt"
	"git.radon.win/radon/radgo/radlib/text/vt/keys"
	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/terminal/keymap"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
	"git.radon.win/radon/radgo/radui/window"
)

// pipeRW is a stream for Attach: what the View writes is recorded, and
// the test feeds the View through out.
type pipeRW struct {
	mu     sync.Mutex
	got    bytes.Buffer
	r      *io.PipeReader
	w      *io.PipeWriter
	closed bool
}

func newPipeRW() *pipeRW {
	r, w := io.Pipe()
	return &pipeRW{r: r, w: w}
}

func (p *pipeRW) Read(b []byte) (int, error) { return p.r.Read(b) }
func (p *pipeRW) Write(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.got.Write(b)
}
func (p *pipeRW) Close() error {
	p.mu.Lock()
	p.closed = true
	p.mu.Unlock()
	p.w.Close()
	return p.r.Close()
}

// take returns and clears what the View wrote, waiting briefly for the
// sender goroutine.
func (p *pipeRW) take(t *testing.T, want int) string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		p.mu.Lock()
		n := p.got.Len()
		p.mu.Unlock()
		if n >= want || time.Now().After(deadline) {
			break
		}
		time.Sleep(time.Millisecond)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	s := p.got.String()
	p.got.Reset()
	return s
}

func newViewH(t *testing.T) (*View, *widgettest.Harness, *pipeRW) {
	v := NewView(nil)
	th, _ := widgettest.Theme(widget.Dark)
	h := widgettest.New(t, v, &widgettest.Options{Width: 500, Height: 300, Theme: th})
	p := newPipeRW()
	v.Attach(p)
	t.Cleanup(func() { v.Close() })
	h.Frame()
	v.Focus()
	return v, h, p
}

// feed writes s to the View as the program's output and frames until
// it is on the screen.
func feed(t *testing.T, h *widgettest.Harness, p *pipeRW, v *View, s string) {
	t.Helper()
	before := v.c.ver
	go p.w.Write([]byte(s))
	for i := 0; i < 2000 && v.c.ver == before; i++ {
		time.Sleep(time.Millisecond)
		h.Frame()
	}
	h.Frame()
}

// TestKeyTable checks the logical-key table against vt/keys: every
// letter, digit and punctuation key types its US character, and the
// named keys have their codes.
func TestKeyTable(t *testing.T) {
	for k := window.KeyA; k <= window.KeyZ; k++ {
		if r := keys.USRune(keymap.Code(k)); r != rune('a'+(k-window.KeyA)) {
			t.Errorf("%v types %q", k, r)
		}
	}
	for k := window.Key0; k <= window.Key9; k++ {
		if r := keys.USRune(keymap.Code(k)); r != rune('0'+(k-window.Key0)) {
			t.Errorf("%v types %q", k, r)
		}
	}
	punct := map[window.Key]rune{
		window.KeySpace: ' ', window.KeyApostrophe: '\'', window.KeyComma: ',', window.KeyMinus: '-',
		window.KeyPeriod: '.', window.KeySlash: '/', window.KeySemicolon: ';', window.KeyEqual: '=',
		window.KeyLeftBracket: '[', window.KeyBackslash: '\\', window.KeyRightBracket: ']', window.KeyGrave: '`',
	}
	for k, want := range punct {
		if r := keys.USRune(keymap.Code(k)); r != want {
			t.Errorf("%v types %q, want %q", k, r, want)
		}
	}
	named := map[window.Key]keys.Code{
		window.KeyEscape: keys.KeyEscape, window.KeyBackspace: keys.KeyBackspace, window.KeyTab: keys.KeyTab,
		window.KeyEnter: keys.KeyEnter, window.KeyF1: keys.KeyF1, window.KeyF10: keys.KeyF10,
		window.KeyF11: keys.KeyF11, window.KeyF12: keys.KeyF12, window.KeyHome: keys.KeyHome,
		window.KeyUp: keys.KeyUp, window.KeyPageUp: keys.KeyPageUp, window.KeyLeft: keys.KeyLeft,
		window.KeyRight: keys.KeyRight, window.KeyEnd: keys.KeyEnd, window.KeyDown: keys.KeyDown,
		window.KeyPageDown: keys.KeyPageDown, window.KeyInsert: keys.KeyInsert, window.KeyDelete: keys.KeyDelete,
		window.KeyF13: keys.KeyF13, window.KeyF24: keys.KeyF24, window.KeyKPEnter: keys.KeyKPEnter,
		window.KeyLeftCtrl: keys.KeyLeftCtrl, window.KeyRightCtrl: keys.KeyRightCtrl,
		window.KeyLeftShift: keys.KeyLeftShift, window.KeyRightShift: keys.KeyRightShift,
		window.KeyLeftAlt: keys.KeyLeftAlt, window.KeyRightAlt: keys.KeyRightAlt,
		window.KeyLeftSuper: keys.KeyLeftSuper, window.KeyRightSuper: keys.KeyRightSuper,
	}
	for k, want := range named {
		if got := keymap.Code(k); got != want {
			t.Errorf("%v = %d, want %d", k, got, want)
		}
	}
}

// TestViewKeypad: a keypad key that also types (#276) reaches the program
// once, whatever the keyboard mode.
func TestViewKeypad(t *testing.T) {
	v, h, p := newViewH(t)
	for _, c := range []struct {
		mode       string // set before
		reset      string // and after
		key        window.Key
		text, want string
	}{
		{"", "", window.KeyKP5, "5", "5"},
		{"", "", window.KeyKPDecimal, ",", ","}, // a German layout
		{"", "", window.KeyKPAdd, "+", "+"},
		{"\x1b=", "\x1b>", window.KeyKP5, "5", "5"}, // vim turns the mode on (#364)
		{"\x1b=", "\x1b>", window.KeyKPDecimal, ",", ","},
		{"\x1b=", "\x1b>", window.KeyKPAdd, "+", "+"},
		{"\x1b[>1u", "\x1b[<u", window.KeyKP5, "5", "5"},
		{"\x1b[>1u", "\x1b[<u", window.KeyKPDecimal, ",", ","},         // the layout's, not "."
		{"\x1b[>2u", "\x1b[<u", window.KeyKP5, "5", "5\x1b[53;129:3u"}, // and its release
		{"\x1b[>8u", "\x1b[<u", window.KeyKP5, "5", "\x1b[57404;129u"},
		{"\x1b[>24u", "\x1b[<u", window.KeyKPAdd, "+", "\x1b[57413;129;43u"},
		// The keypad's "=" types once too (#354).
		{"", "", window.KeyKPEqual, "=", "="},
		{"\x1b=", "\x1b>", window.KeyKPEqual, "=", "="},
		{"\x1b[>1u", "\x1b[<u", window.KeyKPEqual, "=", "="},
		{"\x1b[>8u", "\x1b[<u", window.KeyKPEqual, "=", "\x1b[57415;129u"},
		{"\x1b[>24u", "\x1b[<u", window.KeyKPEqual, "=", "\x1b[57415;129;61u"},
	} {
		if c.mode != "" {
			feed(t, h, p, v, c.mode)
		}
		h.Send(window.KeyEvent{Key: c.key, Pressed: true, Mods: window.ModNumLock})
		h.Send(window.TextEvent{Text: c.text})
		h.Send(window.KeyEvent{Key: c.key, Mods: window.ModNumLock})
		h.Send(window.TextEvent{Text: "|"}) // the end
		if got := p.take(t, len(c.want)+1); got != c.want+"|" {
			t.Errorf("mode %q, %v: %q, want %q", c.mode, c.key, got, c.want+"|")
		}
		if c.reset != "" {
			feed(t, h, p, v, c.reset)
		}
	}
}

// TestViewKeypadModes: the keypad's decimal key is KP_Separator where it
// types ",", its release is the same key as its press, and without Num
// Lock (or with Shift) the keypad navigates, unless the layout types (#276).
func TestViewKeypadModes(t *testing.T) {
	old := isMac
	t.Cleanup(func() { isMac = old })
	isMac = false
	v, h, p := newViewH(t)
	const num, shift = window.ModNumLock, window.ModShift
	for _, c := range []struct {
		mode, reset string
		key         window.Key
		mods        window.Mods
		text, want  string
	}{
		// "," on a German layout.
		{"\x1b[>8u", "\x1b[<u", window.KeyKPDecimal, num, ",", "\x1b[57416;129u"},
		{"\x1b[>26u", "\x1b[<u", window.KeyKPDecimal, num, ",", "\x1b[57416;129;44u\x1b[57416;129:3u"},
		{"\x1b[>26u", "\x1b[<u", window.KeyKPDecimal, num, ".", "\x1b[57409;129;46u\x1b[57409;129:3u"},
		{"\x1b[>2u", "\x1b[<u", window.KeyKPDecimal, num, ",", ",\x1b[44;129:3u"},
		{"\x1b[>3u", "\x1b[<u", window.KeyKPDecimal, num, ",", ",\x1b[57416;129:3u"},
		// The operators type with and without Num Lock.
		{"\x1b[>1u", "\x1b[<u", window.KeyKPDivide, 0, "÷", "÷"},
		// The application keypad is for the operators without Num Lock,
		// also under flags that change no presses.
		{"\x1b=", "\x1b>", window.KeyKPAdd, 0, "+", "\x1bOk"},
		{"\x1b=", "\x1b>", window.KeyKPEqual, 0, "=", "\x1bOX"},
		{"\x1b=\x1b[>4u", "\x1b[<u\x1b>", window.KeyKPAdd, 0, "+", "\x1bOk"},
		{"\x1b=\x1b[>4u", "\x1b[<u\x1b>", window.KeyKP5, num, "5", "5"},
		// Navigation.
		{"", "", window.KeyKP7, 0, "", "\x1b[H"},
		{"", "", window.KeyKP5, 0, "", "\x1b[E"},
		{"", "", window.KeyKPDecimal, 0, "", "\x1b[3~"},
		{"\x1b=", "\x1b>", window.KeyKP8, 0, "", "\x1b[A"},
		// Shift with Num Lock only chooses the key (#365).
		{"", "", window.KeyKP7, num | shift, "", "\x1b[H"},
		{"", "", window.KeyKP3, num | shift, "", "\x1b[6~"},
		{"\x1b=", "\x1b>", window.KeyKP2, num | shift, "", "\x1b[B"},
		{"", "", window.KeyKP2, num | shift | window.ModCtrl, "", "\x1b[1;5B"},
		{"", "", window.KeyKP2, shift, "", "\x1b[1;2B"},
		{"\x1b[>3u", "\x1b[<u", window.KeyKP7, num | shift, "", "\x1b[57423;129u\x1b[57423;129:3u"},
		{"\x1b[>3u", "\x1b[<u", window.KeyKP7, shift, "", "\x1b[57423;2u\x1b[57423;2:3u"},
		{"\x1b[>1u", "\x1b[<u", window.KeyKP7, 0, "", "\x1b[57423u"},
		{"\x1b[>3u", "\x1b[<u", window.KeyKP7, 0, "", "\x1b[57423u\x1b[57423;1:3u"},
		{"\x1b[>8u", "\x1b[<u", window.KeyKP7, 0, "", "\x1b[57423u"},
		// Layouts that type all the same: once, and as the digit.
		{"", "", window.KeyKP7, shift, "7", "7"},
		{"\x1b[>3u", "\x1b[<u", window.KeyKP7, 0, "7", "7\x1b[57406;1:3u"},
		{"\x1b[>24u", "\x1b[<u", window.KeyKP7, 0, "7", "\x1b[57406;;55u"},
		{"", "", window.KeyKP7, window.ModAlt, "7", "\x1b7"},
	} {
		if c.mode != "" {
			feed(t, h, p, v, c.mode)
		}
		// The backends queue the text with its key: no frame between them.
		h.Root().Handle(window.KeyEvent{Key: c.key, Pressed: true, Mods: c.mods})
		if c.text != "" {
			h.Root().Handle(window.TextEvent{Text: c.text})
		}
		h.Frame()
		h.Send(window.KeyEvent{Key: c.key, Mods: c.mods})
		h.Send(window.TextEvent{Text: "|"}) // the end
		if got := p.take(t, len(c.want)+1); got != c.want+"|" {
			t.Errorf("mode %q, %v, %v, text %q: %q, want %q", c.mode, c.key, c.mods, c.text, got, c.want+"|")
		}
		if c.reset != "" {
			feed(t, h, p, v, c.reset)
		}
	}
	// A navigation key is sent without waiting for its release.
	h.Send(window.KeyEvent{Key: window.KeyKP4, Pressed: true})
	h.Frame()
	if got := p.take(t, 3); got != "\x1b[D" {
		t.Errorf("KP4 held: %q", got)
	}
	h.Send(window.KeyEvent{Key: window.KeyKP4})

	// Shift+Page Up scrolls back from the keypad as well.
	if runtime.GOOS != "darwin" { // NavKey has the real system's answer
		feed(t, h, p, v, strings.Repeat("line\r\n", 100))
		top := v.c.top
		h.Send(window.KeyEvent{Key: window.KeyKP9, Pressed: true, Mods: shift})
		h.Send(window.KeyEvent{Key: window.KeyKP9, Mods: shift})
		if v.c.top == top {
			t.Error("Shift+keypad 9 did not scroll")
		}
	}

	// A Mac's keypad has no Num Lock and types, in the application keypad
	// mode too.
	isMac = true
	feed(t, h, p, v, "\x1b=")
	h.Send(window.KeyEvent{Key: window.KeyKP7, Pressed: true})
	h.Send(window.TextEvent{Text: "7"})
	h.Send(window.KeyEvent{Key: window.KeyKP7})
	h.Send(window.TextEvent{Text: "|"})
	if got := p.take(t, 2); got != "7|" {
		t.Errorf("KP7 on a Mac: %q", got)
	}
}

// TestViewKeyLayout: keys on layouts other than US, as KeyEvent.Layout
// tells them (#277).
func TestViewKeyLayout(t *testing.T) {
	old := isMac
	t.Cleanup(func() { isMac = old })
	isMac = false
	v, h, p := newViewH(t)
	const shift, ctrl, alt = window.ModShift, window.ModCtrl, window.ModAlt
	lay := func(pos window.Key, plain, shifted, typed rune, consumed window.Mods) window.KeyLayout {
		return window.KeyLayout{Position: pos, Plain: plain, Shifted: shifted, Typed: typed, Consumed: consumed}
	}
	fr0 := lay(window.Key0, 'à', '0', 'à', 0)
	fr7 := lay(window.Key7, 'è', '7', '7', shift)
	ruC := lay(window.KeyC, 'с', 'С', 'с', 0)
	de7 := lay(window.Key7, '7', '/', '/', shift)
	deU := lay(window.KeyLeftBracket, 'ü', 'Ü', 'ü', 0)
	for _, c := range []struct {
		name, mode, reset string
		key               window.Key
		mods              window.Mods
		layout            window.KeyLayout
		text, want        string
	}{
		{"French Alt+à", "", "", window.KeyUnknown, alt, fr0, "", "\x1bà"},
		{"French Alt+Shift+7", "", "", window.KeyUnknown, alt | shift, fr7, "", "\x1b7"},
		{"French à", "", "", window.KeyUnknown, 0, fr0, "à", "à"},
		{"Russian Alt+c", "", "", window.KeyUnknown, alt, ruC, "", "\x1bс"},
		{"Russian Ctrl+c", "", "", window.KeyUnknown, ctrl, ruC, "", "\x03"},
		{"Russian Ctrl+a beside AZERTY", "", "", window.KeyA, ctrl, lay(window.KeyQ, 'й', 'Й', 'й', 0), "", "\x01"},
		{"Russian Ctrl+/ beside Dvorak", "", "", window.KeySlash, ctrl, lay(window.KeyLeftBracket, 'х', 'Х', 'х', 0), "", "\x1f"},
		{"German Ctrl+Shift+7", "", "", window.Key7, ctrl | shift, de7, "", "\x1f"},
		{"US Ctrl+^", "", "", window.Key6, ctrl | shift, lay(window.Key6, '6', '^', '^', shift), "", "\x1e"},
		{"US Ctrl+_", "", "", window.KeyMinus, ctrl | shift, lay(window.KeyMinus, '-', '_', '_', shift), "", "\x1f"},
		{"US Ctrl+?", "", "", window.KeySlash, ctrl | shift, lay(window.KeySlash, '/', '?', '?', shift), "", "\x7f"},
		{"German Ctrl+ü", "", "", window.KeyUnknown, ctrl, deU, "", "ü"},
		{"US Ctrl+;", "", "", window.KeySemicolon, ctrl, lay(window.KeySemicolon, ';', ':', ';', 0), "", ";"},
		{"US Ctrl+Space", "", "", window.KeySpace, ctrl, lay(window.KeySpace, ' ', ' ', ' ', 0), "", "\x00"},
		{"German AltGr+Q on Windows", "", "", window.KeyQ, ctrl | alt, lay(window.KeyQ, 'q', 'Q', '@', ctrl|alt), "@", "@"},
		{"Ctrl+Alt+A on Windows", "", "", window.KeyA, ctrl | alt, lay(window.KeyA, 'a', 'A', 'a', 0), "", "\x1b\x01"},
		{"modifyOtherKeys", "\x1b[>4;2m", "\x1b[>4;0m", window.KeyUnknown, ctrl, deU, "", "\x1b[27;5;252~"},
		{"kitty, German Ctrl+Shift+7", "\x1b[>5u", "\x1b[<u", window.Key7, ctrl | shift, de7, "", "\x1b[55:47;6u"},
		{"kitty, German Ctrl+ü", "\x1b[>5u", "\x1b[<u", window.KeyUnknown, ctrl, deU, "", "\x1b[252::91;5u"},
		{"kitty, Russian Ctrl+c", "\x1b[>5u", "\x1b[<u", window.KeyUnknown, ctrl, ruC, "", "\x1b[1089::99;5u"},
		{"kitty without alternates", "\x1b[>1u", "\x1b[<u", window.KeyUnknown, ctrl, ruC, "", "\x1b[1089;5u"},
		{"kitty, text", "\x1b[>1u", "\x1b[<u", window.KeyUnknown, 0, ruC, "с", "с"},
		{"kitty, all keys", "\x1b[>31u", "\x1b[<u", window.Key7, shift, de7, "/", "\x1b[55:47;2;47u\x1b[55:47;2:3u"},
		{"kitty, all keys, AltGr on Windows", "\x1b[>24u", "\x1b[<u", window.KeyQ, ctrl | alt,
			lay(window.KeyQ, 'q', 'Q', '@', ctrl|alt), "@", "\x1b[113;;64u"},
	} {
		if c.mode != "" {
			feed(t, h, p, v, c.mode)
		}
		h.Root().Handle(window.KeyEvent{Key: c.key, Pressed: true, Mods: c.mods, Layout: c.layout})
		if c.text != "" {
			h.Root().Handle(window.TextEvent{Text: c.text})
		}
		h.Frame()
		up := c.layout
		up.Typed, up.Consumed = 0, 0
		h.Send(window.KeyEvent{Key: c.key, Mods: c.mods, Layout: up})
		h.Send(window.TextEvent{Text: "|"}) // the end
		if got := p.take(t, len(c.want)+1); got != c.want+"|" {
			t.Errorf("%s: %q, want %q", c.name, got, c.want+"|")
		}
		if c.reset != "" {
			feed(t, h, p, v, c.reset)
		}
	}
}

// What a press sends does not wait for a text that cannot matter, and a text
// that comes with it is not sent again.
func TestViewKeyWait(t *testing.T) {
	old := isMac
	t.Cleanup(func() { isMac = old })
	isMac = false
	v, h, p := newViewH(t)
	const ctrl, alt, super = window.ModCtrl, window.ModAlt, window.ModSuper
	for _, c := range []struct {
		name, mode string
		mac        bool
		key        window.Key
		mods       window.Mods
		text       string
		now, all   string // sent at the press, and in the end
	}{
		{"Ctrl+C", "", false, window.KeyC, ctrl, "c", "\x03", "\x03"},
		{"Alt+X", "", false, window.KeyX, alt, "x", "\x1bx", "\x1bx"},
		{"Up", "", false, window.KeyUp, 0, "", "\x1b[A", "\x1b[A"},
		{"a", "", false, window.KeyA, 0, "a", "", "a"},
		{"a dead key", "", false, window.KeyA, 0, "", "", ""},
		{"Super+A", "", false, window.KeyA, super, "a", "", "a"},
		{"Super+A, kitty", "\x1b[>1u", false, window.KeyA, super, "a", "\x1b[97;9u", "\x1b[97;9u"},
		{"a, all keys", "\x1b[>8u", false, window.KeyA, 0, "a", "", "\x1b[97u"},
		{"Option+E on a Mac", "", true, window.KeyE, alt, "é", "", "é"},
		{"Ctrl+Option+E on a Mac", "", true, window.KeyE, ctrl | alt, "", "\x05", "\x05"},
		{"Menu", "", false, window.KeyMenu, 0, "", "", ""},
	} {
		isMac = c.mac
		if c.mode != "" {
			feed(t, h, p, v, c.mode)
		}
		h.Root().Handle(window.KeyEvent{Key: c.key, Pressed: true, Mods: c.mods})
		if got := p.take(t, len(c.now)); got != c.now {
			t.Errorf("%s: the press sent %q, want %q", c.name, got, c.now)
		}
		if c.text != "" {
			h.Root().Handle(window.TextEvent{Text: c.text})
		}
		h.Root().Handle(window.KeyEvent{Key: c.key, Mods: c.mods})
		h.Send(window.TextEvent{Text: "|"})
		if got, want := p.take(t, len(c.all)-len(c.now)+1), c.all[len(c.now):]+"|"; got != want {
			t.Errorf("%s: then %q, want %q", c.name, got, want)
		}
		if c.mode != "" {
			feed(t, h, p, v, "\x1b[<u")
		}
	}
}

// An Option that the window has act as Alt chooses no character and no text
// comes: the terminal sends Alt at once (#564).
func TestViewOptionAsAlt(t *testing.T) {
	old := isMac
	t.Cleanup(func() { isMac = old })
	isMac = true
	v, h, p := newViewH(t)
	press := func(l window.KeyLayout, mods window.Mods) {
		h.Root().Handle(window.KeyEvent{Key: window.KeyE, Pressed: true, Mods: mods, Layout: l})
	}
	asAlt := window.KeyLayout{Position: window.KeyE, Plain: 'e', Shifted: 'E', Typed: 'e'}
	press(asAlt, window.ModAlt)
	if got := p.take(t, 2); got != "\x1be" {
		t.Errorf("as Alt: %q", got)
	}
	asAlt.Typed, asAlt.Consumed = 'E', window.ModShift
	press(asAlt, window.ModAlt|window.ModShift)
	if got := p.take(t, 2); got != "\x1bE" {
		t.Errorf("as Alt, with Shift: %q", got)
	}
	feed(t, h, p, v, "\x1b[>1u")
	asAlt.Typed, asAlt.Consumed = 'e', 0
	press(asAlt, window.ModAlt)
	if got := p.take(t, 7); got != "\x1b[101;3u" {
		t.Errorf("as Alt, kitty: %q", got)
	}
	feed(t, h, p, v, "\x1b[<u")
	chooses := window.KeyLayout{Position: window.KeyE, Plain: 'e', Shifted: 'E', Typed: '€', Consumed: window.ModAlt}
	press(chooses, window.ModAlt)
	h.Send(window.TextEvent{Text: "€"})
	if got := p.take(t, 3); got != "€" {
		t.Errorf("a character of Option's: %q", got)
	}
	// Keys without a character have none that Option could choose.
	for _, c := range []struct {
		key  window.Key
		want string
	}{{window.KeyLeft, "\x1b[1;3D"}, {window.KeyBackspace, "\x1b\x7f"}, {window.KeyEnter, "\x1b\r"}} {
		h.Root().Handle(window.KeyEvent{Key: c.key, Pressed: true, Mods: window.ModAlt, Layout: window.KeyLayout{Position: c.key}})
		if got := p.take(t, len(c.want)); got != c.want {
			t.Errorf("Option with key %d: %q, want %q", c.key, got, c.want)
		}
	}
}

// TestViewTyping sends keys, text, a paste and focus reports through a
// stream, and drops the text a Ctrl key already sent.
func TestViewTyping(t *testing.T) {
	v, h, p := newViewH(t)
	h.Type("ls")
	h.Press(window.KeyEnter, 0)
	if got := p.take(t, 3); got != "ls\r" {
		t.Fatalf("typed %q", got)
	}
	h.Send(window.KeyEvent{Key: window.KeyC, Pressed: true, Mods: window.ModCtrl})
	h.Send(window.TextEvent{Text: "c"})
	h.Send(window.KeyEvent{Key: window.KeyC, Pressed: false, Mods: window.ModCtrl})
	if got := p.take(t, 1); got != "\x03" {
		t.Fatalf("Ctrl+C sent %q", got)
	}
	v.Paste("a\nb")
	if got := p.take(t, 3); got != "a\rb" {
		t.Fatalf("paste %q", got)
	}
	feed(t, h, p, v, "\x1b[?2004h\x1b[?1004h")
	v.Paste("x\x1b[201~\x1b[2\x1b[201~01~y\x03")
	if got := p.take(t, 14); got != "\x1b[200~x\x1b[2y\x1b[201~" && !strings.HasSuffix(got, "y\x1b[201~") {
		t.Fatalf("bracketed paste %q", got)
	} else if strings.Count(got, "\x1b[201~") != 1 {
		t.Fatalf("bracketed paste ended early: %q", got)
	}
	h.Root().SetFocus(nil)
	if got := p.take(t, 3); got != "\x1b[O" {
		t.Fatalf("focus out sent %q", got)
	}
	// IME: a commit is sent, a preedit is not.
	v.Focus()
	h.Frame()
	if got := p.take(t, 3); got != "\x1b[I" {
		t.Fatalf("focus in sent %q", got)
	}
	h.IME(window.IMEEvent{Preedit: "にほ"})
	h.IME(window.IMEEvent{Commit: "日本"})
	if got := p.take(t, len("日本")); !strings.HasSuffix(got, "日本") {
		t.Fatalf("IME sent %q", got)
	}
}

// TestViewMouse checks mouse reports in the X10 and SGR encodings, the
// wheel, Shift keeping selection, and the alternate screen's wheel.
func TestViewMouse(t *testing.T) {
	v, h, p := newViewH(t)
	feed(t, h, p, v, "\x1b[?1000h")
	r := v.c.cellRect(v.c.scr.LastLine()-int64(v.c.rows)+1+2, 3)
	x, y := r.X+1, r.Y+1
	h.Click(x, y)
	if got := p.take(t, 12); got != "\x1b[M $#\x1b[M#$#" {
		t.Fatalf("X10 click %q", got)
	}
	feed(t, h, p, v, "\x1b[?1006h")
	h.Click(x, y)
	if got := p.take(t, 18); got != "\x1b[<0;4;3M\x1b[<0;4;3m" {
		t.Fatalf("SGR click %q", got)
	}
	h.Scroll(x, y, 0, 1)
	if got := p.take(t, 27); got != strings.Repeat("\x1b[<65;4;3M", 3) {
		t.Fatalf("wheel %q", got)
	}
	// Shift+drag selects instead.
	h.Send(window.KeyEvent{Key: window.KeyLeftShift, Pressed: true, Mods: window.ModShift})
	h.Drag(x, y, x+40, y, 3)
	h.Send(window.KeyEvent{Key: window.KeyLeftShift, Pressed: false})
	if got := p.take(t, 0); got != "" {
		t.Fatalf("Shift+drag reported %q", got)
	}
	// Mouse off, alternate screen: the wheel sends arrows.
	feed(t, h, p, v, "\x1b[?1000l\x1b[?1049h")
	h.Scroll(x, y, 0, -1)
	if got := p.take(t, 9); got != "\x1b[A\x1b[A\x1b[A" {
		t.Fatalf("alt-screen wheel %q", got)
	}
}

// TestViewProgramRequests checks the title, the bell, notifications,
// OSC 52 through OnClipboard, and that reading the clipboard is refused.
func TestViewProgramRequests(t *testing.T) {
	v, h, p := newViewH(t)
	var title string
	bells, allowed := 0, true
	var notes []vt.Notification
	v.OnTitle = func(s string) { title = s }
	v.OnBell = func() { bells++ }
	v.OnNotify = func(n vt.Notification) { notes = append(notes, n) }
	v.OnClipboard = func(string) bool { return allowed }
	h.Root().SetClipboard("secret")
	feed(t, h, p, v, "\x1b]2;"+strings.Repeat("t", 1000)+"\x07\x07\x1b]9;hello\x07\x1b]52;c;aGk=\x07\x1b]52;c;?\x07")
	if len(title) != maxTitle || bells != 1 || len(notes) != 1 || notes[0].Body != "hello" && notes[0].Title != "hello" {
		t.Fatalf("title %d bytes, bells %d, notes %+v", len(title), bells, notes)
	}
	if got := h.Root().Clipboard(); got != "hi" {
		t.Fatalf("clipboard %q", got)
	}
	if got := p.take(t, 0); strings.Contains(got, "52") {
		t.Fatalf("clipboard read answered: %q", got)
	}
	allowed = false
	feed(t, h, p, v, "\x1b]52;c;bm8=\x07")
	if got := h.Root().Clipboard(); got != "hi" {
		t.Fatalf("refused set changed the clipboard to %q", got)
	}
	el := h.Find(a11y.RoleTerminal, "Terminal")
	if !el.Exists() || !el.Has(a11y.Editable) {
		t.Fatal("a11y node")
	}
}

// TestViewExitOnEOF checks OnExit after the stream ends, once its last
// output is on the screen.
func TestViewExitOnEOF(t *testing.T) {
	v, h, p := newViewH(t)
	exited := false
	var shown string
	v.OnExit = func(err error) {
		exited = true
		shown = v.c.accessRows(true)
		if err != nil {
			t.Errorf("exit error %v", err)
		}
	}
	go func() {
		p.w.Write([]byte("bye"))
		p.w.Close()
	}()
	for i := 0; i < 5000 && !exited; i++ {
		time.Sleep(time.Millisecond)
		h.Frame()
	}
	if !exited || !strings.Contains(shown, "bye") {
		t.Fatalf("exited %v, screen %q", exited, shown)
	}
}

func needPty(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("pty test uses /bin/sh")
	}
	if _, err := os.Stat("/dev/ptmx"); err != nil {
		t.Skip("no /dev/ptmx")
	}
}

// TestViewStartShell runs /bin/sh on a real pty: output, typed input,
// the size the program sees, and OnExit with the exit status.
func TestViewStartShell(t *testing.T) {
	needPty(t)
	v := NewView(nil)
	th, _ := widgettest.Theme(widget.Light)
	h := widgettest.New(t, v, &widgettest.Options{Width: 500, Height: 300, Theme: th})
	h.Frame()
	var exitErr error
	exited := false
	v.OnExit = func(err error) { exitErr, exited = err, true }
	cmd := exec.Command("/bin/sh", "-c", `stty size; printf 'ready\n'; read x; echo "got $x"; exit 3`)
	if err := v.Start(cmd); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { v.Close() })
	v.Focus()
	wait := func(s string) {
		t.Helper()
		for i := 0; i < 10000; i++ {
			if strings.Contains(v.c.accessRows(true), s) {
				return
			}
			time.Sleep(time.Millisecond)
			h.Frame()
		}
		t.Fatalf("%q not shown; screen %q", s, v.c.accessRows(true))
	}
	wait("ready")
	cols, rows := v.Size()
	if !strings.Contains(v.c.accessRows(true), strings.Join([]string{itoa(rows), itoa(cols)}, " ")) {
		t.Fatalf("stty size does not show %dx%d: %q", cols, rows, v.c.accessRows(true))
	}
	h.Type("abc")
	h.Press(window.KeyEnter, 0)
	wait("got abc")
	for i := 0; i < 10000 && !exited; i++ {
		time.Sleep(time.Millisecond)
		h.Frame()
	}
	ee, ok := exitErr.(*exec.ExitError)
	if !exited || !ok || ee.ExitCode() != 3 {
		t.Fatalf("exited %v with %v", exited, exitErr)
	}
}

// TestViewCloseEndsReader checks that Close ends a running program and
// its reader, and OnExit follows.
func TestViewCloseEndsReader(t *testing.T) {
	needPty(t)
	v := NewView(nil)
	th, _ := widgettest.Theme(widget.Light)
	h := widgettest.New(t, v, &widgettest.Options{Width: 300, Height: 200, Theme: th})
	h.Frame()
	exited := false
	v.OnExit = func(error) { exited = true }
	if err := v.Start(exec.Command("/bin/sh", "-c", "printf 'x\n'; exec cat")); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5000 && !strings.Contains(v.c.accessRows(true), "x"); i++ {
		time.Sleep(time.Millisecond)
		h.Frame()
	}
	v.Close()
	for i := 0; i < 10000 && !exited; i++ {
		time.Sleep(time.Millisecond)
		h.Frame()
	}
	if !exited {
		t.Fatal("OnExit did not follow Close")
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

// TestViewReviewCases covers S4 review findings: a release after the
// program stopped taking the mouse, touchpad steps adding up, a title
// with invalid UTF-8, and a paste's control characters.
func TestViewReviewCases(t *testing.T) {
	v, h, p := newViewH(t)
	var title string
	v.OnTitle = func(s string) { title = s }
	feed(t, h, p, v, "\x1b[?1000h\x1b[?1006h")
	r := v.c.cellRect(v.c.scr.LastLine()-int64(v.c.rows)+1, 0)
	h.MouseDown(window.ButtonLeft, r.X+1, r.Y+1)
	if got := p.take(t, 9); got != "\x1b[<0;1;1M" {
		t.Fatalf("press %q", got)
	}
	feed(t, h, p, v, "\x1b[?1000l")
	h.MouseUp(window.ButtonLeft, r.X+1, r.Y+1)
	if got := p.take(t, 0); got != "" {
		t.Fatalf("release after mouse off sent %q", got)
	}
	feed(t, h, p, v, "\x1b[?1000h")
	for range 10 {
		h.Send(window.ScrollEvent{X: r.X + 1, Y: r.Y + 1, DY: 0.2, Precise: true})
	}
	if got := p.take(t, 9); strings.Count(got, "\x1b[<65;") != 1 {
		t.Fatalf("ten small touchpad steps sent %q", got)
	}
	feed(t, h, p, v, "\x1b]2;\xff"+strings.Repeat("a", 300)+"\x07")
	if !strings.HasPrefix(title, "\uFFFDaaa") || len(title) > maxTitle {
		t.Fatalf("title %q", title)
	}
	if got := pasteSafe("a\x1b[A\x15b\tc\u009bd\r"); got != "a[Ab\tcd\r" {
		t.Fatalf("pasteSafe %q", got)
	}
}

// TestViewExitWithChildLeft checks OnExit follows the program's exit
// even when a process it started keeps the terminal open.
func TestViewExitWithChildLeft(t *testing.T) {
	needPty(t)
	v := NewView(nil)
	th, _ := widgettest.Theme(widget.Light)
	h := widgettest.New(t, v, &widgettest.Options{Width: 300, Height: 200, Theme: th})
	h.Frame()
	var exitErr error
	exited := false
	v.OnExit = func(err error) { exitErr, exited = err, true }
	if err := v.Start(exec.Command("/bin/sh", "-c", "sleep 30 & exit 4")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { v.Close() })
	start := time.Now()
	for time.Since(start) < 10*time.Second && !exited {
		time.Sleep(time.Millisecond)
		h.Frame()
	}
	ee, ok := exitErr.(*exec.ExitError)
	if !exited || !ok || ee.ExitCode() != 4 {
		t.Fatalf("exited %v with %v after %v", exited, exitErr, time.Since(start))
	}
}

// TestViewKittyAllKeysLayout checks that under kitty's "all keys as
// escapes" a printable key carries the character the layout typed.
func TestViewKittyAllKeysLayout(t *testing.T) {
	v, h, p := newViewH(t)
	feed(t, h, p, v, "\x1b[>24u") // all keys as escapes + associated text
	h.Send(window.KeyEvent{Key: window.Key2, Pressed: true})
	h.Send(window.TextEvent{Text: "é"})
	h.Send(window.KeyEvent{Key: window.Key2, Pressed: false})
	got := p.take(t, 6)
	if !strings.HasPrefix(got, "\x1b[233;;233u") {
		t.Fatalf("AZERTY é sent %q", got)
	}
}

// TestOutputWriteOrder checks Write keeps its place after writer output
// still being shown, and Shift+wheel scrolls the history.
func TestOutputWriteOrder(t *testing.T) {
	o, h := newOutputH(t, nil, 400, 200)
	o.c.enqueue([]byte(strings.Repeat("x", 2*feedBudget)+"\r\nfirst\r\n"), nil)
	o.WriteString("second\n")
	for i := 0; i < 5000 && len(o.c.queue) > 0; i++ {
		h.Frame()
	}
	if txt := o.Text(); !strings.HasSuffix(txt, "first\nsecond") {
		t.Fatalf("order: %q", txt[len(txt)-20:])
	}
	for range 50 {
		o.WriteString("line\n")
	}
	h.Send(window.ScrollEvent{X: 100, Y: 100, DY: -1, Mods: window.ModShift})
	for range 30 {
		h.Advance(16 * time.Millisecond)
		h.Frame()
	}
	if o.Following() {
		t.Fatal("Shift+wheel did not scroll")
	}
}

// TestViewZoomSameGrid checks that a zoom that changes the cells'
// device pixels but not the columns and rows still tells the program
// the new pixel sizes (in-band resize report). Under loose constraints
// a View measures 20 columns by 4 rows at any zoom.
func TestViewZoomSameGrid(t *testing.T) {
	v := NewView(nil)
	v.Grow = 0
	th, _ := widgettest.Theme(widget.Dark)
	h := widgettest.New(t, widget.Row(widget.Column(v, widget.NewSpacer()), widget.NewSpacer()),
		&widgettest.Options{Width: 800, Height: 600, Theme: th})
	p := newPipeRW()
	v.Attach(p)
	t.Cleanup(func() { v.Close() })
	h.Frame()
	c := v.c
	cols, rows := c.cols, c.rows
	var pixels [][2]int
	v.OnPixels = func(w, h int) { pixels = append(pixels, [2]int{w, h}) }
	feed(t, h, p, v, "\x1b[?2048h")
	report := func() string {
		return fmt.Sprintf("\x1b[48;%d;%d;%d;%dt", rows, cols, rows*c.cellPx[1], cols*c.cellPx[0])
	}
	if want, got := report(), p.take(t, len(report())); got != want {
		t.Fatalf("report on 2048h %q, want %q", got, want)
	}
	px1 := c.cellPx
	h.Root().SetUIScale(2)
	h.Frame()
	if c.cols != cols || c.rows != rows {
		t.Fatalf("grid %dx%d at zoom 2, want %dx%d", c.cols, c.rows, cols, rows)
	}
	if c.cellPx == px1 {
		t.Fatalf("cell pixels %v unchanged at zoom 2", c.cellPx)
	}
	if want, got := report(), p.take(t, len(report())); got != want {
		t.Errorf("report at zoom 2 %q, want %q", got, want)
	}
	if want := [2]int{cols * c.cellPx[0], rows * c.cellPx[1]}; len(pixels) != 1 || pixels[0] != want {
		t.Errorf("OnPixels got %v at zoom 2, want one %v", pixels, want)
	}
}

// TestViewPixels checks PixelSize before and after the first layout and
// that a resize calls OnPixels once, after OnResize, with sizes that
// match the new grid.
func TestViewPixels(t *testing.T) {
	v := NewView(nil)
	if w, h := v.PixelSize(); w != 0 || h != 0 {
		t.Errorf("PixelSize before a layout %d,%d", w, h)
	}
	var log []string
	v.OnResize = func(cols, rows int) { log = append(log, fmt.Sprintf("grid %d %d", cols, rows)) }
	v.OnPixels = func(w, h int) { log = append(log, fmt.Sprintf("px %d %d", w, h)) }
	th, _ := widgettest.Theme(widget.Dark)
	h := widgettest.New(t, v, &widgettest.Options{Width: 800, Height: 600, Theme: th})
	t.Cleanup(func() { v.Close() })
	want := func() string {
		cols, rows := v.Size()
		return fmt.Sprintf("[grid %d %d px %d %d]", cols, rows, cols*v.c.cellPx[0], rows*v.c.cellPx[1])
	}
	h.Frame()
	if got := fmt.Sprint(log); got != want() {
		t.Errorf("first layout: %s, want %s", got, want())
	}
	// A window of the grid's first size changes only the pixels.
	u := NewView(nil)
	calls := 0
	u.OnPixels = func(w, h int) {
		calls++
		if pw, ph := u.PixelSize(); w != pw || h != ph || w == 0 {
			t.Errorf("OnPixels(%d, %d), PixelSize %d, %d", w, h, pw, ph)
		}
	}
	hu := widgettest.New(t, u, &widgettest.Options{Width: int(math.Ceil(80*v.c.cw + 2*pad)), Height: int(math.Ceil(24*v.c.ch + 2*pad)), Theme: th})
	t.Cleanup(func() { u.Close() })
	hu.Frame()
	if cols, rows := u.Size(); cols != 80 || rows != 24 || calls != 1 {
		t.Errorf("a %dx%d window: %d OnPixels calls, want 80x24 and 1", cols, rows, calls)
	}
	log = nil
	h.Resize(400, 300)
	h.Frame()
	if got := fmt.Sprint(log); got != want() {
		t.Errorf("resize: %s, want %s", got, want())
	}
}

// TestViewScrollEnd: the end of a touchpad scroll is no wheel notch for
// a program that asked for the mouse or is on the alternate screen, and
// leaves the history where it is (#282).
func TestViewScrollEnd(t *testing.T) {
	v, h, p := newViewH(t)
	end := window.ScrollEvent{X: 100, Y: 100, Precise: true, End: true}
	feed(t, h, p, v, strings.Repeat("line\r\n", 100))
	h.Scroll(100, 100, 0, -1)
	h.Settle(100) // the wheel glides
	off := v.c.bar.Offset()
	h.Send(end)
	h.Settle(100)
	if v.c.bar.Offset() != off {
		t.Errorf("history moved from %v to %v", off, v.c.bar.Offset())
	}
	for _, mode := range []string{"\x1b[?1000h", "\x1b[?1000h\x1b[?1006h", "\x1b[?1000l\x1b[?1049h"} {
		feed(t, h, p, v, mode)
		p.take(t, 0)
		h.Send(end)
		h.Send(window.KeyEvent{Key: window.KeyUp, Pressed: true}) // the next thing sent
		h.Send(window.KeyEvent{Key: window.KeyUp})
		if got := p.take(t, 3); got != "\x1b[A" {
			t.Errorf("after %q an end sent %q", mode, got)
		}
	}
}
