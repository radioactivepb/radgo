//go:build linux

package window

import (
	"maps"
	"slices"
)

// The rich clipboard on X11: SetClipboardData owns CLIPBOARD with one
// target per MIME type (the type's name interned as an atom), plus the
// usual text targets when it has MimeText; TARGETS lists them. Another
// client's TARGETS are read and their names looked up (atomName, cached),
// and a type is read with a ConvertSelection of its atom, INCR included,
// at most x11.MaxSelection bytes. Text keeps its own path (x11Clip and
// Selections.Get), so Clipboard reads it as before.
//
// Without a selection window, or when another client owns CLIPBOARD so
// that taking it failed, the data is kept inside the app as text is:
// until another client takes the clipboard.

// x11ClipData is the rich clipboard set last, or nil.
type x11ClipData struct {
	data  map[string][]byte
	owner uint32 // as x11Clip.owner: the owner when kept inside the app
	kept  bool   // kept inside the app rather than served
}

func (b *x11Backend) setClipboardData(data map[string][]byte) error {
	text, hasText := data[MimeText]
	if hasText && len(data) == 1 {
		b.setClipboard(false, string(text)) // the text path; clears b.richClip
		return nil
	}
	sel := b.sel
	cd := &x11ClipData{data: data}
	b.clip.text[0], b.clip.has[0], b.clip.owner[0] = "", false, 0
	if sel == nil {
		cd.kept = true
		b.keepRich(cd, text, hasText)
		return nil
	}
	names := slices.Sorted(maps.Keys(data))
	names = slices.DeleteFunc(names, func(m string) bool { return m == MimeText })
	atoms, err := b.c.InternAtoms(names...)
	if err != nil {
		return err
	}
	extra := make(map[uint32][]byte, len(names))
	for i, a := range atoms {
		extra[a] = data[names[i]]
	}
	if sel.SetData(false, string(text), hasText, extra) != nil {
		owner, err := sel.Owner(false)
		if err == nil && owner != 0 && owner != sel.Window() {
			b.richClip = nil // another client has it: the copy goes nowhere, as text's
			return nil
		}
		cd.kept, cd.owner = true, owner
		b.keepRich(cd, text, hasText)
		return nil
	}
	b.richClip = cd
	return nil
}

// keepRich keeps cd inside the app, its text where Clipboard finds it.
func (b *x11Backend) keepRich(cd *x11ClipData, text []byte, hasText bool) {
	b.richClip = cd
	if hasText {
		b.clip.text[0], b.clip.has[0], b.clip.owner[0] = string(text), true, cd.owner
	}
}

// ownRich returns the rich data the app still holds, dropping it once
// another client took the clipboard.
func (b *x11Backend) ownRich() map[string][]byte {
	cd := b.richClip
	if cd == nil {
		return nil
	}
	if b.sel == nil {
		return cd.data
	}
	owner, err := b.sel.Owner(false)
	if err == nil && owner != b.sel.Window() && !(cd.kept && owner == cd.owner) {
		b.richClip = nil
		return nil
	}
	return cd.data
}

// maxClipTargets caps the TARGETS atoms looked up for another client's
// clipboard.
const maxClipTargets = 1024

func (b *x11Backend) clipboardTypes() []string {
	if d := b.ownRich(); d != nil {
		return ownTypes(d)
	}
	if b.sel != nil && !b.clip.has[0] {
		// Another client's list (or our own text's targets).
		if ts, err := b.sel.Targets(false); err == nil {
			ts = ts[:min(len(ts), maxClipTargets)] // a buggy owner may list millions
			names := make([]string, 0, len(ts))
			for _, t := range ts {
				if n := b.targetName(t); n != "" {
					names = append(names, n)
				}
			}
			return normalTypes(names)
		}
	}
	if _, ok := b.clipboard(false); ok {
		return []string{MimeText}
	}
	return nil
}

// targetName is an atom's name, cached with the drag and drop names when
// XDND is set up.
func (b *x11Backend) targetName(a uint32) string {
	if b.dnd.ok {
		return b.atomName(a)
	}
	n, _ := b.c.GetAtomName(a)
	return n
}

func (b *x11Backend) clipboardData(mime string) ([]byte, bool) {
	if d := b.ownRich(); d != nil {
		v, ok := d[mime]
		return slices.Clone(v), ok
	}
	if mime == MimeText {
		s, ok := b.clipboard(false)
		if !ok {
			return nil, false
		}
		return []byte(s), true
	}
	if b.sel == nil || b.clip.has[0] {
		return nil, false // only text inside the app
	}
	a, err := b.c.InternAtom(mime, true)
	if err != nil || a == 0 {
		return nil, false // no client ever named the type
	}
	data, err := b.sel.Read(false, a)
	if err != nil {
		return nil, false
	}
	return data, true
}

var _ clipboardBackend = (*x11Backend)(nil)
