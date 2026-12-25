package window

import (
	"errors"
	"os"
	"strings"
	"testing"
)

// TestClipboardTooLargeWindows reads the real clipboard with a lower
// limit. It runs where nobody's clipboard is lost: in CI, or with
// RADUI_CLIPBOARD_TEST=1.
func TestClipboardTooLargeWindows(t *testing.T) {
	if os.Getenv("CI") == "" && os.Getenv("RADUI_CLIPBOARD_TEST") == "" {
		t.Skip("replaces the clipboard: set RADUI_CLIPBOARD_TEST=1")
	}
	a := NewApp()
	defer a.Close()
	w, err := a.NewWindow(Options{})
	if err != nil {
		t.Skip(err)
	}
	const other = "application/x-radgo-test"
	if err := a.SetClipboardData(map[string][]byte{MimeText: []byte(strings.Repeat("x", 5000)), other: make([]byte, 5000)}); err != nil {
		t.Fatal(err)
	}
	defer func(n int) { maxClipboardData = n }(maxClipboardData)
	for limit, want := range map[int]error{4000: ErrClipboardTooLarge, 64 << 20: nil} {
		maxClipboardData = limit
		for _, m := range []string{MimeText, other} {
			w.RequestClipboard(ClipboardRequest{Types: []string{m}})
			evs := clipEvents(a)
			if len(evs) != 1 || !errors.Is(evs[0].Err, want) || (evs[0].Data == nil) != (want != nil) {
				t.Errorf("%s at most %d bytes: %d events, first error %v, want %v", m, limit, len(evs), evs[0].Err, want)
			}
		}
		w.RequestClipboard(ClipboardRequest{Types: []string{"application/x-radgo-none"}})
		if evs := clipEvents(a); len(evs) != 1 || !errors.Is(evs[0].Err, ErrNoClipboardData) {
			t.Errorf("a type that isn't there: %+v", evs)
		}
	}
}
