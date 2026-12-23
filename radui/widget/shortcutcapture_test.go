package widget

import (
	"testing"

	"git.radon.win/radon/radgo/radui/window"
)

// captureHost is a testHost that records SetShortcutCapture calls.
type captureHost struct {
	*testHost
	on    bool
	calls int
}

func (h *captureHost) SetShortcutCapture(on bool) bool {
	h.on = on
	h.calls++
	return true
}

// TestShortcutEditorCapture: the host's shortcut capture is on exactly
// while the editor records, however the recording ends (#116).
func TestShortcutEditorCapture(t *testing.T) {
	setup := func(t *testing.T) (*Root, *captureHost, *ShortcutEditor, *Action) {
		save, find, wrap := keymapTestActions()
		ed := NewShortcutEditor(NewKeymap(save, find, wrap))
		h := &captureHost{testHost: newTestHost(600, 400)}
		r := NewRoot(h, testTheme(t, Light))
		r.SetContent(ed)
		frame(t, r)
		if h.calls != 0 {
			t.Fatalf("%d capture calls before recording", h.calls)
		}
		if !ed.record(save, false) || !h.on {
			t.Fatalf("recording %v, capture %v", ed.recording, h.on)
		}
		return r, h, ed, save
	}
	ways := []struct {
		name string
		end  func(r *Root, ed *ShortcutEditor)
	}{
		{"recorded", func(r *Root, _ *ShortcutEditor) { press(r, window.KeyQ, window.ModPrimary) }},
		{"escape", func(r *Root, _ *ShortcutEditor) { press(r, window.KeyEscape, 0) }},
		{"focus moved", func(r *Root, ed *ShortcutEditor) { r.SetFocus(ed.filter) }},
		{"focus cleared", func(r *Root, _ *ShortcutEditor) { r.SetFocus(nil) }},
		{"hidden", func(_ *Root, ed *ShortcutEditor) { ed.SetHidden(true) }},
		{"disabled", func(_ *Root, ed *ShortcutEditor) { ed.SetDisabled(true) }},
		{"removed", func(r *Root, _ *ShortcutEditor) { r.SetContent(NewLabel("")) }},
		{"window closed", func(r *Root, _ *ShortcutEditor) { r.frameClosed() }},
	}
	for _, way := range ways {
		t.Run(way.name, func(t *testing.T) {
			r, h, ed, _ := setup(t)
			way.end(r, ed)
			if h.on || ed.recording != nil || ed.rec.capture != nil {
				t.Errorf("after %s: capture %v, recording %v", way.name, h.on, ed.recording)
			}
		})
	}

	t.Run("record again", func(t *testing.T) {
		r, h, ed, save := setup(t)
		if !ed.record(save, true) || !h.on {
			t.Fatalf("second record: capture %v", h.on)
		}
		press(r, window.KeyEscape, 0)
		if h.on {
			t.Error("capture left on")
		}
	})

	t.Run("another editor", func(t *testing.T) {
		save, find, wrap := keymapTestActions()
		k := NewKeymap(save, find, wrap)
		a, b := NewShortcutEditor(k), NewShortcutEditor(k)
		h := &captureHost{testHost: newTestHost(600, 800)}
		r := NewRoot(h, testTheme(t, Light))
		r.SetContent(Column(a, b))
		frame(t, r)
		a.record(save, false)
		b.record(find, false)
		if a.recording != nil || b.recording != find || !h.on {
			t.Fatalf("a %v, b %v, capture %v", a.recording, b.recording, h.on)
		}
	})
}
