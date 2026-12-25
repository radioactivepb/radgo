package widget

import (
	"strconv"
	"testing"

	"git.radon.win/radon/radgo/radui/window"
)

// Stepping through a DiffView's changes tells a screen reader which
// change it went to.
func TestDiffStepAnnounced(t *testing.T) {
	ad := &announceFake{fakeAdapter: &fakeAdapter{active: true}}
	r := announceRoot(t, ad)
	d := NewDiffView()
	d.SetTexts("a\nb\nc\nd\ne\nf\ng\n", "a\nB\nc\nd\ne\nF\ng\n", nil)
	r.SetContent(d)
	r.Layout()
	r.SetFocus(d)
	r.Step(nil)
	ad.take()
	say := func(key window.Key, mods window.Mods, want string) {
		t.Helper()
		d.Event(&KeyEvent{Key: key, Mods: mods, Pressed: true})
		r.Step(nil)
		if want != "" {
			want = strconv.Itoa(int(r.accessWin)) + ":" + want + ":0"
		}
		if got := ad.take(); want == "" && len(got) != 0 || want != "" && (len(got) != 1 || got[0] != want) {
			t.Errorf("announced %q, want %q", got, want)
		}
	}
	say(window.KeyF7, 0, "1 of 2. Removed: b. Added: B")
	say(window.KeyF7, 0, "2 of 2. Removed: f. Added: F")
	say(window.KeyF7, 0, "") // there is no third
	say(window.KeyF7, window.ModShift, "1 of 2. Removed: b. Added: B")
}
