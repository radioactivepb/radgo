//go:build linux

package window

import (
	"maps"
	"os"
	"slices"
)

// The rich clipboard on Wayland: every type of the map is offered on one
// wl_data_source, plus the text aliases when it has MimeText; another
// client's offer is read through the same pipe as text and drops
// (receive, at most maxReceive bytes).

// serveBytes is serve for bytes.
func serveBytes(fd int, data []byte) {
	go func() {
		f := os.NewFile(uintptr(fd), "clipboard")
		f.Write(data)
		f.Close()
	}()
}

func (b *wlBackend) setClipboardData(data map[string][]byte) error {
	c := &b.clip
	text, hasText := data[MimeText]
	if hasText && len(data) == 1 {
		b.setClipboard(false, string(text)) // the text path; clears c.data
		return nil
	}
	if b.dataMgr == nil || c.dev == nil {
		// Kept inside the app, as text is.
		c.text, c.data = string(text), data
		return nil
	}
	src, err := b.dataMgr.CreateDataSource()
	if err != nil {
		return err
	}
	var bad []string
	for _, m := range slices.Sorted(maps.Keys(data)) {
		if m == MimeText {
			continue
		}
		if src.Offer(m) != nil {
			bad = append(bad, m) // too long for a request
		}
	}
	if hasText {
		for _, m := range textMimes {
			src.Offer(m)
		}
	}
	src.OnSend = func(mime string, fd int) {
		if d, ok := data[mime]; ok {
			serveBytes(fd, d)
		} else if hasText && textAliases[mime] {
			serveBytes(fd, text)
		} else {
			closeFD(fd)
		}
	}
	src.OnCancelled = func() {
		src.Destroy()
		if c.src == src {
			c.src = nil
		}
	}
	if c.src != nil {
		c.src.Destroy()
	}
	c.src, c.text, c.data = src, string(text), data
	c.dev.SetSelection(src, b.serial)
	if bad != nil {
		return unsupportedTypes(bad)
	}
	return nil
}

func (b *wlBackend) clipboardTypes() []string {
	c := &b.clip
	if c.src != nil || c.dev == nil {
		if c.data != nil {
			return ownTypes(c.data)
		}
		if c.src != nil || c.text != "" {
			return []string{MimeText}
		}
		return nil
	}
	if c.offer == nil {
		return nil
	}
	return normalTypes(c.offer.Mimes)
}

func (b *wlBackend) clipboardData(mime string) ([]byte, bool) {
	c := &b.clip
	if c.src != nil || c.dev == nil {
		if c.data != nil {
			d, ok := c.data[mime]
			if !ok && mime == MimeText {
				return nil, false
			}
			return slices.Clone(d), ok
		}
		if mime != MimeText {
			return nil, false // our own text only
		}
	}
	if mime == MimeText {
		s, ok := b.clipboard(false)
		if !ok {
			return nil, false
		}
		return []byte(s), true
	}
	if c.offer == nil || !slices.Contains(c.offer.Mimes, mime) {
		return nil, false
	}
	offer := c.offer
	data, err := b.receive(func(fd int) error { return offer.Receive(mime, fd) })
	return data, err == nil
}

var _ clipboardBackend = (*wlBackend)(nil)
