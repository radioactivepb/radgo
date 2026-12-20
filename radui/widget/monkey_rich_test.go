package widget

import (
	"fmt"
	"image"
	"math"
	"math/rand"
	"os"
	"strconv"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/doc/markdown"
	"git.radon.win/radon/radgo/radlib/web/html"
	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/window"
)

var ui3Floats = []float64{0, 1, -1, 0.5, 13, 40, 400, 1e9, -1e9, math.NaN(), math.Inf(1), math.Inf(-1)}

func ui3Span(r *rand.Rand) Span {
	s := Span{Text: monkeyStr(r, r.Intn(3) == 0), Style: FontStyle(r.Intn(6))}
	if r.Intn(4) == 0 {
		s.Size = ui3Floats[r.Intn(len(ui3Floats))]
	}
	if r.Intn(4) == 0 {
		s.Scale = ui3Floats[r.Intn(len(ui3Floats))]
	}
	if r.Intn(4) == 0 {
		s.Link = "http://x"
	}
	if r.Intn(5) == 0 {
		s.Position = text.Position(r.Intn(4))
	}
	if r.Intn(6) == 0 {
		im := &InlineImage{Src: "s", Width: ui3Floats[r.Intn(len(ui3Floats))], Height: ui3Floats[r.Intn(len(ui3Floats))]}
		if r.Intn(2) == 0 {
			im.Image = image.NewRGBA(image.Rect(0, 0, r.Intn(40), r.Intn(40)))
		}
		s.Image = im
	}
	s.Underline, s.Strikethrough, s.Muted = r.Intn(5) == 0, r.Intn(5) == 0, r.Intn(5) == 0
	return s
}

func ui3Spans(r *rand.Rand) []Span {
	var out []Span
	for n := r.Intn(4); n > 0; n-- {
		out = append(out, ui3Span(r))
	}
	return out
}

func ui3Block(r *rand.Rand, depth int) Block {
	b := Block{Kind: BlockKind(r.Intn(11)), Spans: ui3Spans(r), Level: r.Intn(9) - 1, Ordered: r.Intn(2) == 0,
		Start: []int{0, 1, -5, 99999, math.MaxInt32, math.MinInt32}[r.Intn(6)], Tight: r.Intn(2) == 0, Task: r.Intn(3) == 0, Checked: r.Intn(2) == 0,
		Code: monkeyStr(r, true), Lang: "go", HeaderRows: r.Intn(4) - 1}
	if depth < 4 {
		for n := r.Intn(4); n > 0; n-- {
			b.Children = append(b.Children, ui3Block(r, depth+1))
		}
		for n := r.Intn(4); n > 0; n-- {
			var row []Block
			for m := r.Intn(4); m > 0; m-- {
				row = append(row, ui3Block(r, depth+2))
			}
			b.Rows = append(b.Rows, row)
		}
	}
	for n := r.Intn(4); n > 0; n-- {
		b.Align = append(b.Align, text.Align(r.Intn(7)))
	}
	if r.Intn(3) == 0 {
		b.Image = "img"
	}
	if r.Intn(3) == 0 {
		b.Link = "l"
	}
	b.Source, b.SourceEnd = r.Intn(50)-5, r.Intn(50)-5
	return b
}

var ui3MD = []string{"# h\n", "- a\n  - b\n", "1. x\n", "> q\n", "```go\nx\n```\n", "| a | b |\n|:-|-:|\n| 1 |\n", "![alt](src)", "[l](u)", "**b** *i* `c` ~~s~~",
	"- [ ] t\n- [x] d\n", "---\n", "<b>h</b>", "\n\n", "a\\\nb", "[^1]\n\n[^1]: note\n", "\x00", "\xff", "\u200b", "\u202e", "|", "*", "_", "`", "<", ">", "[", "]", "(", ")", "!", "#", "\t", " "}

var ui3HTML = []string{"<p>", "</p>", "<ul>", "<li>", "</ul>", "<ol start=-3>", "<table>", "<tr>", "<td colspan=99999>", "<th>", "</table>", "<img src=x alt=y width=1e9 height=-1>", "<a href=javascript:x>", "</a>",
	"<h1>", "<h7>", "<pre>", "<code>", "<blockquote>", "<br>", "<hr>", "<sup>", "<sub>", "<b>", "<i>", "<s>", "<input type=checkbox checked>", "text", "&amp;", "\xff", "<div>", "</div>", "<dl><dt>a<dd>b", "<details><summary>s</summary>", "<svg>", "<math>", "<template>", "<select><option>"}

