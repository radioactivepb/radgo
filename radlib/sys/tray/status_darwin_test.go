//go:build darwin

package tray

import (
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
	"git.radon.win/radon/radgo/radlib/sys/objc"
)

// A click that was still queued when SetMenu replaced the menu runs the
// item the user chose (#390). The maps are filled as SetMenu fills them,
// without AppKit, which needs the main thread.
func TestReplacedMenuClick(t *testing.T) {
	var ran []string
	item := func(name string) *MenuItem {
		return &MenuItem{Label: name, OnClick: func() { ran = append(ran, name) }}
	}
	tr := &Tray{}
	show := func(tag int, it *MenuItem) {
		tr.newMaps()
		tr.items[tag], tr.parents[tag] = it, []*MenuItem{it}
	}
	show(1, item("old"))
	show(2, item("new"))
	tr.click(1)
	tr.click(2)
	tr.click(3)
	if len(ran) != 2 || ran[0] != "old" || ran[1] != "new" {
		t.Errorf("ran %q, want old and new", ran)
	}
}

// What AppKit tells the delegate reaches OnMenu and Poll through ffi
// callbacks, here sent by the test's own goroutine, not the main thread.
func TestMenuDelegate(t *testing.T) {
	if err := objc.Load(); err != nil {
		t.Skip(err)
	}
	cls := menuDelegateClass()
	if cls == 0 {
		t.Fatal("no delegate class")
	}
	if cls != menuDelegateClass() {
		t.Error("defined twice")
	}
	pool := objc.PoolPush()
	defer objc.PoolPop(pool)
	got := make(chan bool, 4)
	tr := &Tray{delegate: cls.Send("alloc").Send("init"), events: newMenuEvents(func(open bool) { got <- open })}
	traysMu.Lock()
	trays[tr.delegate] = tr
	traysMu.Unlock()
	defer func() {
		traysMu.Lock()
		delete(trays, tr.delegate)
		traysMu.Unlock()
		tr.events.close()
		tr.delegate.Release()
	}()
	next := func() bool {
		t.Helper()
		select {
		case v := <-got:
			return v
		case <-time.After(testutil.Scale(5 * time.Second)):
			t.Fatal("no OnMenu")
			return false
		}
	}

	// Any object stands in for the menu.
	menu := objc.New("NSObject")
	defer menu.Release()
	tr.delegate.Send("menuWillOpen:", menu)
	if !next() || tr.open != menu {
		t.Errorf("open: menu %#x, want %#x", tr.open, menu)
	}
	tr.delegate.Send("menuDidClose:", menu)
	if next() || tr.open != 0 {
		t.Errorf("closed: menu %#x", tr.open)
	}
	tr.CloseMenu() // nothing is open

	// An action leaves the tag its item had then, for Poll. A menu item
	// is data: making one needs no main thread.
	if err := objc.Framework("AppKit"); err != nil {
		t.Skip(err)
	}
	item := objc.New("NSMenuItem")
	defer item.Release()
	item.Send("setTag:", 7)
	tr.delegate.Send(itemAction, item)
	item.Send("setTag:", 8)
	tr.openMu.Lock()
	defer tr.openMu.Unlock()
	if len(tr.picked) != 1 || tr.picked[0] != 7 {
		t.Errorf("picked %v, want 7", tr.picked)
	}
}
