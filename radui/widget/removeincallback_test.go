package widget_test

import (
	"fmt"
	"reflect"
	"runtime/debug"
	"slices"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/testutil"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
	"git.radon.win/radon/radgo/radui/window"
)

// radios holds the callbacks of a RadioGroup, which is no widget.
type radios struct {
	*widget.Flex
	group *widget.RadioGroup
}

// callbacks is what has the callbacks of w.
func callbacks(w widget.Widget) any {
	if r, ok := w.(radios); ok {
		return r.group
	}
	return w
}

// removeCase is a widget with things in it to act on.
type removeCase struct {
	name  string
	build func() widget.Widget
}

var removeWords = []string{"alpha", "beta", "gamma", "delta", "epsilon", "zeta"}

func word(i int) string { return removeWords[i%len(removeWords)] }

func removeCases() []removeCase {
	return []removeCase{
		{"Button", func() widget.Widget { return widget.NewButton("go", nil) }},
		{"Checkbox", func() widget.Widget { return widget.NewCheckbox("check", nil) }},
		{"Switch", func() widget.Widget { return widget.NewSwitch("switch", nil) }},
		{"RadioGroup", func() widget.Widget {
			g := widget.NewRadioGroup(nil)
			return radios{widget.Column(g.NewRadio("a"), g.NewRadio("b")), g}
		}},
		{"Slider", func() widget.Widget { return widget.NewSlider(0, 10, 5, nil) }},
		{"SeekBar", func() widget.Widget { return widget.NewSeekBar(time.Minute, nil) }},
		{"VolumeControl", func() widget.Widget { return widget.NewVolumeControl(0.5, nil) }},
		{"TransportControls", func() widget.Widget { return widget.NewTransportControls(nil) }},
		{"SpinBox", func() widget.Widget { return widget.NewSpinBox(0, 10, 1, 5, nil) }},
		{"SegmentedControl", func() widget.Widget { return widget.NewSegmentedControl(nil, "one", "two", "three") }},
		{"Tabs", func() widget.Widget {
			return widget.NewTabs().AddTab("one", widget.NewButton("a", nil)).AddTab("two", widget.NewButton("b", nil))
		}},
		{"TabBar", func() widget.Widget {
			t := widget.NewTabBar()
			t.Add("one")
			t.Add("two")
			return t
		}},
		{"TextField", func() widget.Widget {
			f := widget.NewTextField("name")
			f.SetText("hello world")
			return f
		}},
		{"SearchField", func() widget.Widget { return widget.NewSearchField("find", nil) }},
		{"TextArea", func() widget.Widget {
			a := widget.NewTextArea()
			a.SetText("hello world\nsecond line\n" + strings.Repeat("more\n", 60))
			return a
		}},
		{"CodeEditor", func() widget.Widget {
			c := widget.NewCodeEditor()
			c.SetText("func main() {\n\tprintln()\n}\n" + strings.Repeat("// more\n", 60))
			return c
		}},
		{"RichEditor", func() widget.Widget {
			e := widget.NewRichEditor(nil)
			e.SetMarkdown("see [a link](http://x) and\n\n- [ ] task\n- two")
			return e
		}},
		{"RichText", func() widget.Widget {
			t := widget.NewRichText(widget.Span{Text: "a link", Link: "x"}, widget.Span{Text: " and text"})
			t.Selectable = true
			return t
		}},
		{"DocView", func() widget.Widget { return widget.NewMarkdownView("[link](http://x)\n\n- [ ] task\n- two") }},
		{"List", func() widget.Widget {
			l := widget.NewList(6, word)
			l.Multi, l.Reorderable = true, true
			return l
		}},
		{"ListRename", func() widget.Widget { return widget.NewList(6, word) }},
		{"GridView", func() widget.Widget {
			g := widget.NewGridView(6, word)
			g.Multi = true
			return g
		}},
		{"Tree", func() widget.Widget {
			return widget.NewTree([]int{1, 3}, func(n int) []int {
				if n == 1 {
					return []int{2}
				}
				return nil
			}, word)
		}},
		{"TreeCheck", func() widget.Widget {
			tr := widget.NewTree([]int{1, 3}, func(n int) []int {
				if n == 1 {
					return []int{2}
				}
				return nil
			}, word)
			tr.Checkable = true
			return tr
		}},
		{"Table", func() widget.Widget {
			return widget.NewTable([]widget.TableColumn{{Title: "a"}, {Title: "b"}}, 6,
				func(r, c int) string { return word(r + c) })
		}},
		{"Dropdown", func() widget.Widget { return widget.NewDropdown([]string{"a", "b", "c"}, 0, nil) }},
		{"ComboBox", func() widget.Widget { return widget.NewComboBox([]string{"a", "b", "c"}, nil) }},
		{"Breadcrumb", func() widget.Widget { return widget.NewBreadcrumb("home", "docs", "file") }},
		{"Chip", func() widget.Widget {
			c := widget.NewChip("chip")
			c.Selectable = true
			return c
		}},
		{"Expander", func() widget.Widget { return widget.NewExpander("more", widget.NewButton("in", nil)) }},
		{"Calendar", func() widget.Widget { return widget.NewCalendar(time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC), nil) }},
		{"DatePicker", func() widget.Widget { return widget.NewDatePicker(time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC), nil) }},
		{"TimePicker", func() widget.Widget { return widget.NewTimePicker(time.Date(2026, 1, 15, 9, 30, 0, 0, time.UTC), nil) }},
		{"ColorPicker", func() widget.Widget { return widget.NewColorPicker(gfx.Color{R: 200, A: 255}, nil) }},
		{"ColorButton", func() widget.Widget { return widget.NewColorButton(gfx.Color{R: 200, A: 255}, nil) }},
		{"SplitView", func() widget.Widget {
			return widget.NewSplitView(widget.Horizontal, widget.NewButton("a", nil), widget.NewButton("b", nil))
		}},
		{"NavView", func() widget.Widget {
			n := widget.NewNavView()
			n.AddItem(nil, "one", widget.NewButton("a", nil))
			n.AddItem(nil, "two", widget.NewButton("b", nil))
			return n
		}},
		{"ScrollView", func() widget.Widget { return widget.NewScrollView(widget.NewParagraph(strings.Repeat("words ", 400))) }},
		{"Banner", func() widget.Widget { return widget.NewBanner(widget.BannerInfo, "note") }},
		{"ZoomView", func() widget.Widget { return widget.NewZoomView() }},
		{"DiffView", func() widget.Widget {
			d := widget.NewDiffView()
			_ = d.SetTexts("a\nb\nc\n", "a\nB\nc\n", nil)
			return d
		}},
	}
}

