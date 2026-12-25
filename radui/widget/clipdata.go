package widget

import (
	"bytes"
	"errors"
	"html"
	"image/png"
	"maps"
	"net/url"
	"slices"
	"strings"

	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/window"
)

// DataClipboarder is implemented by hosts whose clipboard carries more
// than text (images, HTML, file lists), as window.Window does. Types are
// MIME types (window.MimeText, MimeHTML, MimeURIList, MimePNG).
type DataClipboarder interface {
	// SetClipboardData puts one item, offered in several types, on the
	// clipboard: data is keyed by type.
	SetClipboardData(data map[string][]byte) error
	// ClipboardTypes lists the types on the clipboard.
	ClipboardTypes() []string
	// ClipboardData returns the clipboard's contents in one type, and
	// false when it does not have them.
	ClipboardData(mime string) ([]byte, bool)
}

var _ DataClipboarder = (*window.Window)(nil)

// errNoDataClipboard is SetClipboardData's error for types other than
// text on a host whose clipboard holds text only.
var errNoDataClipboard = errors.Join(errors.ErrUnsupported, errors.New("widget: the host's clipboard holds text only"))

// SetClipboardData puts data, keyed by MIME type, on the clipboard
// (window.App.SetClipboardData). On a host whose clipboard holds only
// text, window.MimeText goes there and the call returns an error
// matching errors.ErrUnsupported for the rest; without a clipboard host
// the Root keeps everything itself, as it keeps text.
func (r *Root) SetClipboardData(data map[string][]byte) error {
	if c, ok := r.host.(DataClipboarder); ok {
		return c.SetClipboardData(data)
	}
	if len(data) == 0 {
		return errors.New("widget: no clipboard data")
	}
	text, hasText := data[window.MimeText]
	if c, ok := r.host.(Clipboarder); ok {
		if hasText {
			c.SetClipboard(string(text))
		}
		if len(data) > 1 || !hasText {
			return errNoDataClipboard
		}
		return nil
	}
	r.clipboard = string(text)
	r.clipData = make(map[string][]byte, len(data))
	for k, v := range data {
		r.clipData[k] = bytes.Clone(v)
	}
	return nil
}

// ClipboardTypes lists the MIME types on the clipboard, window.MimeText
// first when it holds text (window.App.ClipboardTypes).
func (r *Root) ClipboardTypes() []string {
	if c, ok := r.host.(DataClipboarder); ok {
		return c.ClipboardTypes()
	}
	if c, ok := r.host.(Clipboarder); ok {
		if _, ok := c.Clipboard(); ok {
			return []string{window.MimeText}
		}
		return nil
	}
	if r.clipData != nil {
		ks := slices.Sorted(maps.Keys(r.clipData))
		if i := slices.Index(ks, window.MimeText); i > 0 {
			ks = append(append([]string{window.MimeText}, ks[:i]...), ks[i+1:]...)
		}
		return ks
	}
	if r.clipboard != "" {
		return []string{window.MimeText}
	}
	return nil
}

// ClipboardData reads one MIME type from the clipboard
// (window.App.ClipboardData).
func (r *Root) ClipboardData(mime string) ([]byte, bool) {
	if c, ok := r.host.(DataClipboarder); ok {
		return c.ClipboardData(mime)
	}
	if _, ok := r.host.(Clipboarder); ok || r.clipData == nil {
		if mime == window.MimeText {
			if s := r.Clipboard(); s != "" {
				return []byte(s), true
			}
		}
		return nil, false
	}
	d, ok := r.clipData[mime]
	return bytes.Clone(d), ok
}

// ClipboardRequester is implemented by hosts that read the clipboard in
// the background, as window.Window does: the answer to RequestClipboard
// comes as a window.ClipboardEvent with the returned id, through
// Root.Handle.
type ClipboardRequester interface {
	// RequestClipboard starts a read and returns its id.
	RequestClipboard(window.ClipboardRequest) int
	// CancelClipboard ends the read with that id.
	CancelClipboard(id int)
}

var _ ClipboardRequester = (*window.Window)(nil)

// RequestClipboard reads the clipboard without making the window wait for
// the program that owns it (window.Window.RequestClipboard), and calls
// done with the answer on the UI goroutine. cancel ends the read, after
// which done is not called; it does nothing once done was called.
//
// When the host is not a ClipboardRequester, the clipboard is read as
// ClipboardData and PrimarySelection do, and done is called before
// RequestClipboard returns.
func (r *Root) RequestClipboard(q window.ClipboardRequest, done func(window.ClipboardEvent)) (cancel func()) {
	h, ok := r.host.(ClipboardRequester)
	if !ok {
		done(r.clipboardNow(q))
		return func() {}
	}
	if r.clipReads == nil {
		r.clipReads = map[int]func(window.ClipboardEvent){}
	}
	id := h.RequestClipboard(q)
	r.clipReads[id] = done
	return func() {
		if r.clipReads[id] != nil {
			delete(r.clipReads, id)
			h.CancelClipboard(id)
		}
	}
}

