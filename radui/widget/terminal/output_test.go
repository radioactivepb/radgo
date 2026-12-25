package terminal

import (
	"bytes"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
	"git.radon.win/radon/radgo/radui/window"
)

func newOutputH(t testing.TB, opt *Options, w, h int) (*Output, *widgettest.Harness) {
	o := NewOutput(opt)
	th, err := widgettest.Theme(widget.Light)
	if err != nil {
		t.Fatal(err)
	}
	hs := widgettest.New(t, o, &widgettest.Options{Width: w, Height: h, Theme: th})
	hs.Frame()
	return o, hs
}

// TestOutputWrite checks line feeds return the carriage, Text, colours
// passing through, follow, Clear and the a11y node.
func TestOutputWrite(t *testing.T) {
	o, h := newOutputH(t, nil, 400, 200)
	var follows []bool
	o.OnFollow = func(on bool) { follows = append(follows, on) }
	o.WriteString("\x1b[31mred\x1b[0m line\nsecond\n  indented\n")
	if got, want := o.Text(), "red line\nsecond\n  indented"; got != want {
		t.Fatalf("Text %q, want %q", got, want)
	}
	h.Frame()
	el := h.Find(a11y.RoleTerminal, "Output")
	if !el.Exists() || !strings.HasPrefix(el.Text(), "red line\nsecond\n  indented") || !el.Has(a11y.ReadOnly) || el.Has(a11y.Editable) {
		t.Fatalf("a11y node: exists %v text %q", el.Exists(), el.Text())
	}
	for i := range 100 {
		fmt.Fprintf(o, "n%d\n", i)
	}
	if !o.Following() {
		t.Fatal("not following")
	}
	o.SetFollowing(false)
	if o.Following() || len(follows) != 1 {
		t.Fatalf("follow %v events %v", o.Following(), follows)
	}
	o.Clear()
	if o.Text() != "" || !o.Following() {
		t.Fatalf("after Clear: %q, following %v", o.Text(), o.Following())
	}
	o.WriteString("again")
	if o.Text() != "again" {
		t.Fatalf("after Clear and write: %q", o.Text())
	}
}

// TestOutputKeys checks copy, select all and scrolling keys.
func TestOutputKeys(t *testing.T) {
	o, h := newOutputH(t, nil, 400, 200)
	for i := range 50 {
		fmt.Fprintf(o, "line %d\n", i)
	}
	o.Focus()
	h.Press(window.KeyPageUp, 0)
	if o.Following() {
		t.Fatal("Page Up did not scroll back")
	}
	h.Press(window.KeyEnd, 0)
	if !o.Following() {
		t.Fatal("End did not follow")
	}
	h.Press(window.KeyHome, 0)
	if o.c.firstShown() != o.c.scr.FirstLine() {
		t.Fatal("Home did not go to the top")
	}
	h.Press(window.KeyA, window.ModPrimary)
	if got := o.SelectedText(); !strings.HasPrefix(got, "line 0\nline 1\n") || !strings.Contains(got, "line 49") {
		t.Fatalf("select all: %q", got)
	}
	h.Press(window.KeyC, window.ModPrimary)
	if h.Root().Clipboard() != o.SelectedText() {
		t.Fatal("Primary+C did not copy")
	}
}

