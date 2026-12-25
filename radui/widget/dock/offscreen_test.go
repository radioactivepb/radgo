package dock

import (
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/terminal"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
)

// lineWriter writes far more than an Output's queue holds, on a goroutine
// of its own; done closes when every write has returned.
func lineWriter(out *terminal.Output) (done chan struct{}, stop func()) {
	done = make(chan struct{})
	w := out.Writer()
	go func() {
		defer close(done)
		for i := range 2000 {
			if _, err := fmt.Fprintf(w, "compiling something, step %d\n", i); err != nil {
				return
			}
		}
	}()
	return done, func() { w.Close(); <-done }
}

// finishes runs frames until done closes.
func finishes(t *testing.T, h *widgettest.Harness, done chan struct{}, what string) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); {
		select {
		case <-done:
			return
		case <-time.After(time.Millisecond):
		}
		h.Advance(16 * time.Millisecond)
	}
	t.Fatalf("%s: the writer is still blocked", what)
}

// stays runs frames and fails if done closes: nothing takes the output.
func stays(t *testing.T, h *widgettest.Harness, done chan struct{}, what string) {
	t.Helper()
	for range 40 {
		select {
		case <-done:
			t.Fatalf("%s: the output was taken", what)
		case <-time.After(time.Millisecond):
		}
		h.Advance(16 * time.Millisecond)
	}
}

func buildDock(t *testing.T, content widget.Widget, opt Options) (*Dock, *widgettest.Harness) {
	t.Helper()
	opt.Center = widget.NewTextField("")
	ps := []*Panel{{ID: "build", Title: "Build", Content: content},
		{ID: "p", Title: "Problems", Content: widget.NewLabel("p")}}
	d := New(ps, Layout{Root: lay(t, "V(C [build p])")}, &opt)
	h := widgettest.New(t, d, &widgettest.Options{Width: 900, Height: 600})
	h.Frame()
	return d, h
}

func smallOutput() *terminal.Output { return terminal.NewOutput(&terminal.Options{MaxPending: 4096}) }

const lastLine = "step 1999"

// A program writing to a terminal does not stall because the user looks at
// the tab beside it, or has auto-hidden its panel.
func TestOutputOfPanelOutOfSight(t *testing.T) {
	for name, hide := range map[string]func(*Dock){
		"background tab": func(d *Dock) { d.Show("p") },
		"auto-hidden":    func(d *Dock) { d.AutoHide("build") },
		"put away again": func(d *Dock) { d.AutoHide("build"); d.Show("build"); d.conceal(false) },
		"never shown":    nil,
		"float's tab":    func(d *Dock) { d.Float("build"); d.Float("p"); d.Move("p", "build", Tab) },
	} {
		t.Run(name, func(t *testing.T) {
			out := smallOutput()
			opt := Options{AutoHide: true, Floating: FloatWindowsOrInside}
			var d *Dock
			var h *widgettest.Harness
			if hide == nil {
				opt.Center = widget.NewTextField("")
				ps := []*Panel{{ID: "build", Title: "Build", Content: out},
					{ID: "p", Title: "Problems", Content: widget.NewLabel("p")}}
				l := lay(t, "V(C [p build])")
				d = New(ps, Layout{Root: l}, &opt)
				h = widgettest.New(t, d, &widgettest.Options{Width: 900, Height: 600})
				h.Frame()
			} else {
				d, h = buildDock(t, out, opt)
				hide(d)
				h.Frame()
			}
			if out.Root() != nil {
				t.Fatal("the content is in the tree")
			}
			done, stop := lineWriter(out)
			defer stop()
			finishes(t, h, done, name)
			h.Advance(time.Second)
			if !strings.Contains(out.Text(), lastLine) {
				t.Errorf("the last line is missing")
			}
		})
	}
}

// The same for a terminal inside a panel's content, and one the app adds
// to it while it is out of sight.
func TestOutputInsideContentOutOfSight(t *testing.T) {
	first, second := smallOutput(), smallOutput()
	col := widget.Column(widget.NewLabel("log"), first)
	d, h := buildDock(t, col, Options{})
	d.Show("p")
	h.Frame()
	done, stop := lineWriter(first)
	defer stop()
	finishes(t, h, done, "inside a Column")
	col.Add(second)
	done2, stop2 := lineWriter(second)
	defer stop2()
	finishes(t, h, done2, "added later")
	col.Remove(second)
	done3, stop3 := lineWriter(second)
	defer stop3()
	stays(t, h, done3, "removed by the app")
}

// A program in a float's background tab keeps writing when the panel is
// docked again as a background tab, in another window.
func TestOutputMovesWithItsWindow(t *testing.T) {
	hs, _ := fakeTools(t)
	out := smallOutput()
	d, h := buildDock(t, out, Options{})
	d.Float("p")
	d.Float("build")
	d.Move("build", "p", Tab)
	d.Show("p")
	fv := floatOf(t, d, "build")
	fh := hs[fv.box]
	fh.Frame()
	done, stop := lineWriter(out)
	defer stop()
	finishes(t, fh, done, "background tab of a floating window")
	done2, stop2 := lineWriter(out)
	defer stop2()
	d.Redock("p")
	d.Redock("build")
	d.Show("p")
	h.Frame()
	finishes(t, h, done2, "docked again")
}

