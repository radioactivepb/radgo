//go:build linux

package window

import (
	"bytes"
	"slices"
	"testing"
	"time"
)

// TestX11RichClipboardE2E copies HTML, a file list and a large image
// between two App connections, both ways:
//
//	Xvfb :99 & RADUI_E2E=1 DISPLAY=:99 go test -run X11RichClipboard ./window
func TestX11RichClipboardE2E(t *testing.T) {
	needX11E2E(t)
	a, b := NewApp(), NewApp()
	defer a.Close()
	defer b.Close()
	if a.Err() != nil || b.Err() != nil {
		t.Fatal(a.Err(), b.Err())
	}
	img := bytes.Repeat([]byte("\x89PNG-ish"), 300000) // 2.4 MB: INCR
	data := map[string][]byte{
		MimeText:    []byte("two files"),
		MimeHTML:    []byte("<p>two <b>files</b></p>"),
		MimeURIList: []byte("file:///tmp/a\r\nfile:///tmp/b%20c\r\n"),
		MimePNG:     img,
	}
	if err := a.SetClipboardData(data); err != nil {
		t.Fatal(err)
	}
	want := []string{MimeText, MimePNG, MimeHTML, MimeURIList}
	if got := a.ClipboardTypes(); !slices.Equal(got, want) {
		t.Errorf("A's own types %v", got)
	}
	serving(a, func() {
		got := b.ClipboardTypes()
		for _, m := range want {
			if !slices.Contains(got, m) {
				t.Errorf("B sees types %v, missing %s", got, m)
			}
		}
		if got[0] != MimeText {
			t.Errorf("B's types %v: text not first", got)
		}
		for m, d := range data {
			if g, ok := b.ClipboardData(m); !ok || !bytes.Equal(g, d) {
				t.Errorf("B reads %s: %d bytes, %v", m, len(g), ok)
			}
		}
		if s, ok := b.Clipboard(); !ok || s != "two files" {
			t.Errorf("B reads the text %q %v", s, ok)
		}
		if _, ok := b.ClipboardData("image/gif"); ok {
			t.Error("B read a type nobody offered")
		}
	})

	// The other way, without text.
	if err := b.SetClipboardData(map[string][]byte{MimeHTML: []byte("<i>only html</i>")}); err != nil {
		t.Fatal(err)
	}
	for range a.PollTimeout(50 * time.Millisecond) { // A sees SelectionClear
	}
	serving(b, func() {
		if got := a.ClipboardTypes(); !slices.Equal(got, []string{MimeHTML}) {
			t.Errorf("A sees types %v", got)
		}
		if d, ok := a.ClipboardData(MimeHTML); !ok || string(d) != "<i>only html</i>" {
			t.Errorf("A reads HTML %q %v", d, ok)
		}
		if s, ok := a.Clipboard(); ok {
			t.Errorf("A reads text %q from an HTML-only clipboard", s)
		}
	})

	// Text again: the rich types are gone.
	b.SetClipboard("plain")
	serving(b, func() {
		if got := a.ClipboardTypes(); !slices.Equal(got, []string{MimeText}) {
			t.Errorf("types after SetClipboard %v", got)
		}
	})
}
