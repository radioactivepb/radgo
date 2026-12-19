package widget

import (
	"strings"

	"git.radon.win/radon/radui-go/v2/a11y"
)

// announcement is one Root.Announce call waiting for the next sync.
type announcement struct {
	text string
	p    a11y.Politeness
}

// maxAnnounced is how many announcements wait for one frame; more drop
// the oldest, which a screen reader would have cut off anyway.
const maxAnnounced = 8

// Announce asks screen readers to say text without moving the focus, as
// a live region does on the web: a status change that shows nowhere
// focusable, such as "3 files copied", "Saved" or "Connection lost". p
// says whether it waits until the screen reader has finished what it
// is saying (a11y.Polite) or interrupts it (a11y.Assertive, for errors
// that need attention now).
//
// The text goes out at the next Root.Step(nil), after that frame's
// tree, through the root's Access (Run makes one): on Linux as AT-SPI's
// announcement event (Orca 46 and later read it), on macOS as an
// NSAccessibility announcement, on Windows as a UI Automation
// notification (Windows 10 1709 and later). It is dropped when the
// root has no Access, when no assistive technology listens, and on
// platforms without an adapter. Space around the text is trimmed and
// the text is cut to 1024 bytes; empty or all-space text is ignored
// and takes no place in the queue. At most 8 announcements wait for
// one frame; more drop the oldest. Call it on the UI goroutine.
//
// A Toast is announced already; use Announce for what the app does not
// show as a toast.
func (r *Root) Announce(text string, p a11y.Politeness) {
	if r.acc == nil || strings.TrimSpace(text) == "" {
		return // before the queue, so blank text cannot push real text out
	}
	if len(r.announced) == maxAnnounced {
		r.announced = append(r.announced[:0], r.announced[1:]...)
	}
	r.announced = append(r.announced, announcement{text, p})
}

// AccessBusy reports whether SetAccessBusy marked the widget busy.
func (b *Base) AccessBusy() bool { return b.accBusy }

// SetAccessBusy marks the widget busy (a11y.Busy) for assistive
// technologies, or clears the mark: set it while a background task
// loads or changes what the widget shows (a list being filled, a pane
// being refreshed) and clear it when the task ends, so that a screen
// reader can say the content is not ready yet. A widget with no node of
// its own (a layout container without a Label) gets a group node for
// it. It changes nothing on screen; show progress as well.
func (b *Base) SetAccessBusy(busy bool) {
	if b.accBusy != busy {
		b.accBusy = busy
		b.Invalidate()
	}
}

// AccessInvalid reports whether SetAccessInvalid marked the widget
// invalid.
func (b *Base) AccessInvalid() bool { return b.accInvalid }

// SetAccessInvalid marks the widget's value invalid (a11y.Invalid) for
// assistive technologies, or clears the mark: set it when form
// validation refuses what was entered in a field, and say why in text
// the user can reach (a label beside the field, or Root.Announce). A
// widget with no node of its own is not marked. It changes nothing on
// screen; show the error as well.
func (b *Base) SetAccessInvalid(invalid bool) {
	if b.accInvalid != invalid {
		b.accInvalid = invalid
		b.Invalidate()
	}
}

// accStates is the states SetAccessBusy and SetAccessInvalid set.
func (b *Base) accStates() a11y.State {
	var s a11y.State
	if b.accBusy {
		s |= a11y.Busy
	}
	if b.accInvalid {
		s |= a11y.Invalid
	}
	return s
}