// TestOutputWriterFlood floods an Output from a goroutine while the UI
// frames: the queue stays within MaxPending, everything arrives in
// order, and the UI keeps framing.
func TestOutputWriterFlood(t *testing.T) {
	const maxP = 256 << 10
	o, h := newOutputH(t, &Options{MaxPending: maxP, Scrollback: 100}, 400, 200)
	total := 50 << 20
	if testing.Short() {
		total = 4 << 20
	}
	line := bytes.Repeat([]byte("0123456789"), 6)
	line = append(line, '\n')
	w := o.Writer()
	done := make(chan error, 1)
	go func() {
		chunk := bytes.Repeat(line, 1000) // 61 KB
		n := 0
		for n < total {
			if _, err := w.Write(chunk); err != nil {
				done <- err
				return
			}
			n += len(chunk)
		}
		_, err := w.Write([]byte("the end\n"))
		done <- err
	}()
	deadline := time.Now().Add(2 * time.Minute)
	finished := false
	for !finished || o.c.stopFeed != nil || len(o.c.queue) > 0 {
		if time.Now().After(deadline) {
			t.Fatal("flood did not finish")
		}
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
			finished = true
		default:
		}
		h.Frame()
		o.q.mu.Lock()
		p, q := o.q.pending, 0
		o.q.mu.Unlock()
		for _, ch := range o.c.queue {
			q += len(ch.b)
		}
		if p > maxP || q > 2*maxP {
			t.Fatalf("pending %d, queued %d, max %d", p, q, maxP)
		}
		if !finished {
			time.Sleep(time.Millisecond)
		}
	}
	// Posted takes may still be in flight: one more frame.
	h.Frame()
	if !strings.HasSuffix(o.Text(), "the end") {
		t.Fatalf("last line %q", o.Text()[max(0, len(o.Text())-80):])
	}
}

// TestOutputWriterClose checks that Close unblocks a writer waiting on
// a full queue and that later writes fail.
func TestOutputWriterClose(t *testing.T) {
	o, _ := newOutputH(t, &Options{MaxPending: 10}, 400, 200)
	w := o.Writer()
	errc := make(chan error, 1)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		_, err := w.Write(bytes.Repeat([]byte("x"), 100)) // no frames run: blocks
		errc <- err
	}()
	time.Sleep(20 * time.Millisecond)
	w.Close()
	select {
	case err := <-errc:
		if !errors.Is(err, ErrClosed) {
			t.Fatalf("blocked write returned %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Close did not unblock the write")
	}
	wg.Wait()
	if _, err := w.Write([]byte("y")); !errors.Is(err, ErrClosed) {
		t.Fatalf("write after Close: %v", err)
	}
}

// TestOutputWriterBeforeAttach checks output written before the Output
// is in a window shows once it is.
func TestOutputWriterBeforeAttach(t *testing.T) {
	o := NewOutput(nil)
	w := o.Writer()
	go w.Write([]byte("early\n"))
	time.Sleep(20 * time.Millisecond)
	th, _ := widgettest.Theme(widget.Light)
	h := widgettest.New(t, o, &widgettest.Options{Width: 300, Height: 100, Theme: th})
	for range 5 {
		h.Frame()
	}
	if o.Text() != "early" {
		t.Fatalf("Text %q", o.Text())
	}
}

// TestOutputFind searches the history with a FindBar: count, next
// scrolls the match into view and selects it, marks drawn.
func TestOutputFind(t *testing.T) {
	o := NewOutput(nil)
	f := widget.NewFindBar(o, nil)
	th, _ := widgettest.Theme(widget.Light)
	h := widgettest.New(t, f, &widgettest.Options{Width: 400, Height: 200, Theme: th})
	h.Frame()
	for i := range 200 {
		if i%50 == 7 {
			fmt.Fprintf(o, "error at %d\n", i)
		} else {
			fmt.Fprintf(o, "ok %d\n", i)
		}
	}
	// A match split by a soft wrap is still found.
	o.WriteString(strings.Repeat("-", o.c.cols-3) + "error wrapped\n")
	h.Frame()
	o.Focus()
	h.Press(window.KeyF, window.ModPrimary)
	if !f.IsOpen() {
		t.Fatal("bar did not open")
	}
	f.SetQuery("error")
	if _, n := f.Matches(); n != 5 {
		t.Fatalf("%d matches", n)
	}
	f.Next()
	f.Next()
	sel := o.SelectedText()
	if sel != "error" && sel != "Error" {
		t.Fatalf("selected %q", sel)
	}
	lo, _ := o.c.sel.ordered()
	if first := o.c.firstShown(); lo.Line < first || lo.Line >= first+int64(o.c.rows) {
		t.Fatal("match not scrolled into view")
	}
	h.Frame()
	if len(o.c.findMark.spans) != 5 {
		t.Fatalf("%d marks", len(o.c.findMark.spans))
	}
	f.Close()
	h.Frame()
	if len(o.c.findMark.spans) != 0 {
		t.Fatal("marks left after Close")
	}
}

