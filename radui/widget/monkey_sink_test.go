package widget

import (
	"fmt"
	"math/rand"
	"os"
	"strconv"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/intl/locale"
	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

func sinkRun(t *testing.T, seed int64, steps int) (failure string) {
	r := rand.New(rand.NewSource(seed))
	var log []string
	var dump func() string
	defer func() {
		if dump != nil && os.Getenv("FABLE_DUMP") != "" {
			defer func() { fmt.Println(dump()) }()
		}
		if p := recover(); p != nil {
			tail := log
			if len(tail) > 14 {
				tail = tail[len(tail)-14:]
			}
			failure = fmt.Sprintf("seed %d: panic: %v\nlast ops: %v\n%s", seed, p, tail, monkeyStack())
		}
	}()
	tasks := []string{"a", "b", "c", "d", "e", "f"}
	reorder := NewList(len(tasks), func(i int) string { return tasks[i] })
	reorder.Reorderable = true
	reorder.Multi = r.Intn(2) == 0
	reorder.OnMove = func(rows []int, to int) { MoveRows(tasks, rows, to) }
	big := NewList(1000, func(i int) string { return "Row " + strconv.Itoa(i) })
	big.Multi = true
	type node struct {
		name string
		kids []*node
	}
	mk := func(name string, kids ...*node) *node { return &node{name, kids} }
	tree := NewTree([]*node{mk("src", mk("main.go"), mk("w", mk("b.go"), mk("l.go"))), mk("docs", mk("R.md")), mk("go.mod")},
		func(n *node) []*node { return n.kids }, func(n *node) string { return n.name })
	tabs := NewTabBar()
	docs := []string{"one", "two", "three", "four with a long title", "five"}
	for _, s := range docs {
		tabs.Add(s)
	}
	tabs.Reorderable = true
	tabs.OnSelect = func(i int) { tabs.Select(i) }
	tabs.OnClose = func(i int) { tabs.Remove(i) }
	tabs.OnReorder = func(from, to int) {}
	spin := NewSpinBox(-1e6, 1e6, 1234.5, 0.5, nil)
	spin.Decimals = r.Intn(3)
	spin.LocaleFormat = true
	spin.Locale = []string{"de-DE", "en-IN", "ar-EG", "fr-FR", "de-CH", "fa", "", "tok", "xx-invalid-"}[r.Intn(9)]
	date := NewDatePicker(time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC), nil)
	cal := NewCalendar(time.Date(2024, 2, 29, 0, 0, 0, 0, time.UTC), nil)
	drop := NewDropdown([]string{"x", "y", "z"}, 0, nil)
	color := NewColorButton(gfx.RGB(10, 20, 30), nil)
	slider := NewSlider(0, 10, 3, nil)
	table := NewTable([]TableColumn{{Title: "A"}, {Title: "B", Width: 40}, {Title: "C"}}, 50, func(row, col int) string { return strconv.Itoa(row * col) })
	search := NewSearchField("find", nil)
	field := NewTextField("f")
	pw := NewPasswordField("p")
	area := NewTextArea()
	code := NewCodeEditor()
	code.SetText("func main() {\n\tprintln(\"hi\")\n}\n")
	check := NewCheckbox("c", nil)
	sw := NewSwitch("s", nil)
	radio := NewRadioGroup(nil)
	exp := NewExpander("more", Column(NewLabel("inside"), NewButton("in", nil)))
	md := NewMarkdownView("# T\n\n- a\n- b\n\n[l](http://x)\n\n| a | b |\n|---|---|\n| 1 | 2 |\n")
	pal := NewCommandPalette([]Command{{Title: "Save"}, {Title: "Open File", Shortcut: "Primary+O"}, {Title: "Disabled", Disabled: true}, {Title: "Zoom"}})
	menu := NewMenuBar()
	pages := NewTabs()
	left := Column(tabs, Row(Grow(reorder, 1), Grow(tree, 1), Grow(big, 1)), Row(spin, date, drop, color), slider, search, Row(field, pw), check, sw, radio.NewRadio("r1"), radio.NewRadio("r2"), exp)
	right := Column(Grow(table, 1), Grow(area, 1), Grow(code, 1), cal, md)
	split := NewSplitView(Horizontal, left, right)
	_ = pages
	dump = func() string {
		out := ""
		for n, f := range map[string]*TextField{"spin": spin.field, "field": field, "pw": pw, "date": nil} {
			if f != nil {
				out += fmt.Sprintf("%s: len %d caret %d anchor %d text %q\n", n, len(f.ed.text), f.ed.caret, f.ed.anchor, f.ed.text)
			}
		}
		out += fmt.Sprintf("area: len %d caret %d anchor %d\n", len(area.ed.text), area.ed.caret, area.ed.anchor)
		return out
	}
	root, host := newTestRoot(t, 500+r.Intn(500), 300+r.Intn(500), Column(menu, Grow(NewScrollView(split), 1)))
	if r.Intn(3) == 0 {
		root.SetDirection(DirRTL)
	}
	if r.Intn(3) == 0 {
		if tag, err := locale.Parse([]string{"ar-EG", "he-IL", "ja-JP", "de-DE"}[r.Intn(4)]); err == nil {
			root.SetLocale(tag)
		}
	}
	mods := []window.Mods{0, 0, 0, 0, window.ModShift, window.ModCtrl, window.ModCtrl | window.ModShift, window.ModAlt, window.ModAlt | window.ModShift}
	px, py := 10.0, 10.0
	down := false
	for i := 0; i < steps; i++ {
		var op string
		switch k := r.Intn(40); {
		case k < 8:
			key := window.Key(1 + r.Intn(100))
			if r.Intn(2) == 0 {
				key = []window.Key{window.KeyTab, window.KeyEnter, window.KeySpace, window.KeyEscape, window.KeyUp, window.KeyDown, window.KeyLeft, window.KeyRight, window.KeyPageUp, window.KeyPageDown, window.KeyHome, window.KeyEnd, window.KeyDelete, window.KeyBackspace, window.KeyF10, window.KeyMenu}[r.Intn(16)]
			}
			m := mods[r.Intn(len(mods))]
			op = fmt.Sprintf("key %d mods %d", key, m)
			log = append(log, op)
			root.Handle(window.KeyEvent{Key: key, Pressed: true, Mods: m})
			root.Handle(window.KeyEvent{Key: key, Pressed: false, Mods: m})
		case k < 11:
			s := monkeyStr(r, r.Intn(4) == 0)
			if r.Intn(3) == 0 {
				s = []string{"1", "2", ",", ".", "-", "5", " ", "١", "’"}[r.Intn(9)]
			}
			op = fmt.Sprintf("text %q", s)
			log = append(log, op)
			root.Handle(window.TextEvent{Text: s})
		case k < 22:
			if r.Intn(3) > 0 {
				px, py = float64(r.Intn(host.w+20)-10), float64(r.Intn(host.h+20)-10)
			} else {
				px, py = px+float64(r.Intn(41)-20), py+float64(r.Intn(41)-20)
			}
			op = fmt.Sprintf("move %v,%v", px, py)
			log = append(log, op)
			root.Handle(window.PointerEvent{Kind: window.PointerMove, X: px, Y: py})
		case k < 30:
			b := []window.Button{window.ButtonLeft, window.ButtonLeft, window.ButtonLeft, window.ButtonLeft, window.ButtonRight, window.ButtonMiddle}[r.Intn(6)]
			m := mods[r.Intn(len(mods))]
			pressed := !down
			if b != window.ButtonLeft {
				pressed = r.Intn(2) == 0
			} else {
				down = pressed
			}
			op = fmt.Sprintf("button %d pressed %v at %v,%v mods %d", b, pressed, px, py, m)
			log = append(log, op)
			root.Handle(window.ButtonEvent{Button: b, Pressed: pressed, X: px, Y: py, Mods: m})
		case k < 32:
			op = "scroll"
			log = append(log, op)
			root.Handle(window.ScrollEvent{DX: float64(r.Intn(7) - 3), DY: float64(r.Intn(21) - 10), X: px, Y: py, Mods: mods[r.Intn(len(mods))]})
		case k < 34:
			tree := root.AccessTree("t")
			ids := make([]uint64, 0, len(tree.Nodes))
			for id := range tree.Nodes {
				ids = append(ids, id)
			}
			if len(ids) == 0 {
				continue
			}
			for a := 1; a < len(ids); a++ { // insertion sort, deterministic
				for b := a; b > 0 && ids[b] < ids[b-1]; b-- {
					ids[b], ids[b-1] = ids[b-1], ids[b]
				}
			}
			req := a11y.Request{Node: ids[r.Intn(len(ids))], Kind: a11y.RequestKind(1 + r.Intn(6)), Action: a11y.Action(r.Intn(12)), Number: float64(r.Intn(2000)) - 1000, Str: monkeyStr(r, false), Start: r.Intn(20) - 3, End: r.Intn(20) - 3}
			op = fmt.Sprintf("access %+v", req)
			log = append(log, op)
			root.HandleAccess(req)
		case k < 35:
			host.w, host.h = 50+r.Intn(900), 50+r.Intn(700)
			op = fmt.Sprintf("resize %d %d", host.w, host.h)
			log = append(log, op)
			root.Handle(window.ResizeEvent{Width: host.w, Height: host.h})
		case k < 36:
			op = "api"
			switch r.Intn(12) {
			case 0:
				op = "palette show"
				log = append(log, op)
				root.ShowCommandPalette(pal)
			case 1:
				op = "palette close"
				log = append(log, op)
				pal.Close()
			case 2:
				op = "tabs insert"
				log = append(log, op)
				tabs.Insert(r.Intn(tabs.Len()+1), "new")
			case 3:
				if tabs.Len() > 0 {
					op = "tabs remove"
					log = append(log, op)
					tabs.Remove(r.Intn(tabs.Len()))
				}
			case 4:
				op = "list setcount"
				log = append(log, op)
				big.SetCount(r.Intn(1200))
			case 5:
				op = "dialog"
				log = append(log, op)
				d := NewDialog("T", NewLabel("body"))
				d.AddCancelButton("", nil)
				d.AddButton("OK", ButtonPrimary, func() bool { return r.Intn(2) == 0 })
				root.ShowDialog(d)
			case 6:
				op = "prompt"
				log = append(log, op)
				root.Prompt("t", "m", "init", "ok", func(string, bool) {})
			case 7:
				op = "toast"
				log = append(log, op)
				root.ShowToast(Toast{Text: "hello"})
			case 8:
				op = "spin set"
				log = append(log, op)
				spin.SetValue(float64(r.Intn(2000000)-1000000) / 8)
			case 9:
				op = "popupmenu"
				log = append(log, op)
				root.PopupMenu([]*MenuItem{{Label: "a"}, {Label: "sub", Submenu: []*MenuItem{{Label: "x"}}}, {Label: "b", Disabled: true}}, gfx.Point{X: px, Y: py}, nil)
			case 10:
				op = "theme"
				log = append(log, op)
				root.SetTheme(testTheme(t, []Scheme{Light, Dark}[r.Intn(2)]))
			case 11:
				op = "dir"
				log = append(log, op)
				root.SetDirection([]Direction{DirLTR, DirRTL}[r.Intn(2)])
			}
		case k < 37:
			op = "focus/pointer leave"
			log = append(log, op)
			if r.Intn(2) == 0 {
				root.Handle(window.PointerEvent{Kind: window.PointerLeave, X: px, Y: py})
			} else {
				root.Handle(window.FocusEvent{Focused: r.Intn(2) == 0})
			}
		default:
			op = "frame"
			log = append(log, op)
			root.Layout()
			root.Paint(host.Framebuffer())
			if r.Intn(2) == 0 {
				root.Handle(wakeEvent{})
			}
		}
		if len(tasks) != 6 {
			return fmt.Sprintf("seed %d step %d: reorder list lost rows: %v after %s", seed, i, tasks, op)
		}
		seen := map[string]bool{}
		for _, s := range tasks {
			seen[s] = true
		}
		if len(seen) != 6 {
			return fmt.Sprintf("seed %d step %d: reorder list duplicated rows: %v after %s", seed, i, tasks, op)
		}
		if tabs.Selected() >= tabs.Len() {
			return fmt.Sprintf("seed %d step %d: tab selection %d of %d after %s", seed, i, tabs.Selected(), tabs.Len(), op)
		}
	}
	return ""
}

// TestMonkeySink sends random events to a window holding about 30
// widgets at once. Nothing may panic. From the 0.2.0 bug hunt (#180).
// RADUI_MONKEY_FIRST sets the first seed.
func TestMonkeySink(t *testing.T) {
	seeds := monkeySeeds(6, 2)
	fails := 0
	first := int64(0)
	if s := os.Getenv("RADUI_MONKEY_FIRST"); s != "" {
		first, _ = strconv.ParseInt(s, 10, 64)
	}
	for seed := first; seed < first+int64(seeds); seed++ {
		if f := sinkRun(t, seed, 600); f != "" {
			fails++
			if fails <= 8 {
				t.Error(f)
			}
		}
	}
}