// removeScripts are the ways a widget is acted on. Each runs on a new
// widget.
func removeScripts() map[string]func(h *widgettest.Harness) {
	s := map[string]func(h *widgettest.Harness){}
	for _, y := range []float64{20, 100} {
		for _, x := range []float64{30, 80, 150} {
			s[fmt.Sprintf("click %v,%v", x, y)] = func(h *widgettest.Harness) {
				h.Click(x, y)
				h.Advance(time.Second)
				h.Click(x, y)
				h.Click(x, y) // a double click
			}
			s[fmt.Sprintf("drag %v,%v", x, y)] = func(h *widgettest.Harness) {
				h.Drag(x, y, x+60, y+30, 5)
				h.Drag(x, y, 390, 290, 5)
			}
			s[fmt.Sprintf("menu %v,%v", x, y)] = func(h *widgettest.Harness) {
				h.RightClick(x, y)
				h.Press(window.KeyDown, 0)
				h.Press(window.KeyEnter, 0)
				h.Click(x, y+40)
			}
			s[fmt.Sprintf("open and pick %v,%v", x, y)] = func(h *widgettest.Harness) {
				h.Click(x, y)
				h.Advance(time.Second)
				for _, dy := range []float64{40, 70, 100, 140} {
					h.Click(x, y+dy)
				}
			}
		}
		s[fmt.Sprintf("wheel %v", y)] = func(h *widgettest.Harness) {
			h.Move(80, y)
			h.Scroll(80, y, 0, 3)
			h.Scroll(80, y, 3, -3)
			h.Advance(time.Second)
		}
	}
	keys := []window.Key{window.KeyEnter, window.KeySpace, window.KeyDown, window.KeyRight, window.KeyUp, window.KeyLeft,
		window.KeyEnd, window.KeyHome, window.KeyDelete}
	for _, k := range keys {
		for tabs := 1; tabs <= 2; tabs++ {
			s[fmt.Sprintf("tab %d, key %v", tabs, k)] = func(h *widgettest.Harness) {
				for range tabs {
					h.Press(window.KeyTab, 0)
				}
				h.Press(k, 0)
				h.Press(k, 0)
				h.Press(window.KeyEnter, 0)
			}
		}
	}
	for tabs := 1; tabs <= 2; tabs++ {
		s[fmt.Sprintf("tab %d, type", tabs)] = func(h *widgettest.Harness) {
			for range tabs {
				h.Press(window.KeyTab, 0)
			}
			h.Type("a")
			h.Type("2 ")
			h.Press(window.KeyEnter, 0)
			h.Press(window.KeyZ, window.ModCtrl)
			h.Press(window.KeyA, window.ModCtrl)
			h.Press(window.KeyX, window.ModCtrl)
			h.Press(window.KeyV, window.ModCtrl)
		}
	}
	for tabs := 1; tabs <= 2; tabs++ {
		s[fmt.Sprintf("tab %d, edit", tabs)] = func(h *widgettest.Harness) {
			for range tabs {
				h.Press(window.KeyTab, 0)
			}
			for _, k := range []window.Key{window.KeyF2, window.KeyEnter, window.KeyDown} {
				h.Press(k, 0)
				h.Type("z")
				h.Press(window.KeyEnter, 0)
			}
		}
	}
	for tabs := 1; tabs <= 2; tabs++ {
		s[fmt.Sprintf("tab %d, open and choose", tabs)] = func(h *widgettest.Harness) {
			for range tabs {
				h.Press(window.KeyTab, 0)
			}
			for _, k := range []window.Key{window.KeyEnter, window.KeyDown, window.KeyDown, window.KeyEnter,
				window.KeyDown, window.KeyF2, window.KeyBackspace} {
				h.Press(k, 0)
			}
			h.Type("z")
			h.Press(window.KeyEnter, 0)
		}
	}
	s["assistive technology"] = func(h *widgettest.Harness) {
		var nodes []*a11y.Node
		for _, n := range h.Tree().Nodes {
			nodes = append(nodes, n)
		}
		slices.SortFunc(nodes, func(a, b *a11y.Node) int { return int(int64(a.ID) - int64(b.ID)) })
		for _, n := range nodes {
			var reqs []a11y.Request
			for _, a := range n.Actions {
				reqs = append(reqs, a11y.Request{Kind: a11y.DoAction, Action: a})
			}
			reqs = append(reqs,
				a11y.Request{Kind: a11y.SetValue, Number: 3},
				a11y.Request{Kind: a11y.SetText, Str: "b"},
				a11y.Request{Kind: a11y.InsertText, Str: "c"},
				a11y.Request{Kind: a11y.DeleteText, Start: 0, End: 1},
				a11y.Request{Kind: a11y.SetSelection, Start: 1, End: 3},
				a11y.Request{Kind: a11y.ScrollBy, Y: 20})
			for _, r := range reqs {
				r.Node = n.ID
				h.Root().HandleAccess(r)
				h.Frame()
			}
		}
	}
	return s
}

