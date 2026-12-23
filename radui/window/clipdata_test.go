package window

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestNormalTypes(t *testing.T) {
	got := normalTypes([]string{"TARGETS", "text/html", "UTF8_STRING", "text/plain", "image/png", "text/html", "STRING", "SAVE_TARGETS"})
	if want := []string{MimeText, MimeHTML, MimePNG}; !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if got := normalTypes([]string{"image/png"}); !slices.Equal(got, []string{MimePNG}) {
		t.Errorf("no text: %v", got)
	}
	if got := normalTypes(nil); got != nil {
		t.Errorf("nothing: %v", got)
	}
	if got := ownTypes(map[string][]byte{MimePNG: nil, MimeText: nil, "a/b": nil}); !slices.Equal(got, []string{MimeText, "a/b", MimePNG}) {
		t.Errorf("own %v", got)
	}
}

// textClipBackend is the fake backend with a text clipboard and no
// clipboardBackend, as a platform without rich clipboard support.
type textClipBackend struct {
	fakeBackend
	text string
	has  bool
}

func (f *textClipBackend) setClipboard(primary bool, s string) {
	if !primary {
		f.text, f.has = s, true
	}
}
func (f *textClipBackend) clipboard(primary bool) (string, bool) { return f.text, f.has && !primary }

func TestSetClipboardDataFallback(t *testing.T) {
	a := &App{}
	fb := &textClipBackend{}
	a.be = fb
	for name, data := range map[string]map[string][]byte{
		"empty":     {},
		"no name":   {"": []byte("x")},
		"long name": {strings.Repeat("a", 256): nil},
		"newline":   {"text/x\n": nil},
	} {
		if err := a.SetClipboardData(data); err == nil || errors.Is(err, errors.ErrUnsupported) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if a.ClipboardTypes() != nil {
		t.Error("types before any copy")
	}
	// Text goes through; the rest is unsupported, by name.
	err := a.SetClipboardData(map[string][]byte{MimeText: []byte("hi"), MimePNG: {1}})
	if !errors.Is(err, errors.ErrUnsupported) || !strings.Contains(err.Error(), MimePNG) {
		t.Errorf("error %v", err)
	}
	if fb.text != "hi" {
		t.Errorf("text %q", fb.text)
	}
	if got := a.ClipboardTypes(); !slices.Equal(got, []string{MimeText}) {
		t.Errorf("types %v", got)
	}
	if d, ok := a.ClipboardData(MimeText); !ok || string(d) != "hi" {
		t.Errorf("text data %q %v", d, ok)
	}
	if _, ok := a.ClipboardData(MimePNG); ok {
		t.Error("PNG on a text-only backend")
	}
	var none App
	if err := none.SetClipboardData(map[string][]byte{MimeText: nil}); !errors.Is(err, ErrUnsupported) {
		t.Errorf("no backend: %v", err)
	}
	if none.ClipboardTypes() != nil {
		t.Error("no backend has types")
	}
	a.Close()
	if err := a.SetClipboardData(map[string][]byte{MimeText: nil}); err == nil {
		t.Error("SetClipboardData after Close")
	}
}