// TestOutputReviewCases covers S3 review findings: a match at the end
// of the text marks only itself, and Down at the end of a short Output
// that stopped following follows again.
func TestOutputReviewCases(t *testing.T) {
	o, h := newOutputH(t, nil, 400, 200)
	o.WriteString("foo\n")
	fd := &finder{c: o.c, w: o}
	re := regexp.MustCompile("foo")
	fd.Mark(re, [2]int{0, 3})
	h.Frame()
	sp := o.c.findMark.spans
	if len(sp) != 1 || sp[0].b.Line != sp[0].a.Line || sp[0].b.Col != 3 {
		t.Fatalf("spans %+v", sp)
	}
	fd.Show(0, 3)
	if o.SelectedText() != "foo" {
		t.Fatalf("Show selected %q", o.SelectedText())
	}
	o.Focus()
	h.Press(window.KeyHome, 0)
	o.SetFollowing(false)
	h.Press(window.KeyDown, 0)
	if !o.Following() {
		t.Fatal("Down at the end did not follow")
	}
}

// damageHost is a window with one framebuffer that keeps its content, so
// the Root repaints only what changed.
type damageHost struct {
	fb    *gfx.Surface
	shown bool
}

func (h *damageHost) Size() (int, int)        { return h.fb.W, h.fb.H }
func (h *damageHost) Scale() float64          { return 1 }
func (h *damageHost) FramePending() bool      { return false }
func (h *damageHost) SetCursor(window.Cursor) {}

func (h *damageHost) Framebuffer() *gfx.Surface {
	h.fb.ResetState()
	return h.fb
}

func (h *damageHost) FramebufferAge() int {
	if h.shown {
		return 1
	}
	return 0
}

func (h *damageHost) Present() error                  { h.shown = true; return nil }
func (h *damageHost) PresentDamage(...gfx.Rect) error { return h.Present() }

// TestDamageOutputFocusRing checks that the focus ring of an Output comes
// and goes whole (#139): what lies outside the widget is not repainted
// with it.
func TestDamageOutputFocusRing(t *testing.T) {
	th, err := widgettest.Theme(widget.Dark)
	if err != nil {
		t.Fatal(err)
	}
	o, b := NewOutput(nil), widget.NewButton("B", nil)
	host := &damageHost{fb: gfx.NewSurface(300, 200)}
	r := widget.NewRoot(host, th)
	r.SetContent(widget.Column(b, o).WithPadding(widget.Pad(8)))
	check := func(what string) {
		t.Helper()
		if err := r.Frame(); err != nil {
			t.Fatal(err)
		}
		full := gfx.NewSurface(host.fb.W, host.fb.H)
		r.Paint(full)
		n := 0
		for i := 0; i < len(full.Pix); i += 4 {
			if !bytes.Equal(full.Pix[i:i+4], host.fb.Pix[i:i+4]) {
				n++
			}
		}
		if n > 0 {
			t.Errorf("%s: %d pixels differ from a full repaint", what, n)
		}
	}
	check("start")
	o.Focus()
	check("focus")
	b.Focus()
	check("focus lost")
}

// TestOutputFindInCell: Show selects whole cells, and Selection still
// reports a match that ends inside one, so the FindBar counts it and
// Next goes on to a second match in the same cell.
func TestOutputFindInCell(t *testing.T) {
	o := NewOutput(nil)
	f := widget.NewFindBar(o, nil)
	th, _ := widgettest.Theme(widget.Light)
	h := widgettest.New(t, f, &widgettest.Options{Width: 400, Height: 200, Theme: th})
	o.WriteString("q\u0301\u0301 be\n")
	h.Frame()
	o.Focus()
	h.Press(window.KeyF, window.ModPrimary)
	f.SetQuery("\u0301")
	f.Next()
	seen := map[int]bool{}
	for range 2 {
		cur, _ := f.Matches()
		seen[cur] = true
		f.Next()
	}
	if !seen[1] || !seen[2] {
		t.Errorf("went through matches %v of 2", seen)
	}
}
