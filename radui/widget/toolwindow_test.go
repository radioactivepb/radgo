package widget

import (
	"context"
	"errors"
	"testing"

	"git.radon.win/radon/radgo/radui/window"
)

// fakeToolHost is a tool window for tests: an offscreen host that
// records the options it was opened with and Close.
type fakeToolHost struct {
	*testHost
	owner  Host
	opt    window.Options
	closed bool
}

func (h *fakeToolHost) Close()                { h.closed = true }
func (h *fakeToolHost) hostClosed() bool      { return h.closed }
func (h *fakeToolHost) postLoop(window.Event) {}

// toolFactory returns a toolWinFactory that makes fake tool windows and
// the list it puts them in; fail makes it fail instead.
func toolFactory(fail error) (toolWinFactory, *[]*fakeToolHost) {
	var made []*fakeToolHost
	return func(owner Host, o window.Options) (Host, error) {
		if fail != nil {
			return nil, fail
		}
		h := &fakeToolHost{testHost: newTestHost(o.Width, o.Height), owner: owner, opt: o}
		made = append(made, h)
		return h, nil
	}, &made
}

func TestOpenToolWindowNoWindowHost(t *testing.T) {
	r, _ := newTestRoot(t, 400, 300, NewLabel("main"))
	content := NewLabel("panel")
	if c, err := r.OpenToolWindow(content, nil); !errors.Is(err, ErrNoToolWindow) || c != nil {
		t.Errorf("OpenToolWindow on an offscreen host: %v, %v; want ErrNoToolWindow", c, err)
	}
	if content.Root() != nil {
		t.Error("content attached after a refused OpenToolWindow")
	}
}

