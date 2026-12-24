package window

import "git.radon.win/radon/radgo/radui/internal/lostkey"

// Releases the user did not make: the window lost the keyboard or the
// mouse in the middle of a press. The app gets them, so that nothing
// stays pressed, but they must not click.

// lostPos is where a lost button release is reported, both ways: far
// outside any window. widget.Root knows it and cancels the press
// (widget/root.go, lostRelease).
const lostPos = -1 << 20

// loseKeys marks the key releases queued since the queue had n events as
// made up. widget.Root asks for the mark (lostkey.Is).
func (a *App) loseKeys(n int) {
	for i := n; i < len(a.queue); i++ {
		if k, ok := a.queue[i].(KeyEvent); ok && !k.Pressed {
			k.lost = true
			a.queue[i] = k
		}
	}
}

func init() {
	lostkey.Is = func(ev any) bool {
		k, ok := ev.(KeyEvent)
		return ok && k.lost
	}
}