// onFields lists the callbacks of w: its exported func fields whose
// names start with On.
func onFields(w any) []string {
	var names []string
	v := reflect.ValueOf(w).Elem()
	for _, f := range reflect.VisibleFields(v.Type()) {
		if f.IsExported() && f.Type.Kind() == reflect.Func && strings.HasPrefix(f.Name, "On") {
			names = append(names, f.Name)
		}
	}
	return names
}

// hook sets the callback name of w to call fn and return what keeps
// the widget going: a drag, an action, true.
func hook(w any, name string, fn func()) {
	f := reflect.ValueOf(w).Elem().FieldByName(name)
	t := f.Type()
	// A callback the widget set itself, as a Dropdown does its button's
	// OnClick, still runs.
	var own reflect.Value
	if !f.IsNil() {
		own = reflect.ValueOf(f.Interface())
	}
	f.Set(reflect.MakeFunc(t, func(in []reflect.Value) []reflect.Value {
		fn()
		if own.IsValid() {
			return own.Call(in)
		}
		out := make([]reflect.Value, t.NumOut())
		for i := range out {
			switch o := t.Out(i); {
			case o == reflect.TypeFor[*widget.Drag]():
				out[i] = reflect.ValueOf(&widget.Drag{Text: "x"})
			case o == reflect.TypeFor[window.DragAction]():
				out[i] = reflect.ValueOf(window.DragMove)
			case o.Kind() == reflect.Bool && name != "OnKey" && name != "OnTextClick":
				out[i] = reflect.ValueOf(true)
			default:
				out[i] = reflect.Zero(o)
			}
		}
		return out
	}))
}

