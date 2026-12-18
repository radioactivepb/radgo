package widget

import (
	"context"
	"reflect"
	"strconv"
	"sync"
	"testing"

	"git.radon.win/radon/radui-go/v2/a11y"
)

// announceFake is a fakeAdapter that also records announcements.
type announceFake struct {
	*fakeAdapter
	mu   sync.Mutex
	said []string
}

func (f *announceFake) Announce(win uint32, text string, p a11y.Politeness) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.said = append(f.said, strconv.Itoa(int(win))+":"+text+":"+strconv.Itoa(int(p)))
}

func (f *announceFake) take() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := f.said
	f.said = nil
	return s
}

// announceRoot is a root added to an Access over ad.
func announceRoot(t *testing.T, ad *announceFake) *Root {
	t.Helper()
	useAdapter(t, func(context.Context, *a11y.Options) (accessAdapter, error) { return ad, nil })
	r, _ := newTestRoot(t, 200, 100, NewButton("OK", nil))
	acc, err := openAccess(context.Background(), newFakeApp().Post, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(acc.Close)
	acc.Add(r)
	return r
}

func TestAnnounceRoot(t *testing.T) {
	ad := &announceFake{fakeAdapter: &fakeAdapter{active: true}}
	r := announceRoot(t, ad)
	win := strconv.Itoa(int(r.accessWin))
	r.Announce("3 files copied", a11y.Polite)
	r.Announce("", a11y.Assertive) // ignored
	r.Announce("Disk full", a11y.Assertive)
	if got := ad.take(); got != nil {
		t.Errorf("announced before Step(nil): %q", got)
	}
	r.Step(nil)
	want := []string{win + ":3 files copied:0", win + ":Disk full:1"}
	if got := ad.take(); !reflect.DeepEqual(got, want) {
		t.Errorf("announced %q, want %q", got, want)
	}
	if ad.count(r.accessWin) != 1 {
		t.Errorf("tree not sent before the announcements")
	}
	r.Step(nil)
	if got := ad.take(); got != nil {
		t.Errorf("announced again: %q", got)
	}

	// Too many for one frame keep the newest.
	for i := range maxAnnounced + 3 {
		r.Announce(strconv.Itoa(i), a11y.Polite)
	}
	r.Step(nil)
	got := ad.take()
	if len(got) != maxAnnounced || got[0] != win+":3:0" {
		t.Errorf("flood: %q", got)
	}

	// Nobody listening: dropped, not saved for later.
	ad.fakeAdapter.mu.Lock()
	ad.active = false
	ad.fakeAdapter.mu.Unlock()
	r.Announce("lost", a11y.Polite)
	r.Step(nil)
	ad.fakeAdapter.mu.Lock()
	ad.active = true
	ad.fakeAdapter.mu.Unlock()
	r.Step(nil)
	if got := ad.take(); got != nil {
		t.Errorf("announced while inactive: %q", got)
	}
}

// A root without an Access drops announcements at once.
func TestAnnounceNoAccess(t *testing.T) {
	r, _ := newTestRoot(t, 200, 100, NewLabel("x"))
	r.Announce("Saved", a11y.Polite)
	if len(r.announced) != 0 {
		t.Errorf("kept %d announcements without an Access", len(r.announced))
	}
}

func TestAccessBusyInvalid(t *testing.T) {
	field := NewTextField("Email")
	spin := NewSpinBox(0, 10, 1, 1, nil)
	spin.Label = "Copies"
	pane := Column(NewLabel("Results"))
	r, _ := newTestRoot(t, 300, 200, Column(field, spin, pane))

	field.SetAccessInvalid(true)
	spin.SetAccessInvalid(true)
	pane.SetAccessBusy(true)
	if !field.AccessInvalid() || field.AccessBusy() || !pane.AccessBusy() {
		t.Fatal("getters")
	}
	tr := r.AccessTree("")
	if n := find(tr, a11y.RoleTextField, "Email"); n == nil || n.States&a11y.Invalid == 0 {
		t.Errorf("field not invalid: %+v", n)
	}
	if n := find(tr, a11y.RoleSpinButton, "Copies"); n == nil || n.States&a11y.Invalid == 0 {
		t.Errorf("spin button not invalid: %+v", n)
	}
	var group *a11y.Node
	for _, n := range tr.Nodes {
		if n.Role == a11y.RoleGroup && n.States&a11y.Busy != 0 {
			group = n
		}
	}
	if group == nil || len(group.Children) != 1 || tr.Nodes[group.Children[0]].Name != "Results" {
		t.Errorf("busy pane: %+v", group)
	}

	field.SetAccessInvalid(false)
	pane.SetAccessBusy(false)
	tr = r.AccessTree("")
	if n := find(tr, a11y.RoleTextField, "Email"); n == nil || n.States&a11y.Invalid != 0 {
		t.Errorf("field still invalid: %+v", n)
	}
	for _, n := range tr.Nodes {
		if n.Role == a11y.RoleGroup || n.States&a11y.Busy != 0 {
			t.Errorf("pane still busy: %+v", n)
		}
	}
}

// a11y.Check on a root's tree finds an icon button without a label.
func TestAccessCheckRoot(t *testing.T) {
	bad := NewIconButton(nil, "", nil)
	r, _ := newTestRoot(t, 300, 100, Row(NewIconButton(nil, "Delete", nil), bad, NewTextField("Search")))
	got := a11y.Check(r.AccessTree(""))
	if len(got) != 1 || got[0].Node != r.accessIDOf(bad) || got[0].Role != a11y.RoleButton {
		t.Errorf("Check = %v", got)
	}
}

// orderFake logs tree updates and announcements in the order they come.
type orderFake struct {
	*fakeAdapter
	mu  sync.Mutex
	log []string
}

func (f *orderFake) Update(win uint32, t *a11y.Tree) {
	f.fakeAdapter.Update(win, t)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.log = append(f.log, "update")
}

func (f *orderFake) Announce(win uint32, text string, p a11y.Politeness) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.log = append(f.log, "announce "+text)
}

func (f *orderFake) take() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := f.log
	f.log = nil
	return s
}

// Access.sync sends a frame's tree before its announcements, so a
// screen reader hears of a change after it can see it; blank text
// takes no place in the queue.
func TestAnnounceAfterUpdate(t *testing.T) {
	ad := &orderFake{fakeAdapter: &fakeAdapter{active: true}}
	useAdapter(t, func(context.Context, *a11y.Options) (accessAdapter, error) { return ad, nil })
	lbl := NewLabel("Copying")
	r, _ := newTestRoot(t, 200, 100, lbl)
	acc, err := openAccess(context.Background(), newFakeApp().Post, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(acc.Close)
	acc.Add(r)
	r.Step(nil)
	ad.take()

	lbl.SetText("3 files copied")
	r.Announce("3 files copied", a11y.Polite)
	r.Step(nil)
	if got, want := ad.take(), []string{"update", "announce 3 files copied"}; !reflect.DeepEqual(got, want) {
		t.Errorf("sync order %q, want %q", got, want)
	}

	r.Announce("Saved", a11y.Polite)
	for range maxAnnounced {
		r.Announce(" \t\n ", a11y.Assertive)
	}
	if len(r.announced) != 1 {
		t.Fatalf("%d queued after blank text, want 1", len(r.announced))
	}
	r.Step(nil)
	if got, want := ad.take(), []string{"announce Saved"}; !reflect.DeepEqual(got, want) {
		t.Errorf("announced %q, want %q", got, want)
	}
}
