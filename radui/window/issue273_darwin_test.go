//go:build darwin

package window_test

import (
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/platform/darwin"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/window"
)

// TestDropFromRefusingPartE2E: a drag from another application rests on a
// label, which takes nothing, and is let go on a text field before the app
// has heard that it is there (#273). A stand-in for AppKit's
// NSDraggingInfo asks the view as AppKit does; the pointer does not move.
func TestDropFromRefusingPartE2E(t *testing.T) {
	window.NeedE2E(t)
	window.OnMain(func() { dropFromLabel(t) })
}

func dropFromLabel(t *testing.T) {
	pool := darwin.PoolPush()
	defer darwin.PoolPop(pool)
	a := window.NewApp()
	if a.Err() != nil {
		t.Error(a.Err())
		return
	}
	defer a.Close()
	const height = 200
	w, err := a.NewWindow(window.Options{Title: "drop on the field", Width: 300, Height: height})
	if err != nil {
		t.Error(err)
		return
	}
	th, err := widget.NewTheme(widget.Light)
	if err != nil {
		t.Error(err)
		return
	}
	r := widget.NewRoot(w, th)
	label, field, locked := widget.NewLabel("takes nothing"), widget.NewTextField(""), widget.NewTextField("")
	locked.SetReadOnly(true)
	r.SetContent(widget.Column(label, field, locked).WithPadding(widget.Pad(20)).WithGap(20))
	pump := func() {
		for end := time.Now().Add(100 * time.Millisecond); time.Now().Before(end); {
			for ev := range a.PollTimeout(10 * time.Millisecond) {
				r.Handle(ev)
			}
			if err := r.Frame(); err != nil {
				t.Error(err)
			}
		}
	}
	pump()

	info, err := darwin.DefineClass("RaduiTestDragInfo273", "NSObject", nil, []darwin.Method{
		{Sel: "draggingPasteboard", Types: "@@:"},
		{Sel: "draggingLocation", Types: "{CGPoint=dd}@:"},
		{Sel: "draggingSequenceNumber", Types: "q@:"},
	})
	if err != nil {
		t.Error(err)
		return
	}
	pb := darwin.Class("NSPasteboard").Send("pasteboardWithUniqueName")
	defer pb.Send("releaseGlobally")
	pb.Send("clearContents")
	pb.SendBool("setString:forType:", darwin.String("dropped"), darwin.String("public.utf8-plain-text"))
	darwin.SetReply("draggingPasteboard", darwin.Reply{R0: uintptr(pb)})
	darwin.SetReply("draggingSequenceNumber", darwin.Reply{})
	drag := info.Send("alloc").Send("init")
	defer drag.Release()
	view := darwin.ID(w.Native())
	to := func(on widget.Widget) {
		rc := on.WidgetBase().WindowRect()
		darwin.SetReply("draggingLocation", darwin.Reply{F: [4]float64{rc.X + rc.W/2, height - rc.Y - rc.H/2}})
	}
	const none, copied = 0, 1
	ask := func(on widget.Widget, want uint64, when string) {
		t.Helper()
		to(on)
		if op := view.SendUint("draggingUpdated:", drag); op != want {
			t.Errorf("draggingUpdated: = %d %s, want %d", op, when, want)
		}
	}

	to(label)
	view.SendUint("draggingEntered:", drag)
	pump()
	ask(label, none, "on the label")
	ask(locked, none, "on the read-only field")
	pump()
	ask(label, none, "back on the label")
	pump()
	// No turn of the app's loop from here to the drop.
	ask(field, copied, "on the field, before the app has heard of it")
	if !view.SendBool("performDragOperation:", drag) {
		t.Error("performDragOperation: said NO")
	}
	pump()
	if got := field.Text(); got != "dropped" {
		t.Errorf("the field has %q", got)
	}

	// Taken by the field, then on the label again, and gone.
	to(field)
	view.SendUint("draggingEntered:", drag)
	pump()
	ask(field, copied, "on the field")
	ask(label, copied, "on the label before the app has heard of it")
	pump()
	ask(label, none, "on the label")
	view.Send("draggingExited:", drag)
	pump()
	ask(label, copied, "for a drag that the app has not heard of")
	pump()
}
