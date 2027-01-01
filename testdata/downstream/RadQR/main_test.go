package main

import (
	"bytes"
	"git.radon.win/radon/radgo/radlib/image/qr"
	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
	"image/png"
	"testing"
)

func TestExport(t *testing.T) {
	for level := qr.L; level <= qr.H; level++ {
		s := "RadGo – 東京 123"
		enc := qr.Encoder{Level: level, KeepLevel: true, ECI: true}
		c, err := enc.Encode([]byte(s))
		if err != nil {
			t.Fatal(err)
		}
		data, err := export(c, "png")
		if err != nil {
			t.Fatal(err)
		}
		im, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		r, err := qr.Decode(im)
		if err != nil || r.Text != s || r.Level != level {
			t.Fatal(level, err)
		}
		svg, _ := export(c, "svg")
		if !bytes.HasPrefix(svg, []byte("<svg ")) {
			t.Fatal("missing SVG")
		}
	}
}
func TestWindow(t *testing.T) {
	for i, mode := range []widget.Scheme{widget.Light, widget.Dark} {
		theme, err := widgettest.Theme(mode)
		if err != nil {
			t.Fatal(err)
		}
		h := widgettest.New(t, widget.NewLabel(""), &widgettest.Options{Width: 640, Height: 680, Theme: theme})
		h.Root().SetContent(build(h.Root()))
		h.Frame()
		if !h.Find(a11y.RoleButton, "Export PNG").Enabled() {
			t.Fatal("export disabled")
		}
		r, err := qr.Decode(h.Image())
		if err != nil || r.Text != "https://git.radon.win/radon/radgo" {
			t.Fatal(i, err)
		}
	}
}
