//go:build linux

package window

import (
	"slices"
	"strings"
	"testing"
)

// TestWaylandDragTypeOrder313: a drag offers its types sorted, so that a
// target that knows none of them takes the same one each time, and not one
// of a program's private types, which sort last (#313).
func TestWaylandDragTypeOrder313(t *testing.T) {
	t.Setenv("RADUI_BACKEND", "wayland")
	c := newWlClipFake(t)
	a := NewApp()
	if a.Err() != nil {
		t.Fatal(a.Err())
	}
	defer a.Close()
	w, err := a.NewWindow(Options{})
	if err != nil {
		t.Fatal(err)
	}
	b := a.be.(*wlBackend)
	if b.clip.dev == nil {
		t.Fatal("no data device")
	}
	data := map[string][]byte{}
	for _, m := range []string{"x-radui/drag-1", "video/mp4", "text/html", "image/png", "audio/ogg",
		"application/pdf", "application/json", "text/csv", "image/gif", "font/woff"} {
		data[m] = nil
	}
	b.pressSerial = 7
	ww := w.be.(*wlWindow)
	ww.grab = 1
	if !ww.startDrag(data) {
		t.Fatal("startDrag failed")
	}
	var got []string
	wlPump(t, a, "the offers", func() bool {
		got = got[:0]
		for _, r := range c.requests("wl_data_source") {
			if r.op == 0 { // offer(mime_type): a length, then the string
				n := wle.Uint32(r.args)
				got = append(got, strings.TrimRight(string(r.args[4:4+n]), "\x00"))
			}
		}
		return len(got) >= len(data)
	})
	if !slices.IsSorted(got) || got[len(got)-1] != "x-radui/drag-1" {
		t.Errorf("offered %q, want them sorted", got)
	}
}
