//go:build linux

package window

import (
	"crypto/rand"
	"slices"

	"git.radon.win/radon/radgo/radui/platform/wayland"
)

// Knowing whether a selection is still ours (#439). A compositor ignores
// a set_selection whose serial is too old (a copy made from a timer after
// another program copied, or before any input) and does not say so: the
// source is never cancelled. So each source offers, last, a type nobody
// else has. A selection event that comes once the compositor has seen the
// request, and does not have that type, means the source is not the
// selection, and reads then go to the offer like any other client's.

// wlSource is a source of the clipboard or of the primary selection.
type wlSource interface {
	comparable
	Offer(mime string) error
	Destroy() error
}

// wlCopies are the sources of one selection that the compositor has not
// cancelled, oldest first.
type wlCopies[S wlSource] struct {
	live   []wlCopy[S]
	newest S    // the source of the last copy
	asked  bool // the compositor has seen newest's set_selection
}

type wlCopy[S wlSource] struct {
	src  S
	mark string // the type only src offers
}

// add notes src, about to be set as the selection, and offers its mark.
// The mark has no slash, as UTF8_STRING has none, so that programs
// listing types to the user take it for a protocol name and leave it out
// (normalTypes does). It is random since a process number is the same in
// two sandboxes.
func (k *wlCopies[S]) add(src S) {
	mark := "RADGO_OWN_" + rand.Text()
	src.Offer(mark)
	k.live = append(k.live, wlCopy[S]{src, mark})
	k.newest, k.asked = src, false
}

// cancelled destroys src, which the compositor has cancelled, and clears
// *cur if it was that.
func (k *wlCopies[S]) cancelled(cur *S, src S) {
	src.Destroy()
	k.live = slices.DeleteFunc(k.live, func(c wlCopy[S]) bool { return c.src == src })
	var none S
	if *cur == src {
		*cur = none
	}
}

// check compares the selection, which offers mimes, with the sources: it
// sets *cur to the newest one if that is the selection and to nil if
// not, and destroys older ones that are not. The newest is kept in either
// case: were its offer still on the way, destroying it would empty the
// clipboard, and here it only counts again once the offer is there.
func (k *wlCopies[S]) check(cur *S, mimes []string) {
	if !k.asked {
		return // mimes may be from before the copy
	}
	var none S
	*cur = none
	k.live = slices.DeleteFunc(k.live, func(c wlCopy[S]) bool {
		held := slices.Contains(mimes, c.mark)
		if c.src == k.newest {
			if held {
				*cur = c.src
			}
			return false
		}
		if !held {
			c.src.Destroy()
		}
		return !held
	})
}

// afterCopy calls f when the compositor has seen the requests so far.
func (b *wlBackend) afterCopy(f func()) {
	d, ok := b.conn.Lookup(1).(*wayland.Display) // wl_display is always object 1
	if !ok {
		return
	}
	if cb, err := d.Sync(); err == nil {
		cb.OnDone = func(uint32) { f() }
	}
}

// setSelection makes src, whose types are offered, the clipboard.
func (b *wlBackend) setSelection(src *wayland.DataSource) {
	c := &b.clip
	c.copies.add(src)
	src.OnCancelled = func() { c.copies.cancelled(&c.src, src) }
	// The source before it is destroyed when the compositor cancels it,
	// not here: with it gone first there would be no clipboard for a
	// moment, for others to read or a clipboard manager to fill (#284).
	c.src = src
	c.dev.SetSelection(src, b.serial)
	b.afterCopy(func() {
		if c.copies.newest != src {
			return
		}
		c.copies.asked = true
		// Only a client with the keyboard focus is told the selection.
		// Without it c.offer may be an old one; the selection comes
		// with the focus.
		if b.kbFocus != nil && c.offer != nil {
			c.copies.check(&c.src, c.offer.Mimes)
		}
	})
}

// setPrimarySelection is setSelection for the primary selection.
func (b *wlBackend) setPrimarySelection(src *wayland.PrimarySource) {
	c := &b.clip
	c.pcopies.add(src)
	src.OnCancelled = func() { c.pcopies.cancelled(&c.psrc, src) }
	c.psrc = src
	c.pdev.SetSelection(src, b.serial)
	b.afterCopy(func() {
		if c.pcopies.newest != src {
			return
		}
		c.pcopies.asked = true
		if b.kbFocus != nil && c.poffer != nil {
			c.pcopies.check(&c.psrc, c.poffer.Mimes)
		}
	})
}

// serveText answers a request for a text source's data: s for the text
// types, nothing for another (the mark).
func serveText(mime string, fd int, s string) {
	if !textAliases[mime] {
		closeFD(fd)
		return
	}
	serve(fd, s)
}
