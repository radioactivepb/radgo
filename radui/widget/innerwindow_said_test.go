package widget

import (
	"context"
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/window"
)

// Enter on a window's frame tells a screen reader that it was maximized
// or put back.
func TestInnerWindowSaid(t *testing.T) {
	ad := &orderFake{fakeAdapter: &fakeAdapter{active: true}}
	useAdapter(t, func(context.Context, *a11y.Options) (accessAdapter, error) { return ad, nil })
	desk := NewDesk()
	r, _ := newTestRoot(t, 600, 400, desk)
	acc, err := openAccess(context.Background(), newFakeApp().Post, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(acc.Close)
	acc.Add(r)
	w := desk.Open("Clock", NewLabel("noon"))
	r.SetFocus(w)
	r.Step(nil)
	for _, want := range []string{"announce Maximized", "announce Restored"} {
		ad.take()
		press(r, window.KeyEnter, 0)
		r.Step(nil)
		if got := ad.take(); !slices.Contains(got, want) {
			t.Errorf("after Enter: %q, want %q", got, want)
		}
	}
}
