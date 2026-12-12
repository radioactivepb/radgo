//go:build linux

package window

import (
	"errors"
	"slices"
	"testing"
)

// fakeSel plays *x11.Selections for x11Clip: Set fails when setErr is
// set, Owner reports owner (or ownerErr) and Get returns the owner's text.
type fakeSel struct {
	setErr, ownerErr error
	owner            uint32
	ownerText        string
	gets             int
}

const fakeSelWin = 7

func (f *fakeSel) Set(primary bool, text string) error {
	if f.setErr != nil {
		return f.setErr
	}
	f.owner, f.ownerText = fakeSelWin, text
	return nil
}

func (f *fakeSel) Get(primary bool) (string, error) {
	f.gets++
	if f.owner == 0 {
		return "", errors.New("no selection")
	}
	return f.ownerText, nil
}

func (f *fakeSel) Owner(primary bool) (uint32, error) { return f.owner, f.ownerErr }
func (f *fakeSel) Window() uint32                     { return fakeSelWin }

func TestX11ClipFallback(t *testing.T) {
	fail := errors.New("broken")
	get := func(c *x11Clip, f *fakeSel) string {
		t.Helper()
		s, ok := c.get(f, false)
		if !ok {
			return "<none>"
		}
		return s
	}

	t.Run("set works", func(t *testing.T) {
		var c x11Clip
		f := &fakeSel{}
		c.set(f, false, "mine")
		if got := get(&c, f); got != "mine" || c.has[0] {
			t.Fatalf("got %q, kept %v", got, c.has[0])
		}
	})

	// Set fails while another client owns the selection: the app reads
	// that owner, now and after the owner's text changes, instead of
	// keeping its own text while that client stays owner (#60 item 1).
	t.Run("another owner", func(t *testing.T) {
		var c x11Clip
		f := &fakeSel{setErr: fail, owner: 42, ownerText: "theirs"}
		c.set(f, false, "mine")
		if got := get(&c, f); got != "theirs" {
			t.Fatalf("got %q, want the owner's text", got)
		}
		f.ownerText = "theirs again" // the user copies again in that app
		if got := get(&c, f); got != "theirs again" {
			t.Fatalf("got %q, want the owner's new text", got)
		}
	})

	// With no owner, or the owner query failing, the app keeps its text
	// until another client takes the selection.
	for _, tc := range []struct {
		name     string
		owner    uint32
		ownerErr error
	}{
		{"no owner", 0, nil},
		{"owner query fails", 42, fail},
		{"still our old ownership", fakeSelWin, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var c x11Clip
			f := &fakeSel{setErr: fail, owner: tc.owner, ownerErr: tc.ownerErr, ownerText: "old"}
			c.set(f, false, "mine")
			if got := get(&c, f); got != "mine" || f.gets != 0 {
				t.Fatalf("got %q after %d reads, want the app's own text", got, f.gets)
			}
			f.owner, f.ownerErr, f.ownerText = 99, nil, "theirs"
			if got := get(&c, f); got != "theirs" {
				t.Fatalf("after another owner took it: got %q", got)
			}
			if c.has[0] {
				t.Fatal("the stale text is still kept")
			}
		})
	}

	// The owner query fails in set while we still own the selection
	// from an earlier Set (with older text). Once the query works again
	// it names our own selection window, which is no other client: the
	// new text holds (#69 N1).
	t.Run("owner query fails while we own it", func(t *testing.T) {
		var c x11Clip
		f := &fakeSel{}
		c.set(f, false, "old")
		f.setErr, f.ownerErr = fail, fail
		c.set(f, false, "new")
		f.ownerErr = nil
		if got := get(&c, f); got != "new" || f.gets != 0 {
			t.Fatalf("got %q after %d reads, want the new text", got, f.gets)
		}
	})

	t.Run("no selections", func(t *testing.T) {
		var c x11Clip
		c.set(nil, true, "mine")
		if s, ok := c.get(nil, true); !ok || s != "mine" {
			t.Fatalf("got %q, %v", s, ok)
		}
		if _, ok := c.get(nil, false); ok {
			t.Fatal("the clipboard has the primary selection's text")
		}
	})
}

// TestX11ParentsFirst: the scale order puts every popup after its
// parent, from a slice in the wrong order. The sub-popup's id is lower
// than its parent's, so an order by id alone fails (#69 S2).
func TestX11ParentsFirst(t *testing.T) {
	top := &x11Window{id: 30}
	other := &x11Window{id: 40}
	pop := &x11Window{id: 20, pop: &x11Popup{parent: top}}
	sub := &x11Window{id: 10, pop: &x11Popup{parent: pop}}
	subsub := &x11Window{id: 5, pop: &x11Popup{parent: sub}}
	name := map[*x11Window]string{top: "top", other: "other", pop: "pop", sub: "sub", subsub: "subsub"}
	want := []string{"top", "other", "pop", "sub", "subsub"}
	for _, in := range [][]*x11Window{
		{subsub, sub, pop, other, top},
		{sub, top, subsub, other, pop},
		{pop, subsub, top, sub, other},
	} {
		wins := slices.Clone(in)
		x11ParentsFirst(wins)
		var got []string
		for _, w := range wins {
			got = append(got, name[w])
		}
		if !slices.Equal(got, want) {
			t.Errorf("order %v, want %v", got, want)
		}
	}
}