// bindings lists the Bind methods of w that take a *widget.Value.
func bindings(w any) []string {
	var names []string
	t := reflect.TypeOf(w)
	for i := range t.NumMethod() {
		m := t.Method(i)
		if strings.HasPrefix(m.Name, "Bind") && m.Type.NumIn() == 2 {
			if _, ok := m.Type.In(1).MethodByName("Subscribe"); ok {
				names = append(names, m.Name)
			}
		}
	}
	return names
}

// subscribe binds w to a new Value with its method name, and has a
// subscriber of the Value call fn.
func subscribe(w any, name string, fn func()) {
	bind := reflect.ValueOf(w).MethodByName(name)
	v := reflect.New(bind.Type().In(0).Elem())
	bind.Call([]reflect.Value{v})
	sub := v.MethodByName("Subscribe")
	sub.Call([]reflect.Value{reflect.MakeFunc(sub.Type().In(0), func([]reflect.Value) []reflect.Value {
		fn()
		return nil
	})})
}

// A widget may be removed from its window by any of its own callbacks,
// or by a subscriber of a Value it is bound to:
// what it was doing goes on without a theme or a Root (#435).
func TestRemoveInOwnCallback(t *testing.T) {
	scripts := removeScripts()
	names := make([]string, 0, len(scripts))
	for n := range scripts {
		names = append(names, n)
	}
	slices.Sort(names)
	step := 1
	if testing.Short() || testutil.RaceEnabled {
		step = 11 // every callback, each with a few of the scripts
	}
	for _, c := range removeCases() {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			on := onFields(callbacks(c.build()))
			fields := slices.Concat(on, bindings(callbacks(c.build())))
			theme, err := widgettest.Theme(widget.Light)
			if err != nil {
				t.Fatal(err)
			}
			seen := map[string]bool{}
			for fi, field := range fields {
				for si := fi % step; si < len(names); si += step {
					script := names[si]
					w := c.build()
					col := widget.Column(w)
					h := widgettest.New(t, col, &widgettest.Options{Width: 400, Height: 300,
						Theme: theme, FrameInterval: 50 * time.Millisecond})
					removed := false
					remove := func() {
						if !removed {
							removed = true
							col.Remove(w)
						}
					}
					if !slices.Contains(on, field) {
						subscribe(callbacks(w), field, remove)
					}
					// The others are set too: some are only called when
					// another is (a drop needs a drag).
					for _, other := range on {
						hook(callbacks(w), other, func() {
							if other == field {
								remove()
							}
						})
					}
					func() {
						defer func() {
							if p := recover(); p != nil {
								at := panicAt(string(debug.Stack()))
								if key := field + " " + at; !seen[key] {
									seen[key] = true
									t.Errorf("removed in %s, %s: %v\n\t%s", field, script, p, at)
								}
							}
						}()
						scripts[script](h)
						h.Advance(2 * time.Second)
					}()
				}
			}
		})
	}
}

// panicAt is the first frames of this module in a stack, the test's own
// left out.
func panicAt(stack string) string {
	var at []string
	lines := strings.Split(stack, "\n")
	past := false
	for i := 0; i+1 < len(lines) && len(at) < 3; i++ {
		if strings.HasPrefix(lines[i], "panic(") {
			past = true
		}
		if !past || !strings.HasPrefix(lines[i], "git.radon.win/") || strings.Contains(lines[i+1], "_test.go") {
			continue
		}
		file := strings.TrimSpace(lines[i+1])
		file = file[strings.LastIndex(file, "/")+1:]
		file, _, _ = strings.Cut(file, " ")
		at = append(at, file)
	}
	return strings.Join(at, " < ")
}

