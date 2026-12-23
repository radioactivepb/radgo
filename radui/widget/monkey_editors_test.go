package widget

import (
	"fmt"
	"math"
	"math/rand"
	"os"
	"runtime/debug"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/testutil"
	"git.radon.win/radon/radgo/radui/window"
)

var monkeyValid = []string{"a", "b", " ", "\n", "\t", "é", "世界", "😀", "👨‍👩‍👧", "e\u0301", "אב", "مرحبا", "abc def", "\r\n", "x", ".", "(", ")", "{", "}", "\"", "0", "\u200d", "\u2028", "🇩🇪", "ｆ", "    ", "word ", "longwordlongwordlongword"}
var monkeyBad = []string{"\xff", "\xe4\xb8", "\xf0\x9f", "\x00", "\r", "\u0085", "\ufffd", "\x80", "\xed\xa0\x80"}

func monkeyStr(r *rand.Rand, hostile bool) string {
	s := ""
	for n := r.Intn(4); n >= 0; n-- {
		if hostile && r.Intn(4) == 0 {
			s += monkeyBad[r.Intn(len(monkeyBad))]
		} else {
			s += monkeyValid[r.Intn(len(monkeyValid))]
		}
	}
	return s
}

type monkeyEd interface {
	Widget
	Text() string
	Selection() (int, int)
	Select(a, c int)
	Replace(s, e int, t string)
}

func monkeyRun(t *testing.T, name string, mk func() monkeyEd, seed int64, hostile bool, steps int) (failure string) {
	r := rand.New(rand.NewSource(seed))
	ed := mk()
	root, host := newTestRoot(t, 60+r.Intn(300), 30+r.Intn(200), ed)
	root.SetFocus(ed)
	var log []string
	defer func() {
		if p := recover(); p != nil {
			tail := log
			if len(tail) > 12 {
				tail = tail[len(tail)-12:]
			}
			failure = fmt.Sprintf("%s seed %d hostile %v: panic: %v\nlast ops: %v\n%s", name, seed, hostile, p, tail, monkeyStack())
		}
	}()
	rint := func(n int) int {
		switch r.Intn(12) {
		case 0:
			return -1 - r.Intn(5)
		case 1:
			return n + 1 + r.Intn(5)
		case 2:
			return math.MaxInt
		case 3:
			return math.MinInt
		}
		return r.Intn(n + 1)
	}
	mods := []window.Mods{0, 0, 0, window.ModShift, window.ModCtrl, window.ModCtrl | window.ModShift, window.ModAlt, window.ModAlt | window.ModShift, window.ModSuper}
	for i := 0; i < steps; i++ {
		n := len(ed.Text())
		var op string
		switch k := r.Intn(20); {
		case k < 6:
			key := window.Key(1 + r.Intn(100))
			m := mods[r.Intn(len(mods))]
			op = fmt.Sprintf("key %d mods %d", key, m)
			log = append(log, op)
			root.Handle(window.KeyEvent{Key: key, Pressed: true, Mods: m})
			root.Handle(window.KeyEvent{Key: key, Pressed: false, Mods: m})
		case k < 10:
			s := monkeyStr(r, hostile)
			op = fmt.Sprintf("text %q", s)
			log = append(log, op)
			root.Handle(window.TextEvent{Text: s})
		case k < 12:
			e := window.IMEEvent{Preedit: monkeyStr(r, hostile), Commit: "", DeleteBefore: 0, DeleteAfter: 0}
			if r.Intn(2) == 0 {
				e.Preedit = ""
			}
			if r.Intn(2) == 0 {
				e.Commit = monkeyStr(r, hostile)
			}
			e.CursorBegin, e.CursorEnd = rint(len(e.Preedit)), rint(len(e.Preedit))
			if r.Intn(3) == 0 {
				e.DeleteBefore, e.DeleteAfter = rint(n), rint(n)
				if !hostile {
					e.DeleteBefore, e.DeleteAfter = max(0, min(e.DeleteBefore, 8)), max(0, min(e.DeleteAfter, 8))
				}
			}
			op = fmt.Sprintf("ime %+v", e)
			log = append(log, op)
			root.Handle(e)
		case k < 14:
			x, y := float64(r.Intn(host.w+40)-20), float64(r.Intn(host.h+40)-20)
			m := mods[r.Intn(len(mods))]
			b := []window.Button{window.ButtonLeft, window.ButtonLeft, window.ButtonLeft, window.ButtonMiddle}[r.Intn(4)]
			op = fmt.Sprintf("click %v,%v mods %d button %d", x, y, m, b)
			log = append(log, op)
			root.Handle(window.PointerEvent{Kind: window.PointerMove, X: x, Y: y})
			if r.Intn(3) == 0 { // press and hold, or release, on its own
				root.Handle(window.ButtonEvent{Button: b, Pressed: r.Intn(3) > 0, X: x, Y: y, Mods: m})
				break
			}
			for c := r.Intn(3); c >= 0; c-- {
				root.Handle(window.ButtonEvent{Button: b, Pressed: true, X: x, Y: y, Mods: m})
				if r.Intn(3) == 0 {
					x2, y2 := float64(r.Intn(host.w+40)-20), float64(r.Intn(host.h+40)-20)
					root.Handle(window.PointerEvent{Kind: window.PointerMove, X: x2, Y: y2})
				}
				root.Handle(window.ButtonEvent{Button: b, Pressed: false, X: x, Y: y, Mods: m})
			}
		case k < 15:
			op = "scroll"
			log = append(log, op)
			root.Handle(window.ScrollEvent{DX: float64(r.Intn(7) - 3), DY: float64(r.Intn(21) - 10), X: 10, Y: 10, Mods: mods[r.Intn(len(mods))]})
		case k < 17:
			a, c := rint(n), rint(n)
			s := monkeyStr(r, hostile)
			if r.Intn(2) == 0 {
				op = fmt.Sprintf("Select(%d,%d)", a, c)
				log = append(log, op)
				ed.Select(a, c)
			} else {
				op = fmt.Sprintf("Replace(%d,%d,%q)", a, c, s)
				log = append(log, op)
				ed.Replace(a, c, s)
			}
		case k < 18:
			tree := root.AccessTree("t")
			var ids []uint64
			for id := range tree.Nodes {
				ids = append(ids, id)
			}
			if len(ids) == 0 {
				continue
			}
			// deterministic pick
			id := ids[0]
			for _, x := range ids {
				if x > id {
					id = x
				}
			}
			if r.Intn(2) == 0 && tree.Focus != 0 {
				id = tree.Focus
			}
			req := a11y.Request{Node: id, Kind: a11y.RequestKind(1 + r.Intn(6)), Action: a11y.Action(r.Intn(12)), Number: float64(r.Intn(10)), Str: monkeyStr(r, hostile), Start: rint(n), End: rint(n)}
			op = fmt.Sprintf("access %+v", req)
			log = append(log, op)
			root.HandleAccess(req)
		case k < 19:
			host.w, host.h = r.Intn(400), r.Intn(300)
			op = fmt.Sprintf("resize %d %d", host.w, host.h)
			log = append(log, op)
			root.Handle(window.ResizeEvent{Width: host.w, Height: host.h})
		default:
			op = "paint"
			log = append(log, op)
			root.Layout()
			root.Paint(host.Framebuffer())
		}
		txt := ed.Text()
		a, c := ed.Selection()
		if a < 0 || c < 0 || a > len(txt) || c > len(txt) {
			return fmt.Sprintf("%s seed %d hostile %v step %d: selection %d,%d outside text of %d bytes after %s", name, seed, hostile, i, a, c, len(txt), op)
		}
		if !hostile && !utf8.ValidString(txt) {
			tail := log
			if len(tail) > 8 {
				tail = tail[len(tail)-8:]
			}
			return fmt.Sprintf("%s seed %d step %d: text is not valid UTF-8 after valid input only: %q\nlast ops: %v", name, seed, i, txt, tail)
		}
	}
	root.Layout()
	root.Paint(host.Framebuffer())
	return ""
}