// clipboardNow answers q from a host that only reads at once.
func (r *Root) clipboardNow(q window.ClipboardRequest) window.ClipboardEvent {
	types := q.Types
	if len(types) == 0 {
		types = []string{window.MimeText}
	}
	e := window.ClipboardEvent{Primary: q.Primary}
	for _, m := range types {
		var d []byte
		ok := false
		if !q.Primary {
			d, ok = r.ClipboardData(m)
		} else if m == window.MimeText {
			s := r.PrimarySelection()
			d, ok = []byte(s), s != ""
		}
		if ok {
			e.Type, e.Data = m, d
			return e
		}
	}
	e.Err = window.ErrNoClipboardData
	return e
}

// Copy puts the picture on the clipboard as a PNG (window.MimePNG). It
// fails when the image is not in a Root's tree, shows no picture, or the
// clipboard can't hold images.
func (im *Image) Copy() error {
	r := im.Root()
	if r == nil {
		return errors.New("widget: image not in a window")
	}
	if im.src == nil || im.src.W == 0 || im.src.H == 0 {
		return errors.New("widget: no picture to copy")
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, im.src); err != nil {
		return err
	}
	return r.SetClipboardData(map[string][]byte{window.MimePNG: buf.Bytes()})
}

// copySelection puts the selected text on the clipboard as plain text
// and as HTML (bold, italic, code, links and the like kept).
func (t *RichText) copySelection() {
	a, b := t.Selection()
	s := t.altText(a, b)
	r := t.Root()
	if s == "" || r == nil {
		return
	}
	if _, ok := r.host.(DataClipboarder); !ok {
		r.SetClipboard(s)
		return
	}
	if r.SetClipboardData(map[string][]byte{window.MimeText: []byte(s), window.MimeHTML: []byte(t.selectionHTML(a, b))}) != nil {
		r.SetClipboard(s)
	}
}

// selectionHTML is bytes [a, b) of Text as an HTML fragment.
func (t *RichText) selectionHTML(a, b int) string {
	var out strings.Builder
	if t.HeadingLevel >= 1 && t.HeadingLevel <= 6 {
		out.WriteString("<h" + string(rune('0'+t.HeadingLevel)) + ">")
	}
	pos := 0
	for i := range t.spans {
		s := &t.spans[i]
		st := s.Text
		if s.shown() {
			st = text.ObjectReplacement
		}
		lo, hi := max(a, pos), min(b, pos+len(st))
		pos += len(st)
		if lo >= hi {
			continue
		}
		part := s.Text // a picture: its whole alternative text
		if !s.shown() {
			part = st[lo-(pos-len(st)) : hi-(pos-len(st))]
		}
		var open, close []string
		tag := func(o, c string) { open = append(open, o); close = append([]string{c}, close...) }
		if href, ok := s.Link.(string); ok && safeHref(href) {
			tag(`<a href="`+html.EscapeString(href)+`">`, "</a>")
		}
		switch s.Style {
		case Bold:
			tag("<b>", "</b>")
		case Italic:
			tag("<i>", "</i>")
		case BoldItalic:
			tag("<b><i>", "</i></b>")
		case Mono:
			tag("<code>", "</code>")
		}
		if s.Underline {
			tag("<u>", "</u>")
		}
		if s.Strikethrough {
			tag("<s>", "</s>")
		}
		switch s.Position {
		case text.Superscript:
			tag("<sup>", "</sup>")
		case text.Subscript:
			tag("<sub>", "</sub>")
		}
		if c := s.Color; c.A != 0 {
			tag(`<span style="color:`+cssColor(c.R, c.G, c.B)+`">`, "</span>")
		}
		out.WriteString(strings.Join(open, ""))
		out.WriteString(strings.ReplaceAll(html.EscapeString(part), "\n", "<br>"))
		out.WriteString(strings.Join(close, ""))
	}
	if t.HeadingLevel >= 1 && t.HeadingLevel <= 6 {
		out.WriteString("</h" + string(rune('0'+t.HeadingLevel)) + ">")
	}
	return out.String()
}

func cssColor(r, g, b uint8) string {
	const hex = "0123456789abcdef"
	return string([]byte{'#', hex[r>>4], hex[r&15], hex[g>>4], hex[g&15], hex[b>>4], hex[b&15]})
}

// safeHref reports whether a link may go into the HTML copy: a relative
// reference or one with the scheme http, https or mailto. Rich-text targets
// differ in how well they sanitize, so javascript: and the like are dropped.
func safeHref(h string) bool {
	if h == "" {
		return false
	}
	u, err := url.Parse(h)
	if err != nil {
		return false
	}
	switch strings.ToLower(u.Scheme) {
	case "", "http", "https", "mailto":
		return true
	}
	return false
}
