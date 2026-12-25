package window

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// MIME types for the clipboard (App.SetClipboardData) and drag and drop.
// They are the interchange names on every platform; each backend maps
// them to its own formats.
const (
	// MimeText is UTF-8 text. App.SetClipboard offers it.
	MimeText = "text/plain;charset=utf-8"
	// MimeHTML is an HTML fragment in UTF-8, as rich text from a
	// browser or a word processor ("HTML Format" on Windows, whose
	// header is added and taken off by the backend).
	MimeHTML = "text/html"
	// MimeURIList is a list of URIs, one per line with CRLF line ends
	// (RFC 2483): file:// URIs for files copied in a file manager
	// (CF_HDROP on Windows, file URLs on macOS).
	MimeURIList = "text/uri-list"
	// MimePNG is a PNG image. Windows also offers and reads it as a
	// device-independent bitmap (CF_DIBV5, CF_DIB) for apps that do not
	// know PNG.
	MimePNG = "image/png"
)

// maxClipboardMime bounds the length of a type name.
const maxClipboardMime = 255

// maxClipboardData bounds a type read from the clipboard: 64 MiB, as
// x11.MaxSelection and Wayland's maxReceive.
// Tests lower it.
var maxClipboardData = 64 << 20

// clipboardBackend is the rich clipboard of a backend. A backend without
// it offers and reads text only.
type clipboardBackend interface {
	// setClipboardData takes the clipboard with data (not empty, a
	// copy the backend may keep). It returns an error matching
	// errors.ErrUnsupported naming the types it could not offer, after
	// offering the others.
	setClipboardData(data map[string][]byte) error
	// clipboardTypes lists the types on the clipboard as MIME types,
	// MimeText first when there is text in any form.
	clipboardTypes() []string
	// clipboardData reads one type, at most maxClipboardData bytes.
	clipboardData(mime string) ([]byte, bool)
}

// clipboardReader is a clipboardBackend that says why it has no data:
// ErrClipboardTooLarge, or ErrNoClipboardData for anything else.
type clipboardReader interface {
	readClipboardData(mime string) ([]byte, error)
}

var errNoClipboardData = errors.New("window: no clipboard data")

// SetClipboardData puts one item on the clipboard, offered in several
// types at once, keyed by MIME type: MimeText, MimeHTML, MimeURIList,
// MimePNG, or any other MIME type, which other apps of the same kind
// understand. Apps that paste pick the type they like best, so offer
// plain text beside richer forms. The data is copied, so the map may
// change after the call. SetClipboard(text) is SetClipboardData with
// MimeText alone. The primary selection stays text only.
//
// It fails for an empty map, an empty type name or one over 255 bytes,
// and after Close or the app's error. A type the platform cannot carry
// (on macOS, a MIME type with no Uniform Type Identifier) is left out:
// the others are offered, and the error, which matches
// errors.ErrUnsupported, names the ones left out.
func (a *App) SetClipboardData(data map[string][]byte) error {
	if a.be == nil {
		return ErrUnsupported
	}
	if a.err != nil {
		return a.err
	}
	if a.closed {
		return errAppClosed
	}
	if len(data) == 0 {
		return errNoClipboardData
	}
	cp := make(map[string][]byte, len(data))
	for k, v := range data {
		if k == "" || len(k) > maxClipboardMime || strings.ContainsAny(k, "\x00\r\n") {
			return fmt.Errorf("window: bad clipboard type %q", k)
		}
		cp[k] = slices.Clone(v)
		if cp[k] == nil {
			cp[k] = []byte{}
		}
	}
	if cb, ok := a.be.(clipboardBackend); ok {
		return cb.setClipboardData(cp)
	}
	text, ok := cp[MimeText]
	if ok {
		a.be.setClipboard(false, string(text))
	}
	delete(cp, MimeText)
	if len(cp) > 0 {
		return unsupportedTypes(slices.Sorted(maps.Keys(cp)))
	}
	return nil
}

// unsupportedTypes is SetClipboardData's error for types left out.
func unsupportedTypes(types []string) error {
	return unsupportedError("window: clipboard types not supported here: " + strings.Join(types, ", "))
}

// ClipboardTypes lists the types the clipboard's owner offers, as MIME
// types, best first as the owner lists them; MimeText comes first when
// the clipboard holds text in any form (the platforms' other names for
// text are left out, since ClipboardData(MimeText) reads them all). It
// is nil when the clipboard is empty, and asks the owner on X11 and
// Wayland, waiting as Clipboard does.
func (a *App) ClipboardTypes() []string {
	if a.be == nil || a.err != nil || a.closed {
		return nil
	}
	if cb, ok := a.be.(clipboardBackend); ok {
		return cb.clipboardTypes()
	}
	if _, ok := a.be.clipboard(false); ok {
		return []string{MimeText}
	}
	return nil
}

// ClipboardData reads one type from the clipboard, waiting for its owner
// as Clipboard does. MimeText gives the text as UTF-8 whatever form the
// owner offers it in. ok is false when the type is not offered, the
// owner did not send it in time, or it is over 64 MiB (refused rather
// than cut short).
func (a *App) ClipboardData(mime string) (data []byte, ok bool) {
	if a.be == nil || a.err != nil || a.closed || mime == "" {
		return nil, false
	}
	if cb, ok := a.be.(clipboardBackend); ok {
		return cb.clipboardData(mime)
	}
	if mime == MimeText {
		if s, ok := a.be.clipboard(false); ok {
			return []byte(s), true
		}
	}
	return nil, false
}

// SetClipboardData puts data on the clipboard (App.SetClipboardData).
func (w *Window) SetClipboardData(data map[string][]byte) error { return w.app.SetClipboardData(data) }

// ClipboardTypes lists the clipboard's types (App.ClipboardTypes).
func (w *Window) ClipboardTypes() []string { return w.app.ClipboardTypes() }

// ClipboardData reads one type from the clipboard (App.ClipboardData).
func (w *Window) ClipboardData(mime string) ([]byte, bool) { return w.app.ClipboardData(mime) }

// textAliases are the other names of UTF-8 text on X11 and Wayland.
var textAliases = map[string]bool{
	"text/plain;charset=utf-8": true, "text/plain;charset=UTF-8": true, "UTF8_STRING": true,
	"text/plain": true, "TEXT": true, "STRING": true, "COMPOUND_TEXT": true,
}

// normalTypes turns the types an owner offers into ClipboardTypes's
// list: duplicates and the text aliases go, MimeText comes first when
// any text form was there.
func normalTypes(offered []string) []string {
	var out []string
	text := false
	seen := map[string]bool{}
	for _, m := range offered {
		if textAliases[m] {
			text = true
			continue
		}
		if m == "" || seen[m] || isPlatformTarget(m) {
			continue
		}
		seen[m] = true
		out = append(out, m)
	}
	if text {
		out = append([]string{MimeText}, out...)
	}
	return out
}

// isPlatformTarget reports X11 selection targets that are not data
// (TARGETS, TIMESTAMP and the like) and other non-MIME names.
func isPlatformTarget(m string) bool {
	return !strings.Contains(m, "/")
}

// ownTypes is ClipboardTypes for data the app put there itself.
func ownTypes(data map[string][]byte) []string {
	ks := slices.Sorted(maps.Keys(data))
	if i := slices.Index(ks, MimeText); i > 0 {
		ks = append(append([]string{MimeText}, ks[:i]...), ks[i+1:]...)
	}
	return ks
}