func monkeyStack() string {
	b := debug.Stack()
	lines := strings.Split(string(b), "\n")
	var out []string
	for _, l := range lines {
		if strings.Contains(l, "/widget/") || strings.Contains(l, "/text/") {
			out = append(out, strings.TrimSpace(l))
		}
	}
	if len(out) > 8 {
		out = out[:8]
	}
	return strings.Join(out, "\n")
}

type monkeyCE struct{ *CodeEditor }
type monkeyTA struct{ *TextArea }
type monkeyTF struct{ *TextField }

// monkeySeeds returns how many seeds a monkey test runs: a few by default
// so the suite stays fast, fewer with -short or -race, or
// RADUI_MONKEY_SEEDS for a long hunt. The seeds are fixed, so a failure
// repeats.
func monkeySeeds(def, short int) int {
	if s := os.Getenv("RADUI_MONKEY_SEEDS"); s != "" {
		if n, err := strconv.Atoi(s); err == nil {
			return n
		}
	}
	if smallRuns() {
		return short
	}
	return def
}

// smallRuns reports whether the heaviest random tests should do fewer
// rounds: with -short, and with -race, where the package would otherwise
// take longer than go test's 20 minutes on GitHub's runners.
func smallRuns() bool { return testing.Short() || testutil.RaceEnabled }

// TestMonkeyEditors sends random key, text, IME, pointer, accessibility,
// resize and paint events to each text editor widget. Nothing may panic,
// the selection stays inside the text, and valid input keeps the text
// valid UTF-8. From the 0.2.0 bug hunt (#179, #180).
func TestMonkeyEditors(t *testing.T) {
	seeds := monkeySeeds(12, 3)
	kinds := map[string]func() monkeyEd{
		"CodeEditor": func() monkeyEd { return NewCodeEditor() },
		"TextArea":   func() monkeyEd { return NewTextArea() },
		"TextAreaNoWrap": func() monkeyEd {
			a := NewTextArea()
			a.SetWrap(false)
			return a
		},
		"TextField": func() monkeyEd { return NewTextField("hint") },
		"Password":  func() monkeyEd { return NewPasswordField("pw") },
	}
	_ = gfx.Rect{}
	fails := 0
	for name, mk := range kinds {
		for seed := int64(0); seed < int64(seeds); seed++ {
			for _, hostile := range []bool{false, true} {
				if f := monkeyRun(t, name, mk, seed, hostile, 250); f != "" {
					fails++
					if fails <= 12 {
						t.Error(f)
					}
				}
			}
		}
	}
}
