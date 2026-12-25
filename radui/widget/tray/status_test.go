package tray

import (
	"context"
	"slices"
	"testing"

	systray "git.radon.win/radon/radgo/radlib/sys/tray"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
)

// Status is sys/tray's Status: a value from either package goes into both
// and reaches the tray as it is.
func TestStatusIsSysTrays(t *testing.T) {
	f := trayInstall(t)
	h := widgettest.New(t, widget.NewLabel("x"), nil)

	var fromSys systray.Status = NeedsAttention
	tr, err := New(context.Background(), h.Root(), &Options{Status: fromSys, PollEvery: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()
	if f.opts.Status != systray.NeedsAttention {
		t.Errorf("New gave the tray status %q", f.opts.Status)
	}
	var zero Status // "", which sys/tray shows as Active
	tr.SetStatus(systray.Passive)
	tr.SetStatus(Active)
	tr.SetStatus(zero)
	want := []string{"status Passive", "status Active", "status "}
	if !slices.Equal(f.calls, want) {
		t.Errorf("tray calls %q, want %q", f.calls, want)
	}
}
