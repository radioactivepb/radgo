package widget

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/png"
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/window"
)

// dataHost is a testHost with a rich clipboard.
type dataHost struct {
	*testHost
	data map[string][]byte
}

func (h *dataHost) SetClipboard(s string) { h.data = map[string][]byte{window.MimeText: []byte(s)} }
func (h *dataHost) Clipboard() (string, bool) {
	d, ok := h.data[window.MimeText]
	return string(d), ok
}
func (h *dataHost) SetClipboardData(d map[string][]byte) error { h.data = d; return nil }
func (h *dataHost) ClipboardTypes() []string {
	var ts []string
	for k := range h.data {
		ts = append(ts, k)
	}
	slices.Sort(ts)
	return ts
}
func (h *dataHost) ClipboardData(m string) ([]byte, bool) { d, ok := h.data[m]; return d, ok }

// textHost is a testHost with a text-only clipboard.
type textHost struct {
	*testHost
	text string
}

func (h *textHost) SetClipboard(s string)     { h.text = s }
func (h *textHost) Clipboard() (string, bool) { return h.text, h.text != "" }

func TestRichTextCopiesHTML(t *testing.T) {
	rt := NewRichText(
		Span{Text: "a <b> & "},
		Span{Text: "bold", Style: Bold},
		Span{Text: " "},
		Span{Text: "link", Link: "https://x.test/?a=1&b=2", Style: Italic},
		Span{Text: " H", Position: text.Subscript},
		Span{Text: "2", Color: gfx.RGB(255, 0, 16)},
		Span{Text: "O\nx", Style: Mono, Underline: true, Strikethrough: true},
	)
	rt.Selectable = true
	host := &dataHost{testHost: newTestHost(400, 200)}
	r := NewRoot(host, testTheme(t, Light))
	r.SetContent(rt)
	r.Layout()
	rt.Select(0, len(rt.Text()))
	rt.Focus()
	press(r, window.KeyC, window.ModPrimary)
	if got := string(host.data[window.MimeText]); got != rt.Text() {
		t.Errorf("text %q", got)
	}
	want := `a &lt;b&gt; &amp; <b>bold</b> <a href="https://x.test/?a=1&amp;b=2"><i>link</i></a><sub> H</sub>` +
		`<span style="color:#ff0010">2</span><code><u><s>O<br>x</s></u></code>`
	if got := string(host.data[window.MimeHTML]); got != want {
		t.Errorf("html\n got %s\nwant %s", got, want)
	}
	// Part of a span, in a heading.
	rt.HeadingLevel = 2
	if got := rt.selectionHTML(len("a <b> & b"), len("a <b> & bol")); got != "<h2><b>ol</b></h2>" {
		t.Errorf("partial %q", got)
	}
}

func TestRichTextCopyTextOnlyHost(t *testing.T) {
	rt := NewRichText(Span{Text: "plain", Style: Bold})
	rt.Selectable = true
	host := &textHost{testHost: newTestHost(200, 100)}
	r := NewRoot(host, testTheme(t, Light))
	r.SetContent(rt)
	r.Layout()
	rt.Select(0, 5)
	rt.Focus()
	press(r, window.KeyC, window.ModPrimary)
	if host.text != "plain" {
		t.Errorf("text %q", host.text)
	}
	if err := r.SetClipboardData(map[string][]byte{window.MimeText: []byte("t"), window.MimePNG: {1}}); !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("PNG on a text host: %v", err)
	}
	if host.text != "t" {
		t.Errorf("text part not copied: %q", host.text)
	}
	if got := r.ClipboardTypes(); !slices.Equal(got, []string{window.MimeText}) {
		t.Errorf("types %v", got)
	}
	if d, ok := r.ClipboardData(window.MimeText); !ok || string(d) != "t" {
		t.Errorf("text data %q %v", d, ok)
	}
	if _, ok := r.ClipboardData(window.MimePNG); ok {
		t.Error("PNG from a text host")
	}
}

func TestImageCopy(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 3, 2))
	src.SetNRGBA(1, 1, color.NRGBA{10, 200, 30, 255})
	im := NewImage(src)
	if err := im.Copy(); err == nil {
		t.Error("Copy outside a Root")
	}
	host := &dataHost{testHost: newTestHost(100, 100)}
	r := NewRoot(host, testTheme(t, Light))
	r.SetContent(im)
	r.Layout()
	if err := im.Copy(); err != nil {
		t.Fatal(err)
	}
	got, err := png.Decode(bytes.NewReader(host.data[window.MimePNG]))
	if err != nil {
		t.Fatal(err)
	}
	if got.Bounds().Dx() != 3 || color.NRGBAModel.Convert(got.At(1, 1)) != (color.NRGBA{10, 200, 30, 255}) {
		t.Errorf("copied %v, pixel %v", got.Bounds(), got.At(1, 1))
	}
	im.SetImage(nil)
	if err := im.Copy(); err == nil {
		t.Error("Copy with no picture")
	}
}

func TestRootOwnDataClipboard(t *testing.T) {
	r, _ := newTestRoot(t, 100, 100, NewLabel("x")) // testHost has no clipboard
	if r.ClipboardTypes() != nil {
		t.Error("types before a copy")
	}
	if err := r.SetClipboardData(nil); err == nil {
		t.Error("empty data accepted")
	}
	d := map[string][]byte{window.MimePNG: {1, 2}, window.MimeText: []byte("hi")}
	if err := r.SetClipboardData(d); err != nil {
		t.Fatal(err)
	}
	d[window.MimePNG][0] = 9 // the Root keeps its own copy
	if got := r.ClipboardTypes(); !slices.Equal(got, []string{window.MimeText, window.MimePNG}) {
		t.Errorf("types %v", got)
	}
	if b, ok := r.ClipboardData(window.MimePNG); !ok || b[0] != 1 {
		t.Errorf("png %v %v", b, ok)
	}
	if r.Clipboard() != "hi" {
		t.Errorf("text %q", r.Clipboard())
	}
	r.SetClipboard("only text")
	if got := r.ClipboardTypes(); !slices.Equal(got, []string{window.MimeText}) {
		t.Errorf("types after SetClipboard %v", got)
	}
	if _, ok := r.ClipboardData(window.MimePNG); ok {
		t.Error("PNG kept after SetClipboard")
	}
}

func TestSafeHref(t *testing.T) {
	for h, want := range map[string]bool{
		"https://a.b/c": true, "HTTP://a.b": true, "mailto:x@y.z": true, "/rel/path": true, "a/b?c": true,
		"javascript:alert(1)": false, "JavaScript:x": false, "data:text/html,x": false, "": false, "http://%zz": false,
	} {
		if got := safeHref(h); got != want {
			t.Errorf("safeHref(%q) = %v, want %v", h, got, want)
		}
	}
}
