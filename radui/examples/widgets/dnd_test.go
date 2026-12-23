package main

import (
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radui/widget/widgettest"
	"git.radon.win/radon/radgo/radui/window"
)

// TestDropZoneLabel: the zone lists what a drag offers, and shows its first
// text again when the drag leaves or its drop fails.
func TestDropZoneLabel(t *testing.T) {
	z := newDropZone(func(string) {})
	h := widgettest.New(t, z, &widgettest.Options{Width: 400, Height: 120})
	send := func(ev window.DropEvent) {
		ev.X, ev.Y = 50, 40
		h.Send(ev)
		h.Settle(5)
		h.Frame() // what Paint posted
	}
	enter := window.DropEvent{Kind: window.DropEnter, Mimes: []string{"text/uri-list"}}
	send(enter)
	if got := z.label.Text(); got != "Offered: text/uri-list" {
		t.Errorf("during a drag the label says %q", got)
	}
	send(window.DropEvent{Kind: window.DropLeave})
	if got := z.label.Text(); got != dropZoneText {
		t.Errorf("after a failed drop the label says %q", got)
	}
	send(enter)
	send(window.DropEvent{Kind: window.DropDrop, Mime: "text/uri-list", Data: []byte("file:///tmp/a.txt\r\n")})
	if got := z.label.Text(); !strings.Contains(got, "file:///tmp/a.txt") {
		t.Errorf("after a drop the label says %q", got)
	}
}