func TestOpenToolWindow(t *testing.T) {
	r, _ := newTestRoot(t, 400, 300, NewLabel("main"))
	f, made := toolFactory(nil)
	r.newToolHost = f
	content := NewLabel("A panel's content")
	c, err := r.OpenToolWindow(content, &ToolWindowOptions{Title: "Outline", ScreenX: 30, ScreenY: 40, Positioned: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(*made) != 1 {
		t.Fatalf("%d windows made, want 1", len(*made))
	}
	h := (*made)[0]
	if h.owner != r.host || h.opt.Title != "Outline" || !h.opt.Positioned || h.opt.ScreenX != 30 || h.opt.ScreenY != 40 {
		t.Errorf("opened with %+v, owner %v", h.opt, h.owner)
	}
	if h.opt.Width <= 0 || h.opt.Height <= 0 {
		t.Errorf("natural size %dx%d", h.opt.Width, h.opt.Height)
	}
	if c.Content() != content || content.Root() != c || c.Host() != h || len(r.toolRoots) != 1 {
		t.Fatal("the content is not in the tool window's Root")
	}
	if r.modalOpen() {
		t.Error("a tool window holds back the owner's input")
	}
	// Settings follow the owner.
	r.SetUIScale(1.5)
	if err := r.Step(nil); err != nil {
		t.Fatal(err)
	}
	if c.UIScale() != r.UIScale() {
		t.Errorf("tool window UI scale %v, want the owner's %v", c.UIScale(), r.UIScale())
	}
	// Explicit size.
	c2, err := r.OpenToolWindow(NewLabel("x"), &ToolWindowOptions{Width: 300, Height: 200})
	if err != nil {
		t.Fatal(err)
	}
	if h2 := (*made)[1]; h2.opt.Width != 300 || h2.opt.Height != 200 || h2.opt.Positioned {
		t.Errorf("explicit size: %+v", h2.opt)
	}
	// The window's close button closes it (OnClose nil); the content
	// leaves at the owner's next frame.
	if !c.OnClose() {
		t.Error("close request refused without OnClose")
	}
	c.closeHost()
	if !h.closed {
		t.Error("the window did not close")
	}
	if err := r.Step(nil); err != nil {
		t.Fatal(err)
	}
	if len(r.toolRoots) != 1 || content.Root() != nil || c.Content() != nil {
		t.Errorf("after close: %d tool roots, content's root %v", len(r.toolRoots), content.Root())
	}
	// The owner closing closes the rest.
	r.closeHost()
	if !(*made)[1].closed || len(r.toolRoots) != 0 || c2.Content() != nil {
		t.Error("tool window open after its owner closed")
	}
}

func TestToolWindowOnClose(t *testing.T) {
	r, _ := newTestRoot(t, 400, 300, NewLabel("main"))
	f, made := toolFactory(nil)
	r.newToolHost = f
	asked := 0
	c, err := r.OpenToolWindow(NewLabel("p"), &ToolWindowOptions{OnClose: func() { asked++ }})
	if err != nil {
		t.Fatal(err)
	}
	if c.OnClose() || asked != 1 || (*made)[0].closed {
		t.Errorf("OnClose: allowed, asked %d, closed %v; want refused, 1, open", asked, (*made)[0].closed)
	}
}

func TestOpenToolWindowFails(t *testing.T) {
	r, _ := newTestRoot(t, 400, 300, NewLabel("main"))
	boom := errors.New("boom")
	f, _ := toolFactory(boom)
	r.newToolHost = f
	content := NewLabel("p")
	if c, err := r.OpenToolWindow(content, nil); !errors.Is(err, boom) || c != nil {
		t.Errorf("got %v, %v; want the factory's error", c, err)
	}
	if content.Root() != nil || len(r.toolRoots) != 0 {
		t.Error("content attached, or a tool root kept, after a failed open")
	}
	if err := r.Step(nil); err != nil {
		t.Fatal(err)
	}
}

func TestToolWindowKeysReachOwner(t *testing.T) {
	r, _ := newTestRoot(t, 400, 300, NewLabel("main"))
	f, _ := toolFactory(nil)
	r.newToolHost = f
	ran := 0
	save := NewAction("save", "Save", func() { ran++ })
	save.SetShortcuts("Ctrl+S")
	r.AddActions(save)
	c, err := r.OpenToolWindow(NewTextField(""), nil)
	if err != nil {
		t.Fatal(err)
	}
	c.Handle(window.KeyEvent{Key: window.KeyS, Pressed: true, Mods: window.ModCtrl})
	if ran != 1 {
		t.Errorf("Ctrl+S in the tool window ran the owner's action %d times, want 1", ran)
	}
	// A nested tool window's keys reach the first owner too.
	f2, _ := toolFactory(nil)
	c.newToolHost = f2
	cc, err := c.OpenToolWindow(NewLabel("n"), nil)
	if err != nil {
		t.Fatal(err)
	}
	cc.Handle(window.KeyEvent{Key: window.KeyS, Pressed: true, Mods: window.ModCtrl})
	if ran != 2 {
		t.Errorf("nested: ran %d, want 2", ran)
	}
}

func TestToolWindowGoRunsOnOwner(t *testing.T) {
	r, _ := newTestRoot(t, 400, 300, NewLabel("main"))
	f, _ := toolFactory(nil)
	r.newToolHost = f
	c, err := r.OpenToolWindow(NewLabel("p"), nil)
	if err != nil {
		t.Fatal(err)
	}
	block := make(chan struct{})
	task := c.Go(context.Background(), func(ctx context.Context, _ func(TaskProgress)) error { <-block; return nil }, nil)
	defer close(block)
	found := false
	for _, x := range r.Tasks() {
		found = found || x == task
	}
	if !found {
		t.Error("a tool window's task is not among the owner's Tasks")
	}
}

func TestToolWindowContentRules(t *testing.T) {
	main := NewLabel("main")
	panel := NewLabel("panel")
	box := Column(main, panel)
	r, _ := newTestRoot(t, 400, 300, box)
	f, made := toolFactory(nil)
	r.newToolHost = f
	// Content still in a tree is refused.
	if c, err := r.OpenToolWindow(panel, nil); err == nil || c != nil || len(*made) != 0 {
		t.Fatalf("content in r's tree: %v, %v, %d windows", c, err, len(*made))
	}
	if panel.Root() != r {
		t.Fatal("a refused OpenToolWindow moved the content")
	}
	// Taken out, it opens; OnClose docks it back before the window
	// closes, and closing leaves it where OnClose put it.
	box.SetChildren(main)
	var c *Root
	var err error
	c, err = r.OpenToolWindow(panel, &ToolWindowOptions{OnClose: func() {
		box.SetChildren(main, panel) // straight from the tool window
		c.closeHost()
	}})
	if err != nil {
		t.Fatal(err)
	}
	c.OnClose()
	if err := r.Step(nil); err != nil {
		t.Fatal(err)
	}
	if panel.Root() != r || len(r.toolRoots) != 0 {
		t.Errorf("after OnClose docked it back: panel's root %p (r %p), %d tool roots", panel.Root(), r, len(r.toolRoots))
	}
}

func TestToolWindowModalLayerBlocksOwnerKeys(t *testing.T) {
	r, _ := newTestRoot(t, 400, 300, NewLabel("main"))
	f, _ := toolFactory(nil)
	r.newToolHost = f
	ran := 0
	save := NewAction("save", "Save", func() { ran++ })
	save.SetShortcuts("Ctrl+S")
	r.AddActions(save)
	c, err := r.OpenToolWindow(NewLabel("p"), nil)
	if err != nil {
		t.Fatal(err)
	}
	c.ShowDialog(NewDialog("Sure?", NewLabel("x")))
	c.Handle(window.KeyEvent{Key: window.KeyS, Pressed: true, Mods: window.ModCtrl})
	if ran != 0 {
		t.Error("the owner's action ran behind the tool window's modal dialog")
	}
}

func TestToolWindowContentToUnattachedBox(t *testing.T) {
	r, _ := newTestRoot(t, 400, 300, NewLabel("main"))
	f, _ := toolFactory(nil)
	r.newToolHost = f
	panel := NewLabel("panel")
	box := Column()
	var c *Root
	c, err := r.OpenToolWindow(panel, &ToolWindowOptions{OnClose: func() {
		box.Add(panel) // a container not shown yet
		c.closeHost()
	}})
	if err != nil {
		t.Fatal(err)
	}
	c.OnClose()
	if err := r.Step(nil); err != nil {
		t.Fatal(err)
	}
	if panel.Root() != nil || len(box.Children()) != 1 || box.Children()[0] != panel {
		t.Errorf("panel's root %p, box children %v; want none, the panel", panel.Root(), box.Children())
	}
	// Shown with the box later, it lives in r.
	r.SetContent(box)
	if panel.Root() != r {
		t.Error("the panel did not join r with its box")
	}
}
