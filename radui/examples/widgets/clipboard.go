package main

import (
	"bytes"
	"fmt"
	"image/png"
	"strings"

	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/window"
)

// clipboardPage shows the rich clipboard: Paste lists what the
// clipboard holds and shows a picture, HTML or a file list; Copy puts
// the picture back on the clipboard as PNG; Copy rich text offers text
// and HTML at once.
func clipboardPage(root *widget.Root, say func(string)) widget.Widget {
	well := widget.NewImage(nil)
	types := widget.NewLabel("Copy a screenshot, rich text from a browser or files in the file manager, then press Paste.")
	got := widget.NewLabel("")
	paste := widget.NewButton("Paste", func() {
		ts := root.ClipboardTypes()
		types.SetText("On the clipboard: " + strings.Join(ts, ", "))
		switch {
		case has(ts, window.MimePNG):
			d, ok := root.ClipboardData(window.MimePNG)
			if !ok {
				say("The picture could not be read (over 64 MiB, or the app did not answer)")
				return
			}
			img, err := png.Decode(bytes.NewReader(d))
			if err != nil {
				say("Not a PNG: " + err.Error())
				return
			}
			well.SetImage(img)
			got.SetText(fmt.Sprintf("A %dx%d picture", img.Bounds().Dx(), img.Bounds().Dy()))
		case has(ts, window.MimeURIList):
			d, _ := root.ClipboardData(window.MimeURIList)
			got.SetText("Files:\n" + strings.TrimSpace(string(d)))
		case has(ts, window.MimeHTML):
			d, _ := root.ClipboardData(window.MimeHTML)
			got.SetText("HTML:\n" + string(d))
		case has(ts, window.MimeText):
			d, _ := root.ClipboardData(window.MimeText)
			got.SetText("Text:\n" + string(d))
		default:
			got.SetText("Nothing this page can show")
		}
	})
	copyImage := widget.NewButton("Copy picture", func() {
		if err := well.Copy(); err != nil {
			say("Copy: " + err.Error())
		} else {
			say("Picture copied as PNG")
		}
	})
	copyRich := widget.NewButton("Copy rich text", func() {
		err := root.SetClipboardData(map[string][]byte{
			window.MimeText: []byte("radui: bold and a link"),
			window.MimeHTML: []byte(`radui: <b>bold</b> and a <a href="https://example.com">link</a>`),
		})
		if err != nil {
			say("Copy: " + err.Error())
		} else {
			say("Copied text and HTML; paste into a word processor")
		}
	})
	return widget.Padded(widget.Pad(16), widget.Column(
		widget.Row(paste, copyImage, copyRich),
		types,
		got,
		widget.Grow(well, 1),
	))
}

func has(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