func ui3Join(r *rand.Rand, parts []string, n int) string {
	s := ""
	for ; n > 0; n-- {
		s += parts[r.Intn(len(parts))]
	}
	return s
}

func ui3Run(t *testing.T, seed int64, steps int) (failure string) {
	r := rand.New(rand.NewSource(seed))
	var log []string
	defer func() {
		if p := recover(); p != nil {
			tail := log
			if len(tail) > 16 {
				tail = tail[len(tail)-16:]
			}
			failure = fmt.Sprintf("seed %d: panic: %v\nlast ops: %v\n%s", seed, p, tail, monkeyStack())
		}
	}()
	type node struct {
		name string
		kids []*node
	}
	var all []*node
	var mkTree func(d int) *node
	mkTree = func(d int) *node {
		n := &node{name: "n" + strconv.Itoa(len(all))}
		all = append(all, n)
		if d < 4 {
			for k := r.Intn(4); k > 0; k-- {
				n.kids = append(n.kids, mkTree(d+1))
			}
		}
		return n
	}
	roots := []*node{mkTree(0), mkTree(0), mkTree(0)}
	tree := NewTree(roots, func(n *node) []*node { return n.kids }, func(n *node) string { return n.name })
	tree.Multi = r.Intn(2) == 0
	rows := 30
	cols := []TableColumn{{Title: "A"}, {Title: "B", Width: 40}, {Title: "C", MinWidth: 10, Align: text.AlignEnd}}
	table := NewTable(cols, rows, func(row, col int) string { return strconv.Itoa(row) + ":" + strconv.Itoa(col) })
	asc := true
	table.OnSort = func(col int, a bool) { asc = a; table.SetSortColumn(col, a) }
	_ = asc
	chk := true
	var bar *MenuBar
	items := func() []*MenuItem {
		return []*MenuItem{{Label: "_New", Shortcut: "Primary+N", Action: func() {}}, {Label: "Chk", Checked: &chk}, Sep(),
			{Label: "Sub", Submenu: []*MenuItem{{Label: "x", Action: func() {}}, {Label: "deep", Submenu: []*MenuItem{{Label: "y"}, {Label: "", Submenu: []*MenuItem{}}}}}},
			{Label: "Dis", Disabled: true}, {Label: "Quit", Role: window.MenuRoleQuit, Shortcut: "bogus"}}
	}
	bar = NewMenuBar().AddMenu("_File", items()...).AddMenu("Edit", items()[:2]...).AddMenu("Empty").AddRoleMenu(window.MenuRoleHelp, "Help", items()[3:]...)
	bar.InWindow = r.Intn(2) == 0
	doc := NewDocView()
	doc.OnLink = func(any) {}
	doc.OnTask = func(*Block, bool) {}
	if r.Intn(2) == 0 {
		doc.LoadImage = func(any) image.Image {
			if r.Intn(2) == 0 {
				return nil
			}
			return image.NewRGBA(image.Rect(0, 0, r.Intn(300), r.Intn(300)))
		}
	}
	if r.Intn(2) == 0 {
		doc.Highlight = func(code, lang string) []Span { return ui3Spans(r) }
	}
	md := NewMarkdownView("x")
	rich := NewRichText(ui3Spans(r)...)
	rich.OnLink = func(any) {}
	picker := NewColorPicker(gfx.RGB(1, 2, 3), nil)
	pages := NewTabs()
	pages.AddTab("doc", NewScrollView(doc)).AddTab("md", NewScrollView(md)).AddTab("tree", tree).AddTab("table", table).AddTab("", picker)
	grid := NewGrid(3, NewLabel("a"), NewTextField("b"), NewButton("c", nil), NewCheckbox("d", nil), NewLabel("e"), NewSlider(0, 1, 0.5, nil), rich)
	grid.ColGrow = []float64{1, 0, 2, 5}
	form := Form("Name", NewTextField(""), "Pw", NewPasswordField(""), "Spin", NewSpinBox(0, 10, 1, 1, nil))
	stack := NewStack(grid, form)
	dd := NewDropdownOf([]Choice[string]{{Value: "a", Label: "A"}, {Value: "b", Label: "B"}}, "a", nil)
	lo := NewListOf([]string{"p", "q", "r"}, func(s string) string { return s })
	prog := NewProgressBar(0.3)
	status := NewStatusBar(NewLabel("st"), prog, NewSpinner())
	tool := NewToolbar(NewButton("t", nil), NewIconButton(nil, "ic", nil), dd)
	content := Column(bar, tool, Grow(NewSplitView(Vertical, pages, Row(Grow(stack, 1), Grow(lo, 1))), 1), status)
	root, host := newTestRoot(t, 300+r.Intn(600), 200+r.Intn(500), content)
	if r.Intn(3) == 0 {
		root.SetDirection(DirRTL)
	}
	mods := []window.Mods{0, 0, 0, 0, window.ModShift, window.ModCtrl, window.ModCtrl | window.ModShift, window.ModAlt, window.ModSuper}
	px, py := 10.0, 10.0
	down := false
	for i := 0; i < steps; i++ {
		var op string
		lg := func(s string) { op = s; log = append(log, s) }
		switch k := r.Intn(48); {
		case k < 8:
			key := window.Key(1 + r.Intn(100))
			if r.Intn(2) == 0 {
				key = []window.Key{window.KeyTab, window.KeyEnter, window.KeySpace, window.KeyEscape, window.KeyUp, window.KeyDown, window.KeyLeft, window.KeyRight, window.KeyPageUp, window.KeyPageDown, window.KeyHome, window.KeyEnd, window.KeyDelete, window.KeyBackspace, window.KeyF10, window.KeyMenu}[r.Intn(16)]
			}
			m := mods[r.Intn(len(mods))]
			lg(fmt.Sprintf("key %d mods %d", key, m))
			root.Handle(window.KeyEvent{Key: key, Pressed: true, Mods: m})
			if r.Intn(8) > 0 {
				root.Handle(window.KeyEvent{Key: key, Pressed: false, Mods: m})
			}
		case k < 10:
			s := monkeyStr(r, r.Intn(4) == 0)
			lg(fmt.Sprintf("text %q", s))
			root.Handle(window.TextEvent{Text: s})
		case k < 20:
			if r.Intn(3) > 0 {
				px, py = float64(r.Intn(host.w+20)-10), float64(r.Intn(host.h+20)-10)
			} else {
				px, py = px+float64(r.Intn(41)-20), py+float64(r.Intn(41)-20)
			}
			lg(fmt.Sprintf("move %v,%v", px, py))
			root.Handle(window.PointerEvent{Kind: window.PointerMove, X: px, Y: py})
		case k < 28:
			b := []window.Button{window.ButtonLeft, window.ButtonLeft, window.ButtonLeft, window.ButtonLeft, window.ButtonRight, window.ButtonMiddle}[r.Intn(6)]
			m := mods[r.Intn(len(mods))]
			pressed := !down
			if b != window.ButtonLeft {
				pressed = r.Intn(2) == 0
			} else {
				down = pressed
			}
			lg(fmt.Sprintf("button %d pressed %v at %v,%v mods %d", b, pressed, px, py, m))
			root.Handle(window.ButtonEvent{Button: b, Pressed: pressed, X: px, Y: py, Mods: m})
		case k < 30:
			lg("scroll")
			root.Handle(window.ScrollEvent{DX: ui3Floats[r.Intn(6)], DY: float64(r.Intn(21) - 10), X: px, Y: py, Precise: r.Intn(2) == 0, Mods: mods[r.Intn(len(mods))]})
		case k < 32:
			tr := root.AccessTree("t")
			ids := make([]uint64, 0, len(tr.Nodes))
			for id := range tr.Nodes {
				ids = append(ids, id)
			}
			if len(ids) == 0 {
				continue
			}
			for a := 1; a < len(ids); a++ {
				for b := a; b > 0 && ids[b] < ids[b-1]; b-- {
					ids[b], ids[b-1] = ids[b-1], ids[b]
				}
			}
			req := a11y.Request{Node: ids[r.Intn(len(ids))], Kind: a11y.RequestKind(r.Intn(8)), Action: a11y.Action(r.Intn(13)), Number: ui3Floats[r.Intn(len(ui3Floats))], Str: monkeyStr(r, true), Start: r.Intn(40) - 10, End: r.Intn(40) - 10}
			if r.Intn(6) == 0 {
				req.Node = r.Uint64()
			}
			if r.Intn(6) == 0 {
				req.Start, req.End = math.MaxInt, math.MinInt
			}
			lg(fmt.Sprintf("access %+v", req))
			root.HandleAccess(req)
		case k < 33:
			host.w, host.h = 1+r.Intn(900), 1+r.Intn(700)
			if r.Intn(5) == 0 {
				host.w, host.h = r.Intn(3), r.Intn(3)
			}
			lg(fmt.Sprintf("resize %d %d", host.w, host.h))
			root.Handle(window.ResizeEvent{Width: host.w, Height: host.h})
		case k < 34:
			ev := window.IMEEvent{Preedit: monkeyStr(r, r.Intn(3) == 0), CursorBegin: r.Intn(30) - 10, CursorEnd: r.Intn(30) - 10, Commit: monkeyStr(r, r.Intn(3) == 0), DeleteBefore: r.Intn(8) - 2, DeleteAfter: r.Intn(8) - 2}
			if r.Intn(3) == 0 {
				ev.Preedit = ""
			}
			if r.Intn(8) == 0 {
				ev.CursorBegin, ev.CursorEnd, ev.DeleteBefore, ev.DeleteAfter = math.MaxInt, math.MinInt, math.MaxInt, math.MaxInt
			}
			lg(fmt.Sprintf("ime %+v", ev))
			root.Handle(ev)
		case k < 36:
			kind := window.DropKind(r.Intn(5))
			ev := window.DropEvent{Kind: kind, X: px, Y: py, Mimes: []string{"text/plain;charset=utf-8", "text/uri-list", "x"}[:r.Intn(4)], Mime: []string{"", "text/plain;charset=utf-8", "text/uri-list"}[r.Intn(3)], Data: []byte(monkeyStr(r, true))}
			lg(fmt.Sprintf("drop %+v", ev))
			root.Handle(ev)
			if r.Intn(4) == 0 {
				root.Handle(window.DragEndEvent{Action: window.DragAction(r.Intn(4))})
			}
		case k < 42:
			switch r.Intn(22) {
			case 0:
				var bs []Block
				for n := r.Intn(5); n > 0; n-- {
					bs = append(bs, ui3Block(r, 0))
				}
				lg(fmt.Sprintf("doc setblocks %d", len(bs)))
				doc.SetBlocks(bs)
			case 1:
				src := ui3Join(r, ui3MD, r.Intn(14))
				lg(fmt.Sprintf("md %q", src))
				md.SetMarkdown(src)
				if r.Intn(2) == 0 {
					doc.SetBlocks(MarkdownBlocks(markdown.Parse([]byte(src), nil)))
				}
			case 2:
				src := ui3Join(r, ui3HTML, r.Intn(16))
				lg(fmt.Sprintf("html %q", src))
				if n, err := html.Parse(strings.NewReader(src)); err == nil {
					if bs, err := HTMLBlocks(n, nil); err == nil {
						doc.SetBlocks(bs)
					}
				}
			case 3:
				lg("doc rebuild")
				doc.Rebuild()
			case 4:
				rows = r.Intn(60)
				lg(fmt.Sprintf("table count %d", rows))
				table.SetCount(rows)
			case 5:
				n := r.Intn(5)
				lg(fmt.Sprintf("table columns %d", n))
				table.Columns = nil
				for c := 0; c < n; c++ {
					table.Columns = append(table.Columns, TableColumn{Title: monkeyStr(r, false), Width: ui3Floats[r.Intn(len(ui3Floats))], MinWidth: ui3Floats[r.Intn(len(ui3Floats))], Align: text.Align(r.Intn(6))})
				}
				table.Refresh()
			case 6:
				lg("table sort")
				table.SetSortColumn(r.Intn(8)-2, r.Intn(2) == 0)
			case 7:
				// mutate the tree's model, then tell it
				n := all[r.Intn(len(all))]
				if len(n.kids) > 0 && r.Intn(2) == 0 {
					n.kids = n.kids[:r.Intn(len(n.kids))]
				} else {
					c := &node{name: "new"}
					all = append(all, c)
					n.kids = append(n.kids, c)
				}
				lg("tree mutate")
				if r.Intn(3) > 0 {
					tree.Refresh()
				}
			case 8:
				n := all[r.Intn(len(all))]
				lg("tree expand/select " + n.name)
				switch r.Intn(4) {
				case 0:
					tree.SetExpanded(n, r.Intn(2) == 0)
				case 1:
					tree.SelectNode(n)
				case 2:
					tree.SetRoots(roots[:r.Intn(len(roots)+1)])
				case 3:
					_ = tree.SelectedNodes()
					if n := tree.List.Count(); n > 0 {
						_ = tree.Node(r.Intn(n))
					}
				}
			case 9:
				lg("tabs select")
				pages.Select(r.Intn(pages.Len()+4) - 2)
			case 10:
				lg("rich set")
				rich.SetSpans(ui3Spans(r)...)
			case 11:
				lg("grid")
				grid.Cols = r.Intn(6) - 1
				grid.ColGrow = []float64{ui3Floats[r.Intn(len(ui3Floats))], ui3Floats[r.Intn(len(ui3Floats))]}[:r.Intn(3)]
				grid.ColGap = ui3Floats[r.Intn(len(ui3Floats))]
			case 12:
				lg("progress")
				prog.SetValue(ui3Floats[r.Intn(len(ui3Floats))])
			case 13:
				lg("dialog")
				d := NewDialog("T", NewLabel("body"))
				if r.Intn(2) == 0 {
					d.AddCancelButton("", nil)
				}
				d.AddButton("OK", ButtonPrimary, func() bool { return r.Intn(2) == 0 })
				root.ShowDialog(d)
			case 14:
				lg("popover")
				cl := root.ShowPopoverAt(NewColorPicker(gfx.RGB(9, 9, 9), nil), gfx.Rect{X: px, Y: py, W: ui3Floats[r.Intn(6)], H: 10}, window.PopupSide(r.Intn(7)), nil)
				if r.Intn(3) == 0 {
					cl()
					cl()
				}
			case 15:
				lg("menu chk / mutate")
				chk = !chk
			case 16:
				lg("theme/dir")
				if r.Intn(2) == 0 {
					root.SetTheme(testTheme(t, []Scheme{Light, Dark}[r.Intn(2)]))
				} else {
					root.SetDirection([]Direction{DirLTR, DirRTL}[r.Intn(2)])
				}
			case 17:
				lg("scale")
				host.scale = []float64{1, 1.25, 1.5, 2, 3, 0.5}[r.Intn(6)]
				root.Handle(window.ScaleEvent{Scale: host.scale})
			case 18:
				lg("picker set")
				picker.SetColor(gfx.RGBA(uint8(r.Intn(256)), uint8(r.Intn(256)), uint8(r.Intn(256)), uint8(r.Intn(256))))
			case 19:
				lg("popupmenu")
				cl := root.PopupMenu(items(), gfx.Point{X: px, Y: py}, nil)
				if r.Intn(3) == 0 {
					cl()
				}
			case 20:
				lg("setfocus")
				var ws []Widget
				Walk(content, func(w Widget) bool { ws = append(ws, w); return true })
				root.SetFocus(ws[r.Intn(len(ws))])
			case 21:
				lg("listof")
				lo.SetItems([]string{"p", "q", "r", "s"}[:r.Intn(5)])
				dd.SelectItem([]string{"a", "b", "zz"}[r.Intn(3)])
				dd.Select(r.Intn(6) - 2)
			}
		case k < 43:
			lg("focus/pointer leave")
			if r.Intn(2) == 0 {
				root.Handle(window.PointerEvent{Kind: window.PointerLeave, X: px, Y: py})
			} else {
				root.Handle(window.FocusEvent{Focused: r.Intn(2) == 0})
			}
		default:
			lg("frame")
			root.Layout()
			root.Paint(host.Framebuffer())
			if r.Intn(2) == 0 {
				root.Handle(wakeEvent{})
			}
		}
		_ = op
	}
	return ""
}

// TestMonkeyRich sends random events and model changes to rich text,
// document views and the other widgets of the final 0.2.0 review (#194-#204).
// Nothing may panic. RADUI_MONKEY_FIRST sets the first seed.
func TestMonkeyRich(t *testing.T) {
	seeds := monkeySeeds(40, 6)
	first := int64(0)
	if s := os.Getenv("RADUI_MONKEY_FIRST"); s != "" {
		first, _ = strconv.ParseInt(s, 10, 64)
	}
	fails := 0
	for seed := first; seed < first+int64(seeds); seed++ {
		if f := ui3Run(t, seed, 500); f != "" {
			fails++
			if fails <= 6 {
				t.Error(f)
			}
		}
	}
}