// A text area and a code editor removed by OnScroll, which runs while
// they are laid out after an edit that made the text short, do not go
// on to show the caret (#435).
func TestRemoveInOnScrollAfterEdit(t *testing.T) {
	long := strings.Repeat("line\n", 200)
	area := widget.NewTextArea()
	area.SetText(long)
	code := widget.NewCodeEditor()
	code.SetText(long)
	for name, c := range map[string]struct {
		w        widget.Widget
		onScroll *func(gfx.Point)
	}{"TextArea": {area, &area.OnScroll}, "CodeEditor": {code, &code.OnScroll}} {
		t.Run(name, func(t *testing.T) {
			col := widget.Column(c.w)
			h := widgettest.New(t, col, &widgettest.Options{Width: 400, Height: 200})
			c.w.WidgetBase().Focus()
			h.Press(window.KeyA, widget.ModCommand)
			h.Advance(time.Second)
			*c.onScroll = func(gfx.Point) { col.Remove(c.w) }
			h.Press(window.KeyDelete, 0)
			if c.w.WidgetBase().Root() != nil {
				t.Fatal("OnScroll did not run")
			}
			h.Advance(time.Second)
		})
	}
}

// The menu key asks the focused field for its menu, which may take the
// field out of the tree: no menu opens, as there is nothing to hang it
// from (#435).
func TestRemoveInContextMenu(t *testing.T) {
	for name, w := range map[string]widget.Widget{
		"TextField": widget.NewTextField(""), "TextArea": widget.NewTextArea(), "CodeEditor": widget.NewCodeEditor(),
	} {
		t.Run(name, func(t *testing.T) {
			col := widget.Column(w)
			h := widgettest.New(t, col, nil)
			w.WidgetBase().ContextMenu = func() []*widget.MenuItem {
				col.Remove(w)
				return []*widget.MenuItem{{Label: "item"}}
			}
			w.WidgetBase().Focus()
			h.Press(window.KeyMenu, 0)
			if w.WidgetBase().Root() != nil {
				t.Fatal("ContextMenu did not run")
			}
			if n := len(h.Root().Layers()); n != 0 {
				t.Errorf("%d layers open, want none", n)
			}
		})
	}
}

// A CodeEditor that leaves the tree, from its own callback or not,
// takes its completion list along: the list is drawn with the editor's
// theme (#435).
func TestRemoveWithCompletions(t *testing.T) {
	for _, how := range []string{"timer", "OnChange", "OnTyped"} {
		t.Run(how, func(t *testing.T) {
			c := widget.NewCodeEditor()
			c.OnComplete = func(int) []widget.CompletionItem {
				return []widget.CompletionItem{{Label: "alpha"}, {Label: "able"}}
			}
			col := widget.Column(c)
			h := widgettest.New(t, col, nil)
			c.Focus()
			h.Press(window.KeySpace, window.ModCtrl)
			if !c.CompletionsShown() {
				t.Fatal("no completions")
			}
			remove := func() { col.Remove(c) }
			switch how {
			case "timer":
				h.Root().After(time.Millisecond, remove)
				h.Advance(time.Second)
			case "OnChange":
				c.OnChange = remove
				h.Type("a")
			case "OnTyped":
				c.OnTyped = func(string) { remove() }
				h.Type("a")
			}
			if c.Root() != nil {
				t.Fatal("not removed")
			}
			if n := len(h.Root().Layers()); n != 0 || c.CompletionsShown() {
				t.Errorf("%d layers open, completions shown: %v", n, c.CompletionsShown())
			}
			// Back in the tree it completes again.
			c.OnChange, c.OnTyped = nil, nil
			col.Add(c)
			h.Frame()
			c.Focus()
			c.SetText("")
			h.Press(window.KeySpace, window.ModCtrl)
			if !c.CompletionsShown() {
				t.Error("no completions once added again")
			}
		})
	}
}