// A terminal the app took away is as one removed from any tree: its
// writers block once its queue is full.
func TestOutputOfPanelTakenAway(t *testing.T) {
	for name, take := range map[string]func(*Dock, *widgettest.Harness){
		"panel closed":  func(d *Dock, h *widgettest.Harness) { d.Close("build") },
		"panel removed": func(d *Dock, h *widgettest.Harness) { d.RemovePanel("build") },
		"dock removed":  func(d *Dock, h *widgettest.Harness) { h.Root().SetContent(widget.NewLabel("x")) },
	} {
		t.Run(name, func(t *testing.T) {
			out := smallOutput()
			d, h := buildDock(t, out, Options{})
			d.Show("p")
			h.Frame()
			take(d, h)
			h.Frame()
			done, stop := lineWriter(out)
			defer stop()
			stays(t, h, done, name)
		})
	}
}

// A program in a background terminal that asks where the cursor is (vim,
// fzf, shell prompts do) is answered, and OnTitle runs.
func TestBackgroundTerminalAnswers(t *testing.T) {
	v := terminal.NewView(nil)
	title := ""
	v.OnTitle = func(s string) { title = s }
	d, h := buildDock(t, v, Options{})
	term, prog := net.Pipe()
	v.Attach(term)
	defer prog.Close()
	defer v.Close()
	h.Frame()
	d.Show("p")
	h.Frame()
	answer := make(chan string, 1)
	go func() {
		prog.Write([]byte("\x1b]0;build done\x07\x1b[6n"))
		b := make([]byte, 64)
		n, _ := prog.Read(b)
		answer <- string(b[:n])
	}()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); {
		h.Advance(16 * time.Millisecond)
		select {
		case a := <-answer:
			if a != "\x1b[1;1R" {
				t.Errorf("answered %q", a)
			}
			if title != "build done" {
				t.Errorf("title %q", title)
			}
			return
		case <-time.After(time.Millisecond):
		}
	}
	t.Fatal("no answer to the cursor query while the tab is in the background")
}

// Select on an editor in a background tab, or in a panel just added,
// scrolls to the caret once it is shown.
func TestSelectBeforeShown(t *testing.T) {
	text := strings.Repeat("line of text\n", 500)
	c := widget.NewCodeEditor()
	c.SetText(text)
	a := widget.NewTextArea()
	a.SetText(text)
	r := widget.NewRichEditor(nil)
	r.SetMarkdown(strings.Repeat("para\n\n", 500))
	ps := []*Panel{{ID: "c", Title: "c", Content: c}, {ID: "a", Title: "a", Content: a},
		{ID: "r", Title: "r", Content: r}, {ID: "o", Title: "o", Content: widget.NewLabel("o")}}
	d := New(ps, Layout{Root: lay(t, "H([o c a r] C)")}, &Options{Documents: true})
	h := widgettest.New(t, d, &widgettest.Options{Width: 900, Height: 600})
	h.Frame()
	for _, at := range []int{4000, 2000} { // before the first showing, and after
		for id, x := range map[string]struct {
			sel   func(int, int)
			caret func() float64
			w     widget.Widget
		}{
			"c": {c.Select, func() float64 { return c.CaretRect().Y - c.WindowRect().Y }, c},
			"a": {a.Select, func() float64 { return a.CaretRect().Y - a.WindowRect().Y }, a},
			"r": {r.Select, func() float64 { return r.CaretRect().Y - r.WindowRect().Y }, r},
		} {
			n := at
			if id == "r" {
				n /= 2
			}
			x.sel(n, n)
			d.Show(id)
			h.Frame()
			if y := x.caret(); y <= 0 || y >= x.w.WidgetBase().Bounds().H {
				t.Errorf("%s at %d: caret at y %v of %v", id, n, y, x.w.WidgetBase().Bounds().H)
			}
			d.Show("o")
			h.Frame()
		}
	}

	doc := widget.NewCodeEditor()
	doc.SetText(text)
	if err := d.AddPanel(&Panel{ID: "f", Title: "f", Content: doc, Document: true}); err != nil {
		t.Fatal(err)
	}
	doc.Select(4000, 4000)
	h.Frame()
	if y := doc.CaretRect().Y - doc.WindowRect().Y; y <= 0 || y >= doc.Bounds().H {
		t.Errorf("new document: caret at y %v of %v", y, doc.Bounds().H)
	}
}

// A terminal in a Dock that is itself a panel keeps going while the outer
// panel, or its own, is out of sight.
func TestOutputInNestedDockOutOfSight(t *testing.T) {
	shown, behind := smallOutput(), smallOutput()
	inner := New([]*Panel{{ID: "s", Title: "s", Content: shown}, {ID: "b", Title: "b", Content: behind}},
		Layout{Root: lay(t, "H([s b])")}, nil)
	d, h := buildDock(t, inner, Options{})
	d.Show("p")
	h.Frame()
	for name, out := range map[string]*terminal.Output{"its shown tab": shown, "its background tab": behind} {
		done, stop := lineWriter(out)
		defer stop()
		finishes(t, h, done, name)
	}
}

// A terminal the user scrolled up stays on the same lines while it takes
// output out of sight.
func TestScrolledOutputOutOfSight(t *testing.T) {
	out := smallOutput()
	for i := range 200 {
		fmt.Fprintf(out, "old %d\n", i)
	}
	d, h := buildDock(t, out, Options{})
	out.SetFollowing(false)
	out.Write([]byte("\x1b[H")) // nothing that scrolls
	h.Frame()
	d.Show("p")
	h.Frame()
	done, stop := lineWriter(out)
	defer stop()
	finishes(t, h, done, "scrolled up")
	d.Show("build")
	h.Frame()
	if out.Following() {
		t.Error("it follows again")
	}
}
